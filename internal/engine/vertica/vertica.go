// Package vertica runs queries and reads metadata of Vertica servers for the desktop client.
package vertica

import (
	"context"
	"crypto/tls"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/vertica/vertica-sql-go/common"
	"github.com/vertica/vertica-sql-go/msgs"
)

// Vertica error codes that change the message shown to the user.
const (
	codeAuthorization   = "28"
	codeUnknownDatabase = "3D000"
	codeQueryCanceled   = "57014"
)

var (
	errDatabaseMismatch = errors.New("could not verify the connected database")
	errDatabaseMissing  = errors.New("database does not exist")
	errCertificate      = errors.New("TLS certificate verification failed. Check host and advanced ca_file")
	errHostLookup       = errors.New("host lookup failed")
	errConnectTimeout   = errors.New("connection timed out")
	errConnection       = errors.New("connection failed. Check host, port and Use TLS")
	errAuthentication   = errors.New("authentication failed")
	errServerRejected   = errors.New("the server rejected connection")
	errMarkers          = errors.New("Replace every ? with a value.") //nolint:revive,staticcheck // Shown as is.
)

const (
	querySession  = "SELECT CURRENT_USER(), CURRENT_DATABASE(), CURRENT_SCHEMA(), VERSION()"
	setReadOnly   = "SET SESSION CHARACTERISTICS AS TRANSACTION READ ONLY"
	setReadWrite  = "SET SESSION CHARACTERISTICS AS TRANSACTION READ WRITE"
	showReadOnly  = "SHOW TRANSACTION_READ_ONLY"
	autocommitOff = "SET SESSION AUTOCOMMIT TO OFF"
	autocommitOn  = "SET SESSION AUTOCOMMIT TO ON"
	rollback      = "ROLLBACK"
	cleanup       = 3 * time.Second
	idle          = 'I'
	statementName = "rilo"
	affectedRows  = "OUTPUT" // The column with the number of rows that a write changed.
)

var (
	guardedRead = regexp.MustCompile(`(?i)^\s*(select|with|show|explain|profile|at)\b`)
	// Only a transaction starts with these words. A comment can follow them.
	beginning = regexp.MustCompile(`(?i)^\s*(begin|start)\b`)
)

// Conn is one Vertica session.
type Conn struct {
	s       *session
	guard   bool
	timeout time.Duration
	// begun reports that Rilo turned autocommit off for a transaction.
	begun bool
}

// Connect opens a session and verifies its database.
func Connect(ctx context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	var config *tls.Config
	if t.TLS {
		var err error
		if config, err = t.TLSConfig(); err != nil {
			return nil, engine.Info{}, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, t.ConnectTimeout())
	defer cancel()
	s, err := open(ctx, t, config)
	if err != nil {
		return nil, engine.Info{}, connectError(ctx, err)
	}
	c := &Conn{s: s, guard: t.Guard, timeout: t.QueryTimeout()}
	if t.Guard {
		err = c.exec(ctx, setReadOnly)
	}
	var rows [][]string
	if err == nil {
		rows, err = c.rows(ctx, 4, querySession)
	}
	if err != nil || len(rows) != 1 || !strings.EqualFold(rows[0][1], t.Database) {
		s.close()
		return nil, engine.Info{}, errDatabaseMismatch
	}
	row := rows[0]
	return c, engine.Info{
		User: row[0], Database: row[1], Schema: row[2], Version: strings.TrimPrefix(row[3], "Vertica Analytic Database v"),
		PID: s.pid, Latency: time.Since(start).Milliseconds(),
	}, nil
}

// Close ends the session.
func (c *Conn) Close(context.Context) { c.s.close() }

// Closed reports whether the session is lost.
func (c *Conn) Closed() bool { return c.s.closed }

// InTransaction reports whether a transaction is open.
func (c *Conn) InTransaction() bool { return !c.s.closed && c.s.tx != idle }

func connectError(ctx context.Context, err error) error {
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	var reported serverError
	switch {
	case errors.As(err, &reported):
		switch {
		case strings.HasPrefix(reported.SQLState, codeAuthorization):
			return fmt.Errorf("%w (%s). Check credentials and access rules", errAuthentication, reported.SQLState)
		case reported.SQLState == codeUnknownDatabase:
			return errDatabaseMissing
		default:
			return fmt.Errorf("%w (%s)", errServerRejected, reported.SQLState)
		}
	case errors.As(err, &cert):
		return errCertificate
	case errors.As(err, &dns):
		return errHostLookup
	case ctx.Err() != nil:
		return errConnectTimeout
	case errors.Is(err, errNoTLS), errors.Is(err, errAuthMethod):
		return err
	default:
		return errConnection
	}
}

// read runs one statement and passes at most limit rows to keep, or every row if limit is 0.
// The server refuses a second statement in sql.
func (c *Conn) read(ctx context.Context, sql string, limit int, keep func(*engine.Result, []*string), args ...string) (engine.Result, error) {
	result := engine.Result{Columns: []engine.Column{}, Rows: [][]*string{}}
	bind := &msgs.FEBindMsg{Statement: statementName}
	for _, v := range args {
		bind.NamedArgs = append(bind.NamedArgs, driver.NamedValue{Value: v})
		bind.OIDTypes = append(bind.OIDTypes, int32(common.ColTypeVarChar))
	}
	markers, described, broken := false, false, false
	err := c.s.send(ctx, func(msg msgs.BackEndMsg) {
		switch msg := msg.(type) {
		case *msgs.BEParameterDescMsg:
			markers = len(msg.ParameterTypes) > len(args)
		case *msgs.BECmdDescriptionMsg:
			result.Tag = msg.CommandTag
		case *msgs.BERowDescMsg:
			broken = broken || described
			described = true
			for _, f := range msg.Columns {
				result.Columns = append(result.Columns, engine.Column{Name: f.FieldName, Type: strings.ToLower(f.DataTypeName)})
			}
		case *msgs.BEDataRowMsg:
			// The driver would otherwise read past the end of a value that is too short.
			row := slices.Clip(*msg)
			values := row.Columns()
			if broken = broken || !described || int(values.NumCols) != len(result.Columns); broken {
				return
			}
			cells := make([]*string, len(result.Columns))
			for i := range cells {
				if v := values.Chunk(); v != nil {
					text := string(v)
					cells[i] = &text
				}
			}
			keep(&result, cells)
		}
	}, nil,
		// The name is taken until a statement is closed, even after an error.
		&msgs.FECloseMsg{TargetType: msgs.CmdTargetTypeStatement, TargetName: statementName},
		&msgs.FEParseMsg{PreparedName: statementName, Command: sql},
		&msgs.FEDescribeMsg{TargetType: msgs.CmdTargetTypeStatement, TargetName: statementName},
		bind,
		&msgs.FEExecuteMsg{RowLimit: uint32(limit)}, //nolint:gosec // At most the largest page that App.Page asks for.
		&msgs.FESyncMsg{},
	)
	if broken {
		c.s.close()
		return result, errMessage
	}
	if err != nil && markers {
		err = errMarkers
	}
	return result, err
}

func (c *Conn) exec(ctx context.Context, sql string) error {
	_, err := c.read(ctx, sql, 0, func(*engine.Result, []*string) {})
	return err
}

// rows reads a whole result of a metadata query with width columns. NULL becomes an empty string.
func (c *Conn) rows(ctx context.Context, width int, sql string, args ...string) ([][]string, error) {
	defer c.settle(ctx)
	var list [][]string
	result, err := c.read(ctx, sql, 0, func(_ *engine.Result, row []*string) {
		values := make([]string, len(row))
		for i, v := range row {
			if v != nil {
				values[i] = *v
			}
		}
		list = append(list, values)
	}, args...)
	if err != nil {
		return nil, err
	}
	if len(result.Columns) != width {
		c.s.close()
		return nil, errMessage
	}
	return list, nil
}

// begin turns autocommit off, because the server ignores BEGIN otherwise.
func (c *Conn) begin(ctx context.Context) error {
	if !c.s.autocommit {
		return nil
	}
	err := c.exec(ctx, autocommitOff)
	c.begun = err == nil
	return err
}

// settle turns autocommit on again after a transaction. It also ends the transaction that a failed statement
// leaves open without one, because it keeps the locks of that statement.
func (c *Conn) settle(ctx context.Context) {
	switch {
	case c.s.closed:
	case c.s.tx != idle && c.s.autocommit:
		c.cleanUp(ctx, rollback)
	case c.s.tx == idle && c.begun:
		c.begun = false
		c.cleanUp(ctx, autocommitOn)
	}
}

// cleanUp runs sql even if the statement before it was cancelled. It closes the session if that fails.
func (c *Conn) cleanUp(ctx context.Context, sql string) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), cleanup)
	defer stop()
	if c.exec(ctx, sql) != nil {
		c.s.close()
	}
}

// Run executes statements in order and stops at the first error.
func (c *Conn) Run(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) engine.Outcome {
	if readOnly && !c.guard {
		return c.runReadOnly(ctx, statements, sink)
	}
	return c.run(ctx, statements, sink, c.guard)
}

// runReadOnly makes the whole session read-only meanwhile. The first word of a query does not tell whether it writes,
// as in SELECT … INTO.
func (c *Conn) runReadOnly(ctx context.Context, statements []string, sink *engine.Sink) engine.Outcome {
	// Without autocommit, every statement here leaves a transaction open. It would keep its own mode.
	end := func() {
		if c.InTransaction() {
			c.cleanUp(ctx, rollback)
		}
	}
	defer end()
	mode, err := c.rows(ctx, 2, showReadOnly)
	end()
	if err == nil && (len(mode) != 1 || mode[0][1] != "true") {
		// A cancelled statement can still have changed the mode.
		defer func() {
			end()
			c.cleanUp(ctx, setReadWrite)
		}()
		err = c.exec(ctx, setReadOnly)
		end()
	}
	if err != nil {
		return engine.Outcome{Error: runError(ctx, err), Tx: string(c.s.tx), Closed: c.s.closed}
	}
	return c.run(ctx, statements, sink, true)
}

func (c *Conn) run(ctx context.Context, statements []string, sink *engine.Sink, guard bool) (out engine.Outcome) {
	start := time.Now()
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = string(c.s.tx)
		out.Closed = c.s.closed
		if out.Closed {
			out.Error = "Session lost. Outcome unknown. Check the server before retrying."
		}
	}()
	if text := strings.Join(statements, ""); strings.TrimSpace(text) == "" || strings.ContainsRune(text, 0) {
		out.Error = "Select non-empty SQL without NUL characters."
		return out
	}
	for i, sql := range statements {
		where := ""
		if len(statements) > 1 {
			where = fmt.Sprintf("Statement %d: ", i+1)
		}
		if guard && !guardedRead.MatchString(sql) {
			out.Error = where + "Read-only mode blocks writes. Only queries such as SELECT can run."
			if i > 0 {
				out.Error += " Earlier statements ran."
			}
			return out
		}
		open := c.InTransaction()
		result, err := c.statement(ctx, sql, sink)
		if err != nil {
			out.Error = where + runError(ctx, err)
			if i > 0 {
				out.Error = strings.TrimSuffix(out.Error, ".") + ". Earlier statements ran."
			}
			if open && !c.InTransaction() {
				// DDL commits the transaction first, even if it then fails. Other errors can roll it back.
				out.Error = strings.TrimSuffix(out.Error, ".") + ". The transaction ended. Check what it saved."
			}
			return out
		}
		out.Add(result)
	}
	return out
}

func (c *Conn) statement(ctx context.Context, sql string, sink *engine.Sink) (engine.Result, error) {
	defer c.settle(ctx)
	if beginning.MatchString(sql) {
		if err := c.begin(ctx); err != nil {
			return engine.Result{}, err
		}
	}
	result, err := c.read(ctx, sql, sink.Want(0), func(r *engine.Result, row []*string) { sink.Keep(r, row) })
	// A write returns the number of its rows as a result.
	if len(result.Columns) == 1 && result.Columns[0].Name == affectedRows && len(result.Rows) == 1 && result.Rows[0][0] != nil && writes[result.Tag] {
		result.Tag += " " + *result.Rows[0][0]
		result.Columns, result.Rows = []engine.Column{}, [][]*string{}
	}
	return result, err
}

var writes = map[string]bool{"INSERT": true, "UPDATE": true, "DELETE": true, "MERGE": true}

func runError(ctx context.Context, err error) string {
	if errors.Is(err, errMarkers) || errors.Is(err, errLocalData) {
		return err.Error()
	}
	e, ok := errors.AsType[serverError](err)
	switch {
	case ctx.Err() != nil && (!ok || e.SQLState == codeQueryCanceled):
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "Statement cancelled after timeout."
		}
		return "Statement cancelled."
	case !ok:
		return "Request interrupted. Outcome unknown."
	case strings.Contains(e.Message, "multiple commands"):
		return "Could not separate the statements. Select and run them one at a time."
	}
	message := e.SQLState + " · " + e.Message
	if e.Position != "" {
		message += " (position " + e.Position + ")"
	}
	return message
}
