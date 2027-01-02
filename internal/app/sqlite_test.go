package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
)

func sqliteProfile(a *app.App, path string) profiles.Profile {
	return profiles.Profile{ID: a.NewProfile().ID, Engine: profiles.SQLite, Database: path}
}

type overview struct {
	names        []string
	rows, errors map[string]string
}

// databaseInfo joins the cells of each section with | and its rows with new lines.
func databaseInfo(t *testing.T, a *app.App, token string) overview {
	t.Helper()
	list, err := a.DatabaseInfo(token)
	require.NoError(t, err)
	info := overview{rows: map[string]string{}, errors: map[string]string{}}
	for _, s := range list {
		info.names = append(info.names, s.Name)
		info.errors[s.Name] = s.Error
		rows := make([]string, len(s.Result.Rows))
		for n, row := range s.Result.Rows {
			cells := make([]string, len(row))
			for i, v := range row {
				if v != nil {
					cells[i] = *v
				}
			}
			rows[n] = strings.Join(cells, "|")
		}
		info.rows[s.Name] = strings.Join(rows, "\n")
	}
	return info
}

func Test_SQLite_CancelDuringResolve(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := sqliteProfile(a, filepath.Join(dir, "shop.db"))
	require.NoError(t, os.WriteFile(p.Database, nil, 0600))
	current, err := a.Connect(p, "", "")
	require.NoError(t, err)

	p.ID = a.NewProfile().ID
	app.BeforeResolveForTest(a, func() { a.CancelConnection(p.ID) })
	_, err = a.Test(p, "")
	require.EqualError(t, err, "connection attempt cancelled")
	_, err = a.Connect(p, "", current.Token)
	require.EqualError(t, err, "connection attempt cancelled")
	_, err = a.DatabaseInfo(current.Token)
	require.NoError(t, err)
}

func Test_SQLite_Session(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "shop #1.db")
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := sqliteProfile(a, path)

	_, err := a.Test(p, "")
	require.ErrorContains(t, err, "does not exist")
	require.NoFileExists(t, path, "a mistyped path must not create a database")
	require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("not a database ", 100)), 0600))
	_, err = a.Test(p, "")
	require.ErrorContains(t, err, "not a SQLite database")
	require.NoError(t, os.WriteFile(path, nil, 0600))

	// Wait less for locks. PostgreSQL settings do not apply.
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("connect_timeout_seconds = 1\n[postgres]\nsearch_path = [\"\"]"), 0600))
	w, err := a.Connect(p, "", "")
	require.NoError(t, err)
	require.Equal(t, "shop #1.db", w.Info.Database)
	run := func(tab, sql string, limit int) engine.Outcome {
		t.Helper()
		out, e := a.Run(w.Token, tab, "test", []string{sql}, limit)
		require.NoError(t, e)
		return out
	}

	out := run("a", `-- Triggers contain semicolons.
CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, price REAL DEFAULT 1.5, data BLOB);
CREATE TABLE sales (item INTEGER REFERENCES items(id) ON DELETE CASCADE, n INT);
CREATE INDEX sales_item ON sales(item);
CREATE VIEW names AS SELECT name FROM items;
CREATE TRIGGER fix AFTER INSERT ON items BEGIN UPDATE items SET price = 2 WHERE id = new.id AND price < 0; SELECT 1; END;
/* rows */ INSERT INTO items VALUES (1, 'bolt', -1, x'00ff'), (2, '', NULL, NULL);
SELECT id, name, price, data, 9007199254740993 AS big FROM items ORDER BY id; -- end`, 500)
	require.Empty(t, out.Error)
	require.Len(t, out.Results, 7)
	require.Equal(t, "INSERT 2", out.Results[5].Tag)
	rows := out.Results[6]
	require.Equal(t, "SELECT 2", rows.Tag)
	require.Equal(t, engine.Column{Name: "id", Type: "integer"}, rows.Columns[0])
	require.Equal(t, engine.Column{Name: "big", Type: "integer"}, rows.Columns[4])
	require.Equal(t, "2.0", *rows.Rows[0][2])
	require.Equal(t, "X'00FF'", *rows.Rows[0][3])
	require.Equal(t, "9007199254740993", *rows.Rows[0][4])
	require.Empty(t, *rows.Rows[1][1])
	require.Nil(t, rows.Rows[1][3])

	require.Empty(t, run("a", "CREATE VIEW broken AS SELECT id FROM gone", 500).Error)
	catalog, err := a.Catalog(w.Token)
	require.NoError(t, err)
	require.Equal(t, []engine.Relation{
		{Schema: "main"},
		{Schema: "main", Name: "broken", Kind: "v"},
		{Schema: "main", Name: "items", Kind: "r", Columns: []string{"id", "name", "price", "data"}},
		{Schema: "main", Name: "names", Kind: "v", Columns: []string{"name"}},
		{Schema: "main", Name: "sales", Kind: "r", Columns: []string{"item", "n"}},
	}, catalog)
	catalog = catalog[1:]
	// The object list can reload while a dialog reads from the same session.
	var calls sync.WaitGroup
	failed := make(chan error, 40)
	for range 20 {
		calls.Go(func() { _, e := a.Catalog(w.Token); failed <- e })
		calls.Go(func() { _, e := a.Details(w.Token, catalog[1]); failed <- e })
	}
	calls.Wait()
	close(failed)
	for e := range failed {
		require.NoError(t, e)
	}
	d, err := a.Details(w.Token, catalog[1])
	require.NoError(t, err)
	require.Equal(t, []string{`"id"`, `"name"`, `"price"`, `"data"`}, d.Names)
	require.Contains(t, d.Columns, `"price" REAL DEFAULT 1.5`)
	require.Equal(t, []string{`PRIMARY KEY ("id")`, `UNIQUE ("name")`}, d.Constraints)
	require.True(t, strings.HasPrefix(d.DDL, "CREATE TABLE items"))
	require.Len(t, d.Triggers, 1)
	require.Contains(t, d.Triggers[0], "CREATE TRIGGER fix AFTER INSERT")
	d, err = a.Details(w.Token, catalog[3])
	require.NoError(t, err)
	require.Equal(t, []string{`FOREIGN KEY ("item") REFERENCES "items" ("id") ON DELETE CASCADE`}, d.Constraints)
	require.Equal(t, []string{"CREATE INDEX sales_item ON sales(item)"}, d.Indexes)
	_, err = a.Details(w.Token, engine.Relation{Schema: "main", Name: "gone"})
	require.ErrorContains(t, err, "no longer exists")

	const numbers = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 30) SELECT i FROM n"
	require.Len(t, run("a", numbers, 30).Results[0].Rows, 30)
	require.False(t, run("a", numbers, 30).Results[0].Truncated)
	require.True(t, run("a", numbers, 7).Results[0].Truncated)
	require.Len(t, run("a", numbers, 7).Results[0].Rows, 7)
	require.Len(t, run("a", numbers, -1).Results[0].Rows, 1)

	out = run("a", "INSERT INTO sales VALUES (1, 1); SELECT nope FROM sales", 500)
	require.Contains(t, out.Error, "no such column: nope (position 41)")
	require.Contains(t, out.Error, "Earlier statements ran.")
	// The committed row must not be reported as rolled back.
	out = run("a", "BEGIN; INSERT INTO sales VALUES (1, 2); COMMIT; INSERT INTO items VALUES (1, 'x', 1, 1)", 500)
	require.Equal(t, "UNIQUE constraint failed: items.id. Earlier statements ran.", out.Error)
	require.Len(t, out.Results, 3)
	require.Contains(t, run("a", "INSERT INTO items VALUES (?, 'x', 1, 1)", 500).Error, "Replace parameters")

	info := databaseInfo(t, a, w.Token)
	require.Equal(t, []string{"File"}, info.names)
	require.Regexp(t, `^\d+ KB\|0 KB\|UTF-8\|(wal|delete)\|0$`, info.rows["File"])

	// Tabs have separate sessions and an open transaction blocks disconnecting.
	require.Equal(t, "T", run("a", "BEGIN; DELETE FROM items", 500).Tx)
	require.Equal(t, "2", *run("b", "SELECT count(*) FROM items", 500).Results[0].Rows[0][0])
	require.Error(t, a.Disconnect(w.Token))
	_, err = app.ImportCSVForTest(a, w.Token, strings.NewReader("name\nnew\n"), catalog[1])
	require.EqualError(t, err, "database is locked")
	require.Equal(t, "I", run("a", "ROLLBACK", 500).Tx)

	// A reader blocks the commit, which a shortened preview reaches only when the statement closes.
	require.Empty(t, run("b", "BEGIN; SELECT id FROM items", 500).Error)
	require.Contains(t, run("a", "UPDATE items SET price = 9 RETURNING id", 1).Error, "database is locked")
	require.Empty(t, run("b", "ROLLBACK", 500).Error)
	require.Equal(t, "0", *run("a", "SELECT count(*) FROM items WHERE price = 9", 500).Results[0].Rows[0][0])

	table := catalog[1]
	message, err := app.ImportCSVForTest(a, w.Token, strings.NewReader("name,price\nnut,2\ngear,\n"), table)
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(message, "2 rows"))
	_, err = app.ImportCSVForTest(a, w.Token, strings.NewReader("name\nnew\nbolt\n"), table)
	require.EqualError(t, err, "data row 2: UNIQUE constraint failed: items.name")
	_, err = app.ImportCSVForTest(a, w.Token, strings.NewReader("name,price\nnew,1\nshort\n"), table)
	require.Error(t, err)
	require.Equal(t, "4", *run("a", "SELECT count(*) FROM items", 500).Results[0].Rows[0][0], "failed imports add nothing")

	done := make(chan engine.Outcome, 1)
	go func() {
		slow, _ := a.Run(w.Token, "a", "slow", []string{"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n) SELECT count(*) FROM n"}, 500)
		done <- slow
	}()
	time.Sleep(200 * time.Millisecond)
	a.Cancel(w.Token, "a", "slow")
	select {
	case slow := <-done:
		require.Equal(t, "Statement cancelled.", slow.Error)
	case <-time.After(5 * time.Second):
		t.Fatal("cancel timed out")
	}
	require.Empty(t, run("a", "SELECT 1", 500).Error)
	require.NoError(t, a.Disconnect(w.Token))
}

func Test_SQLite_ReadOnly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "data.db")
	require.NoError(t, os.WriteFile(path, nil, 0600))
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := sqliteProfile(a, path)
	w, err := a.Connect(p, "", "")
	require.NoError(t, err)
	_, err = a.Run(w.Token, "a", "setup", []string{"CREATE TABLE t (id INT); INSERT INTO t VALUES (1)"}, 500)
	require.NoError(t, err)
	require.NoError(t, a.Disconnect(w.Token))

	p.Guard = true
	w, err = a.Connect(p, "", "")
	require.NoError(t, err)
	cache, err := a.Run(w.Token, "a", "cache", []string{"PRAGMA cache_size"}, 500)
	require.NoError(t, err)
	require.Equal(t, "-65536", *cache.Results[0].Rows[0][0])
	copied := filepath.Join(dir, "copy.db")
	for _, sql := range []string{
		"DELETE FROM t", "WITH x AS (SELECT 1) DELETE FROM t", "SELECT 1; DELETE FROM t", "PRAGMA user_version = 5",
		"VACUUM INTO '" + copied + "'", "ATTACH '" + copied + "' AS other", "SELECT 1; ATTACH '" + copied + "' AS other",
	} {
		out, e := a.Run(w.Token, "a", "denied", []string{sql}, 500)
		require.NoError(t, e)
		require.NotEmpty(t, out.Error, sql)
	}
	require.NoFileExists(t, copied)
	out, err := a.Run(w.Token, "a", "read", []string{"SELECT id FROM t; -- again\nSELECT id FROM t"}, 500)
	require.NoError(t, err)
	require.Empty(t, out.Error)
	require.Len(t, out.Results, 2)
	require.Len(t, out.Results[1].Rows, 1)
	_, err = app.ImportCSVForTest(a, w.Token, strings.NewReader("id\n1\n"), engine.Relation{Schema: "main", Name: "t", Kind: "r"})
	require.ErrorContains(t, err, "read-only")
}
