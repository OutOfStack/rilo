// Package clickhouse runs queries and reads metadata of ClickHouse servers for the desktop client.
package clickhouse

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	ch "github.com/ClickHouse/clickhouse-go/v2"
	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/jackc/pgx/v5"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
)

// ClickHouse error codes that change the message shown to the user.
const (
	codeUnknownDatabase  = 81
	codeReadOnly         = 164
	codeUnknownUser      = 192
	codeWrongPassword    = 193
	codeRequiredPassword = 194
	codeSessionNotFound  = 372
	codeAuthentication   = 516
)

var (
	errInvalidCA        = errors.New("ca_file contains no valid PEM certificates")
	errDatabaseMismatch = errors.New("could not verify the connected database")
	errDatabaseMissing  = errors.New("database does not exist")
	errCertificate      = errors.New("TLS certificate verification failed. Check host and advanced ca_file")
	errHostLookup       = errors.New("host lookup failed")
	errConnectTimeout   = errors.New("connection timed out")
	errConnection       = errors.New("connection failed. Check host, Use TLS and the HTTP port, usually 8443 with TLS or 8123 without")
	errAuthentication   = errors.New("authentication failed")
	errServerRejected   = errors.New("ClickHouse rejected connection")
)

const (
	queryServer  = "SELECT version(), currentUser(), currentDatabase(), getSetting('readonly')"
	queryRunning = `SELECT user, toString(address) AS address, if(client_name = '', http_user_agent, client_name) AS client,
 round(elapsed, 1) AS seconds, read_rows, formatReadableSize(memory_usage) AS memory, query_id, query
 FROM system.processes WHERE query_id <> queryID() ORDER BY elapsed DESC`
	killQuery = "KILL QUERY WHERE query_id = {id:String} SYNC"
)

// The server renders every value as text, so no type needs its own conversion.
const format = "TabSeparatedWithNamesAndTypes"

// A larger row is an error, so it cannot exhaust memory.
const maxRow = 32 << 20

// Conn runs one statement per HTTP request. A server session starts only when a statement needs one.
type Conn struct {
	db    driver.Conn
	guard bool
	// Users with readonly=1 cannot write, and the server refuses every setting sent for them.
	locked   bool
	timeout  time.Duration
	target   string
	database string // Sent with each request until USE changes it for the session.
	session  string
	closed   bool
}

// Connect verifies the server, the user and the database.
func Connect(ctx context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, t.ConnectTimeout())
	defer cancel()
	options := &ch.Options{
		Protocol:    ch.HTTP,
		Addr:        []string{net.JoinHostPort(t.Host, strconv.Itoa(int(t.Port)))},
		Auth:        ch.Auth{Username: t.Username, Password: t.Password},
		DialTimeout: t.ConnectTimeout(),
		// Contexts end requests first. This only bounds a server that never answers.
		ReadTimeout:  t.QueryTimeout() + 10*time.Second,
		MaxOpenConns: 1,
		MaxIdleConns: 1,
		TransportFunc: func(t *http.Transport) (http.RoundTripper, error) {
			return transport{t}, nil
		},
	}
	options.ClientInfo.Products = append(options.ClientInfo.Products, struct{ Name, Version string }{Name: "Rilo", Version: "0"})
	if t.TLS {
		options.TLS = &tls.Config{ServerName: t.Host, MinVersion: tls.VersionTLS12}
		if t.CAFile != "" {
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(t.CA) {
				return nil, engine.Info{}, errInvalidCA
			}
			options.TLS.RootCAs = roots
		}
		// Without a password, the driver would log in with a client certificate.
		options.HttpHeaders = map[string]string{"X-ClickHouse-SSL-Certificate-Auth": "off"}
	}
	db, err := ch.Open(options)
	if err != nil {
		return nil, engine.Info{}, errConnection
	}
	c := &Conn{db: db, guard: t.Guard, timeout: t.QueryTimeout(), target: t.Database, database: t.Database}
	rows, err := c.rows(ch.Context(ctx, ch.WithSettings(ch.Settings{"database": t.Database})), queryServer)
	if err != nil {
		_ = db.Close()
		return nil, engine.Info{}, connectError(ctx, err)
	}
	if len(rows) != 1 || rows[0][2] != t.Database {
		_ = db.Close()
		return nil, engine.Info{}, errDatabaseMismatch
	}
	c.locked = rows[0][3] == "1"
	info := engine.Info{Version: rows[0][0], User: rows[0][1], Database: rows[0][2], Schema: rows[0][2]}
	info.Latency = time.Since(start).Milliseconds()
	return c, info, nil
}

type transport struct{ *http.Transport }

// RoundTrip drops a setting that the driver always sends. It has no effect on text results,
// and older servers, such as 25.3, then refuse users who cannot change settings.
func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	q := r.URL.Query()
	q.Del("http_write_exception_in_output_format")
	r.URL.RawQuery = q.Encode()
	return t.Transport.RoundTrip(r)
}

func connectError(ctx context.Context, err error) error {
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	if e, ok := errors.AsType[*ch.Exception](err); ok {
		switch e.Code {
		case codeUnknownUser, codeWrongPassword, codeRequiredPassword, codeAuthentication:
			return fmt.Errorf("%w (%d). Check credentials and access rules", errAuthentication, e.Code)
		case codeUnknownDatabase:
			return errDatabaseMissing
		default:
			return fmt.Errorf("%w (%d)", errServerRejected, e.Code)
		}
	}
	switch {
	case errors.As(err, &cert):
		return errCertificate
	case errors.As(err, &dns):
		return errHostLookup
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		return errConnectTimeout
	default:
		return errConnection
	}
}

// Close releases the connection. The server drops an unused session by itself.
func (c *Conn) Close(context.Context) {
	c.closed = true
	_ = c.db.Close()
}

// Closed reports whether Close was called. A lost connection is replaced by the next request.
func (c *Conn) Closed() bool { return c.closed }

// InTransaction is always false, because ClickHouse has no general transactions.
func (c *Conn) InTransaction() bool { return false }

// Activity lists the queries that run on the connected server.
func (c *Conn) Activity(ctx context.Context) engine.Outcome {
	return c.Run(ctx, []string{queryRunning}, 500)
}

// The server refuses writes in read-only mode too, but not KILL QUERY.
var guardedRead = regexp.MustCompile(`(?i)^[\s(]*(select|with|from|values|show|explain|describe|desc|exists|set|use)\b`)

var (
	// These look only for words, also inside names and text. Finding real clauses would need a full parser.
	mentionsInsert = regexp.MustCompile(`(?i)\binsert\b`)
	parallelWith   = regexp.MustCompile(`(?is)\bparallel(\W+|\W*(/\*|--|//|#).*\b)with\b`)
	// A needless session does no harm, so this only looks for the word.
	changesSession = regexp.MustCompile(`(?is)^\s*(set|use|execute|create\b.*\btemporary)\b`)
	changesDefault = regexp.MustCompile(`(?i)^\s*use\b`)
	firstWord      = regexp.MustCompile(`^[\s(]*(\w+)`)
	serverVersion  = regexp.MustCompile(`\s*\(version [^()]*(\([^()]*\))?\)\s*$`)
)

// Run executes the statements in order and stops at the first error.
func (c *Conn) Run(ctx context.Context, statements []string, limit int) (out engine.Outcome) {
	start := time.Now()
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = "I"
	}()
	sql := strings.Join(statements, "\n")
	if strings.TrimSpace(sql) == "" || strings.ContainsRune(sql, 0) {
		out.Error = "Select non-empty SQL without NUL characters."
		return out
	}
	preview := engine.NewPreview(limit)
	for i, statement := range statements {
		where, earlier := "", ""
		if len(statements) > 1 {
			where = fmt.Sprintf("Statement %d: ", i+1)
		}
		if i > 0 {
			earlier = " Earlier statements ran."
		}
		if c.guard && !guardedRead.MatchString(statement) {
			out.Error = where + "Read-only mode blocks writes. Only queries such as SELECT can run." + earlier
			return out
		}
		// It can hide KILL QUERY, BACKUP and INSERT behind an allowed statement.
		if c.guard && parallelWith.MatchString(statement) {
			out.Error = where + "Read-only mode blocks PARALLEL WITH." + earlier
			return out
		}
		result, err := c.run(ctx, statement, preview)
		if err != nil {
			out.Error = where + strings.TrimSuffix(describe(ctx, err), ".") + "."
			if ctx.Err() != nil && !c.guard && (!guardedRead.MatchString(statement) || mentionsInsert.MatchString(statement) || parallelWith.MatchString(statement)) {
				out.Error += " ClickHouse keeps the changes it already made."
			}
			if e, ok := errors.AsType[*ch.Exception](err); ok && e.Code == codeReadOnly && c.guard && mentionsInsert.MatchString(statement) {
				out.Error += " In read-only mode a query that contains the word insert cannot change settings."
			}
			out.Error += earlier
			return out
		}
		if len(out.Results) < engine.MaxResults {
			out.Results = append(out.Results, result)
		} else {
			out.Error = "Only the first 100 statement results are shown."
		}
	}
	return out
}

func (c *Conn) run(ctx context.Context, sql string, preview *engine.Preview) (engine.Result, error) {
	settings := ch.Settings{}
	if c.database != "" {
		settings["database"] = c.database
	}
	if c.guard && !c.locked {
		// Level 2 allows other settings, but also INSERT INTO FUNCTION. Level 1 allows neither.
		settings["readonly"] = 2
		if mentionsInsert.MatchString(sql) {
			settings["readonly"] = 1
		}
		settings["cancel_http_readonly_queries_on_client_close"] = 1
	}
	session := c.session
	if session != "" {
		// Fail instead of silently continuing without the settings and temporary tables.
		settings["session_check"] = 1
	} else if changesSession.MatchString(sql) {
		session = rand.Text()
	}
	if session != "" {
		settings["session_id"] = session
		settings["session_timeout"] = 3600
	}
	id := rand.Text()
	result := engine.Result{Rows: [][]*string{}}
	reads := guardedRead.MatchString(sql)
	var err error
	result.Columns, err = c.query(ch.Context(ctx, ch.WithSettings(settings), ch.WithQueryID(id)), sql, func(row []*string) bool {
		// Stopping early could cut a write short.
		return preview.Keep(&result, row) || !reads
	})
	if ctx.Err() != nil || errors.Is(err, bufio.ErrTooLong) || result.Truncated && reads {
		// The server does not stop by itself when Rilo stops reading.
		c.kill(ctx, id)
	}
	if e, ok := errors.AsType[*ch.Exception](err); ok && e.Code == codeSessionNotFound {
		c.session, c.database = "", c.target
	}
	if err != nil {
		return result, err
	}
	c.session = session
	if changesDefault.MatchString(sql) {
		c.database = ""
	}
	if word := firstWord.FindStringSubmatch(sql); word != nil {
		result.Tag = strings.ToUpper(word[1])
	}
	if len(result.Columns) > 0 {
		result.Tag += fmt.Sprintf(" %d", len(result.Rows))
	}
	return result, nil
}

// ponytail: behind a load balancer this can reach another server, which does not know the query.
func (c *Conn) kill(ctx context.Context, id string) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	_, _ = c.rows(ctx, killQuery, ch.Named("id", id))
}

// query calls each for every row until it returns false.
func (c *Conn) query(ctx context.Context, sql string, each func([]*string) bool, args ...any) ([]engine.Column, error) {
	columns := []engine.Column{}
	stream, err := c.db.QueryFormat(ctx, format, sql, args...)
	if err != nil {
		return columns, err
	}
	defer func() { _ = stream.Close() }()
	// Line breaks inside values are escaped.
	lines := bufio.NewScanner(stream)
	lines.Buffer(nil, maxRow)
	for n := 0; lines.Scan(); n++ {
		row := cells(lines.Text())
		switch {
		case n == 0:
			for _, name := range row {
				columns = append(columns, engine.Column{Name: text(name)})
			}
		case len(row) != len(columns):
			// An error cut the output short. Err reports it.
		case n == 1:
			for i, kind := range row {
				columns[i].Type = text(kind)
			}
		case !each(row):
			return columns, nil
		}
	}
	return columns, lines.Err()
}

// rows returns the rows of a metadata query as text.
func (c *Conn) rows(ctx context.Context, sql string, args ...any) ([][]string, error) {
	var list [][]string
	_, err := c.query(ctx, sql, func(row []*string) bool {
		values := make([]string, len(row))
		for i, v := range row {
			values[i] = text(v)
		}
		list = append(list, values)
		return true
	}, args...)
	return list, err
}

var unescape = strings.NewReplacer(`\\`, `\`, `\'`, "'", `\n`, "\n", `\t`, "\t", `\r`, "\r", `\0`, "\x00", `\b`, "\b", `\f`, "\f")

func cells(line string) []*string {
	parts := strings.Split(line, "\t")
	row := make([]*string, len(parts))
	for i, part := range parts {
		if part != `\N` {
			// A String can hold any bytes.
			s := strings.ToValidUTF8(unescape.Replace(part), "\uFFFD")
			row[i] = &s
		}
	}
	return row
}

func text(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func describe(ctx context.Context, err error) string {
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "Statement cancelled after timeout."
	case ctx.Err() != nil:
		return "Statement cancelled."
	case errors.Is(err, bufio.ErrTooLong):
		return "A row is larger than 32 MB. Select fewer columns."
	case strings.Contains(err.Error(), "trailing FORMAT clause"):
		return "Remove the FORMAT clause. Rilo shows every result as a table."
	}
	if e, ok := errors.AsType[*ch.Exception](err); ok {
		if e.Code == codeSessionNotFound {
			return "The server ended this tab's session. Its SET, USE and temporary tables are gone. Run again to continue without them."
		}
		return fmt.Sprintf("%d · %s", e.Code, serverVersion.ReplaceAllString(e.Message, ""))
	}
	if e, ok := errors.AsType[*ch.HTTPError](err); ok {
		return fmt.Sprintf("The server answered with HTTP status %d.", e.StatusCode)
	}
	return "Request interrupted. Outcome unknown."
}

// Quote returns a dotted name with quoted parts. ClickHouse reads backslashes in it as escapes.
func Quote(parts ...string) string {
	return strings.ReplaceAll(pgx.Identifier(parts).Sanitize(), `\`, `\\`)
}
