package postgres

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/outofstack/rilo/internal/engine"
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

const (
	// Otherwise, a scan of a large table starts where the last one stopped, and the pages of a result do not fit together.
	querySession  = "SELECT current_user, current_database(), COALESCE(current_schema(), ''), set_config('synchronize_seqscans', 'off', false)"
	beginReadOnly = "BEGIN READ ONLY"
	rollback      = "ROLLBACK"
)

// cancelDelay is how long the server has to confirm that it stopped a statement.
const cancelDelay = 4 * time.Second

// Conn is one PostgreSQL session.
type Conn struct {
	pg      *pgx.Conn
	guard   bool
	timeout time.Duration
}

// Connect opens a PostgreSQL session using only the resolved target settings.
func Connect(ctx context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, t.ConnectTimeout())
	defer cancel()
	var info engine.Info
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
		if cfg.TLSConfig, err = t.TLSConfig(); err != nil {
			return nil, info, err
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
		return &pgconn.CancelRequestContextWatcherHandler{Conn: c, DeadlineDelay: cancelDelay}
	}
	c, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return nil, info, connectError(err, t.TLS)
	}
	err = c.QueryRow(ctx, querySession).Scan(&info.User, &info.Database, &info.Schema, nil)
	if err != nil || info.Database != t.Database {
		closeConn(ctx, c)
		return nil, info, errDatabaseMismatch
	}
	info.Version = c.PgConn().ParameterStatus("server_version")
	info.PID = c.PgConn().PID()
	info.Latency = time.Since(start).Milliseconds()
	return &Conn{pg: c, guard: t.Guard, timeout: t.QueryTimeout()}, info, nil
}

// Close gives a session a short cleanup window even after its request was cancelled.
func (c *Conn) Close(ctx context.Context) { closeConn(ctx, c.pg) }

// Closed reports whether the session is lost.
func (c *Conn) Closed() bool { return c.pg.IsClosed() }

// InTransaction reports whether an explicit transaction is open, even a failed one.
func (c *Conn) InTransaction() bool { return !c.pg.IsClosed() && c.pg.PgConn().TxStatus() != 'I' }

func closeConn(ctx context.Context, c *pgx.Conn) {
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

// read passes the rows of r to sink. If stops is set, it ends the statement once sink takes no more.
func (c *Conn) read(ctx context.Context, sink *engine.Sink, r *pgconn.ResultReader, stops bool) (engine.Result, error) {
	result := engine.Result{Columns: []engine.Column{}, Rows: [][]*string{}}
	for _, f := range r.FieldDescriptions() {
		typ := fmt.Sprintf("oid %d", f.DataTypeOID)
		if t, ok := c.pg.TypeMap().TypeForOID(f.DataTypeOID); ok {
			typ = t.Name
		}
		result.Columns = append(result.Columns, engine.Column{Name: f.Name, Type: typ})
	}
	for r.NextRow() {
		raw := r.Values()
		row := make([]*string, len(raw))
		for i, v := range raw {
			if v != nil {
				s := string(v)
				row[i] = &s
			}
		}
		if !sink.Keep(&result, row) {
			if stops {
				c.stop(ctx)
			}
			break
		}
	}
	// Drain the rows that the server still sends.
	tag, err := r.Close()
	result.Tag = tag.String()
	return result, err
}

// stop asks the server to end the running statement. If that fails, the statement only takes longer.
// A row limit in the protocol would need no second connection, but PostgreSQL then runs the query without parallel workers.
func (c *Conn) stop(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, cancelDelay)
	defer cancel()
	_ = c.pg.PgConn().CancelRequest(ctx)
}

var guardedRead = regexp.MustCompile(`(?i)^\s*(select|with|values|show|table|explain)\b`)

// Run executes the supplied statements. A query ends once sink takes no more rows, but only if nothing can write.
func (c *Conn) Run(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) (out engine.Outcome) {
	start := time.Now()
	pg := c.pg.PgConn()
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = string(pg.TxStatus())
		out.Closed = pg.IsClosed()
		if out.Closed {
			out.Error = "Session lost. Outcome unknown. Check the server before retrying."
		}
	}()
	sql := strings.Join(statements, "\n")
	if strings.TrimSpace(sql) == "" || strings.ContainsRune(sql, 0) {
		out.Error = "Select non-empty SQL without NUL characters."
		return out
	}
	if c.guard || readOnly {
		if pg.TxStatus() != 'I' {
			out.Error = "Finish the current transaction first."
			return out
		}
		c.runGuarded(ctx, statements, sink, &out)
		return out
	}
	var err error
	completed := 0
	multi := pg.Exec(ctx, sql)
	for multi.NextResult() {
		var result engine.Result
		// Stopping the statement here could undo what it or an earlier one changed.
		result, err = c.read(ctx, sink, multi.ResultReader(), false)
		out.Add(result)
		if err != nil {
			break
		}
		completed++
	}
	if e := multi.Close(); err == nil {
		err = e
	}
	if err != nil {
		out.Error = runError(ctx, err)
		if completed > 0 {
			out.Error += " Earlier statements may have rolled back."
		}
	}
	return out
}

// runGuarded gives every statement its own read-only transaction and stops at the first error.
func (c *Conn) runGuarded(ctx context.Context, statements []string, sink *engine.Sink, out *engine.Outcome) {
	for i, sql := range statements {
		where := ""
		if len(statements) > 1 {
			where = fmt.Sprintf("Statement %d: ", i+1)
		}
		if !guardedRead.MatchString(sql) {
			out.Error = where + "Read-only mode blocks writes. Only queries such as SELECT can run."
			return
		}
		_, err := c.pg.Exec(ctx, beginReadOnly)
		if err == nil {
			var result engine.Result
			// The extended protocol accepts exactly one statement, so none can end this transaction and write.
			result, err = c.read(ctx, sink, c.pg.PgConn().ExecParams(ctx, sql, nil, nil, nil, nil), !sink.Limited(sql))
			if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == codeQueryCanceled && result.Truncated {
				err = nil // The wanted rows are here.
			}
			out.Add(result)
			clean, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			_, rollbackErr := c.pg.Exec(clean, rollback)
			stop()
			if rollbackErr != nil {
				c.Close(ctx)
				return // The caller reports the lost session.
			}
		}
		if err != nil {
			out.Error = where + runError(ctx, err)
			return
		}
	}
}

func runError(ctx context.Context, err error) string {
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return "Request interrupted. Outcome unknown."
	}
	if pe.Code == codeSyntaxError && strings.Contains(pe.Message, "multiple commands") {
		return "Could not separate the statements. Select and run them one at a time."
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
	return message
}
