package app

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/outofstack/rilo/internal/engine/postgres"
	"github.com/outofstack/rilo/internal/profiles"
)

var (
	errExportFormat     = errors.New("unknown export format")
	errRowWidth         = errors.New("wrong number of result columns")
	errDuplicateColumns = errors.New("duplicate column names. Add aliases before JSON export")
	errGuardedImport    = errors.New("read-only mode blocks imports")
	errTableRequired    = errors.New("select a writable table")
	errColumnName       = errors.New("invalid column name")
	errClipboard        = errors.New("clipboard unavailable")
	errGuideMissing     = errors.New("usage guide missing")
)

// EditAdvanced opens the profile’s TOML settings in a system editor.
func (a *App) EditAdvanced(id string) error {
	path, err := a.store.Advanced(id)
	if err != nil {
		return err
	}
	return openFile(path, false)
}

// Copy puts text on the system clipboard.
func (a *App) Copy(text string) error {
	if !a.dialogs.copy(text) {
		return errClipboard
	}
	return nil
}

// ShowGuide reveals the bundled usage guide in the system file manager.
func (a *App) ShowGuide() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	base := filepath.Dir(exe)
	if runtime.GOOS == "darwin" && filepath.Base(base) == "MacOS" {
		base = filepath.Join(base, "..", "Resources")
	}
	path := filepath.Join(base, "skills", "rilo", "SKILL.md")
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("%w at %s. Run make build to package it", errGuideMissing, path)
	}
	return openFile(path, true)
}

// Use fixed system commands and pass the absolute path as a single argument.
func openFile(path string, reveal bool) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// Closing Rilo must not terminate an editor with unsaved changes.
	ctx := context.Background()
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		if reveal {
			cmd = exec.CommandContext(ctx, "explorer.exe", "/select,")
		} else {
			cmd = exec.CommandContext(ctx, "notepad.exe")
		}
	case "darwin":
		flag := "-t"
		if reveal {
			flag = "-R"
		}
		cmd = exec.CommandContext(ctx, "open", flag)
	default:
		if reveal {
			path = filepath.Dir(path)
		}
		cmd = exec.CommandContext(ctx, "xdg-open")
	}
	cmd.Args = append(cmd.Args, path)
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("open %s: %w", path, err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (a *App) save(name string, write func(io.Writer) error) error {
	path, err := a.dialogs.save(name)
	if err != nil || path == "" {
		return err
	}
	// The system save dialog has already asked before replacing a file.
	return profiles.WriteFile(path, write)
}

// Export saves the loaded rows in the selected format.
func (a *App) Export(result postgres.Result, format string) error {
	if format != "csv" && format != "jsonl" {
		return errExportFormat
	}
	return a.save("rilo-results."+format, func(w io.Writer) error { return exportRows(w, result, format) })
}

func exportRows(w io.Writer, r postgres.Result, format string) error {
	for _, row := range r.Rows {
		if len(row) != len(r.Columns) {
			return errRowWidth
		}
	}
	if format == "jsonl" {
		return exportJSONL(w, r)
	}
	return exportCSV(w, r)
}

func exportJSONL(w io.Writer, r postgres.Result) error {
	seen := map[string]bool{}
	for _, c := range r.Columns {
		if seen[c.Name] {
			return errDuplicateColumns
		}
		seen[c.Name] = true
	}
	enc := jsontext.NewEncoder(w)
	for _, row := range r.Rows {
		item := make(map[string]*string, len(row))
		for i, v := range row {
			item[r.Columns[i].Name] = v
		}
		if err := json.MarshalEncode(enc, item, json.Deterministic(true)); err != nil {
			return err
		}
	}
	return nil
}

func exportCSV(w io.Writer, r postgres.Result) error {
	writer := csv.NewWriter(w)
	fields := make([]string, len(r.Columns))
	for i, c := range r.Columns {
		fields[i] = safeCell(c.Name)
	}
	if err := writer.Write(fields); err != nil {
		return err
	}
	for _, row := range r.Rows {
		for i, v := range row {
			fields[i] = ""
			if v != nil {
				fields[i] = safeCell(*v)
			}
		}
		if len(fields) == 1 && fields[0] == "" {
			// csv.Writer emits a blank line here, which readers skip.
			writer.Flush()
			if _, err := io.WriteString(w, "\"\"\n"); err != nil {
				return err
			}
			continue
		}
		if err := writer.Write(fields); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}

func safeCell(s string) string {
	// Plain numbers such as -5 are not formulas.
	if _, err := strconv.ParseFloat(s, 64); err == nil || errors.Is(err, strconv.ErrRange) {
		return s
	}
	trimmed := strings.TrimSpace(s)
	if trimmed != "" && strings.ContainsAny(trimmed[:1], "=+-@") {
		return "'" + s
	}
	return s
}

// ImportCSV previews a local file and appends approved rows in one transaction.
func (a *App) ImportCSV(token string, obj postgres.Relation) (string, error) {
	if _, err := a.importTarget(token); err != nil {
		return "", err
	}
	path, err := a.dialogs.openCSV()
	if err != nil || path == "" {
		return "", err
	}
	file, err := os.Open(path) //nolint:gosec // The user picked this path in a native dialog. Follow symlinks.
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	return a.importCSV(token, file, obj, func(message string) bool {
		ok, _ := a.dialogs.confirm("Append CSV rows?", message)
		return ok
	})
}

func (a *App) importTarget(token string) (profiles.Target, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := a.workspaces[token]
	if w == nil {
		return profiles.Target{}, errStaleConnection
	}
	if w.target.Guard {
		return profiles.Target{}, errGuardedImport
	}
	return w.target, nil
}

func (a *App) importCSV(token string, file io.Reader, obj postgres.Relation, approve func(string) bool) (string, error) {
	connection, err := a.importTarget(token)
	if err != nil {
		return "", err
	}
	if obj.Kind != "r" && obj.Kind != "p" {
		return "", errTableRequired
	}
	input := bufio.NewReader(file)
	if bom, _ := input.Peek(3); string(bom) == "\ufeff" {
		_, _ = input.Discard(3)
	}
	reader := csv.NewReader(input)
	names, err := reader.Read()
	if err != nil {
		return "", fmt.Errorf("read header: %w", err)
	}
	fields, params := make([]string, len(names)), make([]string, len(names))
	for i, name := range names {
		if name == "" || strings.ContainsRune(name, 0) {
			return "", errColumnName
		}
		fields[i] = pgx.Identifier{name}.Sanitize()
		params[i] = fmt.Sprintf("$%d", i+1)
	}
	row, err := reader.Read()
	if err != nil {
		return "", fmt.Errorf("read first data row: %w", err)
	}
	target := pgx.Identifier{obj.Schema, obj.Name}.Sanitize()
	sample := strings.Join(row, " | ")
	if len(sample) > 300 {
		sample = sample[:300] + "…"
	}
	if !approve(fmt.Sprintf("Append to %s @ %s:%d / %s / ", connection.Username, connection.Host, connection.Port, connection.Database) + target + "?\nColumns: " + strings.Join(fields, ", ") + "\nFirst row: " + sample + "\nAll values are text. Empty fields are empty strings. The entire import is one transaction.") {
		return "", nil
	}
	// Lease only after the dialogs. The query timeout applies to each batch of rows, not the whole file.
	ctx, s, done, err := a.lease(token, "", "", true)
	if err != nil {
		return "", err
	}
	defer done()
	c := s.conn
	bounded := func(run func(context.Context) error) error {
		batchCtx, stop := context.WithTimeout(ctx, connection.QueryTimeout())
		defer stop()
		return run(batchCtx)
	}
	var tx pgx.Tx
	err = bounded(func(ctx context.Context) (e error) {
		tx, e = c.Begin(ctx)
		return e
	})
	if err != nil {
		return "", err
	}
	defer func() {
		// Rollback must still work when the import was cancelled.
		clean, stop := context.WithTimeout(context.WithoutCancel(ctx), connection.QueryTimeout())
		defer stop()
		if rollbackErr := tx.Rollback(clean); rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			postgres.Close(ctx, c)
		}
	}()
	sql := "INSERT INTO " + target + " (" + strings.Join(fields, ",") + ") VALUES (" + strings.Join(params, ",") + ")"
	batch := &pgconn.Batch{}
	count, pending, size := 0, 0, 0
	send := func() error {
		if pending == 0 {
			return nil
		}
		sendErr := bounded(func(ctx context.Context) error {
			results := c.PgConn().ExecBatch(ctx, batch)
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
	for ; err == nil; row, err = reader.Read() {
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
				return "", e
			}
		}
	}
	if e := send(); e != nil {
		return "", e
	}
	if !errors.Is(err, io.EOF) {
		return "", err
	}
	if err := bounded(tx.Commit); err != nil {
		return "", fmt.Errorf("commit failed. Check the target before retrying: %w", err)
	}
	return fmt.Sprintf("%d rows appended to %s", count, target), nil
}
