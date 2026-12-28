package app_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/app"
	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
)

// clickhouseApp returns a profile for a new database on a disposable server, its password and the settings folder.
func clickhouseApp(t *testing.T) (*app.App, profiles.Profile, string, string) {
	t.Helper()
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_CLICKHOUSE_PORT"), 10, 16)
	if err != nil {
		t.Skip("set RILO_TEST_CLICKHOUSE_PORT to the HTTP port of a disposable ClickHouse server")
	}
	password := os.Getenv("RILO_TEST_CLICKHOUSE_PASSWORD")
	dir := t.TempDir()
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := profiles.Profile{ID: a.NewProfile().ID, Engine: profiles.ClickHouse, Host: "127.0.0.1", Port: uint16(port), Database: "default", Username: "default"}
	name := "rilo_" + strings.ToLower(p.ID)
	admin, err := a.Connect(p, password, "")
	require.NoError(t, err)
	exec := func(sql string) {
		out, e := a.Run(admin.Token, "admin", "test", []string{sql}, 1)
		require.NoError(t, e)
		require.Empty(t, out.Error)
	}
	exec("CREATE DATABASE " + name)
	t.Cleanup(func() { exec("DROP DATABASE " + name) })
	p.ID, p.Database = a.NewProfile().ID, name
	return a, p, password, dir
}

func Test_ClickHouse_Session(t *testing.T) {
	t.Parallel()
	a, p, password, _ := clickhouseApp(t)
	name := p.Database
	for _, tc := range []struct {
		change func(*profiles.Profile)
		pass   string
		want   string
	}{
		{func(*profiles.Profile) {}, "incorrect", "authentication failed ("},
		{func(p *profiles.Profile) { p.Database = "missing" }, password, "database does not exist"},
		{func(p *profiles.Profile) { p.TLS = true }, password, "Use TLS and the HTTP port"},
		{func(p *profiles.Profile) { p.Port = 1 }, password, "Use TLS and the HTTP port"},
	} {
		bad := p
		tc.change(&bad)
		_, err := a.Test(bad, tc.pass)
		require.ErrorContains(t, err, tc.want)
		require.NotContains(t, err.Error(), "incorrect")
	}
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	require.Regexp(t, `^\d+\.\d+`, w.Info.Version)
	require.Equal(t, engine.Info{Version: w.Info.Version, User: "default", Database: name, Schema: name, Latency: w.Info.Latency}, w.Info)
	run := func(tab string, limit int, statements ...string) engine.Outcome {
		t.Helper()
		out, e := a.Run(w.Token, tab, "test", statements, limit)
		require.NoError(t, e)
		require.Equal(t, "I", out.Tx)
		return out
	}
	value := func(tab, sql string) string {
		t.Helper()
		out := run(tab, 10, sql)
		require.Empty(t, out.Error)
		return *out.Results[0].Rows[0][0]
	}

	out := run("a", 500, `SELECT NULL::Nullable(String) AS n, '\\N' AS text, '' AS empty, 'a\tb\nc\\d\'' AS s, 18446744073709551615 AS u,
 1.50::Decimal(9, 2) AS d, map('k', [1, NULL]) AS m, unhex('ff41') AS bytes, toDateTime64('2024-01-02 03:04:05.678', 3) AS at, 1 AS "x\ty"`)
	require.Empty(t, out.Error)
	row := out.Results[0].Rows[0]
	require.Nil(t, row[0])
	got := make([]string, 0, len(row))
	for _, v := range row[1:] {
		got = append(got, *v)
	}
	require.Equal(t, []string{`\N`, "", "a\tb\nc\\d'", "18446744073709551615", "1.5", "{'k':[1,NULL]}", "\uFFFDA", "2024-01-02 03:04:05.678", "1"}, got)
	require.Equal(t, engine.Column{Name: "x\ty", Type: "UInt8"}, out.Results[0].Columns[9])
	require.Equal(t, "Nullable(String)", out.Results[0].Columns[0].Type)
	require.Equal(t, "SELECT 1", out.Results[0].Tag)

	out = run("a", 500, "CREATE TABLE items (id UInt32) ENGINE = MergeTree ORDER BY id", "INSERT INTO items VALUES (1), (2)", "SELECT count() FROM items", "SELECT nope", "DROP TABLE items")
	require.Len(t, out.Results, 3)
	require.Equal(t, "INSERT", out.Results[1].Tag)
	require.Regexp(t, `^Statement 4: 47 · Unknown expression.+\(UNKNOWN_IDENTIFIER\)\. Earlier statements ran\.$`, out.Error)
	require.Equal(t, "2", value("a", "SELECT count() FROM items"), "nothing after the error may run")

	// SET, USE and temporary tables stay in their tab.
	out = run("a", 10, "CREATE /* here */ TEMPORARY TABLE kept AS SELECT 5 AS x", "SET max_threads = 3", "USE system", "SELECT x, getSetting('max_threads'), currentDatabase() FROM kept")
	require.Empty(t, out.Error)
	kept := out.Results[3].Rows[0]
	require.Equal(t, []string{"5", "3", "system"}, []string{*kept[0], *kept[1], *kept[2]})
	require.Equal(t, "system", value("a", "SELECT currentDatabase()"))
	require.Equal(t, name, value("b", "SELECT currentDatabase()"))
	require.Contains(t, run("b", 10, "SELECT count() FROM kept").Error, "UNKNOWN_TABLE")

	require.Contains(t, run("a", 10, "SELECT 1 FORMAT JSON").Error, "Remove the FORMAT clause")
	// The server has already sent rows when this one fails.
	out = run("a", 10_000, "SELECT throwIf(number = 9000), repeat('x', 1000) FROM numbers(10000) SETTINGS max_block_size = 100, max_threads = 1")
	require.Contains(t, out.Error, "FUNCTION_THROW_IF_VALUE_IS_NON_ZERO")
	require.Empty(t, out.Results)
	out = run("a", 10, "INSERT INTO "+name+".items SELECT throwIf(number = 5) FROM numbers(10)")
	require.Contains(t, out.Error, "FUNCTION_THROW_IF_VALUE_IS_NON_ZERO")
}

func Test_ClickHouse_StopsQueries(t *testing.T) {
	t.Parallel()
	a, p, password, dir := clickhouseApp(t)
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("query_timeout_seconds = 3"), 0600))
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	running := func(mark string) int {
		out, e := a.Activity(w.Token)
		require.NoError(t, e)
		require.Empty(t, out.Error)
		n := 0
		for _, row := range out.Results[0].Rows {
			if strings.Contains(*row[7], mark) {
				n++
			}
		}
		return n
	}
	run := func(sql string) engine.Outcome {
		out, e := a.Run(w.Token, "a", "run", []string{sql}, 500)
		require.NoError(t, e)
		return out
	}
	const endless = "SELECT sum(sipHash64(number)) FROM system.numbers -- "
	require.Empty(t, run("SET max_threads = 1").Error)
	done := make(chan engine.Outcome)
	go func() { done <- run(endless + "cancel") }()
	require.Eventually(t, func() bool { return running("cancel") == 1 }, 3*time.Second, 50*time.Millisecond)
	a.Cancel(w.Token, "a", "run")
	require.Equal(t, "Statement cancelled.", (<-done).Error)
	require.Zero(t, running("cancel"))
	require.Equal(t, "Statement cancelled after timeout.", run(endless+"timeout").Error)
	require.Zero(t, running("timeout"))
	out := run("SELECT number FROM system.numbers -- preview")
	require.Empty(t, out.Error)
	require.Len(t, out.Results[0].Rows, 500)
	require.True(t, out.Results[0].Truncated)
	require.Zero(t, running("preview"))
	out = run("SELECT arrayStringConcat(arrayMap(i -> repeat('x', 1000000), range(40))) UNION ALL SELECT toString(sum(sipHash64(number))) FROM system.numbers -- large")
	require.Contains(t, out.Error, "A row is larger than 32 MB.")
	require.Zero(t, running("large"))
	out, err = a.Run(w.Token, "a", "run", []string{"SELECT sleepEachRow(0.05) FROM numbers(200) SETTINGS max_block_size = 1"}, 1)
	require.NoError(t, err)
	require.Empty(t, out.Error)
	require.Less(t, out.Elapsed, int64(2000), "a full preview must not wait for more rows")
	require.Empty(t, run("SELECT 1").Error, "the session must not stay locked")
}

func Test_ClickHouse_ReadOnly(t *testing.T) {
	t.Parallel()
	a, p, password, _ := clickhouseApp(t)
	name := p.Database
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	run := func(sql string) string {
		out, e := a.Run(w.Token, "a", "test", []string{sql}, 10)
		require.NoError(t, e)
		return out.Error
	}
	require.Empty(t, run("CREATE TABLE items (id UInt32) ENGINE = MergeTree ORDER BY id"))
	user := name + "_ro"
	require.Empty(t, run("CREATE USER "+user+" IDENTIFIED BY 'p' SETTINGS readonly = 1"))
	t.Cleanup(func() { run("DROP USER " + user) })
	require.Empty(t, run("GRANT SELECT ON *.* TO "+user))
	for _, login := range []struct{ user, password string }{{"default", password}, {user, "p"}} {
		p.ID, p.Username, p.Guard = a.NewProfile().ID, login.user, true
		c, e := a.Connect(p, login.password, "")
		require.NoError(t, e)
		guarded := func(sql string) string {
			out, runErr := a.Run(c.Token, "a", "test", []string{sql}, 10)
			require.NoError(t, runErr)
			return out.Error
		}
		for _, sql := range []string{
			"INSERT INTO items VALUES (1)", "INSERT INTO FUNCTION null('a Int8') VALUES (1)", "DROP TABLE items", "KILL QUERY WHERE 1",
			"CREATE TEMPORARY TABLE x (a Int8)", "WITH 1 AS x INSERT INTO items SELECT x", "WITH 1 AS x INSERT INTO FUNCTION null('a Int8') SELECT x",
			"SET readonly = 0", "SELECT 1 SETTINGS readonly = 0", "SELECT 1; DROP TABLE items",
			"EXPLAIN PIPELINE INSERT INTO FUNCTION null('a Int8') SELECT 1",
		} {
			require.Regexp(t, `READONLY|Read-only mode|SYNTAX_ERROR|ACCESS_DENIED`, guarded(sql), sql)
		}
		for _, sql := range []string{
			"SELECT 1 PARALLEL WITH INSERT INTO items VALUES (1)", "SET max_threads = 1 PARALLEL\u00a0WITH KILL QUERY WHERE 0",
			"SHOW TABLES PARALLEL /* /* a */ b */ WITH INSERT INTO FUNCTION null('a Int8') SELECT 1",
		} {
			require.Equal(t, "Read-only mode blocks PARALLEL WITH.", guarded(sql))
		}
		for _, sql := range []string{"SELECT 'parallel processing', 'with retries'", "SELECT count() FROM items", "(SELECT 1) UNION ALL (SELECT 2)", "SHOW TABLES", "DESCRIBE items", "EXPLAIN SELECT 1", "WITH 'insert' AS x SELECT x", "USE system"} {
			require.Empty(t, guarded(sql), sql)
		}
		// The server forbids any change of settings to the second user.
		require.Equal(t, login.user == user, guarded("SELECT 1 SETTINGS max_threads = 1") != "")
	}
}

func Test_ClickHouse_CatalogAndImport(t *testing.T) {
	t.Parallel()
	a, p, password, _ := clickhouseApp(t)
	name := p.Database
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	run := func(statements ...string) engine.Outcome {
		t.Helper()
		out, e := a.Run(w.Token, "a", "test", statements, 10)
		require.NoError(t, e)
		require.Empty(t, out.Error)
		return out
	}
	const odd = `it's "a\b" (x)`
	run(`CREATE TABLE items (id UInt32, name String, note Nullable(String), upper String MATERIALIZED upper(name), day Date DEFAULT '2024-01-01',
 INDEX by_name name TYPE bloom_filter GRANULARITY 2) ENGINE = MergeTree PARTITION BY toYYYYMM(day) ORDER BY (id, name)`,
		"CREATE VIEW names AS SELECT name FROM items",
		"CREATE MATERIALIZED VIEW totals ENGINE = SummingMergeTree ORDER BY day AS SELECT day, count() AS n FROM items GROUP BY day",
		"CREATE DICTIONARY lookup (id UInt64, name String) PRIMARY KEY id SOURCE(CLICKHOUSE(TABLE 'items')) LAYOUT(FLAT()) LIFETIME(0)",
		"CREATE TABLE `.inner_backup` (id UInt8) ENGINE = Memory",
		"CREATE TABLE `it's \"a\\\\b\" (x)` (`c\\\\\"1` String) ENGINE = Memory")
	catalog, err := a.Catalog(w.Token)
	require.NoError(t, err)
	var mine []engine.Relation
	for _, o := range catalog {
		require.NotEqual(t, "system", o.Schema)
		if o.Schema == name {
			mine = append(mine, o)
		}
	}
	items := engine.Relation{Schema: name, Name: "items", Kind: "r", Columns: []string{"id", "name", "note", "upper", "day"}}
	strange := engine.Relation{Schema: name, Name: odd, Kind: "r", Columns: []string{`c\"1`}}
	require.Equal(t, []engine.Relation{{Schema: name, Name: ".inner_backup", Kind: "r", Columns: []string{"id"}}, strange, items,
		{Schema: name, Name: "lookup", Kind: "f", Columns: []string{"id", "name"}},
		{Schema: name, Name: "names", Kind: "v", Columns: []string{"name"}},
		{Schema: name, Name: "totals", Kind: "m", Columns: []string{"day", "n"}},
	}, mine)
	for _, o := range mine {
		d, e := a.Details(w.Token, o)
		require.NoError(t, e, o.Name)
		require.Contains(t, d.DDL, "CREATE ")
		require.Len(t, d.Fields, len(o.Columns))
		require.NotNil(t, d.Constraints)
		require.NotNil(t, d.Indexes)
	}
	d, err := a.Details(w.Token, items)
	require.NoError(t, err)
	require.Equal(t, []string{`"id"`, `"name"`, `"note"`, `"day"`}, d.Names)
	require.Equal(t, `"upper" String MATERIALIZED upper(name)`, d.Columns[3])
	require.Equal(t, []string{"PRIMARY KEY (id, name)", "ORDER BY (id, name)", "PARTITION BY (toYYYYMM(day))"}, d.Constraints)
	require.Equal(t, []string{`INDEX "by_name" name TYPE bloom_filter GRANULARITY 2`}, d.Indexes)
	_, err = a.Details(w.Token, engine.Relation{Schema: name, Name: "missing"})
	require.ErrorContains(t, err, "no longer exists")

	load := func(csv string, o engine.Relation) (string, error) {
		return app.ImportCSVForTest(a, w.Token, strings.NewReader(csv), o)
	}
	message, err := load("c\\\"\"1\n\"tab\t, line\n, \\N and 'quotes'\"\n", strange)
	require.ErrorContains(t, err, "bare")
	require.Empty(t, message)
	message, err = load("\"c\\\"\"1\"\n\"tab\t, line\n, \\N and 'quotes'\"\n\\N\n", strange)
	require.NoError(t, err)
	require.Contains(t, message, "2 rows appended")
	out := run("SELECT COLUMNS('.') FROM `it's \"a\\\\b\" (x)`")
	require.Equal(t, "tab\t, line\n, \\N and 'quotes'", *out.Results[0].Rows[0][0])
	require.Equal(t, `\N`, *out.Results[0].Rows[1][0])

	_, err = load("id,name,note\n1,bolt,\nx,nut,\n", items)
	require.ErrorContains(t, err, `data row 2: column id: text "x`)
	require.NotContains(t, err.Error(), "added")
	var big strings.Builder
	big.WriteString("id,name\n")
	for i := range 100_005 {
		fmt.Fprintf(&big, "%d,n\n", i)
	}
	big.WriteString("bad,n\n")
	_, err = load(big.String(), items)
	require.ErrorContains(t, err, "data row 100006: column id")
	require.ErrorContains(t, err, "The first 100000 rows were added")
	require.Equal(t, "100000", *run("SELECT count() FROM items").Results[0].Rows[0][0])
}
