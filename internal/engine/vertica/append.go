package vertica

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"regexp"
	"strconv"
	"strings"

	"github.com/vertica/vertica-sql-go/msgs"
)

// batchBytes bounds the memory of an import and the time that one batch needs.
const batchBytes = 32 << 20

const (
	// The table and columns are quoted names. The marks are control characters, so values can hold line breaks.
	// Every value is enclosed. The server would skip a row with a single empty value otherwise. No value is NULL.
	copyRows = `COPY %s (%s) FROM STDIN DELIMITER E'\001' RECORD TERMINATOR E'\002' ENCLOSED BY E'\004' NULL E'\003'
 ESCAPE AS E'\\' ENFORCELENGTH ABORT ON ERROR NO COMMIT`
	commit = "COMMIT"
)

var (
	escape   = strings.NewReplacer(`\`, `\\`, "\x01", "\\\x01", "\x02", "\\\x02", "\x03", "\\\x03", "\x04", "\\\x04")
	rejected = regexp.MustCompile(`(?s)^COPY: Input record (-?\d+) has been rejected \((.*)\)$`)
)

// Append sends rows in batches within one transaction. The query timeout applies to each batch, not to the whole import.
func (c *Conn) Append(ctx context.Context, table string, columns []string, rows iter.Seq2[[]string, error]) (int, error) {
	bounded := func(run func(context.Context) error) error {
		batchCtx, stop := context.WithTimeout(ctx, c.timeout)
		defer stop()
		return run(batchCtx)
	}
	defer c.settle(ctx)
	if err := bounded(c.begin); err != nil {
		return 0, err
	}
	defer func() {
		if c.InTransaction() {
			c.cleanUp(ctx, rollback)
		}
	}()
	sql := fmt.Sprintf(copyRows, table, strings.Join(columns, ","))
	count, pending := 0, 0
	var data []byte
	send := func() error {
		if pending == 0 {
			return nil
		}
		err := bounded(func(ctx context.Context) error {
			return c.s.send(ctx, func(msgs.BackEndMsg) {}, data, &msgs.FEQueryMsg{Query: sql})
		})
		if err != nil {
			if m := rejected.FindStringSubmatch(err.Error()); m != nil {
				row, _ := strconv.Atoi(m[1])
				if row < 1 {
					// The server parses larger batches in parallel and does not know the row then.
					return fmt.Errorf("data rows %d to %d: %s", count+1, count+pending, m[2]) //nolint:err113 // The text comes from Vertica.
				}
				return fmt.Errorf("data row %d: %s", count+row, m[2]) //nolint:err113 // The text comes from Vertica.
			}
			return errors.New(runError(ctx, err)) //nolint:err113 // The text comes from Vertica.
		}
		count += pending
		data, pending = data[:0], 0
		return nil
	}
	for row, err := range rows {
		if err != nil {
			// A bad row before this one comes first in the file.
			if e := send(); e != nil {
				return 0, e
			}
			return 0, err
		}
		for i, v := range row {
			if i > 0 {
				data = append(data, 1)
			}
			data = append(data, 4)
			data = append(data, escape.Replace(v)...)
			data = append(data, 4)
		}
		data = append(data, 2)
		if pending++; len(data) >= batchBytes {
			if err = send(); err != nil {
				return 0, err
			}
		}
	}
	if err := send(); err != nil {
		return 0, err
	}
	if err := bounded(func(ctx context.Context) error { return c.exec(ctx, commit) }); err != nil {
		return 0, fmt.Errorf("commit failed. Check the target before retrying: %w", err)
	}
	return count, nil
}
