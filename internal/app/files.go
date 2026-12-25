package app

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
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
	wr "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) EditAdvanced(id string) error {
	path, err := a.store.Advanced(id)
	if err != nil {
		return err
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("notepad.exe", path)
	case "darwin":
		cmd = exec.Command("open", "-t", path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("open %s in a text editor", path)
	}
	go cmd.Wait()
	return nil
}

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
		return fmt.Errorf("usage guide missing at %s. Run wails build to package it", path)
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer.exe", "/select,", path)
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(path))
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func (a *App) save(name string, write func(io.Writer) error) error {
	path, err := wr.SaveFileDialog(a.ctx, wr.SaveDialogOptions{Title: "Save " + name, DefaultFilename: name})
	if err != nil || path == "" {
		return err
	}
	if _, err = os.Stat(path); err == nil {
		if ok, e := confirm(a.ctx, "Replace existing file?", path); !ok {
			return e
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".rilo-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = write(file)
	if e := file.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (a *App) Export(result postgres.Result, format string) error {
	if format != "csv" && format != "jsonl" {
		return errors.New("unknown export format")
	}
	return a.save("rilo-results."+format, func(w io.Writer) error { return exportRows(w, result, format) })
}

func exportRows(w io.Writer, r postgres.Result, format string) error {
	for _, row := range r.Rows {
		if len(row) != len(r.Columns) {
			return errors.New("wrong number of result columns")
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
			return errors.New("duplicate column names. Add aliases before JSON export")
		}
		seen[c.Name] = true
	}
	enc := json.NewEncoder(w)
	for _, row := range r.Rows {
		item := make(map[string]*string, len(row))
		for i, v := range row {
			item[r.Columns[i].Name] = v
		}
		if err := enc.Encode(item); err != nil {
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

func (a *App) ImportCSV(token string, obj postgres.Relation) (string, error) {
	if _, err := a.importTarget(token); err != nil {
		return "", err
	}
	path, err := wr.OpenFileDialog(a.ctx, wr.OpenDialogOptions{Title: "Append CSV rows", Filters: []wr.FileFilter{{DisplayName: "CSV files", Pattern: "*.csv"}}})
	if err != nil || path == "" {
		return "", err
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return a.importCSV(token, file, obj, func(message string) bool {
		ok, _ := confirm(a.ctx, "Append CSV rows?", message)
		return ok
	})
}

func (a *App) importTarget(token string) (profiles.Target, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if token == "" || token != a.token {
		return profiles.Target{}, errors.New("connection changed. Reconnect explicitly")
	}
	if a.target.Guard {
		return profiles.Target{}, errors.New("write guard blocks imports")
	}
	return a.target, nil
}

func (a *App) importCSV(token string, file io.Reader, obj postgres.Relation, approve func(string) bool) (string, error) {
	connection, err := a.importTarget(token)
	if err != nil {
		return "", err
	}
	if obj.Kind != "r" && obj.Kind != "p" {
		return "", errors.New("select a writable table")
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
			return "", errors.New("invalid column name")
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
	if !approve("Append to " + connection.Database + " / " + target + "?\nColumns: " + strings.Join(fields, ", ") + "\nFirst row: " + sample + "\nAll values are text. Empty fields are empty strings. The entire import is one transaction.") {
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
		ctx, stop := context.WithTimeout(ctx, connection.QueryTimeout())
		defer stop()
		return run(ctx)
	}
	var tx pgx.Tx
	err = bounded(func(ctx context.Context) (e error) {
		tx, e = c.Begin(ctx)
		return e
	})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(context.Background())
	sql := "INSERT INTO " + target + " (" + strings.Join(fields, ",") + ") VALUES (" + strings.Join(params, ",") + ")"
	batch := &pgconn.Batch{}
	count, pending, size := 0, 0, 0
	send := func() error {
		if pending == 0 {
			return nil
		}
		err := bounded(func(ctx context.Context) error {
			results := c.PgConn().ExecBatch(ctx, batch)
			for results.NextResult() {
				if _, e := results.ResultReader().Close(); e == nil {
					count++
				}
			}
			return results.Close()
		})
		batch, pending, size = &pgconn.Batch{}, 0, 0
		if err != nil {
			// The server skips the rest of a batch after an error, so count stops before the bad row.
			return fmt.Errorf("data row %d: %w", count+1, err)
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
