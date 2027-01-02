package app_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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

// The proxy stands for a load balancer in front of two servers. The other one does not know the query.
func Test_ClickHouse_StopsQueriesBehindBalancer(t *testing.T) {
	t.Parallel()
	a, p, password, dir := clickhouseApp(t)
	direct, err := a.Connect(p, password, "")
	require.NoError(t, err)
	server, err := url.Parse("http://" + net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))))
	require.NoError(t, err)
	var kills, misses atomic.Int32
	var lost atomic.Bool        // Name a session that the server does not know.
	var hold, fails atomic.Bool // Keep the query's connection open after Rilo leaves. Answer with the error of newer servers.
	var clients sync.Map
	var atKill atomic.Pointer[func()]
	proxy := httputil.NewSingleHostReverseProxy(server)
	proxy.ErrorHandler = func(http.ResponseWriter, *http.Request, error) {}
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	balancer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if lost.Load() {
			q := r.URL.Query()
			q.Set("session_id", "lost")
			r.URL.RawQuery = q.Encode()
		}
		if bytes.Contains(body, []byte("KILL QUERY")) {
			clients.Store(r.RemoteAddr, true)
			if f := atKill.Load(); f != nil {
				(*f)()
			}
			if kills.Add(1) <= misses.Load() {
				w.Header().Set("X-Clickhouse-Server-Display-Name", "other")
				if fails.Load() {
					w.Header().Set("X-Clickhouse-Exception-Code", "785")
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = io.WriteString(w, "Code: 785. DB::Exception: No query to kill. (NOTHING_TO_KILL)")
				}
				return
			}
		}
		if hold.Load() {
			ctx, stop := context.WithCancel(context.WithoutCancel(r.Context()))
			defer stop()
			r = r.WithContext(ctx)
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(balancer.CloseClientConnections)
	address, err := url.Parse(balancer.URL)
	require.NoError(t, err)
	port, err := strconv.ParseUint(address.Port(), 10, 16)
	require.NoError(t, err)
	p.ID, p.Port = a.NewProfile().ID, uint16(port)
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("query_timeout_seconds = 30"), 0600))
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	run := func(token, sql string) engine.Outcome {
		out, e := a.Run(token, "a", "run", []string{sql}, 10)
		require.NoError(t, e)
		return out
	}
	running := func(mark string) string {
		out := run(direct.Token, "SELECT count() FROM system.processes WHERE query LIKE '%"+mark+"%' AND query_id <> queryID()")
		require.Empty(t, out.Error)
		return *out.Results[0].Rows[0][0]
	}
	cancel := func(sql, mark string, missed int32) string {
		kills.Store(0)
		misses.Store(missed)
		done := make(chan engine.Outcome)
		go func() { done <- run(w.Token, sql+" -- "+mark) }()
		require.Eventually(t, func() bool { return running(mark) == "1" }, 5*time.Second, 50*time.Millisecond)
		a.Cancel(w.Token, "a", "run")
		return (<-done).Error
	}
	const read = "SELECT sum(sipHash64(number)) FROM system.numbers"
	const write = "INSERT INTO FUNCTION null('n UInt64') SELECT number FROM system.numbers"
	const kept = "Statement cancelled. ClickHouse keeps the changes it already made."

	// The kill finds the server after some tries, each on a new connection.
	hold.Store(true)
	require.Equal(t, "Statement cancelled.", cancel(read, "held read", 3))
	require.Equal(t, "0", running("held read"))
	require.Equal(t, int32(4), kills.Load())
	clients.Clear()
	fails.Store(true)
	require.Equal(t, kept, cancel(write, "held write", 3))
	require.Equal(t, "0", running("held write"))
	connections := 0
	clients.Range(func(any, any) bool { connections++; return true })
	require.Equal(t, 4, connections)
	fails.Store(false)

	// It never does. Reads end with their connection, and Rilo says that a write may go on.
	hold.Store(false)
	require.Equal(t, "Statement cancelled.", cancel(read, "lost read", 99))
	require.Equal(t, int32(4), kills.Load())
	require.Eventually(t, func() bool { return running("lost read") == "0" }, 5*time.Second, 50*time.Millisecond)
	require.Equal(t, kept+" ClickHouse did not confirm that it stopped the statement, so it may still run.", cancel(write, "lost write", 99))
	require.Equal(t, int32(10), kills.Load())
	require.Equal(t, "1", running("lost write"))
	run(direct.Token, "KILL QUERY WHERE query LIKE '%lost write' SYNC")

	// A full preview asks only until the server of the query answers. A query with an added limit ends by itself.
	for query, asks := range map[string]int32{
		"SELECT number FROM system.numbers LIMIT 1000000000000":                                   1,
		"SELECT number FROM system.numbers UNION ALL SELECT number FROM system.numbers\nLIMIT 11": 1,
		"SELECT number FROM system.numbers":                                                       0,
	} {
		kills.Store(0)
		misses.Store(0)
		require.True(t, run(w.Token, query).Results[0].Truncated)
		require.Equal(t, asks, kills.Load(), query)
	}

	// Without its session, a query can read other tables. Only a new run may go on.
	require.Empty(t, run(w.Token, "USE system").Error)
	const database = "SELECT currentDatabase() FROM numbers(20)"
	lost.Store(true)
	for range 2 {
		out, e := a.Page(w.Token, "a", "run", database, 10, 10)
		require.NoError(t, e)
		require.Contains(t, out.Error, "The server ended this tab's session.")
		lost.Store(false)
		require.NotEmpty(t, run(w.Token, "SELECT nope").Error) // Nothing new to show.
	}
	require.Equal(t, p.Database, *run(w.Token, database).Results[0].Rows[0][0])
	out, err := a.Page(w.Token, "a", "run", database, 10, 10)
	require.NoError(t, err)
	require.Empty(t, out.Error)

	// The server refuses to stop the reads of this user on disconnect. This one goes on after its preview.
	user := p.Database + "_locked"
	require.Empty(t, run(direct.Token, "CREATE USER "+user+" IDENTIFIED BY 'p' SETTINGS readonly CONST").Error)
	t.Cleanup(func() { run(direct.Token, "DROP USER "+user) })
	require.Empty(t, run(direct.Token, "GRANT SELECT ON *.* TO "+user).Error)
	locked := p
	locked.ID, locked.Username = a.NewProfile().ID, user
	l, err := a.Connect(locked, "p", "")
	require.NoError(t, err)
	stop := func() { a.Cancel(l.Token, "a", "run") }
	for _, f := range []*func(){nil, &stop} { // Also cancelled while Rilo tries to stop it.
		atKill.Store(f)
		kills.Store(0)
		misses.Store(99)
		out, e := a.Run(l.Token, "a", "run", []string{"SELECT sleepEachRow(1) FROM numbers(30) SETTINGS max_block_size = 1 -- lost rows"}, 1)
		require.NoError(t, e)
		require.Equal(t, "The preview is full. ClickHouse did not confirm that it stopped the statement, so it may still run.", out.Error)
		require.Len(t, out.Results[0].Rows, 1)
		require.Equal(t, int32(10), kills.Load())
		run(direct.Token, "KILL QUERY WHERE query LIKE '%lost rows' SYNC")
	}
	atKill.Store(nil)
	// These end by themselves, so nothing is left to stop.
	misses.Store(0)
	for range 20 {
		out := run(l.Token, "SELECT number FROM numbers(11) LIMIT 11")
		require.Empty(t, out.Error)
		require.True(t, out.Results[0].Truncated)
		require.Len(t, out.Results[0].Rows, 10)
	}

	// An import that runs into the time limit is a write too.
	require.Empty(t, run(direct.Token, "CREATE TABLE slow (n UInt32, wait UInt8 MATERIALIZED sleep(3)) ENGINE = Memory").Error)
	p.ID = a.NewProfile().ID
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("query_timeout_seconds = 1"), 0600))
	w, err = a.Connect(p, password, "")
	require.NoError(t, err)
	kills.Store(0)
	misses.Store(99)
	_, err = app.ImportCSVForTest(a, w.Token, strings.NewReader("n\n1\n"), engine.Relation{Schema: p.Database, Name: "slow", Kind: "r"})
	require.ErrorContains(t, err, "Statement cancelled after timeout. Later rows may have been added too. ClickHouse did not confirm that it stopped the statement")
}

func Test_ClickHouse_DatabaseInfo(t *testing.T) {
	t.Parallel()
	a, p, password, _ := clickhouseApp(t)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	user, role := p.Database+"_user", p.Database+"_role"
	exec := func(sql string) { t.Helper(); commands(t, a, w.Token, sql) }
	exec("CREATE ROLE " + role)
	defer exec("DROP ROLE " + role)
	exec("CREATE USER " + user + " IDENTIFIED WITH sha256_password BY 'limited'")
	defer exec("DROP USER " + user)
	exec("GRANT " + role + " TO " + user)
	exec("GRANT SELECT, INSERT ON " + p.Database + ".* TO " + role)
	exec("GRANT SELECT(a) ON " + p.Database + ".t TO " + user + " WITH GRANT OPTION")
	exec("REVOKE SELECT ON " + p.Database + ".secret FROM " + role)

	exec("CREATE FUNCTION " + role + " AS (x) -> x + 1")
	defer exec("DROP FUNCTION " + role)

	info := databaseInfo(t, a, w.Token)
	require.Equal(t, []string{"Users", "Roles", "Grants", "Functions", "Disks", "Cluster nodes"}, info.names)
	for name, message := range info.errors {
		require.Empty(t, message, name)
	}
	require.Contains(t, info.rows["Users"], user+"|sha256_password|all|")
	require.Contains(t, info.rows["Roles"], role+"|"+user+"|")
	require.Contains(t, info.rows["Grants"], role+"|GRANT|"+p.Database+".*|INSERT, SELECT|no")
	require.Contains(t, info.rows["Grants"], role+"|REVOKE|"+p.Database+".secret|SELECT|no")
	require.Contains(t, info.rows["Grants"], user+"|GRANT|"+p.Database+".t (a)|SELECT|yes")
	require.Contains(t, info.rows["Functions"], role+"|SQLUserDefined|CREATE FUNCTION "+role+" AS x -> (x + 1)")
	require.Regexp(t, `^default\|Local\|/var/lib/clickhouse/\|`, info.rows["Disks"])

	p.ID, p.Username = a.NewProfile().ID, user
	limited, err := a.Connect(p, "limited", "")
	require.NoError(t, err)
	info = databaseInfo(t, a, limited.Token)
	require.Contains(t, info.rows["Functions"], role, "every user may see functions")
	delete(info.errors, "Functions")
	require.Len(t, info.errors, 5)
	for name, message := range info.errors {
		require.Contains(t, message, "Not enough privileges", name)
	}
}

// Rilo must not depend on settings that an administrator locked.
func Test_ClickHouse_LockedSettings(t *testing.T) {
	t.Parallel()
	a, p, password, _ := clickhouseApp(t)
	admin, err := a.Connect(p, password, "")
	require.NoError(t, err)
	run := func(token, sql string) string {
		out, e := a.Run(token, "a", "test", []string{sql}, 10)
		require.NoError(t, e)
		return out.Error
	}
	require.Empty(t, run(admin.Token, "SELECT 1 SETTINGS readonly = 1"))
	for i, setting := range []string{"readonly", "cancel_http_readonly_queries_on_client_close"} {
		user := fmt.Sprintf("%s_%d", p.Database, i)
		require.Empty(t, run(admin.Token, "CREATE USER "+user+" IDENTIFIED BY 'p' SETTINGS "+setting+" CONST"))
		t.Cleanup(func() { run(admin.Token, "DROP USER "+user) })
		require.Empty(t, run(admin.Token, "GRANT SELECT ON *.* TO "+user))
		p.ID, p.Username = a.NewProfile().ID, user
		w, e := a.Connect(p, "p", "")
		require.NoError(t, e)
		require.Empty(t, run(w.Token, "SELECT 1"), setting)
	}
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
