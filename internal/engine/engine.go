// Package engine defines what the desktop client needs from every database engine.
package engine

import (
	"context"
	"fmt"
	"iter"
	"regexp"
	"strings"
)

// Conn is one database session. Callers must not use it concurrently.
type Conn interface {
	// Run executes statements in order and passes their rows to sink. A query cannot write if readOnly is set,
	// even in a writable session. Callers must not set it in a transaction.
	// Only SQLite and writable PostgreSQL sessions accept a whole script in one item, and only without readOnly.
	Run(ctx context.Context, statements []string, sink *Sink, readOnly bool) Outcome
	Catalog(ctx context.Context) ([]Relation, error)
	Details(ctx context.Context, obj Relation) (Details, error)
	// Activity lists the client sessions of the connected server, or its running queries.
	Activity(ctx context.Context) Outcome
	// Overview describes the database and its server, such as users, roles and extensions.
	Overview(ctx context.Context) []Section
	// Append inserts text rows and returns their number. Table and columns are quoted.
	// It uses one transaction, except in ClickHouse and Cassandra.
	Append(ctx context.Context, table string, columns []string, rows iter.Seq2[[]string, error]) (int, error)
	InTransaction() bool
	Closed() bool
	Close(ctx context.Context)
}

// Info describes the verified database and the session used to connect.
type Info struct {
	Version  string
	User     string
	Database string
	Schema   string
	PID      uint32
	Latency  int64
}

// Relation identifies a catalog object. Kind is r (table), p (partitioned table), v (view),
// m (materialized view), f (foreign table), c (MongoDB collection) or the type of a Redis key, such as hash.
// It is empty for a schema without objects.
// The Kind constants mark objects without rows. The name of a function includes its arguments.
type Relation struct {
	Schema, Name, Kind string
	// Columns holds plain names for suggestions in the editor.
	Columns []string
}

// Kinds of objects that have only a definition, which Details returns as DDL.
const (
	KindFunction = "function"
	KindSequence = "sequence"
	KindType     = "type"
)

// Details separates shareable field types from defaults, constraints and index definitions.
type Details struct {
	Fields      []string
	Names       []string
	Keys        []string // The primary key, if every WHERE needs the whole of it. Otherwise empty.
	Columns     []string
	Constraints []string
	Indexes     []string
	Triggers    []string // Nil if the engine has none.
	DDL         string
}

// Column describes a result field and its database type.
type Column struct{ Name, Type string }

// Result holds one statement’s preview. A nil cell represents SQL NULL.
type Result struct {
	// Documents reports that each row is one Extended JSON document.
	Documents bool
	Columns   []Column
	Rows      [][]*string
	Tag       string
	Truncated bool
}

// Outcome records the results and final session state for a run.
// Tx is I (idle), T (in a transaction) or E (failed transaction).
type Outcome struct {
	Results []Result
	Error   string
	Tx      string
	Elapsed int64
	Closed  bool
}

// Add appends r, or reports that the run has more results than Rilo shows.
func (o *Outcome) Add(r Result) {
	if len(o.Results) < MaxResults {
		o.Results = append(o.Results, r)
	} else {
		o.Error = "Only the first 100 statement results are shown."
	}
}

// Section is one table of an overview, or the reason it could not be read.
type Section struct {
	Name   string
	Result Result
	Error  string
}

// Query fills one section.
type Query struct{ Name, SQL string }

// Sections runs each query by itself, so one that the user may not run leaves the others intact.
func Sections(queries []Query, run func(sql string) Outcome) []Section {
	list := make([]Section, len(queries))
	for i, q := range queries {
		out := run(q.SQL)
		list[i] = Section{Name: q.Name, Error: out.Error}
		if out.Error == "" && len(out.Results) > 0 {
			list[i].Result = out.Results[0]
		}
	}
	return list
}

// Table turns rows of text into a result. Columns are separated by commas.
func Table(columns string, rows [][]string) Result {
	r := Result{Rows: [][]*string{}}
	for name := range strings.SplitSeq(columns, ",") {
		r.Columns = append(r.Columns, Column{Name: name})
	}
	preview := NewPreview(500)
	for _, row := range rows {
		cells := make([]*string, len(row))
		for i := range row {
			cells[i] = &row[i]
		}
		if !preview.Keep(&r, cells) {
			break
		}
	}
	return r
}

// Sentence starts a message with a capital letter and ends it with a period.
func Sentence(s string) string {
	if s == "" {
		return "Unknown error."
	}
	return strings.ToUpper(s[:1]) + strings.TrimSuffix(s[1:], ".") + "."
}

// Partial adds the number of rows that a failed import without a transaction left behind.
func Partial(err error, added int) error {
	if added == 0 {
		return err
	}
	return fmt.Errorf("%w. The first %d rows were added", err, added)
}

const (
	// MaxResults bounds the statement results shown for one run.
	MaxResults = 100
	// The results of one run share this limit, so a script cannot exhaust memory.
	maxBytes = 20 << 20
)

// Sink takes the rows of one run.
type Sink struct {
	want int
	skip int
	each func(r *Result, row []*string) bool
}

// NewPreview keeps up to limit rows of each result.
func NewPreview(limit int) *Sink { return NewPage(0, limit) }

// NewPage keeps up to limit rows after the first skip rows. It is for a run with one result, unless skip is 0.
func NewPage(skip, limit int) *Sink {
	bytes := maxBytes
	// One more row tells whether the preview is complete.
	return &Sink{want: skip + limit + 1, skip: skip, each: func(r *Result, row []*string) bool {
		if len(r.Rows) >= limit || bytes <= 0 {
			return false
		}
		// Besides its text, a value needs a pointer and a string header, and a row needs a slice header.
		size := 24
		for _, v := range row {
			size += 24
			if v != nil {
				size += len(*v)
			}
		}
		if bytes -= size; bytes < 0 {
			return false
		}
		r.Rows = append(r.Rows, row)
		return true
	}}
}

// NewStream passes every row to each, with the result it belongs to, until each returns false. It keeps none.
func NewStream(each func(r *Result, row []*string) bool) *Sink { return &Sink{each: each} }

// Want returns how many rows of a result to request, or all if the sink takes every row.
func (s *Sink) Want(all int) int {
	if s.want == 0 {
		return all
	}
	return s.want
}

var (
	// Without FROM there are few rows, and functions of Vertica such as EXPORT_OBJECTS refuse a limit.
	plainSelect = regexp.MustCompile(`(?is)^\s*(?:select|with)\b.*\bfrom\b`)
	notCode     = regexp.MustCompile(`(?s)'[^']*'|"[^"]*"|--[^\n]*|/\*.*?\*/`)
	// A query with one of these can already have a limit, cannot take one at its end, or is more than a query.
	// ClickHouse limits only the last part of a UNION, EXCEPT or INTERSECT.
	// The words also count inside text and names. The query then runs without an added limit.
	notPlain = regexp.MustCompile(`(?i);|\b(?:limit|top|union|except|intersect|offset|fetch|for|into|settings|format|parallel|insert|update|delete|merge)\b`)
)

// Limit adds the number of rows that s wants to a plain SELECT, so that the server can plan for it.
// A large sort is then much faster. Functions that the query calls run only for these rows.
func (s *Sink) Limit(sql string) string {
	text := strings.TrimRight(sql, "; \t\r\n")
	if s.want == 0 || !plainSelect.MatchString(notCode.ReplaceAllString(text, " ")) || notPlain.MatchString(text) {
		return sql
	}
	// A comment can end the text, so the limit needs its own line.
	return text + s.limit()
}

// Limited reports whether sql is what Limit returns for a plain SELECT. The server then needs no request to stop.
func (s *Sink) Limited(sql string) bool {
	text, ok := strings.CutSuffix(sql, s.limit())
	return ok && s.Limit(text) == sql
}

func (s *Sink) limit() string { return fmt.Sprintf("\nLIMIT %d", s.want) }

// Skip reports whether the next row comes before the page. Call it before Keep if a row is slow to build.
func (s *Sink) Skip() bool {
	if s.skip == 0 {
		return false
	}
	s.skip--
	return true
}

// Keep passes a row of r on. It returns false and marks r as truncated once the sink takes no more rows of r.
// The columns of r must be known.
func (s *Sink) Keep(r *Result, row []*string) bool {
	if s.Skip() {
		return true
	}
	r.Truncated = r.Truncated || !s.each(r, row)
	return !r.Truncated
}
