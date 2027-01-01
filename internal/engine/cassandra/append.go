package cassandra

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/outofstack/rilo/internal/engine"
)

const (
	// The columns and the table are quoted names. A row is only read to learn the types.
	queryImportTypes = "SELECT %s FROM %s LIMIT 1"
	// JSON lets the server convert text to the type of each column. Without a value, a column stays as it is.
	insertRow = "INSERT INTO %s JSON ? DEFAULT UNSET"
)

var errRepeated = errors.New("a column is named twice")

// Rows sent at the same time.
const batchRows = 100

// Append inserts each row by itself, many at a time. Rows with an existing key replace the values of their columns.
func (c *Conn) Append(ctx context.Context, table string, columns []string, rows iter.Seq2[[]string, error]) (int, error) {
	if len(slices.Compact(slices.Sorted(slices.Values(columns)))) < len(columns) {
		return 0, errRepeated
	}
	typeCtx, stop := context.WithTimeout(ctx, c.target.QueryTimeout())
	defer stop()
	result, err := c.query(typeCtx, fmt.Sprintf(queryImportTypes, strings.Join(columns, ", "), table), 1, func(*engine.Result, []*string) bool { return false })
	if err != nil {
		return 0, errors.New(describe(typeCtx, err)) //nolint:err113 // The text comes from the server.
	}
	insert := fmt.Sprintf(insertRow, table)
	start := time.Now().UnixMicro()
	added := 0
	var batch []string
	send := func() error {
		n, e := c.insert(ctx, insert, batch, added, start)
		added += n
		batch = batch[:0]
		return e
	}
	for row, err := range rows {
		if err != nil {
			return added, engine.Partial(err, added)
		}
		// The quotes around a name also keep its letter case in JSON.
		values := make(map[string]any, len(row))
		for i, v := range row {
			text := result.Columns[i].Type == typeText || result.Columns[i].Type == "ascii"
			switch raw := jsontext.Value(v); {
			// ScyllaDB does not read a collection from a string.
			case !text && strings.ContainsAny(v, "[{") && raw.IsValid():
				values[columns[i]] = raw
			// An empty field is a text. Other types have no value for it.
			case text || v != "":
				values[columns[i]] = v
			}
		}
		data, err := json.Marshal(values)
		if err != nil {
			return added, engine.Partial(fmt.Errorf("data row %d: %w", added+len(batch)+1, err), added)
		}
		if batch = append(batch, string(data)); len(batch) == batchRows {
			if err = send(); err != nil {
				return added, err
			}
		}
	}
	return added, send()
}

// insert returns the number of rows before the first one that failed.
// The timestamps let the last of several rows with the same key win.
func (c *Conn) insert(ctx context.Context, cql string, rows []string, before int, start int64) (int, error) {
	ctx, stop := context.WithTimeout(ctx, c.target.QueryTimeout())
	defer stop()
	failed := make([]error, len(rows))
	var wait sync.WaitGroup
	for i, row := range rows {
		wait.Go(func() { failed[i] = c.session.Query(cql, row).WithTimestamp(start + int64(before+i)).ExecContext(ctx) })
	}
	wait.Wait()
	for i, err := range failed {
		if err != nil {
			more := i+1 < len(rows) || unsure(ctx, err)
			err = fmt.Errorf("data row %d: %s", before+i+1, describe(ctx, err)) //nolint:err113 // The text comes from the server.
			err = engine.Partial(err, before+i)
			if more {
				err = fmt.Errorf("%w. Rows up to %d may have been added. Importing again replaces them", err, before+len(rows))
			}
			return i, err
		}
	}
	return len(rows), nil
}
