// Package sqlite runs queries and reads metadata of SQLite files for the desktop client.
package sqlite

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ncruces/go-sqlite3"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
)

var (
	errFileMissing = errors.New("database file does not exist")
	errNotDatabase = errors.New("not a SQLite database, or it is encrypted")
	errLocked      = errors.New("database is locked by another program")
	errOpen        = errors.New("could not open the database file. Check its permissions")
	errNoActivity  = errors.New("SQLite has no server sessions")
)

// The schema of the opened file. Others are attached.
const mainSchema = "main"

const (
	// Up to 64 MB per session, filled as data is read. The 2 MB default makes joins read the same pages repeatedly.
	setCacheSize = "PRAGMA cache_size = -65536"
	// Opening reads nothing. The schema table shows whether this is a database.
	queryVersion = "SELECT sqlite_version() FROM (SELECT count(*) FROM sqlite_schema)"
)

// Conn is one session on a database file.
type Conn struct {
	db     *sqlite3.Conn
	guard  bool
	closed bool
}

// Connect opens an existing file. Read-only profiles open it without write access.
func Connect(_ context.Context, t profiles.Target) (*Conn, engine.Info, error) {
	start := time.Now()
	// SQLite reports a missing file and a denied one the same way.
	if _, err := os.Stat(t.Database); errors.Is(err, os.ErrNotExist) {
		return nil, engine.Info{}, errFileMissing
	}
	flags := sqlite3.OPEN_READWRITE
	if t.Guard {
		flags = sqlite3.OPEN_READONLY
	}
	db, err := sqlite3.OpenFlags(t.Database, flags)
	if err != nil {
		return nil, engine.Info{}, connectError(err)
	}
	c := &Conn{db: db, guard: t.Guard}
	if err = db.BusyTimeout(t.ConnectTimeout()); err == nil {
		err = db.Exec(setCacheSize)
	}
	if err == nil {
		var version [][]string
		if version, err = c.query(queryVersion); err == nil {
			info := engine.Info{Version: version[0][0], Database: filepath.Base(t.Database), Schema: mainSchema}
			info.Latency = time.Since(start).Milliseconds()
			return c, info, nil
		}
	}
	_ = db.Close()
	return nil, engine.Info{}, connectError(err)
}

func connectError(err error) error {
	switch {
	case errors.Is(err, sqlite3.NOTADB):
		return errNotDatabase
	case errors.Is(err, sqlite3.BUSY):
		return errLocked
	default:
		return errOpen
	}
}

// Close ends the session and rolls back an open transaction.
func (c *Conn) Close(context.Context) {
	c.closed = true
	_ = c.db.Close()
}

// Closed reports whether Close was called.
func (c *Conn) Closed() bool { return c.closed }

// InTransaction reports whether an explicit transaction is open.
func (c *Conn) InTransaction() bool { return !c.closed && !c.db.GetAutocommit() }

// Activity is not available, because a file has no server that knows its clients.
func (c *Conn) Activity(context.Context) engine.Outcome {
	return engine.Outcome{Error: errNoActivity.Error()}
}

var overview = []engine.Query{{Name: "File", SQL: queryFile}}

// Overview describes the file. SQLite has no users or roles.
func (c *Conn) Overview(ctx context.Context) []engine.Section {
	return engine.Sections(overview, func(sql string) engine.Outcome { return c.Run(ctx, []string{sql}, engine.NewPreview(1), false) })
}

// The file is opened read-only. This also keeps out statements that write elsewhere, such as VACUUM INTO.
var guardedRead = regexp.MustCompile(`(?i)^\s*(select|with|values|explain|pragma)\b`)

var countsChanges = regexp.MustCompile(`(?i)^(insert|update|delete|replace)$`)

// SQLite can apply a PRAGMA while it prepares the statement, before Rilo can check it.
var pragma = regexp.MustCompile(`(?i)\bpragma\b`)

// Run executes the statements in order and stops at the first error.
func (c *Conn) Run(ctx context.Context, statements []string, sink *engine.Sink, readOnly bool) (out engine.Outcome) {
	start := time.Now()
	defer c.db.SetInterrupt(c.db.SetInterrupt(ctx))
	defer func() {
		out.Elapsed = time.Since(start).Milliseconds()
		out.Tx = "I"
		if c.InTransaction() {
			out.Tx = "T"
		}
	}()
	sql := strings.Join(statements, ";\n")
	if strings.TrimSpace(sql) == "" || strings.ContainsRune(sql, 0) {
		out.Error = "Select non-empty SQL without NUL characters."
		return out
	}
	if readOnly && pragma.MatchString(sql) {
		out.Error = "A query with the word PRAGMA cannot be exported as a whole."
		return out
	}
	completed := 0
	for rest := sql; rest != ""; {
		stmt, tail, err := c.db.Prepare(rest)
		if err != nil {
			out.Error = runError(ctx, err, sql, completed)
			return out
		}
		transaction := c.InTransaction()
		text := rest[:len(rest)-len(tail)]
		rest = tail
		if stmt == nil {
			continue // Only a comment or white space.
		}
		if message := refuse(stmt, text, c.guard || readOnly); message != "" {
			_ = stmt.Close()
			out.Error = message
			return out
		}
		if readOnly && completed > 0 {
			_ = stmt.Close()
			out.Error = "Select one query that returns rows."
			return out
		}
		result := c.read(stmt, text, sink)
		err = stmt.Err()
		// A statement that stopped at the row limit commits only here.
		if e := stmt.Close(); err == nil {
			err = e
		}
		if err != nil {
			out.Error = runError(ctx, err, sql, completed)
			// Some errors, such as a full disk, also end the transaction.
			if transaction && !c.InTransaction() {
				out.Error = strings.TrimSuffix(out.Error, ".") + ". The transaction was rolled back."
			}
			return out
		}
		out.Add(result)
		completed++
	}
	return out
}

func refuse(stmt *sqlite3.Stmt, text string, guard bool) string {
	switch {
	case stmt.BindCount() > 0:
		// SQLite would run them as NULL.
		return "Replace parameters such as $1 with values before running."
	case guard && (!stmt.ReadOnly() || !guardedRead.MatchString(comments.ReplaceAllString(text, ""))):
		return "Read-only mode blocks writes. Only queries such as SELECT can run."
	default:
		return ""
	}
}

func (c *Conn) read(stmt *sqlite3.Stmt, text string, sink *engine.Sink) engine.Result {
	result := engine.Result{Columns: []engine.Column{}, Rows: [][]*string{}}
	for i := range stmt.ColumnCount() {
		result.Columns = append(result.Columns, engine.Column{Name: stmt.ColumnName(i), Type: strings.ToLower(stmt.ColumnDeclType(i))})
	}
	// A write finishes before its first row, so stopping early never cuts it short. Closing commits it.
	for stmt.Step() {
		row := make([]*string, len(result.Columns))
		for i := range row {
			row[i] = cell(stmt, i)
			// Expressions have no declared type.
			if len(result.Rows) == 0 && result.Columns[i].Type == "" && row[i] != nil {
				result.Columns[i].Type = strings.ToLower(stmt.ColumnType(i).String())
			}
		}
		if !sink.Keep(&result, row) {
			break
		}
	}
	result.Tag = strings.ToUpper(firstWord.FindString(comments.ReplaceAllString(text, "")))
	switch {
	case len(result.Columns) > 0:
		result.Tag += fmt.Sprintf(" %d", len(result.Rows))
	case countsChanges.MatchString(result.Tag):
		result.Tag += fmt.Sprintf(" %d", c.db.Changes())
	}
	return result
}

var (
	comments  = regexp.MustCompile(`^(?:\s|--[^\n]*(?:\n|$)|(?s:/\*.*?\*/))+`)
	firstWord = regexp.MustCompile(`^\w+`)
)

func cell(stmt *sqlite3.Stmt, i int) *string {
	kind := stmt.ColumnType(i)
	if kind == sqlite3.NULL {
		return nil
	}
	if kind == sqlite3.BLOB {
		s := fmt.Sprintf("X'%X'", stmt.ColumnRawBlob(i))
		return &s
	}
	// SQLite does not check that text is UTF-8.
	s := strings.ToValidUTF8(stmt.ColumnText(i), "\uFFFD")
	return &s
}

func runError(ctx context.Context, err error, sql string, completed int) string {
	message := describe(err)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		message = "Statement cancelled after timeout."
	case ctx.Err() != nil:
		message = "Statement cancelled."
	default:
		if e, ok := errors.AsType[*sqlite3.Error](err); ok && e.SQL() != "" {
			message += fmt.Sprintf(" (position %d)", utf8.RuneCountInString(strings.TrimSuffix(sql, e.SQL()))+1)
		}
	}
	if completed > 0 {
		message = strings.TrimSuffix(message, ".") + ". Earlier statements ran."
	}
	return message
}

// describe drops the generic error class, such as "constraint failed", that precedes the details.
func describe(err error) string {
	message := err.Error()
	if e, ok := errors.AsType[*sqlite3.Error](err); ok {
		message = strings.TrimPrefix(message, e.Code().Error()+": ")
	}
	return strings.TrimPrefix(message, "sqlite3: ")
}

// query returns the rows of trusted metadata SQL as text.
func (c *Conn) query(sql string, args ...string) ([][]string, error) {
	stmt, _, err := c.db.Prepare(sql)
	if err != nil {
		return nil, err
	}
	defer func() { _ = stmt.Close() }()
	for i, arg := range args {
		if err = stmt.BindText(i+1, arg); err != nil {
			return nil, err
		}
	}
	var rows [][]string
	for stmt.Step() {
		row := make([]string, stmt.ColumnCount())
		for i := range row {
			row[i] = stmt.ColumnText(i)
		}
		rows = append(rows, row)
	}
	return rows, stmt.Err()
}
