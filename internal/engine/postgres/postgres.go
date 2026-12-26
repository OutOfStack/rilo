package postgres

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/outofstack/rilo/internal/profiles"
)

// PostgreSQL error codes that change the message shown to the user.
const (
	codeInvalidAuthorization = "28000"
	codeInvalidPassword      = "28P01"
	codeUnknownDatabase      = "3D000"
	codeSyntaxError          = "42601"
	codeQueryCanceled        = "57014"
)

var (
	errClientDefaults   = errors.New("invalid PostgreSQL client defaults")
	errInvalidCA        = errors.New("ca_file contains no valid PEM certificates")
	errDatabaseMismatch = errors.New("could not verify the connected database")
	errDatabaseMissing  = errors.New("database does not exist")
	errCertificate      = errors.New("TLS certificate verification failed. Check host and advanced ca_file")
	errHostLookup       = errors.New("host lookup failed")
	errConnectTimeout   = errors.New("connection timed out")
	errTLSConnection    = errors.New("connection failed. Check host, port and server TLS support")
	errConnection       = errors.New("connection failed. Check host and port")
	errAuthentication   = errors.New("authentication failed")
	errServerRejected   = errors.New("PostgreSQL rejected connection")
)

// Info describes the verified database and the session used to connect.
type Info struct {
	Version  string
	User     string
	Database string
	Schema   string
	PID      uint32
	Latency  int64
}

// Connect opens a PostgreSQL session using only the resolved target settings.
func Connect(ctx context.Context, t profiles.Target) (*pgx.Conn, Info, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, t.ConnectTimeout())
	defer cancel()
	var info Info
	// Parse a constant, then assign validated fields directly. Never interpolate a DSN.
	cfg, err := pgx.ParseConfig("host=127.0.0.1 port=5432 sslmode=disable sslcertmode=disable user=rilo password=unused dbname=postgres")
	if err != nil {
		return nil, info, errClientDefaults
	}
	cfg.Host, cfg.Port, cfg.Database, cfg.User, cfg.Password = t.Host, t.Port, t.Database, t.Username, t.Password
	cfg.Fallbacks = nil
	cfg.ConnectTimeout = t.ConnectTimeout()
	cfg.MaxProtocolMessageBodyLen = 32 << 20
	if t.TLS {
		cfg.TLSConfig = &tls.Config{ServerName: t.Host, MinVersion: tls.VersionTLS12}
		if t.CAFile != "" {
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(t.CA) {
				return nil, info, errInvalidCA
			}
			cfg.TLSConfig.RootCAs = roots
		}
	}
	cfg.RuntimeParams = map[string]string{"application_name": t.Postgres.Application, "client_encoding": "UTF8", "standard_conforming_strings": "on"}
	if path := t.SearchPath(); path != "" {
		cfg.RuntimeParams["search_path"] = path
	}
	if t.Guard {
		cfg.RuntimeParams["default_transaction_read_only"] = "on"
	}
	cfg.BuildContextWatcherHandler = func(c *pgconn.PgConn) ctxwatch.Handler {
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, DeadlineDelay: 4 * time.Second}
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, info, connectError(err, t.TLS)
	}
	err = c.QueryRow(ctx, "SELECT current_user, current_database(), COALESCE(current_schema(), '')").Scan(&info.User, &info.Database, &info.Schema)
	if err != nil || info.Database != t.Database {
		Close(ctx, c)
		return nil, info, errDatabaseMismatch
	}
	info.Version = c.PgConn().ParameterStatus("server_version")
	info.PID = c.PgConn().PID()
	info.Latency = time.Since(start).Milliseconds()
	return c, info, nil
}

// Close gives a session a short cleanup window even after its request was cancelled.
func Close(ctx context.Context, c *pgx.Conn) {
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = c.Close(ctx)
}

func connectError(err error, secure bool) error {
	var pg *pgconn.PgError
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	switch {
	case errors.As(err, &pg):
		switch pg.Code {
		case codeInvalidPassword, codeInvalidAuthorization:
			// Servers that only accept TLS reject the endpoint before checking the password.
			if pg.Code == codeInvalidAuthorization && !secure {
				return fmt.Errorf("%w (%s). The server may require TLS. Turn on Use TLS or check access rules", errAuthentication, pg.Code)
			}
			return fmt.Errorf("%w (%s). Check credentials and access rules", errAuthentication, pg.Code)
		case codeUnknownDatabase:
			return errDatabaseMissing
		default:
			return fmt.Errorf("%w (%s)", errServerRejected, pg.Code)
		}
	case errors.As(err, &cert):
		return errCertificate
	case errors.As(err, &dns):
		return errHostLookup
	case errors.Is(err, context.DeadlineExceeded):
		return errConnectTimeout
	case secure:
		return errTLSConnection
	default:
		return errConnection
	}
}

// Column describes a result field and its PostgreSQL type.
type Column struct{ Name, Type string }

// Result holds one statement’s preview. A nil cell represents SQL NULL.
type Result struct {
	Columns   []Column
	Rows      [][]*string
	Tag       string
	Truncated bool
}

// Outcome records the results and final session state for a run.
type Outcome struct {
	Results []Result
	Error   string
	Tx      string
	Elapsed int64
	Closed  bool
}

type budget struct{ rows, bytes int }

func (b *budget) read(c *pgx.Conn, r *pgconn.ResultReader) (Result, error) {
	result := Result{Columns: []Column{}, Rows: [][]*string{}}
	for _, f := range r.FieldDescriptions() {
		typ := fmt.Sprintf("oid %d", f.DataTypeOID)
		if t, ok := c.TypeMap().TypeForOID(f.DataTypeOID); ok {
			typ = t.Name
		}
		result.Columns = append(result.Columns, Column{f.Name, typ})
	}
	for r.NextRow() {
		if b.rows == 0 || b.bytes <= 0 {
			result.Truncated = true
			break
		}
		raw := r.Values()
		row := make([]*string, len(raw))
		for i, v := range raw {
			b.bytes -= len(v) + 8
			if b.bytes < 0 {
				break
			}
			if v != nil {
				s := string(v)
				row[i] = &s
			}
		}
		if b.bytes < 0 {
			result.Truncated = true
			break
		}
		result.Rows = append(result.Rows, row)
		b.rows--
	}
	// Drain rows beyond the preview. Cancelling here could undo later statements.
	tag, err := r.Close()
	result.Tag = tag.String()
	return result, err
}

var guardedRead = regexp.MustCompile(`(?i)^\s*(select|with|values|show|table|explain)\b`)

// Run executes the supplied SQL and drains results beyond the preview limit.
func Run(ctx context.Context, c *pgx.Conn, sql string, guard bool) (out Outcome) {
	start := time.Now()
	pg := c.PgConn()
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = string(pg.TxStatus())
		out.Closed = pg.IsClosed()
		if out.Closed {
			out.Error = "Session lost. Outcome unknown. Check the server before retrying."
		}
	}()
	if strings.TrimSpace(sql) == "" || strings.ContainsRune(sql, 0) {
		out.Error = "Select non-empty SQL without NUL characters."
		return out
	}
	b := budget{rows: 500, bytes: 5 << 20}
	var err error
	completed := 0
	if guard {
		if pg.TxStatus() != 'I' {
			out.Error = "Finish the current transaction first."
			return out
		}
		if !guardedRead.MatchString(sql) {
			out.Error = "Read-only mode blocks writes. Select a single query such as SELECT."
			return out
		}
		// The extended protocol accepts exactly one statement. PostgreSQL enforces read-only.
		if _, err = c.Exec(ctx, "BEGIN READ ONLY"); err == nil {
			var result Result
			result, err = b.read(c, pg.ExecParams(ctx, sql, nil, nil, nil, nil))
			out.Results = []Result{result}
			clean, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_, rollbackErr := c.Exec(clean, "ROLLBACK")
			stop()
			if rollbackErr != nil {
				Close(ctx, c)
			}
		}
	} else {
		multi := pg.Exec(ctx, sql)
		for multi.NextResult() {
			var result Result
			result, err = b.read(c, multi.ResultReader())
			if len(out.Results) < 100 {
				out.Results = append(out.Results, result)
			} else {
				out.Error = "Only the first 100 statement results are shown."
			}
			if err != nil {
				break
			}
			completed++
		}
		if e := multi.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		out.Error = runError(ctx, err, guard, completed)
	}
	return out
}

func runError(ctx context.Context, err error, guard bool, completed int) string {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return "Request interrupted. Outcome unknown."
	}
	if guard && pe.Code == codeSyntaxError && strings.Contains(pe.Message, "multiple commands") {
		return "Read-only mode runs one query at a time. Select one statement."
	}
	message := fmt.Sprintf("%s · %s", pe.Code, pe.Message)
	if pe.Position > 0 {
		message += fmt.Sprintf(" (position %d)", pe.Position)
	}
	if pe.Code == codeQueryCanceled {
		message = "Statement cancelled by PostgreSQL."
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			message = "Statement cancelled after timeout."
		}
	}
	if completed > 0 {
		message += " Earlier statements may have rolled back."
	}
	return message
}
