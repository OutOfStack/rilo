package postgres

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// The table and columns are quoted names.
const insertRow = "INSERT INTO %s (%s) VALUES (%s)"

// Append sends rows in batches. The query timeout applies to each batch, not to the whole import.
func (c *Conn) Append(ctx context.Context, table string, columns []string, rows iter.Seq2[[]string, error]) (int, error) {
	bounded := func(run func(context.Context) error) error {
		batchCtx, stop := context.WithTimeout(ctx, c.timeout)
		defer stop()
		return run(batchCtx)
	}
	var tx pgx.Tx
	err := bounded(func(ctx context.Context) (e error) {
		tx, e = c.pg.Begin(ctx)
		return e
	})
	if err != nil {
		return 0, err
	}
	defer func() {
		// Rollback must still work when the import was cancelled.
		clean, stop := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
		defer stop()
		if rollbackErr := tx.Rollback(clean); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			c.Close(ctx)
		}
	}()
	params := make([]string, len(columns))
	for i := range columns {
		params[i] = fmt.Sprintf("$%d", i+1)
	}
	sql := fmt.Sprintf(insertRow, table, strings.Join(columns, ","), strings.Join(params, ","))
	batch := &pgconn.Batch{}
	count, pending, size := 0, 0, 0
	send := func() error {
		if pending == 0 {
			return nil
		}
		sendErr := bounded(func(ctx context.Context) error {
			results := c.pg.PgConn().ExecBatch(ctx, batch)
			for results.NextResult() {
				if _, e := results.ResultReader().Close(); e == nil {
					count++
				}
			}
			return results.Close()
		})
		batch, pending, size = &pgconn.Batch{}, 0, 0
		if sendErr != nil {
			// The server skips the rest of a batch after an error, so count stops before the bad row.
			return fmt.Errorf("data row %d: %w", count+1, sendErr)
		}
		return nil
	}
	for row, err := range rows {
		if err != nil {
			// A bad row the server already has comes first in the file.
			if e := send(); e != nil {
				return 0, e
			}
			return 0, err
		}
		args := make([][]byte, len(row))
		for i, v := range row {
			args[i] = []byte(v)
			size += len(v)
		}
		if pending == 0 {
			batch.ExecParams(sql, args, nil, nil, nil)
		} else {
			// Reuse the statement parsed for the first row of this batch.
			batch.ExecPrepared("", args, nil, nil)
		}
		pending++
		if pending == 200 || size >= 1<<20 {
			if e := send(); e != nil {
				return 0, e
			}
		}
	}
	if e := send(); e != nil {
		return 0, e
	}
	if err := bounded(tx.Commit); err != nil {
		return 0, fmt.Errorf("commit failed. Check the target before retrying: %w", err)
	}
	return count, nil
}
