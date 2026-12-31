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

	"github.com/outofstack/rilo/internal/engine"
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
	errFileMissing      = errors.New("file missing")
)

// EditAdvanced opens the profile’s TOML settings in a system editor.
func (a *App) EditAdvanced(id, engine string) error {
	path, err := a.store.Advanced(id, engine)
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

// CopyRows puts rows on the system clipboard in the format of an export.
func (a *App) CopyRows(rows engine.Result, format string) error {
	var text strings.Builder
	if err := exportRows(&text, rows, format); err != nil {
		return err
	}
	return a.Copy(text.String())
}

// Indent spreads JSON over several lines and keeps its numbers exact. Other text returns unchanged.
func (a *App) Indent(text string) string {
	value := jsontext.Value(text)
	if kind := value.Kind(); kind != '{' && kind != '[' || value.Indent(jsontext.WithIndent("  ")) != nil {
		return text
	}
	return string(value)
}

// ShowGuide reveals the bundled usage guide in the system file manager.
func (a *App) ShowGuide() error {
	return revealBundled("skills", "rilo", "SKILL.md")
}

// revealBundled shows a file of the package in the system file manager.
func revealBundled(name ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	base := filepath.Dir(exe)
	if runtime.GOOS == "darwin" && filepath.Base(base) == "MacOS" {
		base = filepath.Join(base, "..", "Resources")
	}
	path := filepath.Join(append([]string{base}, name...)...)
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("%w at %s. Run make build to package it", errFileMissing, path)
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
func (a *App) Export(result engine.Result, format string) error {
	if format != "csv" && format != "jsonl" {
		return errExportFormat
	}
	return a.save("rilo-results."+format, func(w io.Writer) error { return exportRows(w, result, format) })
}

func exportRows(w io.Writer, r engine.Result, format string) error {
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

func exportJSONL(w io.Writer, r engine.Result) error {
	seen := map[string]bool{}
	for _, c := range r.Columns {
		if seen[c.Name] {
			return errDuplicateColumns
		}
		seen[c.Name] = true
	}
	enc := jsontext.NewEncoder(w)
	if r.Documents {
		for _, row := range r.Rows {
			// A document can repeat a name.
			line := jsontext.Value(*row[0])
			if err := line.Compact(); err != nil {
				return err
			}
			if _, err := w.Write(append(line, '\n')); err != nil {
				return err
			}
		}
		return nil
	}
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

func exportCSV(w io.Writer, r engine.Result) error {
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

// ChooseDatabaseFile asks for a SQLite file. A cancelled dialog returns an empty path.
func (a *App) ChooseDatabaseFile() (string, error) { return a.dialogs.openDatabase() }

// ImportCSV previews a local file and appends approved rows. ClickHouse and Cassandra add them without a transaction, other engines in one.
func (a *App) ImportCSV(token string, obj engine.Relation) (string, error) {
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

func (a *App) importCSV(token string, file io.Reader, obj engine.Relation, approve func(string) bool) (string, error) {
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
	d := drivers[connection.Engine]
	fields := make([]string, len(names))
	for i, name := range names {
		if name == "" || strings.ContainsRune(name, 0) {
			return "", errColumnName
		}
		fields[i] = d.quote(name)
	}
	first, err := reader.Read()
	if err != nil {
		return "", fmt.Errorf("read first data row: %w", err)
	}
	target := d.quote(obj.Schema, obj.Name)
	sample := strings.Join(first, " | ")
	if len(sample) > 300 {
		sample = sample[:300] + "…"
	}
	if !approve("Append to " + connection.Address() + " / " + target + "?\nColumns: " + strings.Join(fields, ", ") + "\nFirst row: " + sample + "\nAll values are text. " + d.importNote) {
		return "", nil
	}
	// Lease only after the dialogs. Engines bound their own work, because an import can take long.
	ctx, s, done, err := a.leaseMetadata(token, true)
	if err != nil {
		return "", err
	}
	defer done()
	count, err := s.conn.Append(ctx, target, fields, func(yield func([]string, error) bool) {
		for row, e := first, error(nil); !errors.Is(e, io.EOF); row, e = reader.Read() {
			if !yield(row, e) {
				return
			}
		}
	})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d rows appended to %s", count, target), nil
}
