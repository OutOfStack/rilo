package app_test

import (
	"bytes"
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

// exportCase describes what the export of all rows, and showing them in pages, must do on one engine.
type exportCase struct {
	a     *app.App
	token string
	dir   string // Holds only exported files.
	// setup runs in the tab. The queries below need its settings or temporary tables.
	setup  []string
	query  string // Returns the numbers from 1 to count in order.
	count  int
	format string
	line   string // Each line of the file, with its number as %d.
	write  string // Changes data and returns rows.
	intact string // Returns no rows unless write did something.
	after  string // A write that the tab must still accept.
	slow   string // Returns rows for longer than the time limit. Empty skips cancelling.
}

// checkExport exports more rows than a run keeps, then checks that failures leave files, data and the session alone.
func checkExport(t *testing.T, c exportCase) {
	t.Helper()
	path := filepath.Join(c.dir, "rows")
	app.SaveToForTest(c.a, path)
	for _, statement := range c.setup {
		commands(t, c.a, c.token, statement)
	}
	summary, err := c.a.ExportAll(c.token, "a", "export", c.query, c.format)
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf("%d rows exported to %s", c.count, path), summary)
	data, err := os.ReadFile(path) //nolint:gosec // A temporary folder of the test.
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if c.format == "csv" {
		lines = lines[1:]
	}
	require.Len(t, lines, c.count)
	for i, line := range lines {
		require.Equal(t, fmt.Sprintf(c.line, i+1), line)
	}

	unchanged := func() {
		t.Helper()
		kept, e := os.ReadFile(path) //nolint:gosec // A temporary folder of the test.
		require.NoError(t, e)
		require.True(t, bytes.Equal(data, kept), "a failed export must keep the file it would replace")
		files, e := os.ReadDir(c.dir)
		require.NoError(t, e)
		require.Len(t, files, 1, "no temporary file may stay")
	}
	_, err = c.a.ExportAll(c.token, "a", "export", c.write, c.format)
	require.ErrorContains(t, err, "no file was written")
	unchanged()
	page := func(query string, skip int) engine.Outcome {
		out, e := c.a.Page(c.token, "a", "page", query, skip, 700)
		require.NoError(t, e)
		return out
	}
	for skip, want := range map[int]int{0: 700, 10_000: 700, c.count - 700: 700, c.count - 5: 5, c.count: 0} {
		out := page(c.query, skip)
		require.Empty(t, out.Error)
		require.Equal(t, "I", out.Tx)
		r := out.Results[0]
		require.Len(t, r.Rows, want, skip)
		require.Equal(t, skip+want < c.count, r.Truncated, skip)
		require.NotEmpty(t, r.Columns)
		for i, row := range r.Rows {
			require.Equal(t, strconv.Itoa(skip+i+1), strings.Trim(*row[0], "{}\"n: \n"))
		}
	}
	require.NotEmpty(t, page(c.write, 0).Error)
	// No error may name the LIMIT that Rilo adds.
	for _, unfinished := range []string{"SELECT 1 FROM", "SELECT 1 FROM (SELECT 2) x WHERE 1 ="} {
		out, e := c.a.Run(c.token, "a", "run", []string{unfinished}, 500)
		require.NoError(t, e)
		require.NotEmpty(t, out.Error)
		require.NotRegexp(t, `(?i)limit 501|"limit"|"501"|\(limit|\(501`, out.Error)
	}
	require.Empty(t, commands(t, c.a, c.token, c.intact).Results[0].Rows)
	commands(t, c.a, c.token, c.after)

	if c.slow == "" {
		return
	}
	done := make(chan error, 1)
	go func() {
		_, e := c.a.ExportAll(c.token, "a", "slow", c.slow, c.format)
		done <- e
	}()
	select {
	case err = <-done:
		t.Fatal("the export must outlast the time limit of a run", err)
	case <-time.After(3 * time.Second):
	}
	_, err = c.a.Run(c.token, "a", "run", []string{c.query}, 1)
	require.ErrorContains(t, err, "session busy")
	c.a.Cancel(c.token, "a", "slow")
	select {
	case err = <-done:
		require.ErrorContains(t, err, "ancelled")
	case <-time.After(15 * time.Second):
		t.Fatal("the export must stop")
	}
	unchanged()
	commands(t, c.a, c.token, c.query)
}

// shortLimit gives a run one second. An export must ignore it.
func shortLimit(t *testing.T, dir string, p profiles.Profile) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("query_timeout_seconds = 1\n"), 0600))
}

func Test_SQLite_ExportAll(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "shop.db")
	require.NoError(t, os.WriteFile(file, nil, 0600))
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := sqliteProfile(a, file)
	shortLimit(t, dir, p)
	w, err := a.Connect(p, "", "")
	require.NoError(t, err)
	const endless = "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT i"
	c := exportCase{
		a: a, token: w.Token, dir: t.TempDir(), format: "csv", count: 25_000,
		setup:  []string{"CREATE TABLE items (id)", "CREATE TEMP TABLE mine AS " + endless + " FROM n LIMIT 25000"},
		query:  "SELECT i, hex(zeroblob(500)) AS filler FROM mine ORDER BY i",
		line:   "%d," + strings.Repeat("00", 500),
		write:  "INSERT INTO items VALUES (1) RETURNING id",
		intact: "SELECT id FROM items",
		after:  "INSERT INTO items VALUES (2)",
		slow:   endless + " FROM n",
	}
	checkExport(t, c)
	export := func(query, format string) (string, error) {
		_, e := a.ExportAll(w.Token, "a", "export", query, format)
		data, readErr := os.ReadFile(filepath.Join(c.dir, "rows"))
		require.NoError(t, readErr)
		return string(data), e
	}
	before, err := export("SELECT 1 AS i, NULL AS n, '=1+1' AS f", "jsonl")
	require.NoError(t, err)
	require.Equal(t, []string{`{"f":"=1+1","i":"1","n":null}`, ""}, strings.Split(before, "\n"))
	for query, want := range map[string]string{
		endless + ", i FROM n":                     "duplicate column names",
		"SELECT 1; SELECT 2":                       "Select one query",
		"SELECT 1 WHERE 0; " + endless + " FROM n": "Select one query",
		"SELECT 1; INSERT INTO items VALUES (3)":   "Read-only mode blocks writes",
		"PRAGMA user_version = 7":                  "PRAGMA",
		"SELECT abs(i - 9223372036854775807 - 1) FROM (SELECT 9 AS i UNION ALL SELECT 0)": "integer overflow",
	} {
		after, e := export(query, "jsonl")
		require.ErrorContains(t, e, want, query)
		require.Equal(t, before, after, query)
	}
	// An empty result still names its columns.
	empty, err := export("SELECT id FROM items WHERE 0", "csv")
	require.NoError(t, err)
	require.Equal(t, "id\n", empty)

	_, err = a.Run(w.Token, "a", "run", []string{"BEGIN; DELETE FROM items"}, 1)
	require.NoError(t, err)
	_, err = export("SELECT id FROM items", "csv")
	require.ErrorContains(t, err, "finish the open transaction")
	_, err = a.Page(w.Token, "a", "page", "SELECT id FROM items", 1, 1)
	require.ErrorContains(t, err, "finish the open transaction")
	// A cancelled dialog runs nothing.
	app.SaveToForTest(a, "")
	summary, err := a.ExportAll(w.Token, "a", "export", "SELECT 1", "csv")
	require.NoError(t, err)
	require.Empty(t, summary)
}

// postgresApp returns a profile for a disposable server with writes enabled, its password and the settings folder.
func postgresApp(t *testing.T) (*app.App, profiles.Profile, string, string) {
	t.Helper()
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_PORT"), 10, 16)
	if err != nil {
		t.Skip("set RILO_TEST_PORT for a disposable PostgreSQL instance")
	}
	dir := t.TempDir()
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := a.NewProfile()
	p.Host, p.Port, p.Username, p.TLS, p.Guard = "127.0.0.1", uint16(port), "postgres", false, false
	return a, p, os.Getenv("RILO_TEST_PASSWORD"), dir
}

func Test_Postgres_ExportAll(t *testing.T) {
	t.Parallel()
	a, p, password, dir := postgresApp(t)
	shortLimit(t, dir, p)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	checkExport(t, exportCase{
		a: a, token: w.Token, dir: t.TempDir(), format: "csv", count: 30_000,
		setup:  []string{"CREATE TEMP TABLE mine AS SELECT generate_series(1, 30000) AS i; CREATE TEMP TABLE items (id int)"},
		query:  "SELECT i, repeat('x', 1000) AS filler FROM mine ORDER BY i;",
		line:   "%d," + strings.Repeat("x", 1000),
		write:  "WITH made AS (INSERT INTO pg_largeobject_metadata VALUES (1, 10) RETURNING oid) SELECT * FROM made",
		intact: "SELECT oid FROM pg_largeobject_metadata WHERE oid = 1",
		after:  "INSERT INTO items VALUES (2)",
		slow:   "SELECT generate_series(1, 100000000000)",
	})
}

// A query without LIMIT must not wait for rows that nobody sees, and its pages must fit together.
func Test_Postgres_RowLimit(t *testing.T) {
	t.Parallel()
	a, p, password, _ := postgresApp(t)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	table := "rilo_" + strings.ToLower(p.ID)
	// Above a quarter of the shared buffers, scans of a table can start in the middle.
	commands(t, a, w.Token, "CREATE UNLOGGED TABLE "+table+" AS SELECT id, repeat('x', 1000) AS filler FROM generate_series(1, 60000) id")
	defer commands(t, a, w.Token, "DROP TABLE "+table)
	page := func(query string, skip int) [][]*string {
		t.Helper()
		out, e := a.Page(w.Token, "a", "page", query, skip, 500)
		require.NoError(t, e)
		require.Empty(t, out.Error)
		require.Equal(t, "I", out.Tx)
		require.True(t, out.Results[0].Truncated)
		require.Len(t, out.Results[0].Rows, 500)
		return out.Results[0].Rows
	}
	for _, skip := range []int{0, 500, 10_000, 10_500, 50_000, 0} {
		require.Equal(t, strconv.Itoa(skip+1), *page("TABLE "+table, skip)[0][0])
	}
	start := time.Now()
	// Reading all 60 billion rows would take hours.
	page("SELECT id FROM "+table+" CROSS JOIN generate_series(1, 1000000)", 10_000)
	require.Less(t, time.Since(start), 10*time.Second)

	// PostgreSQL can sort for a limit in memory. A function in a query runs only for the rows that Rilo reads.
	commands(t, a, w.Token, `CREATE TEMP TABLE done (id int);
CREATE FUNCTION pg_temp.finish(job int) RETURNS int LANGUAGE sql AS 'INSERT INTO done VALUES (job) RETURNING id'`)
	require.Len(t, commands(t, a, w.Token, "SELECT pg_temp.finish(id) FROM generate_series(1, 2000) id").Results[0].Rows, 500)
	require.Equal(t, "501", *commands(t, a, w.Token, "SELECT count(*) FROM done").Results[0].Rows[0][0])

	// A query that fails while it runs must not run again. A rollback does not undo nextval.
	commands(t, a, w.Token, `CREATE TEMP SEQUENCE used;
CREATE FUNCTION pg_temp.fail() RETURNS int LANGUAGE plpgsql AS $$ BEGIN PERFORM nextval('used'); EXECUTE 'SELEC'; RETURN 1; END $$;
CREATE FUNCTION pg_temp.refuse() RETURNS int LANGUAGE plpgsql AS $$ BEGIN PERFORM nextval('used'); RAISE 'syntax error (position 1)'; END $$`)
	for i, call := range []string{"fail", "refuse"} {
		out, e := a.Run(w.Token, "a", "test", []string{"SELECT pg_temp." + call + "() FROM generate_series(1, 2)"}, 500)
		require.NoError(t, e)
		require.Contains(t, out.Error, "syntax error")
		require.Equal(t, strconv.Itoa(i+1), *commands(t, a, w.Token, "SELECT last_value FROM used").Results[0].Rows[0][0])
	}
}

func Test_ClickHouse_ExportAll(t *testing.T) {
	t.Parallel()
	a, p, password, dir := clickhouseApp(t)
	shortLimit(t, dir, p)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	c := exportCase{
		a: a, token: w.Token, dir: t.TempDir(), format: "jsonl", count: 300_000,
		setup:  []string{"CREATE TABLE items (id Int32) ORDER BY id", "CREATE TEMPORARY TABLE mine AS SELECT number + 1 AS i FROM numbers(300000)"},
		query:  "SELECT i, repeat('x', 100) AS filler FROM mine ORDER BY i",
		line:   `{"filler":"` + strings.Repeat("x", 100) + `","i":"%d"}`,
		write:  "INSERT INTO items VALUES (1)",
		intact: "SELECT id FROM items",
		after:  "INSERT INTO items VALUES (2)",
		slow:   "SELECT number FROM system.numbers",
	}
	checkExport(t, c)
	// The server waits before its first row. The row of WITH TOTALS follows an empty line.
	summary, err := a.ExportAll(w.Token, "a", "export", "SELECT number AS n, count() + sum(sleepEachRow(1)) FROM numbers(3) GROUP BY n WITH TOTALS ORDER BY n", "csv")
	require.NoError(t, err)
	require.Contains(t, summary, "4 rows")
	data, err := os.ReadFile(filepath.Join(c.dir, "rows"))
	require.NoError(t, err)
	require.Equal(t, []string{"0,1", "1,1", "2,1", "0,3", ""}, strings.Split(string(data), "\n")[1:])
	_, err = a.ExportAll(w.Token, "a", "export", "SELECT throwIf(number = 200000) FROM numbers(300000) SETTINGS max_block_size = 1000, max_threads = 1", "csv")
	require.ErrorContains(t, err, "no file was written")
}

func Test_MongoDB_ExportAll(t *testing.T) {
	t.Parallel()
	a, p, password, dir := mongodbApp(t)
	shortLimit(t, dir, p)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	checkExport(t, exportCase{
		a: a, token: w.Token, dir: t.TempDir(), format: "jsonl", count: 25_000,
		query:  `{ aggregate: 1, pipeline: [{ $documents: [{ n: { $range: [1, 25001] } }] }, { $unwind: "$n" }] }`,
		line:   `{"n":%d}`,
		write:  `{ aggregate: 1, pipeline: [{ $documents: [{ n: 1 }] }, { $out: "items" }] }`,
		intact: `{ find: "items" }`,
		after:  `{ insert: "items", documents: [{ n: 2 }] }`,
		slow: `{ aggregate: 1, pipeline: [{ $documents: [{ a: { $range: [0, 100000] }, b: { $range: [0, 100000] } }] },
 { $unwind: "$a" }, { $unwind: "$b" }] }`,
	})
}

func Test_Redis_ExportAll(t *testing.T) {
	t.Parallel()
	a, p, password, dir := redisApp(t, "9")
	shortLimit(t, dir, p)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	checkExport(t, exportCase{
		a: a, token: w.Token, dir: t.TempDir(), format: "csv", count: 25_000,
		setup:  []string{`EVAL "for i = 1, 25000 do redis.call('RPUSH', KEYS[1], i) end" 1 numbers`},
		query:  "LRANGE numbers 0 -1",
		line:   "%d",
		write:  "RPUSH items 1",
		intact: "LRANGE items 0 -1",
		after:  "RPUSH items 2",
		slow:   "XREAD BLOCK 0 STREAMS log $",
	})
}

func Test_Cassandra_ExportAll(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			commands(t, c.a, c.token, "CREATE TABLE numbers (p int, n int, PRIMARY KEY (p, n))", "CREATE TABLE items (id int PRIMARY KEY)")
			var rows strings.Builder
			rows.WriteString("p,n\n")
			for i := range 12_000 {
				fmt.Fprintf(&rows, "1,%d\n", i+1)
			}
			_, err := app.ImportCSVForTest(c.a, c.token, strings.NewReader(rows.String()), engine.Relation{Schema: c.p.Database, Name: "numbers", Kind: "r"})
			require.NoError(t, err)
			checkExport(t, exportCase{
				a: c.a, token: c.token, dir: t.TempDir(), format: "csv", count: 12_000,
				query:  "SELECT n FROM numbers WHERE p = 1;",
				line:   "%d",
				write:  "INSERT INTO items (id) VALUES (1) IF NOT EXISTS",
				intact: "SELECT id FROM items",
				after:  "INSERT INTO items (id) VALUES (2)",
			})
		})
	}
}

func Test_Vertica_ExportAll(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	c := exportCase{
		a: v.a, token: v.token, dir: t.TempDir(), format: "csv", count: 25_000,
		setup: []string{
			"CREATE TABLE items (id INT)",
			"CREATE LOCAL TEMP TABLE mine ON COMMIT PRESERVE ROWS AS SELECT ROW_NUMBER() OVER () AS i FROM v_catalog.system_columns a CROSS JOIN v_catalog.system_columns b LIMIT 25000",
		},
		query:  "SELECT i, REPEAT('x', 1000) AS filler FROM mine ORDER BY i",
		line:   "%d," + strings.Repeat("x", 1000),
		write:  "SELECT 1 AS n INTO TABLE made",
		intact: "SELECT table_name FROM v_catalog.tables WHERE table_schema = '" + v.schema + "' AND table_name = 'made'",
		after:  "INSERT INTO items VALUES (2)",
		slow:   "SELECT a.column_name FROM v_catalog.system_columns a CROSS JOIN v_catalog.system_columns b CROSS JOIN v_catalog.system_columns c",
	}
	checkExport(t, c)
	require.Equal(t, "I", v.run(t, 1, "SELECT 1").Tx)

	// The tab keeps its own settings. Without autocommit, an export must not leave a transaction open.
	require.Empty(t, v.run(t, 1, "SET SESSION AUTOCOMMIT TO OFF", "COMMIT").Error)
	for _, mode := range []string{"true", "false"} {
		access := map[string]string{"true": "READ ONLY", "false": "READ WRITE"}[mode]
		require.Empty(t, v.run(t, 1, "SET SESSION CHARACTERISTICS AS TRANSACTION "+access, "COMMIT").Error)
		_, err := v.a.ExportAll(v.token, "a", "export", c.query, "csv")
		require.NoError(t, err)
		_, err = v.a.ExportAll(v.token, "a", "export", c.write, "csv")
		require.ErrorContains(t, err, "read-only transaction")
		out := v.run(t, 1, "SHOW TRANSACTION_READ_ONLY", "COMMIT")
		require.Equal(t, mode, *out.Results[0].Rows[0][1])
	}
}
