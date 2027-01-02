// Package clickhouse runs queries and reads metadata of ClickHouse servers for the desktop client.
package clickhouse

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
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
	codeLockedSetting    = 452
	codeAuthentication   = 516
	codeNothingToKill    = 785
)

var (
	errDatabaseMismatch = errors.New("could not verify the connected database")
	errDatabaseMissing  = errors.New("database does not exist")
	errCertificate      = errors.New("TLS certificate verification failed. Check host and advanced ca_file")
	errHostLookup       = errors.New("host lookup failed")
	errConnectTimeout   = errors.New("connection timed out")
	errConnection       = errors.New("connection failed. Check host, Use TLS and the HTTP port, usually 8443 with TLS or 8123 without")
	errAuthentication   = errors.New("authentication failed")
	errServerRejected   = errors.New("ClickHouse rejected connection")
	errStillRunning     = errors.New("ClickHouse did not confirm that it stopped the statement, so it may still run")
	errMessage          = errors.New("ClickHouse sent a row with the wrong number of columns")
	errPreviewRunning   = errors.New("The preview is full. ClickHouse did not confirm that it stopped the statement, so it may still run") //nolint:staticcheck // Shown as is.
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

const (
	// Behind a balancer that picks servers at random, this reaches one of three servers in 98 of 100 cases.
	killTries = 10
	// These usually ended with their connection, so more tries would only delay Cancel.
	killReadTries = 4
)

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
	lost     bool // The server ended the session, and nothing new has run since.
	closed   bool
}

// Connect verifies the server, the user and the database.
func Connect(ctx context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, t.ConnectTimeout())
	defer cancel()
	options := &ch.Options{
		Protocol:     ch.HTTP,
		Addr:         []string{net.JoinHostPort(t.Host, strconv.Itoa(int(t.Port)))},
		Auth:         ch.Auth{Username: t.Username, Password: t.Password},
		DialTimeout:  t.ConnectTimeout(),
		MaxOpenConns: 1,
		MaxIdleConns: 1,
		TransportFunc: func(t *http.Transport) (http.RoundTripper, error) {
			// Contexts end requests. An export has no time limit, and its first row can take long.
			t.ResponseHeaderTimeout = 0
			return transport{t}, nil
		},
	}
	options.ClientInfo.Products = append(options.ClientInfo.Products, struct{ Name, Version string }{Name: "Rilo", Version: "0"})
	if t.TLS {
		config, err := t.TLSConfig()
		if err != nil {
			return nil, engine.Info{}, err
		}
		options.TLS = config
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

// request is attached to the context of a request that needs more than the driver offers.
type request struct {
	server string // The server that answered.
	last   bool   // Closes the connection afterwards.
}

type requestKey struct{}

// RoundTrip drops a setting that the driver always sends. It has no effect on text results,
// and older servers, such as 25.3, then refuse users who cannot change settings.
func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	q := r.URL.Query()
	q.Del("http_write_exception_in_output_format")
	r.URL.RawQuery = q.Encode()
	own, _ := r.Context().Value(requestKey{}).(*request)
	r.Close = own != nil && own.last
	res, err := t.Transport.RoundTrip(r)
	if own != nil && err == nil {
		own.server = res.Header.Get("X-Clickhouse-Server-Display-Name")
	}
	return res, err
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
	return c.Run(ctx, []string{queryRunning}, engine.NewPreview(500), false)
}

var overview = []engine.Query{
	{Name: "Users", SQL: queryUsers}, {Name: "Roles", SQL: queryRoles}, {Name: "Grants", SQL: queryGrants}, {Name: "Functions", SQL: queryFunctions}, {Name: "Disks", SQL: queryDisks}, {Name: "Cluster nodes", SQL: queryClusters},
}

// Overview lists the access rights, disks and cluster nodes that the connected server knows.
func (c *Conn) Overview(ctx context.Context) []engine.Section {
	return engine.Sections(overview, func(sql string) engine.Outcome { return c.Run(ctx, []string{sql}, engine.NewPreview(500), false) })
}

// The server refuses writes in read-only mode too, but not KILL QUERY.
var guardedRead = regexp.MustCompile(`(?i)^[\s(]*(select|with|from|values|show|explain|describe|desc|exists|set|use)\b`)

var (
	// These look only for words, also inside names and text. Finding real clauses would need a full parser.
	mentionsInsert = regexp.MustCompile(`(?i)\binsert\b`)
	parallelWith   = regexp.MustCompile(`(?is)\bparallel(\W+|\W*(/\*|--|//|#).*\b)with\b`)
	// A needless session does no harm, so this only looks for the word.
	changesSession = regexp.MustCompile(`(?is)^\s*(set|use|execute|create\b.*\btemporary)\b`)
	firstWord      = regexp.MustCompile(`^[\s(]*(\w+)`)
	serverVersion  = regexp.MustCompile(`\s*\(version [^()]*(\([^()]*\))?\)\s*$`)
)

const sessionLost = "The server ended this tab's session. Its SET, USE and temporary tables are gone. Run again to continue without them"

// Run executes the statements in order and stops at the first error.
func (c *Conn) Run(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) (out engine.Outcome) {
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
	// A repeated query could read other tables without the session.
	if readOnly && c.lost {
		out.Error = sessionLost + "."
		return out
	}
	guard := c.guard || readOnly
	for i, statement := range statements {
		where, earlier := "", ""
		if len(statements) > 1 {
			where = fmt.Sprintf("Statement %d: ", i+1)
		}
		if i > 0 {
			earlier = " Earlier statements ran."
		}
		if ctx.Err() != nil {
			out.Error = where + describe(ctx, ctx.Err()) + "." + earlier
			return out
		}
		if guard && !guardedRead.MatchString(statement) {
			out.Error = where + "Read-only mode blocks writes. Only queries such as SELECT can run." + earlier
			return out
		}
		// It can hide KILL QUERY, BACKUP and INSERT behind an allowed statement.
		if guard && parallelWith.MatchString(statement) {
			out.Error = where + "Read-only mode blocks PARALLEL WITH." + earlier
			return out
		}
		result, err := c.run(ctx, statement, sink, guard)
		if err != nil {
			if errors.Is(err, errPreviewRunning) {
				out.Add(result)
			}
			out.Error = where + describe(ctx, err) + "."
			if ctx.Err() != nil && !guard && (!guardedRead.MatchString(statement) || mentionsInsert.MatchString(statement) || parallelWith.MatchString(statement)) {
				out.Error += " ClickHouse keeps the changes it already made."
			}
			if errors.Is(err, errStillRunning) {
				out.Error += " " + errStillRunning.Error() + "."
			}
			if e, ok := errors.AsType[*ch.Exception](err); ok && e.Code == codeReadOnly && guard && mentionsInsert.MatchString(statement) {
				out.Error += " In read-only mode a query that contains the word insert cannot change settings."
			}
			out.Error += earlier
			return out
		}
		out.Add(result)
	}
	return out
}

func (c *Conn) run(ctx context.Context, sql string, sink *engine.Sink, guard bool) (engine.Result, error) {
	// The server stops a query by itself when the connection closes, but only in its read-only mode.
	reads := guardedRead.MatchString(sql) && !changesSession.MatchString(sql) && !mentionsInsert.MatchString(sql) && !parallelWith.MatchString(sql)
	readonly := !c.locked && (guard || reads)
	result, err := c.send(ctx, sql, sink, readonly)
	if e, ok := errors.AsType[*ch.Exception](err); ok && readonly && !guard && (e.Code == codeLockedSetting || e.Code == codeReadOnly) {
		// An administrator or the query itself controls these settings.
		return c.send(ctx, sql, sink, false)
	}
	return result, err
}

func (c *Conn) send(ctx context.Context, sql string, sink *engine.Sink, readonly bool) (engine.Result, error) {
	settings := ch.Settings{}
	if c.database != "" {
		settings["database"] = c.database
	}
	if readonly {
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
	reads := guardedRead.MatchString(sql)
	own := &request{}
	running := false
	result, err := c.query(ch.Context(context.WithValue(ctx, requestKey{}, own), ch.WithSettings(settings), ch.WithQueryID(id)), sql, func(r *engine.Result, row []*string) bool {
		// Stopping early could cut a write short.
		return sink.Keep(r, row) || !reads
	})
	cut := result.Truncated && reads && !sink.Limited(sql)
	if ctx.Err() != nil || errors.Is(err, bufio.ErrTooLong) || cut {
		// The server does not always stop by itself when Rilo stops reading.
		tries := killTries
		if readonly {
			tries = killReadTries
		}
		if killed := c.kill(ctx, id, own.server, tries); !killed && !readonly {
			// Without a server name, a query that ended by itself looks the same.
			running = cut && own.server != ""
			if err != nil {
				err = errors.Join(err, errStillRunning)
			}
		}
	}
	if e, ok := errors.AsType[*ch.Exception](err); ok && e.Code == codeSessionNotFound {
		c.session, c.database, c.lost = "", c.target, true
	}
	if err != nil {
		return result, err
	}
	c.session, c.lost = session, false
	if word := firstWord.FindStringSubmatch(sql); word != nil {
		result.Tag = strings.ToUpper(word[1])
	}
	if result.Tag == "USE" {
		c.database = ""
	}
	if len(result.Columns) > 0 {
		result.Tag += fmt.Sprintf(" %d", len(result.Rows))
	}
	if running {
		return result, errPreviewRunning
	}
	return result, nil
}

// kill stops a query and reports whether it ended. Behind a load balancer a request can reach a server that does not know
// the query, so kill tries again. The name of the query's server is empty if it has not answered yet.
// KILL QUERY ON CLUSTER needs more permissions, and it waits behind other distributed DDL.
func (c *Conn) kill(ctx context.Context, id, server string, tries int) bool {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	for range tries {
		// Some balancers choose a server only for a new connection.
		own := &request{last: true}
		list, err := c.rows(context.WithValue(ctx, requestKey{}, own), killQuery, ch.Named("id", id))
		if len(list) > 0 && list[0][0] == "finished" {
			return true
		}
		// Older servers answer with nothing. It also means that the query ended by itself, if its own server says so.
		// ponytail: servers can share a configured display name. Nothing else in the answer tells them apart.
		e, _ := errors.AsType[*ch.Exception](err)
		unknown := err == nil && len(list) == 0 || e != nil && e.Code == codeNothingToKill
		if unknown && server != "" && own.server == server {
			return true
		}
	}
	return false
}

// query calls each for every row until it returns false.
func (c *Conn) query(ctx context.Context, sql string, each func(*engine.Result, []*string) bool, args ...any) (engine.Result, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	result := engine.Result{Columns: []engine.Column{}, Rows: [][]*string{}}
	stream, err := c.db.QueryFormat(ctx, format, sql, args...)
	if err != nil {
		return result, err
	}
	defer func() { _ = stream.Close() }()
	// Line breaks inside values are escaped.
	lines := bufio.NewScanner(stream)
	lines.Buffer(nil, maxRow)
	broken := false
	for n := 0; lines.Scan(); n++ {
		row := cells(lines.Text())
		switch {
		case n == 0:
			for _, name := range row {
				result.Columns = append(result.Columns, engine.Column{Name: text(name)})
			}
		case len(row) != len(result.Columns):
			// An error cut the output short, which Err reports. An empty line precedes the row of WITH TOTALS.
			broken = broken || lines.Text() != ""
		case n == 1:
			for i, kind := range row {
				result.Columns[i].Type = text(kind)
			}
		case !each(&result, row):
			stop() // Otherwise Close waits for up to 64 KB more.
			return result, nil
		}
	}
	if err = lines.Err(); err == nil && broken {
		err = errMessage
	}
	return result, err
}

// rows returns the rows of a metadata query as text.
func (c *Conn) rows(ctx context.Context, sql string, args ...any) ([][]string, error) {
	var list [][]string
	_, err := c.query(ctx, sql, func(_ *engine.Result, row []*string) bool {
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

// describe returns the message without its final period.
func describe(ctx context.Context, err error) string {
	switch {
	case errors.Is(err, errPreviewRunning): // Even if the context ended during the kill.
		return err.Error()
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "Statement cancelled after timeout"
	case ctx.Err() != nil:
		return "Statement cancelled"
	case errors.Is(err, bufio.ErrTooLong):
		return "A row is larger than 32 MB. Select fewer columns"
	case errors.Is(err, errMessage):
		return err.Error()
	case strings.Contains(err.Error(), "trailing FORMAT clause"):
		return "Remove the FORMAT clause. Rilo shows every result as a table"
	}
	if e, ok := errors.AsType[*ch.Exception](err); ok {
		if e.Code == codeSessionNotFound {
			return sessionLost
		}
		return fmt.Sprintf("%d · %s", e.Code, strings.TrimSuffix(serverVersion.ReplaceAllString(e.Message, ""), "."))
	}
	if e, ok := errors.AsType[*ch.HTTPError](err); ok {
		return fmt.Sprintf("The server answered with HTTP status %d", e.StatusCode)
	}
	return "Request interrupted. Outcome unknown"
}

// Quote returns a dotted name with quoted parts. ClickHouse reads backslashes in it as escapes.
func Quote(parts ...string) string {
	return strings.ReplaceAll(pgx.Identifier(parts).Sanitize(), `\`, `\\`)
}
