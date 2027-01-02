package app_test

import (
	"crypto/x509"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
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

// vertica is a connection whose tab "a" uses a new schema of a disposable server.
type vertica struct {
	a        *app.App
	p        profiles.Profile
	password string
	dir      string
	token    string
	schema   string
}

func newVertica(t *testing.T) vertica {
	t.Helper()
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_VERTICA_PORT"), 10, 16)
	if err != nil {
		t.Skip("set RILO_TEST_VERTICA_PORT to the port of a disposable Vertica server")
	}
	dir := t.TempDir()
	v := vertica{a: app.New(profiles.Store{Dir: dir}), password: os.Getenv("RILO_TEST_VERTICA_PASSWORD"), dir: dir}
	t.Cleanup(func() { _ = v.a.ServiceShutdown() })
	v.p = profiles.Profile{ID: v.a.NewProfile().ID, Engine: profiles.Vertica, Host: "127.0.0.1", Port: uint16(port), Database: "rilo", Username: "dbadmin"}
	w, err := v.a.Connect(v.p, v.password, "")
	require.NoError(t, err)
	v.token, v.schema = w.Token, "rilo_"+strings.ToLower(v.p.ID)
	commands(t, v.a, v.token, "CREATE SCHEMA "+v.schema)
	t.Cleanup(func() { commands(t, v.a, v.token, "DROP SCHEMA "+v.schema+" CASCADE") })
	require.Empty(t, v.run(t, 1, "SET SEARCH_PATH TO "+v.schema).Error)
	return v
}

func (v vertica) run(t *testing.T, limit int, statements ...string) engine.Outcome {
	t.Helper()
	out, err := v.a.Run(v.token, "a", "test", statements, limit)
	require.NoError(t, err)
	return out
}

func (v vertica) read(t *testing.T, sql string) []string {
	t.Helper()
	out := v.run(t, 100, sql)
	require.Empty(t, out.Error)
	return texts(out.Results[0])
}

func Test_Vertica_Connect(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	for _, tc := range []struct {
		change func(*profiles.Profile)
		pass   string
		want   string
	}{
		{func(*profiles.Profile) {}, "incorrect", "authentication failed (28"},
		{func(p *profiles.Profile) { p.Database = "missing" }, v.password, "database does not exist"},
		{func(p *profiles.Profile) { p.Port = 1 }, v.password, "connection failed. Check host, port and Use TLS"},
		{func(p *profiles.Profile) { p.Host = "missing.invalid" }, v.password, "host lookup failed"},
	} {
		bad := v.p
		tc.change(&bad)
		_, err := v.a.Test(bad, tc.pass)
		require.ErrorContains(t, err, tc.want)
		require.NotContains(t, err.Error(), "incorrect")
	}
	other := v.p
	other.ID = v.a.NewProfile().ID
	w, err := v.a.Connect(other, v.password, "")
	require.NoError(t, err)
	require.Regexp(t, `^\d+\.\d+`, w.Info.Version)
	require.NotZero(t, w.Info.PID)
	require.Equal(t, engine.Info{Version: w.Info.Version, User: "dbadmin", Database: "rilo", Schema: "public", PID: w.Info.PID, Latency: w.Info.Latency}, w.Info)
}

func Test_Vertica_Password(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	for _, method := range []string{"MD5", "SHA512"} {
		user := v.schema + strings.ToLower(method)
		commands(t, v.a, v.token, "CREATE USER "+user, "ALTER USER "+user+" SECURITY_ALGORITHM '"+method+"' IDENTIFIED BY 'pass word'")
		t.Cleanup(func() { commands(t, v.a, v.token, "DROP USER "+user) })
		p := v.p
		p.ID, p.Username = v.a.NewProfile().ID, user
		_, err := v.a.Test(p, "pass word")
		require.NoError(t, err, method)
		_, err = v.a.Test(p, "password")
		require.ErrorContains(t, err, "authentication failed", method)
	}
}

func Test_Vertica_Values(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	out := v.run(t, 5, `SELECT 12345678901234567890123.4567890123::NUMERIC(40,10) AS n, 9223372036854775807 AS i, 0.1::FLOAT AS f, 'NaN'::FLOAT, true AS b,
 NULL AS x, '' AS e, 'a\nb' AS s, X'00ff5c41' AS v, '2024-01-02'::DATE, INTERVAL '1 day 2 hours', ARRAY[1,NULL], ROW('a',1)`)
	require.Empty(t, out.Error)
	require.Equal(t, []string{`12345678901234567890123.4567890123|9223372036854775807|0.1|NaN|t|<nil>||a\nb|\000\377\\A|2024-01-02|1 02:00|[1,null]|{"f0":"a","f1":1}`}, texts(out.Results[0]))
	require.Equal(t, engine.Column{Name: "n", Type: "numeric"}, out.Results[0].Columns[0])
	require.Equal(t, engine.Column{Name: "v", Type: "varbinary"}, out.Results[0].Columns[8])
	require.Equal(t, "SELECT", out.Results[0].Tag)

	// The text of each value also works as a literal.
	require.Empty(t, v.run(t, 5, "CREATE TABLE c (v VARBINARY(9), b BOOLEAN, f FLOAT, i INTERVAL, a ARRAY[INT])",
		`INSERT INTO c VALUES ('\000\377\\A', 't', 'NaN', '1 02:00', '[1,null]')`).Error)
	require.Equal(t, []string{`\000\377\\A|t|NaN|1 02:00|[1,null]`}, v.read(t, "SELECT v, b, f, i, a FROM c"))

	big := v.run(t, 5, "SELECT column_name FROM v_catalog.system_columns")
	require.Len(t, big.Results[0].Rows, 5)
	require.True(t, big.Results[0].Truncated)
	require.False(t, v.run(t, 1, "SELECT 1").Results[0].Truncated)
	wide := v.run(t, 500, "SELECT REPEAT('x', 65000) FROM v_catalog.system_columns")
	require.Empty(t, wide.Error)
	require.True(t, wide.Results[0].Truncated)
	require.Less(t, len(wide.Results[0].Rows), 330)
}

func Test_Vertica_Statements(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	out := v.run(t, 5, "CREATE TABLE items (id INT, name VARCHAR(5))", "INSERT INTO items SELECT 1, 'a' UNION ALL SELECT 2, 'b'",
		"UPDATE items SET name = 'c'", "MERGE INTO items i USING (SELECT 1 AS id) s ON i.id = s.id WHEN MATCHED THEN UPDATE SET name = 'd'",
		"DELETE FROM items WHERE id = 2", "SELECT id, name FROM items", "SELECT 1 AS \"OUTPUT\"")
	require.Empty(t, out.Error)
	tags := make([]string, len(out.Results))
	for i, r := range out.Results {
		tags[i] = r.Tag
	}
	require.Equal(t, []string{"CREATE TABLE", "INSERT 2", "UPDATE 2", "MERGE 1", "DELETE 1", "SELECT", "SELECT"}, tags)
	require.Empty(t, out.Results[1].Columns)
	require.Equal(t, []string{"1|d"}, texts(out.Results[5]))
	require.Equal(t, []string{"1"}, texts(out.Results[6]))

	// This function refuses a LIMIT.
	require.Empty(t, v.run(t, 5, "SELECT 1", "SELECT DISPLAY_LICENSE() /* from */").Error)

	const local = "Files of this computer are not sent to the server. Import a CSV file into a table, or use a file on the server."
	for sql, want := range map[string]string{
		"SELECT nope":                       `42703 · Column "nope" does not exist`,
		"SELECT * FROM items WHERE id = ?":  "Replace every ? with a value.",
		"SELECT 1; SELECT 2":                "Could not separate the statements. Select and run them one at a time.",
		"COPY items FROM STDIN":             local,
		"COPY items FROM LOCAL STDIN":       local,
		`COPY items FROM LOCAL 'C:/no.csv'`: local,
		" ":                                 "Select non-empty SQL without NUL characters.",
	} {
		out = v.run(t, 5, sql)
		require.Equal(t, want, out.Error, sql)
		require.Equal(t, "I", out.Tx, sql)
		require.Equal(t, []string{"1|d"}, v.read(t, "SELECT id, name FROM items"), sql)
	}
	out = v.run(t, 5, "SELECT 1", "SELEC 2", "DROP TABLE items")
	require.Regexp(t, `^Statement 2: 42601 · Syntax error .+ \(position 1\)\. Earlier statements ran\.$`, out.Error)
	require.Len(t, out.Results, 1)

	// A failed statement keeps its locks until its transaction ends.
	require.Contains(t, v.run(t, 5, "INSERT INTO items VALUES (3, 'too long')").Error, "too long for type")
	commands(t, v.a, v.token, "TRUNCATE TABLE "+v.schema+".items")

	require.Empty(t, v.run(t, 5, "CREATE FUNCTION plus(x INT) RETURN INT AS BEGIN RETURN x + 1; END",
		"CREATE PROCEDURE fill(n INT) LANGUAGE PLvSQL AS $$ BEGIN PERFORM INSERT INTO items VALUES (n, 'p'); PERFORM COMMIT; END; $$", "CALL fill(7)").Error)
	require.Equal(t, []string{"8|p"}, v.read(t, "SELECT plus(id), name FROM items"))
}

func Test_Vertica_Transactions(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	require.Empty(t, v.run(t, 5, "CREATE TABLE items (id INT)").Error)
	count := func() string {
		out, err := v.a.Run(v.token, "b", "test", []string{"SELECT COUNT(*) FROM " + v.schema + ".items"}, 1)
		require.NoError(t, err)
		require.Empty(t, out.Error)
		return texts(out.Results[0])[0]
	}
	out := v.run(t, 5, "begin work", "INSERT INTO items VALUES (1)")
	require.Empty(t, out.Error)
	require.Equal(t, "T", out.Tx)
	require.Equal(t, "0", count())
	out = v.run(t, 5, "SELECT nope")
	require.Equal(t, "T", out.Tx, "an error keeps the transaction")
	require.Equal(t, "I", v.run(t, 5, "ROLLBACK").Tx)
	require.Equal(t, "0", count())
	out = v.run(t, 5, "START /* a */ TRANSACTION", "INSERT INTO items VALUES (1)", "ROLLBACK")
	require.Empty(t, out.Error)
	require.Equal(t, "I", out.Tx)
	require.Equal(t, "0", count())
	out = v.run(t, 5, "BEGIN", "INSERT INTO items VALUES (1)", "CREATE TABLE items (id INT)")
	require.Equal(t, "I", out.Tx)
	require.Regexp(t, `already exists\. Earlier statements ran\. The transaction ended\. Check what it saved\.$`, out.Error)
	require.Equal(t, "1", count(), "even DDL that fails commits")
	require.Empty(t, v.run(t, 5, "TRUNCATE TABLE items").Error)
	require.Equal(t, "I", v.run(t, 5, "INSERT INTO items VALUES (1)").Tx, "autocommit is on again")
	require.Equal(t, "1", count())
	out = v.run(t, 5, "START TRANSACTION", "INSERT INTO items VALUES (2)", "COMMIT")
	require.Empty(t, out.Error)
	require.Equal(t, "I", out.Tx)
	require.Equal(t, "2", count())
	require.Equal(t, "I", v.run(t, 5, "BEGIN", "CREATE TABLE other (id INT)").Tx, "DDL commits")

	// Without autocommit, a statement starts a transaction by itself.
	require.Equal(t, "T", v.run(t, 5, "SET SESSION AUTOCOMMIT TO OFF", "INSERT INTO items VALUES (3)").Tx)
	require.Equal(t, "2", count())
	require.Equal(t, "T", v.run(t, 5, "COMMIT", "BEGIN", "COMMIT", "INSERT INTO items VALUES (4)").Tx)
	require.Equal(t, "3", count())
	require.Equal(t, "I", v.run(t, 5, "ROLLBACK").Tx)
	out = v.run(t, 5, "INSERT INTO items VALUES (5)", "TRUNCATE TABLE other", "ROLLBACK")
	require.Empty(t, out.Error)
	require.Equal(t, "I", out.Tx)
	require.Equal(t, "4", count(), "TRUNCATE commits")
}

func Test_Vertica_ReadOnly(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	require.Empty(t, v.run(t, 5, "CREATE TABLE items (id INT)", "INSERT INTO items VALUES (1)", "CREATE SEQUENCE numbers",
		"CREATE PROCEDURE fill() LANGUAGE PLvSQL AS $$ BEGIN PERFORM INSERT INTO items VALUES (2); PERFORM COMMIT; END; $$").Error)
	p := v.p
	p.ID, p.Guard = v.a.NewProfile().ID, true
	w, err := v.a.Connect(p, v.password, "")
	require.NoError(t, err)
	table := v.schema + ".items"
	run := func(sql string) engine.Outcome {
		out, e := v.a.Run(w.Token, "a", "test", []string{sql}, 5)
		require.NoError(t, e)
		require.Equal(t, "I", out.Tx, sql)
		return out
	}
	for _, sql := range []string{"SELECT id FROM " + table, "WITH x AS (SELECT 1) SELECT * FROM x", "SHOW search_path", "EXPLAIN SELECT id FROM " + table,
		"PROFILE SELECT id FROM " + table, "AT EPOCH LATEST SELECT id FROM " + table} {
		require.Empty(t, run(sql).Error, sql)
	}
	const blocked = "Read-only mode blocks writes. Only queries such as SELECT can run."
	for _, sql := range []string{"INSERT INTO " + table + " VALUES (2)", "BEGIN READ WRITE", "SET SESSION CHARACTERISTICS AS TRANSACTION READ WRITE",
		"CALL " + v.schema + ".fill()", "DROP TABLE " + table, "COMMIT"} {
		require.Equal(t, blocked, run(sql).Error, sql)
	}
	out, err := v.a.Run(w.Token, "a", "test", []string{"SELECT 1", "COMMIT"}, 5)
	require.NoError(t, err)
	require.Equal(t, "Statement 2: "+blocked+" Earlier statements ran.", out.Error)
	for _, sql := range []string{"SELECT id INTO TABLE " + v.schema + ".copy FROM " + table, "PROFILE INSERT INTO " + table + " VALUES (2)",
		"SELECT id INTO LOCAL TEMP TABLE copy FROM " + table, "PROFILE DELETE FROM " + table} {
		require.Contains(t, run(sql).Error, "read-only transaction", sql)
	}
	require.Equal(t, []string{"1"}, v.read(t, "SELECT id FROM items"))
	_, err = app.ImportCSVForTest(v.a, w.Token, strings.NewReader("id\n1\n"), engine.Relation{Schema: v.schema, Name: "items", Kind: "r"})
	require.ErrorContains(t, err, "read-only mode blocks imports")
}

func Test_Vertica_CatalogAndDetails(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	require.Empty(t, v.run(t, 5,
		`CREATE TABLE "Order.s" (id IDENTITY PRIMARY KEY ENABLED, "Day" DATE NOT NULL DEFAULT CURRENT_DATE, total NUMERIC(10,2) CONSTRAINT pos CHECK (total > 0), up INT SET USING 1) PARTITION BY "Day"`,
		`CREATE TABLE lines (b INT REFERENCES "Order.s"(id), a INT, "select" INT, PRIMARY KEY (b, a))`,
		"INSERT INTO lines (a, b) VALUES (1, 1)",
		`CREATE VIEW "V" AS SELECT id, "Day" FROM "Order.s"`,
		"CREATE EXTERNAL TABLE ext (a INT) AS COPY FROM '/tmp/none.csv'",
		"CREATE SEQUENCE numbers",
		"CREATE FUNCTION plus(x INT, y VARCHAR) RETURN INT AS BEGIN RETURN x + 1; END",
		`CREATE FUNCTION plus("X y" NUMERIC(9,2)) RETURN INT AS BEGIN RETURN 2; END`,
		`CREATE PROCEDURE "do it"(x INT, y VARCHAR(10)) LANGUAGE PLvSQL AS $$ BEGIN RAISE NOTICE 'a'; END; $$`).Error)
	list, err := v.a.Catalog(v.token)
	require.NoError(t, err)
	var own []engine.Relation
	for _, o := range list {
		require.NotContains(t, []string{"v_catalog", "v_monitor"}, o.Schema)
		if o.Schema == v.schema {
			own = append(own, engine.Relation{Name: o.Name, Kind: o.Kind, Columns: o.Columns})
		}
	}
	require.ElementsMatch(t, []engine.Relation{
		{},
		{Name: "Order.s", Kind: "p", Columns: []string{"id", "Day", "total", "up"}},
		{Name: "V", Kind: "v", Columns: []string{"id", "Day"}},
		{Name: "do it(x int, y varchar(10))", Kind: "function"},
		{Name: "ext", Kind: "f", Columns: []string{"a"}},
		{Name: "lines", Kind: "r", Columns: []string{"b", "a", "select"}},
		{Name: "numbers", Kind: "sequence"},
		{Name: `plus("X y" Numeric)`, Kind: "function"},
		{Name: "plus(x Integer, y Varchar)", Kind: "function"},
	}, own)

	details := func(name, kind string) engine.Details {
		t.Helper()
		d, e := v.a.Details(v.token, engine.Relation{Schema: v.schema, Name: name, Kind: kind})
		require.NoError(t, e)
		return d
	}
	d := details("Order.s", "p")
	require.Equal(t, []string{"id int", `Day date`, "total numeric(10,2)", "up int"}, d.Fields)
	require.Equal(t, []string{"Day", "total", "up"}, d.Names)
	require.Equal(t, []string{"id int IDENTITY NOT NULL", "Day date DEFAULT (now())::date NOT NULL", "total numeric(10,2)", "up int SET USING 1"}, d.Columns)
	require.Equal(t, []string{"CONSTRAINT C_PRIMARY PRIMARY KEY (id) ENABLED", `CONSTRAINT pos CHECK (("Order.s".total > 0)) ENABLED`}, d.Constraints)
	require.Contains(t, d.DDL, `CREATE TABLE `+v.schema+`."Order.s"`)
	require.Nil(t, d.Triggers)
	d = details("lines", "r")
	require.Equal(t, []string{"b", "a", `"select"`}, d.Names)
	require.Equal(t, []string{"CONSTRAINT C_PRIMARY PRIMARY KEY (b, a) DISABLED", "CONSTRAINT C_FOREIGN FOREIGN KEY (b) references " + v.schema + `."Order.s" (id)`}, d.Constraints)
	require.Len(t, d.Indexes, 1)
	require.Regexp(t, `^`+v.schema+`\.lines_super superprojection SEGMENTED BY hash\(.+\) -- no statistics$`, d.Indexes[0])
	require.Contains(t, details("V", "v").DDL, "VIEW "+v.schema+".V AS")
	require.Equal(t, []string{"id int", "Day date"}, details("V", "v").Columns)
	require.Contains(t, details("ext", "f").DDL, "COPY FROM '/tmp/none.csv'")
	require.Contains(t, details("numbers", "sequence").DDL, "CREATE SEQUENCE "+v.schema+".numbers")
	require.Contains(t, details(`plus("X y" Numeric)`, "function").DDL, "RETURN 2")
	require.Contains(t, details("plus(x Integer, y Varchar)", "function").DDL, "RETURN (x + 1)")
	require.Contains(t, details("do it(x int, y varchar(10))", "function").DDL, "RAISE NOTICE ''a''")

	activity, err := v.a.Activity(v.token)
	require.NoError(t, err)
	require.Empty(t, activity.Error)
	require.Contains(t, strings.Join(texts(activity.Results[0]), "\n"), "|dbadmin|Rilo|")
	info := databaseInfo(t, v.a, v.token)
	require.Equal(t, []string{"Database", "Nodes", "Users", "Roles", "Grants", "Resource pools"}, info.names)
	require.Equal(t, map[string]string{"Database": "", "Nodes": "", "Users": "", "Roles": "", "Grants": "", "Resource pools": ""}, info.errors)
	require.Contains(t, info.rows["Users"], "dbadmin|yes|no|")
	require.Contains(t, info.rows["Nodes"], "|UP|")
}

func Test_Vertica_LimitedUser(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	user := v.schema + "u"
	commands(t, v.a, v.token, "CREATE TABLE "+v.schema+".items (id INT)", "CREATE TABLE "+v.schema+".secret (id INT)", "CREATE USER "+user+" IDENTIFIED BY 'limited'",
		"GRANT USAGE ON SCHEMA "+v.schema+" TO "+user, "GRANT SELECT ON "+v.schema+".items TO "+user)
	t.Cleanup(func() { commands(t, v.a, v.token, "DROP USER "+user) })
	p := v.p
	p.ID, p.Username, p.Guard = v.a.NewProfile().ID, user, true
	w, err := v.a.Connect(p, "limited", "")
	require.NoError(t, err)
	list, err := v.a.Catalog(w.Token)
	require.NoError(t, err)
	require.Contains(t, list, engine.Relation{Schema: v.schema, Name: "items", Kind: "r", Columns: []string{"id"}})
	d, err := v.a.Details(w.Token, engine.Relation{Schema: v.schema, Name: "items", Kind: "r"})
	require.NoError(t, err)
	require.Equal(t, []string{"id int"}, d.Columns)
	out, err := v.a.Run(w.Token, "a", "test", []string{"SELECT id FROM " + v.schema + ".secret"}, 5)
	require.NoError(t, err)
	require.Contains(t, out.Error, "ermission denied")
}

func Test_Vertica_Import(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	require.Empty(t, v.run(t, 5, `CREATE TABLE "My items" (id INT, "a ""b""" VARCHAR(12), n NUMERIC(30,3), b BOOLEAN, v VARBINARY(9), at TIMESTAMP)`).Error)
	load := func(file io.Reader) (string, error) {
		return app.ImportCSVForTest(v.a, v.token, file, engine.Relation{Schema: v.schema, Name: "My items", Kind: "r"})
	}
	message, err := load(strings.NewReader("id,\"a \"\"b\"\"\",n,b,v,at\n" +
		"1,\" x \",123456789012345678901234567.125,true,\\000\\377,2024-01-02 03:04:05\n" +
		"2,\"a\n\\\"\"'\t\",1,0,,2024-01-02\n3,\"\x01\x02\x03\x04\",1,f,x,2024-01-02\n4,\\N,1,f,x,2024-01-02\n5,NULL,1,f,x,2024-01-02\n6,éя,1,f,x,2024-01-02\n"))
	require.NoError(t, err)
	require.Equal(t, `6 rows appended to "`+v.schema+`"."My items"`, message)
	require.Equal(t, []string{
		"1| x |123456789012345678901234567.125|t|\\000\\377|2024-01-02 03:04:05",
		"2|a\n\\\"'\t|1.000|f||2024-01-02 00:00:00", "3|\x01\x02\x03\x04|1.000|f|x|2024-01-02 00:00:00",
		`4|\N|1.000|f|x|2024-01-02 00:00:00`, "5|NULL|1.000|f|x|2024-01-02 00:00:00", "6|éя|1.000|f|x|2024-01-02 00:00:00",
	}, v.read(t, `SELECT id, "a ""b""", n, b, v, at FROM "My items" ORDER BY id`))

	require.Empty(t, v.run(t, 5, `TRUNCATE TABLE "My items"`).Error)
	message, err = load(strings.NewReader("\"a \"\"b\"\"\"\n\"\"\nx\n\"\"\n"))
	require.NoError(t, err)
	require.Contains(t, message, "3 rows appended")
	require.Equal(t, []string{"0", "0", "1"}, v.read(t, `SELECT LENGTH("a ""b""") FROM "My items" ORDER BY 1`), "empty fields are empty strings")

	for file, want := range map[string]string{
		"id\n1\n2\nx\n":                       "data row 3: Invalid integer format 'x' for column 1 (id)",
		"id\n1\n\"\"\n":                       "data row 2: Invalid integer format '' for column 1 (id)",
		"\"a \"\"b\"\"\"\n0123456789abcdef\n": "data row 1: The 16-byte value is too long for type Varchar(12), column 1 (a \"b\")",
		"nope\n1\n":                           `42703 · Column "nope" does not exist`,
		"id\n1\n2,3\n":                        "record on line 3: wrong number of fields",
		"id\nx\n2,3\n":                        "data row 1: Invalid integer format 'x' for column 1 (id)",
		"id\n" + strings.Repeat("1\n", 9) + "1.5\n": "data row 10: Invalid integer format '1.5' for column 1 (id)",
	} {
		_, err = load(strings.NewReader(file))
		require.EqualError(t, err, want)
		require.Equal(t, []string{"3"}, v.read(t, `SELECT COUNT(*) FROM "My items"`), "a failed import adds nothing")
	}

	// The error is in the second batch.
	line := strings.Repeat("0123456789,1\n", 100_000)
	rows := make([]io.Reader, 0, 32)
	rows = append(rows, strings.NewReader("\"a \"\"b\"\"\",id\n"))
	for range 30 {
		rows = append(rows, strings.NewReader(line))
	}
	_, err = load(io.MultiReader(append(rows, strings.NewReader("x,y\n"))...))
	require.Regexp(t, `^data rows? (\d+ to )?3000001: Invalid integer format 'y' for column 2 \(id\)$`, err.Error())
	require.Equal(t, []string{"3"}, v.read(t, `SELECT COUNT(*) FROM "My items"`))
	commands(t, v.a, v.token, "INSERT INTO "+v.schema+`."My items" (id) VALUES (1)`)
	require.Equal(t, []string{"4"}, v.read(t, `SELECT COUNT(*) FROM "My items"`), "an import turns autocommit on again")
}

func Test_Vertica_CancelAndDisconnect(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	server := newProxy(t, net.JoinHostPort(v.p.Host, strconv.Itoa(int(v.p.Port))), nil)
	p := v.p
	p.ID = v.a.NewProfile().ID
	p.Port = netip.MustParseAddrPort(server.listener.Addr().String()).Port()
	require.NoError(t, os.WriteFile(filepath.Join(v.dir, p.ID+".toml"), []byte("query_timeout_seconds = 3\n"), 0600))
	w, err := v.a.Connect(p, v.password, "")
	require.NoError(t, err)
	run := func(statements ...string) engine.Outcome {
		out, e := v.a.Run(w.Token, "a", "test", statements, 5)
		require.NoError(t, e)
		return out
	}
	commands(t, v.a, v.token, "CREATE TABLE "+v.schema+".big AS SELECT ROW_NUMBER() OVER () AS n FROM v_catalog.system_columns")
	slow := strings.ReplaceAll("SELECT COUNT(*) FROM s.big a, s.big b, s.big c WHERE MOD(a.n * b.n + c.n, 7) = 3", "s.big", v.schema+".big")
	running := func() string {
		return texts(commands(t, v.a, v.token, "SELECT COUNT(*) FROM v_monitor.sessions WHERE current_statement LIKE 'SELECT COUNT(*) FROM "+v.schema+"%'").Results[0])[0]
	}
	require.Equal(t, "Statement cancelled after timeout.", run(slow).Error)
	require.Equal(t, "0", running())
	start := time.Now()
	time.AfterFunc(500*time.Millisecond, func() { v.a.Cancel(w.Token, "a", "test") })
	out := run(slow)
	require.Equal(t, "Statement cancelled.", out.Error)
	require.Equal(t, "I", out.Tx)
	require.Less(t, time.Since(start), 2500*time.Millisecond)
	require.Empty(t, run("SELECT 1").Error, "the session stays usable")
	require.Equal(t, "T", run("BEGIN", "INSERT INTO "+v.schema+".big VALUES (0)").Tx)
	time.AfterFunc(500*time.Millisecond, func() { v.a.Cancel(w.Token, "a", "test") })
	out = run(slow)
	require.Equal(t, "Statement cancelled.", out.Error)
	require.Equal(t, "T", out.Tx, "a cancelled statement keeps the transaction")
	require.Empty(t, run("ROLLBACK").Error)

	server.slow.Store(true) // The answer to the cancel request does not arrive either.
	start = time.Now()
	out = run(slow)
	require.True(t, out.Closed)
	require.Equal(t, "Session lost. Outcome unknown. Check the server before retrying.", out.Error)
	require.Less(t, time.Since(start), 15*time.Second)
	server.slow.Store(false)
	require.Eventually(t, func() bool { return running() == "0" }, 10*time.Second, 200*time.Millisecond)
}

func Test_Vertica_TLS(t *testing.T) {
	t.Parallel()
	v := newVertica(t)
	reset := func() {
		commands(t, v.a, v.token, "ALTER TLS CONFIGURATION server CERTIFICATE NULL TLSMODE 'DISABLE'", "DROP CERTIFICATE IF EXISTS rilo_cert", "DROP KEY IF EXISTS rilo_key")
	}
	reset() // An interrupted run leaves TLS on.
	p := v.p
	p.ID, p.TLS = v.a.NewProfile().ID, true
	_, err := v.a.Test(p, v.password)
	require.EqualError(t, err, "the server does not offer TLS")
	ca := filepath.Join(v.dir, "ca.crt")
	settings := []byte("ca_file = '" + ca + "'\nquery_timeout_seconds = 1\n")
	require.NoError(t, os.WriteFile(ca, nil, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(v.dir, p.ID+".toml"), settings, 0600))
	_, err = v.a.Test(p, v.password)
	require.ErrorContains(t, err, "ca_file contains no valid PEM certificates")
	require.NoError(t, os.Remove(filepath.Join(v.dir, p.ID+".toml")))

	web := httptest.NewTLSServer(nil) // It has a certificate for 127.0.0.1.
	t.Cleanup(web.Close)
	key, err := x509.MarshalPKCS8PrivateKey(web.TLS.Certificates[0].PrivateKey)
	require.NoError(t, err)
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw})
	commands(t, v.a, v.token, "CREATE KEY rilo_key TYPE 'RSA' AS '"+string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}))+"'",
		"CREATE CERTIFICATE rilo_cert AS '"+string(cert)+"' KEY rilo_key", "ALTER TLS CONFIGURATION server CERTIFICATE rilo_cert TLSMODE 'ENABLE'")
	t.Cleanup(reset)
	_, err = v.a.Test(p, v.password)
	require.ErrorContains(t, err, "TLS certificate verification failed")
	require.NoError(t, os.WriteFile(ca, cert, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(v.dir, p.ID+".toml"), settings, 0600))
	w, err := v.a.Connect(p, v.password, "")
	require.NoError(t, err)
	out, err := v.a.Run(w.Token, "a", "test", []string{"SELECT ssl_state FROM v_monitor.sessions WHERE session_id = CURRENT_SESSION()", "SELECT SLEEP(9)", "SELECT 1"}, 5)
	require.NoError(t, err)
	require.NotContains(t, texts(out.Results[0])[0], "None")
	require.Contains(t, out.Error, "cancelled after timeout")
	require.False(t, out.Closed)
	p.ID, p.Host = v.a.NewProfile().ID, "localhost"
	require.NoError(t, os.WriteFile(filepath.Join(v.dir, p.ID+".toml"), settings, 0600))
	_, err = v.a.Test(p, v.password)
	require.ErrorContains(t, err, "TLS certificate verification failed", "the certificate is for another name")
}
