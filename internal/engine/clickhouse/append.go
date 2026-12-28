package clickhouse

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"iter"
	"regexp"
	"strconv"
	"strings"

	ch "github.com/ClickHouse/clickhouse-go/v2"
)

// ClickHouse recommends 10,000 to 100,000 rows per INSERT. The server adds such a batch as one block.
const (
	batchRows  = 100_000
	batchBytes = 32 << 20
)

// The table and columns are quoted names. The rows follow the statement.
const insertRows = "INSERT INTO %s (%s) FORMAT TabSeparated\n"

var (
	escape   = strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`)
	failedAt = regexp.MustCompile(`\(at row (\d+)\)`)
	failedIn = regexp.MustCompile(`name: (.+?), +type: .+?, +ERROR: (.+)`)
)

// Append sends rows in batches. There is no transaction, so an error tells how many rows were added.
func (c *Conn) Append(ctx context.Context, table string, columns []string, rows iter.Seq2[[]string, error]) (int, error) {
	insert := fmt.Sprintf(insertRows, table, strings.Join(columns, ","))
	var data strings.Builder
	data.WriteString(insert)
	added, pending := 0, 0
	send := func() error {
		batchCtx, stop := context.WithTimeout(ctx, c.timeout)
		defer stop()
		id := rand.Text()
		options := ch.Context(batchCtx, ch.WithQueryID(id), ch.WithSettings(ch.Settings{
			"async_insert": 0,
			// Exec trusts the HTTP status, which is final only after the whole insert.
			"wait_end_of_query": 1,
		}))
		// The driver's own insert functions misread quoted names with spaces or parentheses.
		err := c.db.Exec(options, data.String())
		if batchCtx.Err() != nil && !c.kill(ctx, id, "", killTries) {
			err = errors.Join(err, errStillRunning)
		}
		if err != nil {
			return importError(batchCtx, err, added)
		}
		added += pending
		pending = 0
		data.Reset()
		data.WriteString(insert)
		return nil
	}
	for row, err := range rows {
		if err != nil {
			return added, partial(err, added)
		}
		for i, v := range row {
			if i > 0 {
				data.WriteByte('\t')
			}
			_, _ = escape.WriteString(&data, v)
		}
		data.WriteByte('\n')
		if pending++; pending == batchRows || data.Len() >= batchBytes {
			if err = send(); err != nil {
				return added, err
			}
		}
	}
	if pending > 0 {
		if err := send(); err != nil {
			return added, err
		}
	}
	return added, nil
}

func importError(ctx context.Context, err error, added int) error {
	message := describe(ctx, err)
	e, ok := errors.AsType[*ch.Exception](err)
	if errors.Is(err, errStillRunning) {
		return fmt.Errorf("%w. Later rows may have been added too. %w", partial(errors.New(message), added), errStillRunning) //nolint:err113 // Built from the cause.
	}
	if !ok {
		return fmt.Errorf("%w. Later rows may have been added too", partial(errors.New(message), added)) //nolint:err113 // Built from the cause.
	}
	if at := failedAt.FindStringSubmatch(e.Message); at != nil {
		row, _ := strconv.Atoi(at[1])
		// What follows repeats the values of several rows.
		message, _, _ = strings.Cut(message, ": "+at[0])
		if in := failedIn.FindStringSubmatch(e.Message); in != nil {
			message = "column " + in[1] + ": " + in[2]
		}
		message = fmt.Sprintf("data row %d: %s", added+row, message)
	}
	return partial(errors.New(message), added) //nolint:err113 // The text comes from ClickHouse.
}

func partial(err error, added int) error {
	if added == 0 {
		return err
	}
	return fmt.Errorf("%w. The first %d rows were added", err, added)
}
