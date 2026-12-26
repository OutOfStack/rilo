package app_test

import (
	"bytes"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/zalando/go-keyring"
)

const codeDivisionByZero = "22012"

func TestPostgres(t *testing.T) {
	t.Parallel()
	if os.Getenv("RILO_TEST_PORT") == "" {
		t.Skip("set RILO_TEST_PORT for a disposable PostgreSQL instance")
	}
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_PORT"), 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(profiles.Store{Dir: t.TempDir()})
	p := a.NewProfile()
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.Username = "postgres"
	p.TLS = false
	p.Guard = false
	password := os.Getenv("RILO_TEST_PASSWORD")
	if _, err = a.Test(p, "incorrect"); err == nil || strings.Contains(err.Error(), "incorrect") {
		t.Fatal("expected redacted authentication failure", err)
	}
	p.TLS = true
	if _, err = a.Test(p, password); err == nil {
		t.Fatal("unexpected TLS downgrade")
	}
	p.TLS = false
	if err = a.SaveProfile(p, password); err != nil {
		t.Fatal(err)
	}
	info, err := a.Test(p, password)
	if err != nil || info.Database != "postgres" {
		t.Fatal(info, err)
	}
	w, err := a.Connect(p, password, "")
	if err != nil {
		t.Fatal(err)
	}
	defer a.ServiceShutdown()
	run := func(tab, sql string) engine.Outcome {
		t.Helper()
		out, runErr := a.Run(w.Token, tab, "test", []string{sql}, 500)
		if runErr != nil || out.Error != "" {
			t.Fatalf("%v: %+v", runErr, out)
		}
		return out
	}
	out := run("a", "SELECT 12345678901234567890.1200::numeric, NULL::text, ''::text, pg_backend_pid(); SELECT 2")
	if len(out.Results) != 2 {
		t.Fatal(out)
	}
	row := out.Results[0].Rows[0]
	if *row[0] != "12345678901234567890.1200" || row[1] != nil || row[2] == nil || *row[2] != "" {
		t.Fatal("value precision/null mismatch")
	}
	pid := *row[3]
	if *run("b", "SELECT pg_backend_pid()").Results[0].Rows[0][0] == pid {
		t.Fatal("shared sessions")
	}
	schema := "rilo_" + strings.ToLower(p.ID)
	run("a", "CREATE SCHEMA "+schema+"; CREATE TABLE "+schema+".orders (id bigint PRIMARY KEY, label text); CREATE VIEW "+schema+".current_orders AS SELECT id, label FROM "+schema+".orders; CREATE MATERIALIZED VIEW "+schema+".summary AS SELECT count(*) FROM "+schema+".orders")
	defer a.Run(w.Token, "b", "cleanup", []string{"DROP SCHEMA IF EXISTS " + schema + " CASCADE"}, 500)
	out = run("a", "SELECT generate_series(1,510); INSERT INTO "+schema+".orders VALUES (1,'first')")
	if len(out.Results[0].Rows) != 500 || !out.Results[0].Truncated || out.Results[1].Tag != "INSERT 0 1" {
		t.Fatal("bad preview or batch tag")
	}
	catalog, err := a.Catalog(w.Token)
	if err != nil {
		t.Fatal(err)
	}
	var kinds strings.Builder
	for _, o := range catalog {
		if o.Schema != schema {
			continue
		}
		kinds.WriteString(o.Kind)
		d, detailErr := a.Details(w.Token, o)
		if detailErr != nil || !strings.Contains(d.DDL, "CREATE") {
			t.Fatal(d, detailErr)
		}
		if o.Kind == "r" {
			if len(d.Indexes) == 0 {
				t.Fatal("missing indexes")
			}
			for _, bad := range []bool{false, true} {
				data := "\ufeffid,label\n2,second\n"
				if bad {
					data = "id,label\n3,third\n1,duplicate\n"
				}
				_, e := app.ImportCSVForTest(a, w.Token, strings.NewReader(data), o)
				if (e != nil) != bad {
					t.Fatal("CSV", e)
				}
			}
			// Cross a batch boundary, then fail on a known row in the second batch.
			var rows strings.Builder
			rows.WriteString("id,label\n")
			for i := range 450 {
				rows.WriteString(strconv.Itoa(1000 + i))
				rows.WriteString(",bulk\n")
			}
			if message, e := app.ImportCSVForTest(a, w.Token, strings.NewReader(rows.String()), o); e != nil || !strings.HasPrefix(message, "450 rows") {
				t.Fatal("batched CSV", message, e)
			}
			run("a", "DELETE FROM "+schema+".orders WHERE id >= 1000")
			lines := strings.SplitAfter(rows.String(), "\n")
			lines[301] = lines[1]
			if _, e := app.ImportCSVForTest(a, w.Token, strings.NewReader(strings.Join(lines, "")), o); e == nil || !strings.HasPrefix(e.Error(), "data row 301:") {
				t.Fatal("wrong failing CSV row", e)
			}
		}
	}
	if kinds.String() != "vrm" {
		t.Fatal("catalog:", kinds.String())
	}
	out = run("a", "SELECT id, label FROM "+schema+".orders ORDER BY id")
	if len(out.Results[0].Rows) != 2 {
		t.Fatal("import rollback failed")
	}
	var buf bytes.Buffer
	if err = app.ExportRows(&buf, out.Results[0], "jsonl"); err != nil || !strings.Contains(buf.String(), "second") {
		t.Fatal(buf.String(), err)
	}
	activity, err := a.Activity(w.Token)
	if err != nil || activity.Error != "" || len(activity.Results[0].Rows) < 3 {
		t.Fatal(activity, err)
	}
	batch, _ := a.Run(w.Token, "a", "batch", []string{"INSERT INTO " + schema + ".orders VALUES (9,'lost'); SELECT id FROM " + schema + ".missing"}, 500)
	if len(batch.Results) != 1 || !strings.Contains(batch.Error, "rolled back") {
		t.Fatal("missing rollback warning", batch)
	}
	run("a", "SELECT pg_terminate_backend("+strconv.FormatUint(uint64(w.Info.PID), 10)+")")
	time.Sleep(250 * time.Millisecond)
	_, _ = a.Catalog(w.Token) // Notices the lost connection.
	if _, err = a.Catalog(w.Token); err != nil {
		t.Fatal("metadata session did not recover", err)
	}
	if run("a", "BEGIN").Tx != "T" {
		t.Fatal("expected transaction")
	}
	if a.Disconnect(w.Token) == nil {
		t.Fatal("disconnected with live transaction")
	}
	other := p
	other.ID = a.NewProfile().ID
	other.Alias = "Second"
	if _, err = a.Connect(other, password, w.Token); err == nil {
		t.Fatal("auto-disconnect abandoned transaction")
	}
	secondary, err := a.Connect(other, password, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Run(secondary.Token, "a", "second", []string{"SELECT 1"}, 500); err != nil {
		t.Fatal(err)
	}
	if expired := app.ExpireIdleForTest(a, time.Now().Add(31*time.Minute)); len(expired) != 1 || expired[0] != secondary.Token {
		t.Fatalf("only the idle connection should expire: %v", expired)
	}
	if _, err = a.Catalog(secondary.Token); err == nil {
		t.Fatal("expired token accepted")
	}
	failed, _ := a.Run(w.Token, "a", "failed", []string{"select 1/0"}, 500)
	if failed.Tx != "E" || !strings.Contains(failed.Error, codeDivisionByZero) {
		t.Fatal(failed)
	}
	run("a", "ROLLBACK")
	ch := make(chan engine.Outcome, 1)
	go func() { res, _ := a.Run(w.Token, "a", "slow", []string{"SELECT pg_sleep(15)"}, 500); ch <- res }()
	time.Sleep(250 * time.Millisecond)
	if expired := app.ExpireIdleForTest(a, time.Now().Add(31*time.Minute)); len(expired) != 0 {
		t.Fatal("idle timeout interrupted a running query")
	}
	a.Cancel(w.Token, "a", "slow")
	select {
	case res := <-ch:
		if !strings.Contains(res.Error, "cancelled") || res.Closed {
			t.Fatal(res)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("cancel timed out")
	}
	if *run("a", "SELECT pg_backend_pid()").Results[0].Rows[0][0] != pid {
		t.Fatal("session changed")
	}
	run("a", "DROP SCHEMA "+schema+" CASCADE")
	if _, err = a.Connect(other, "incorrect", w.Token); err == nil {
		t.Fatal("switched without authentication")
	}
	if _, err = a.Connect(p, password, ""); err == nil {
		t.Fatal("duplicate profile session opened")
	}
	if *run("a", "SELECT pg_backend_pid()").Results[0].Rows[0][0] != pid {
		t.Fatal("failed switch closed the original session")
	}
	oldToken := w.Token
	other.Guard = true
	w, err = a.Connect(other, password, oldToken)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Run(oldToken, "a", "stale", []string{"select 1"}, 500); err == nil {
		t.Fatal("stale connection accepted")
	}
	for _, q := range []string{"SET default_transaction_read_only=off", "SELECT 1;COMMIT; SELECT 1", "SELECT 1; SELECT 2", "WITH x AS (SELECT 1) SELECT * INTO guard_must_block_this_table FROM x"} {
		res, runErr := a.Run(w.Token, "a", "denied", []string{q}, 500)
		if runErr != nil || res.Error == "" {
			t.Fatal(q, res, runErr)
		}
	}
	// Only separate items run together, each in its own read-only transaction.
	several, err := a.Run(w.Token, "a", "several", []string{"SELECT 1", "SELECT 2", "WITH x AS (SELECT 1) SELECT * INTO nope FROM x", "SELECT 3"}, 500)
	if err != nil || len(several.Results) != 3 || several.Tx != "I" || !strings.HasPrefix(several.Error, "Statement 3: 25006") {
		t.Fatal(several, err)
	}
	several, err = a.Run(w.Token, "a", "commit", []string{"SELECT 1", "COMMIT", "DROP TABLE x"}, 500)
	if err != nil || len(several.Results) != 1 || !strings.HasPrefix(several.Error, "Statement 2: Read-only mode blocks writes") {
		t.Fatal(several, err)
	}
	many := slices.Repeat([]string{"SELECT 1"}, engine.MaxResults+1)
	many = append(many, "SELECT 1/0")
	several, err = a.Run(w.Token, "a", "many", many, 500)
	if err != nil || len(several.Results) != engine.MaxResults || !strings.HasPrefix(several.Error, "Statement 102: "+codeDivisionByZero) {
		t.Fatal(several.Error, err)
	}
	run("a", "select 1")
	if closeErr := a.Disconnect(w.Token); closeErr != nil {
		t.Fatal(closeErr)
	}
	// A password typed when connecting replaces an outdated one in the vault.
	keyring.MockInit()
	other.Remember = true
	if err = a.SaveProfile(other, "outdated"); err != nil {
		t.Fatal(err)
	}
	for _, typed := range []string{password, ""} {
		if w, err = a.Connect(other, typed, ""); err != nil {
			t.Fatal("remembered password", err)
		}
		if err = a.Disconnect(w.Token); err != nil {
			t.Fatal(err)
		}
	}
}
