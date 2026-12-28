package sqlite

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"strings"
)

// The table and columns are quoted names.
const insertRow = "INSERT INTO %s (%s) VALUES (?%s)"

// Append inserts every row or none. SQLite converts the text to the type of each column.
func (c *Conn) Append(ctx context.Context, table string, columns []string, rows iter.Seq2[[]string, error]) (count int, err error) {
	defer c.db.SetInterrupt(c.db.SetInterrupt(ctx))
	tx, err := c.db.BeginImmediate()
	if err != nil {
		return 0, describeRow(0, err)
	}
	defer func() {
		// Commits, or rolls back if err is set.
		if tx.End(&err); err != nil {
			count, err = 0, errors.New(describe(err)) //nolint:err113 // The text comes from SQLite.
		}
	}()
	stmt, _, err := c.db.Prepare(fmt.Sprintf(insertRow, table, strings.Join(columns, ","), strings.Repeat(",?", len(columns)-1)))
	if err != nil {
		return 0, describeRow(0, err)
	}
	defer func() { _ = stmt.Close() }()
	for row, rowErr := range rows {
		if rowErr != nil {
			return 0, rowErr
		}
		count++
		for i, v := range row {
			if err = stmt.BindText(i+1, v); err != nil {
				return 0, describeRow(count, err)
			}
		}
		if err = stmt.Exec(); err != nil {
			return 0, describeRow(count, err)
		}
	}
	return count, nil
}

func describeRow(row int, err error) error {
	message := errors.New(describe(err)) //nolint:err113 // The text comes from SQLite.
	if row == 0 {
		return message
	}
	return fmt.Errorf("data row %d: %w", row, message)
}
