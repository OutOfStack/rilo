package app_test

import (
	"bytes"
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/engine/postgres"
	"github.com/outofstack/rilo/internal/profiles"
)

func TestPostgres(t *testing.T) {
	if os.Getenv("RILO_TEST_PORT") == "" {
		t.Skip("set RILO_TEST_PORT for a disposable PostgreSQL instance")
	}
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_PORT"), 10, 16)
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(profiles.Store{Dir: t.TempDir()})
	a.Startup(context.Background())
	p := a.NewProfile()
	p.Host = "127.0.0.1"
	p.Port = uint16(port)
	p.Username = "postgres"
	p.Environment = "Local"
	p.Alias = "Integration"
	p.TLS = false
	p.Guard = false
	password := os.Getenv("RILO_TEST_PASSWORD")
	if _, err := a.Test(p, "incorrect"); err == nil || strings.Contains(err.Error(), "incorrect") {
		t.Fatal("expected redacted authentication failure", err)
	}
	p.TLS = true
	if _, err := a.Test(p, password); err == nil {
		t.Fatal("unexpected TLS downgrade")
	}
	p.TLS = false
	if err := a.SaveProfile(p, password); err != nil {
		t.Fatal(err)
	}
	info, err := a.Test(p, password)
	if err != nil || info.Database != "postgres" {
		t.Fatal(info, err)
	}
	w, err := a.Connect(p, password)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown(context.Background())
	run := func(tab, sql string) postgres.Outcome {
		t.Helper()
		out, err := a.Run(w.Token, tab, "test", sql)
		if err != nil || out.Error != "" {
			t.Fatalf("%v: %+v", err, out)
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
	run("a", "CREATE SCHEMA "+schema+"; CREATE TABLE "+schema+".orders (id bigint PRIMARY KEY, label text); CREATE VIEW "+schema+".current_orders AS SELECT * FROM "+schema+".orders; CREATE MATERIALIZED VIEW "+schema+".summary AS SELECT count(*) FROM "+schema+".orders")
	defer a.Run(w.Token, "b", "cleanup", "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	out = run("a", "SELECT generate_series(1,510); INSERT INTO "+schema+".orders VALUES (1,'first')")
	if len(out.Results[0].Rows) != 500 || !out.Results[0].Truncated || out.Results[1].Tag != "INSERT 0 1" {
		t.Fatal("bad preview or batch tag")
	}
	catalog, err := a.Catalog(w.Token)
	if err != nil {
		t.Fatal(err)
	}
	var kinds string
	for _, o := range catalog {
		if o.Schema != schema {
			continue
		}
		kinds += o.Kind
		d, err := a.Details(w.Token, o)
		if err != nil || !strings.Contains(d.DDL, "CREATE") {
			t.Fatal(d, err)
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
			rows := "id,label\n"
			for i := range 450 {
				rows += strconv.Itoa(1000+i) + ",bulk\n"
			}
			if message, e := app.ImportCSVForTest(a, w.Token, strings.NewReader(rows), o); e != nil || !strings.HasPrefix(message, "450 rows") {
				t.Fatal("batched CSV", message, e)
			}
			run("a", "DELETE FROM "+schema+".orders WHERE id >= 1000")
			lines := strings.SplitAfter(rows, "\n")
			lines[301] = lines[1]
			if _, e := app.ImportCSVForTest(a, w.Token, strings.NewReader(strings.Join(lines, "")), o); e == nil || !strings.HasPrefix(e.Error(), "data row 301:") {
				t.Fatal("wrong failing CSV row", e)
			}
		}
	}
	if kinds != "vrm" {
		t.Fatal("catalog:", kinds)
	}
	out = run("a", "SELECT * FROM "+schema+".orders ORDER BY id")
	if len(out.Results[0].Rows) != 2 {
		t.Fatal("import rollback failed")
	}
	var buf bytes.Buffer
	if err := app.ExportRows(&buf, out.Results[0], "jsonl"); err != nil || !strings.Contains(buf.String(), "second") {
		t.Fatal(buf.String(), err)
	}
	if activity, err := a.Activity(w.Token); err != nil || activity.Error != "" || len(activity.Results[0].Rows) < 3 {
		t.Fatal(activity, err)
	}
	batch, _ := a.Run(w.Token, "a", "batch", "INSERT INTO "+schema+".orders VALUES (9,'lost'); SELECT * FROM "+schema+".missing")
	if len(batch.Results) != 1 || !strings.Contains(batch.Error, "rolled back") {
		t.Fatal("missing rollback warning", batch)
	}
	run("a", "SELECT pg_terminate_backend("+strconv.FormatUint(uint64(w.Info.PID), 10)+")")
	time.Sleep(250 * time.Millisecond)
	_, _ = a.Catalog(w.Token) // Notices the lost connection.
	if _, err := a.Catalog(w.Token); err != nil {
		t.Fatal("metadata session did not recover", err)
	}
	if run("a", "BEGIN").Tx != "T" {
		t.Fatal("expected transaction")
	}
	if a.Disconnect(w.Token, false) == nil {
		t.Fatal("disconnected with live transaction")
	}
	failed, _ := a.Run(w.Token, "a", "failed", "select 1/0")
	if failed.Tx != "E" || !strings.Contains(failed.Error, "22012") {
		t.Fatal(failed)
	}
	run("a", "ROLLBACK")
	ch := make(chan postgres.Outcome, 1)
	go func() { res, _ := a.Run(w.Token, "a", "slow", "SELECT pg_sleep(15)"); ch <- res }()
	time.Sleep(250 * time.Millisecond)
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
	if err := a.Disconnect(w.Token, false); err != nil {
		t.Fatal(err)
	}
	p.Guard = true
	oldToken := w.Token
	w, err = a.Connect(p, password)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Run(oldToken, "a", "stale", "select 1"); err == nil {
		t.Fatal("stale connection accepted")
	}
	for _, q := range []string{"SET default_transaction_read_only=off", "SELECT 1;COMMIT; SELECT 1", "WITH x AS (SELECT 1) SELECT * INTO guard_must_block_this_table FROM x"} {
		res, err := a.Run(w.Token, "a", "denied", q)
		if err != nil || res.Error == "" {
			t.Fatal(q, res, err)
		}
	}
	run("a", "select 1")
}
