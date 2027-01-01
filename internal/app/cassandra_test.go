package app_test

import (
	"context"
	"crypto/tls"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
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

// cassandra is a new keyspace on a disposable server.
type cassandra struct {
	a        *app.App
	p        profiles.Profile
	password string
	dir      string
	token    string
	version  string
}

var cassandraKinds = []string{profiles.Cassandra, profiles.ScyllaDB}

func newCassandra(t *testing.T, kind string) cassandra {
	t.Helper()
	prefix := "RILO_TEST_" + strings.ToUpper(kind)
	port, err := strconv.ParseUint(os.Getenv(prefix+"_PORT"), 10, 16)
	if err != nil {
		t.Skip("set " + prefix + "_PORT to the port of a disposable server")
	}
	c := cassandra{password: os.Getenv(prefix + "_PASSWORD"), dir: t.TempDir()}
	c.a = app.New(profiles.Store{Dir: c.dir})
	t.Cleanup(func() { _ = c.a.ServiceShutdown() })
	c.p = profiles.Profile{ID: c.a.NewProfile().ID, Engine: kind, Host: "127.0.0.1", Port: uint16(port), Database: "system", Username: "cassandra"}
	admin, err := c.a.Connect(c.p, c.password, "")
	require.NoError(t, err)
	c.p.ID = c.a.NewProfile().ID
	c.p.Database = "rilo_" + strings.ToLower(c.p.ID)
	options := " WITH replication = {'class': 'NetworkTopologyStrategy', 'replication_factor': 1}"
	if kind == profiles.ScyllaDB {
		// Version 2025.1 has neither indexes nor IF NOT EXISTS with tablets.
		options += " AND tablets = {'enabled': false}"
	}
	commands(t, c.a, admin.Token, "CREATE KEYSPACE "+c.p.Database+options)
	t.Cleanup(func() { commands(t, c.a, admin.Token, "DROP KEYSPACE "+c.p.Database) })
	w, err := c.a.Connect(c.p, c.password, "")
	require.NoError(t, err)
	c.token, c.version = w.Token, w.Info.Version
	return c
}

func (c cassandra) run(t *testing.T, limit int, statements ...string) engine.Outcome {
	t.Helper()
	out, err := c.a.Run(c.token, "a", "test", statements, limit)
	require.NoError(t, err)
	return out
}

// texts returns the rows with NULL as <nil>.
func texts(r engine.Result) []string {
	list := make([]string, len(r.Rows))
	for i, row := range r.Rows {
		values := make([]string, len(row))
		for j, v := range row {
			values[j] = "<nil>"
			if v != nil {
				values[j] = *v
			}
		}
		list[i] = strings.Join(values, "|")
	}
	return list
}

func Test_Cassandra_Connect(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			for _, tc := range []struct {
				change func(*profiles.Profile)
				pass   string
				want   string
			}{
				{func(*profiles.Profile) {}, "incorrect", "authentication failed"},
				{func(p *profiles.Profile) { p.Username = "" }, "", "requires a username"},
				{func(p *profiles.Profile) { p.Database = "missing" }, c.password, "keyspace does not exist"},
				{func(p *profiles.Profile) { p.TLS = true }, c.password, "Use TLS"},
				{func(p *profiles.Profile) { p.Port = 1 }, c.password, "Check host, port and Use TLS"},
				{func(p *profiles.Profile) { p.Host = "missing.invalid" }, c.password, "host lookup failed"},
			} {
				bad := c.p
				tc.change(&bad)
				start := time.Now()
				_, err := c.a.Test(bad, tc.pass)
				require.ErrorContains(t, err, tc.want)
				require.NotContains(t, err.Error(), "incorrect")
				if bad.Host == c.p.Host { // How long a failed host lookup takes depends on the network.
					require.Less(t, time.Since(start), 5*time.Second, "a wrong setting must not wait for the timeout")
				}
			}
			info, err := c.a.Test(c.p, c.password)
			require.NoError(t, err)
			major, _, _ := strings.Cut(info.Version, ".")
			year, err := strconv.Atoi(major)
			require.NoError(t, err)
			require.Equal(t, c.p.Engine == profiles.ScyllaDB, year > 2000, info.Version)
			require.Regexp(t, `^\d+\.\d+\.\d+$`, info.Version)
			require.Equal(t, engine.Info{Version: info.Version, User: "cassandra", Database: c.p.Database, Schema: c.p.Database, Latency: info.Latency}, info)

			c.p.ID = c.a.NewProfile().ID
			file := filepath.Join(c.dir, c.p.ID+".toml")
			require.NoError(t, os.WriteFile(file, []byte("[cassandra]\nconsistency = \"MOST\"\n"), 0600))
			_, err = c.a.Test(c.p, c.password)
			require.ErrorContains(t, err, "unknown consistency")
			require.NoError(t, os.WriteFile(file, []byte("[cassandra]\nconsistency = \"THREE\"\n"), 0600))
			w, err := c.a.Connect(c.p, c.password, "")
			require.NoError(t, err)
			commands(t, c.a, c.token, "CREATE TABLE t (id int PRIMARY KEY, note text)")
			for _, statement := range []string{"SELECT * FROM t WHERE id = 1", "INSERT INTO t (id, note) VALUES (1, 'copy from system.local')", "SELECT id /* from system.local */ FROM t"} {
				out, e := c.a.Run(w.Token, "a", "test", []string{statement}, 1)
				require.NoError(t, e)
				require.Regexp(t, "^1000 · .*THREE", out.Error)
			}
			// Each node has its own copy of these.
			commands(t, c.a, w.Token, "SELECT key FROM system.local", `SELECT key FROM "system"."local"`, "SELECT key /* it's local */ FROM system.local", "USE system", "SELECT key FROM local")
		})
	}
}

// The server does not tell which types are frozen.
var unfrozen = regexp.MustCompile(`frozen<(address|words|list<date>)>`)

func Test_Cassandra_Values(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			commands(t, c.a, c.token, `CREATE TYPE address (city text, "Zip" int, since date)`, `CREATE TYPE words ("select" int)`)
			insert := func(kind, value string) string {
				commands(t, c.a, c.token, "DROP TABLE IF EXISTS v", "CREATE TABLE v (id int PRIMARY KEY, v "+kind+")")
				commands(t, c.a, c.token, "INSERT INTO v (id, v) VALUES (1, "+value+")")
				out := commands(t, c.a, c.token, "SELECT v FROM v")
				require.Equal(t, unfrozen.ReplaceAllString(kind, "$1"), out.Results[0].Columns[0].Type)
				return texts(out.Results[0])[0]
			}
			for _, tc := range []struct{ kind, value, want string }{
				{"text", "'it''s'", "it's"},
				{"text", "''", ""},
				{"text", "null", "<nil>"},
				{"ascii", "'a'", "a"},
				{"bigint", "-9223372036854775808", "-9223372036854775808"},
				{"varint", "123456789012345678901234567890", "123456789012345678901234567890"},
				{"decimal", "-0.10", "-0.10"},
				{"tinyint", "-1", "-1"},
				{"smallint", "300", "300"},
				{"float", "1234567.5", "1234567.5"},
				{"double", "1e-7", "1e-07"},
				{"double", "-Infinity", "-Infinity"},
				{"double", "NaN", "NaN"},
				{"boolean", "true", "true"},
				{"blob", "0x00ff", "0x00ff"},
				{"uuid", "123e4567-e89b-12d3-a456-426614174000", "123e4567-e89b-12d3-a456-426614174000"},
				{"timeuuid", "123e4567-e89b-12d3-a456-426614174000", "123e4567-e89b-12d3-a456-426614174000"},
				{"inet", "'2001:db8::1'", "2001:db8::1"},
				{"date", "'1969-12-31'", "1969-12-31"},
				{"time", "'23:59:58.000000001'", "23:59:58.000000001"},
				{"timestamp", "'2024-01-02 03:04:05.678+0200'", "2024-01-02 01:04:05.678+0000"},
				{"duration", "-1mo2d3h4m5s6ms7us8ns", "-1mo2d3h4m5s6ms7us8ns"},
				{"duration", "90m", "1h30m"},
				{"list<int>", "[2, 1, 2]", "[2, 1, 2]"},
				{"set<text>", "{'b', 'it''s'}", "{'b', 'it''s'}"},
				{"map<int, text>", "{10: 'a', 9: 'b'}", "{9: 'b', 10: 'a'}"},
				{"map<text, frozen<list<date>>>", "{'x': ['2024-01-02']}", "{'x': ['2024-01-02']}"},
				{"tuple<int, text>", "(1, null)", "(1, null)"},
				{"tuple<int, text>", "null", "<nil>"},
				{"frozen<address>", `{city: 'Oslo', "Zip": 5}`, `{"city": 'Oslo', "Zip": 5, "since": null}`},
				{"frozen<words>", `{"select": 1}`, `{"select": 1}`},
				{"list<frozen<address>>", `[{city: 'Oslo'}]`, `[{"city": 'Oslo', "Zip": null, "since": null}]`},
				{"vector<float, 3>", "[1, 2.5, -3]", "[1, 2.5, -3]"},
				{"vector<text, 2>", "['a', '" + strings.Repeat("b", 200) + "']", "['a', '" + strings.Repeat("b", 200) + "']"},
			} {
				// Cassandra 5 and ScyllaDB 2025.4 added vectors.
				if strings.HasPrefix(tc.kind, "vector") && regexp.MustCompile(`^(4|2025\.[1-3])\.`).MatchString(c.version) {
					continue
				}
				t.Log(tc.kind, tc.value)
				require.Equal(t, tc.want, insert(tc.kind, tc.value))
				if strings.HasPrefix(tc.want, "{") {
					require.Equal(t, tc.want, insert(tc.kind, tc.want), "a copied value is valid CQL")
				}
			}
		})
	}
}

func Test_Cassandra_Queries(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			commands(t, c.a, c.token, "CREATE TABLE items (id int, n int, name text, PRIMARY KEY (id, n))")
			for i := range 25 {
				commands(t, c.a, c.token, "BEGIN BATCH INSERT INTO items (id, n) VALUES (1, "+strconv.Itoa(2*i)+"); INSERT INTO items (id, n) VALUES (1, "+strconv.Itoa(2*i+1)+"); APPLY BATCH;")
			}
			out := c.run(t, 50, "SELECT n FROM items")
			require.Len(t, out.Results[0].Rows, 50)
			require.False(t, out.Results[0].Truncated)
			out = c.run(t, 10, "-- a comment\nSELECT n FROM items;")
			require.Len(t, out.Results[0].Rows, 10)
			require.True(t, out.Results[0].Truncated)

			out = commands(t, c.a, c.token, "INSERT INTO items (id, n) VALUES (1, 1) IF NOT EXISTS")
			require.Equal(t, "[applied]", out.Results[0].Columns[0].Name)
			require.Equal(t, "false", *out.Results[0].Rows[0][0])
			require.Equal(t, []string{"50"}, texts(commands(t, c.a, c.token, "SELECT count(*) FROM items").Results[0]))
			out = commands(t, c.a, c.token, "SELECT id, n, name FROM items WHERE id = 9")
			require.Len(t, out.Results[0].Columns, 3)
			require.Empty(t, out.Results[0].Rows)

			for statement, want := range map[string]string{
				"SELEC 1":                              "^2000 · ",
				"SELECT * FROM missing":                "^2200 · ",
				"SELECT * FROM items WHERE id = ?":     `^Replace every \? and :name with a value\.$`,
				"SELECT 1 FROM items; SELECT 2":        "^2000 · ",
				"USE missing":                          `^Keyspace does not exist\.$`,
				"USE a b":                              "^Write USE with the name of one keyspace",
				"SELECT * FROM items WHERE name = 'a'": "^2200 · .*ALLOW FILTERING",
			} {
				require.Regexp(t, want, c.run(t, 5, statement).Error, statement)
			}
			out = c.run(t, 5, "DELETE FROM items WHERE id = 1 AND n = 0", "SELEC", "DELETE FROM items WHERE id = 1 AND n = 1")
			require.Regexp(t, `^Statement 2: 2000 · .*\. Earlier statements ran\.$`, out.Error)
			require.Equal(t, []string{"49"}, texts(commands(t, c.a, c.token, "SELECT count(*) FROM items").Results[0]))

			// USE lasts until the next one, and a failed one changes nothing.
			commands(t, c.a, c.token, "USE system")
			commands(t, c.a, c.token, "SELECT cluster_name FROM local")
			commands(t, c.a, c.token, `USE "`+c.p.Database+`";`, "SELECT n FROM items")

			// Another connection adds a column between two equal queries.
			const all = "SELECT * FROM items" //nolint:unqueryvet // Its columns change.
			c.p.ID = c.a.NewProfile().ID
			c.p.Guard = true
			other, err := c.a.Connect(c.p, c.password, "")
			require.NoError(t, err)
			commands(t, c.a, other.Token, all)
			commands(t, c.a, c.token, "ALTER TABLE items ADD added int", "INSERT INTO items (id, n, added) VALUES (1, 0, 7)")
			require.Equal(t, "1|0|7|<nil>", texts(commands(t, c.a, other.Token, all).Results[0])[0])

			for _, statement := range []string{
				"INSERT INTO items (id, n) VALUES (3, 3)", "/* SELECT */ DELETE FROM items WHERE id = 1", "TRUNCATE items",
				"BEGIN BATCH INSERT INTO items (id, n) VALUES (3, 3); APPLY BATCH", "DROP TABLE items", "GRANT SELECT ON items TO cassandra",
			} {
				out, err = c.a.Run(other.Token, "a", "test", []string{statement}, 5)
				require.NoError(t, err)
				require.Contains(t, out.Error, "Read-only mode blocks writes", statement)
			}
			commands(t, c.a, other.Token, "DESCRIBE TABLE items", "LIST ROLES")
		})
	}
}

func Test_Cassandra_CatalogAndDetails(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			ks := c.p.Database
			list, err := c.a.Catalog(c.token)
			require.NoError(t, err)
			require.Contains(t, list, engine.Relation{Schema: ks}, "an empty keyspace is listed")
			commands(t, c.a, c.token,
				`CREATE TYPE address (city text, "Zip" int)`,
				`CREATE TABLE "Orders" (region text, "Day" date, id int, total decimal, note text STATIC, home frozen<address>, PRIMARY KEY ((region, "Day"), id)) WITH CLUSTERING ORDER BY (id DESC)`,
				`CREATE INDEX by_total ON "Orders" (total)`,
				`CREATE MATERIALIZED VIEW by_id AS SELECT id, region, "Day" FROM "Orders" WHERE id IS NOT NULL AND region IS NOT NULL AND "Day" IS NOT NULL PRIMARY KEY (id, region, "Day")`)
			list, err = c.a.Catalog(c.token)
			require.NoError(t, err)
			var mine []engine.Relation
			for _, o := range list {
				require.NotEqual(t, "system", o.Schema)
				if o.Schema == ks {
					mine = append(mine, o)
				}
			}
			require.Equal(t, []engine.Relation{
				{Schema: ks, Name: "Orders", Kind: "r", Columns: []string{"region", "Day", "id", "note", "home", "total"}},
				{Schema: ks, Name: "address", Kind: engine.KindType},
				{Schema: ks, Name: "by_id", Kind: "m", Columns: []string{"id", "region", "Day"}},
			}, mine)

			d, err := c.a.Details(c.token, mine[0])
			require.NoError(t, err)
			require.Equal(t, []string{`"region"`, `"Day"`, `"id"`}, d.Keys)
			require.Equal(t, []string{`"region" text`, `"Day" date`, `"id" int`, `"note" text STATIC`, `"home" frozen<address>`, `"total" decimal`}, d.Columns)
			require.Equal(t, []string{`PRIMARY KEY (("region", "Day"), "id")`, `CLUSTERING ORDER BY ("id" DESC)`}, d.Constraints)
			require.Len(t, d.Indexes, 1)
			require.Contains(t, d.Indexes[0], "CREATE INDEX by_total")
			require.Contains(t, d.DDL, "CREATE TABLE")
			require.Contains(t, d.DDL, "CREATE INDEX by_total")
			d, err = c.a.Details(c.token, mine[1])
			require.NoError(t, err)
			require.Contains(t, d.DDL, "CREATE TYPE")
			d, err = c.a.Details(c.token, mine[2])
			require.NoError(t, err)
			require.Contains(t, d.DDL, "CREATE MATERIALIZED VIEW")
			_, err = c.a.Details(c.token, engine.Relation{Schema: ks, Name: "gone", Kind: "r"})
			require.ErrorContains(t, err, "no longer exists")
		})
	}
}

func Test_Cassandra_Import(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			commands(t, c.a, c.token, `CREATE TABLE "People" (id int PRIMARY KEY, "Name" text, born date, tags set<text>, ok boolean, price decimal, u uuid)`,
				`INSERT INTO "People" (id, ok) VALUES (1, true)`)
			table := engine.Relation{Schema: c.p.Database, Name: "People", Kind: "r"}
			load := func(csv string) (string, error) {
				return app.ImportCSVForTest(c.a, c.token, strings.NewReader(csv), table)
			}
			_, err := load("id,Name,born,price,u\n1,first,,1.5,\n2,,2024-01-02,,123e4567-e89b-12d3-a456-426614174000\n1,\"it's \"\"last\"\"\",,,\n")
			require.NoError(t, err)
			require.ElementsMatch(t, []string{
				`1|it's "last"|<nil>|true|1.5|<nil>`, `2||2024-01-02|<nil>|<nil>|123e4567-e89b-12d3-a456-426614174000`,
			}, texts(commands(t, c.a, c.token, `SELECT id, "Name", born, ok, price, u FROM "People"`).Results[0]))

			_, err = load("id,born\n3,2024-01-02\nx,2024-01-02\n")
			require.ErrorContains(t, err, "data row 2: ")
			require.ErrorContains(t, err, "The first 1 rows were added")
			_, err = load("id,missing\n3,4\n")
			require.ErrorContains(t, err, "missing")
			_, err = load("id,id\n3,4\n")
			require.ErrorContains(t, err, "named twice")
			_, err = load("Name\nnobody\n")
			require.Error(t, err)

			var many strings.Builder
			many.WriteString("id,Name\n")
			for i := range 1234 {
				many.WriteString(strconv.Itoa(100+i) + ",n\n")
			}
			_, err = load(many.String())
			require.NoError(t, err)
			require.Equal(t, []string{"1237"}, texts(commands(t, c.a, c.token, `SELECT count(*) FROM "People"`).Results[0]))
			_, err = load("id,tags\n9,\"[\"\"b\"\", \"\"a\"\"]\"\n")
			require.NoError(t, err)
			require.Equal(t, []string{"{'a', 'b'}"}, texts(commands(t, c.a, c.token, `SELECT tags FROM "People" WHERE id = 9`).Results[0]))
			_, err = load("id,tags\n9,\"{'a', 'b'}\"\n")
			require.ErrorContains(t, err, "data row 1: ")
			require.NotContains(t, err.Error(), "Source")
		})
	}
}

func Test_Cassandra_Overview(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			out, err := c.a.Activity(c.token)
			require.NoError(t, err)
			require.Empty(t, out.Error)
			require.Contains(t, "\n"+strings.Join(texts(out.Results[0]), "\n"), "\ncassandra|")
			info := databaseInfo(t, c.a, c.token)
			require.Equal(t, []string{"Keyspaces", "Connected node", "Other nodes", "Roles", "Permissions"}, info.names)
			for name, message := range info.errors {
				require.Empty(t, message, name)
			}
			require.Contains(t, info.rows["Keyspaces"], c.p.Database)
			require.Contains(t, info.rows["Roles"], "cassandra")

			// A user without rights still sees the rest.
			user := c.p.Database + "_user"
			commands(t, c.a, c.token, "CREATE ROLE "+user+" WITH PASSWORD = 'limited' AND LOGIN = true", "CREATE TABLE secret (id int PRIMARY KEY)")
			t.Cleanup(func() { commands(t, c.a, c.token, "DROP ROLE "+user) })
			p := c.p
			p.ID, p.Username = c.a.NewProfile().ID, user
			w, err := c.a.Connect(p, "limited", "")
			require.NoError(t, err)
			list, err := c.a.Catalog(w.Token)
			require.NoError(t, err)
			require.NotEmpty(t, list)
			out, err = c.a.Run(w.Token, "a", "test", []string{"SELECT * FROM secret"}, 5)
			require.NoError(t, err)
			require.Regexp(t, "^2100 · ", out.Error)
			limited := databaseInfo(t, c.a, w.Token)
			require.Contains(t, limited.errors["Permissions"], "2100 · ")
			require.Empty(t, limited.errors["Keyspaces"])
			require.NoError(t, c.a.Disconnect(w.Token))
		})
	}
}

// proxy can delay answers and drop connections without a change to the server.
type proxy struct {
	listener net.Listener
	slow     atomic.Bool
	mu       sync.Mutex
	open     []net.Conn
}

func newProxy(t *testing.T, server string, config *tls.Config) *proxy {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	if config != nil {
		listener = tls.NewListener(listener, config)
	}
	p := &proxy{listener: listener}
	t.Cleanup(p.drop)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			client, e := listener.Accept()
			if e != nil {
				return
			}
			remote, e := (&net.Dialer{}).DialContext(context.Background(), "tcp", server)
			if e != nil {
				_ = client.Close()
				continue
			}
			p.mu.Lock()
			p.open = append(p.open, client, remote)
			p.mu.Unlock()
			go func() { _, _ = io.Copy(remote, client) }()
			go func() {
				buffer := make([]byte, 64<<10)
				for {
					n, e := remote.Read(buffer)
					if e != nil {
						_ = client.Close()
						return
					}
					for p.slow.Load() {
						time.Sleep(20 * time.Millisecond)
					}
					_, _ = client.Write(buffer[:n])
				}
			}()
		}
	}()
	return p
}

func (p *proxy) drop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, conn := range p.open {
		_ = conn.Close()
	}
	p.open = nil
}

func Test_Cassandra_CancelAndReconnect(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			commands(t, c.a, c.token, "CREATE TABLE items (id int PRIMARY KEY, log list<int>)")
			server := newProxy(t, net.JoinHostPort(c.p.Host, strconv.Itoa(int(c.p.Port))), nil)
			c.p.ID = c.a.NewProfile().ID
			c.p.Port = netip.MustParseAddrPort(server.listener.Addr().String()).Port()
			require.NoError(t, os.WriteFile(filepath.Join(c.dir, c.p.ID+".toml"), []byte("query_timeout_seconds = 3\n"), 0600))
			w, err := c.a.Connect(c.p, c.password, "")
			require.NoError(t, err)
			run := func(statement string) string {
				out, e := c.a.Run(w.Token, "a", "test", []string{statement}, 5)
				require.NoError(t, e)
				return out.Error
			}
			// The driver sends a write at once only if it knows the statement.
			const add = "UPDATE items SET log = log + [1] WHERE id = 2"
			require.Empty(t, run(add))

			server.slow.Store(true)
			require.Equal(t, "Statement cancelled after timeout. The server may still apply it.", run(add))
			start := time.Now()
			time.AfterFunc(300*time.Millisecond, func() { c.a.Cancel(w.Token, "a", "test") })
			require.Equal(t, "Statement cancelled.", run("SELECT id FROM items"))
			require.Less(t, time.Since(start), 2*time.Second)
			server.slow.Store(false)
			require.Empty(t, run("SELECT id FROM items"), "the connection stays usable")
			require.Equal(t, []string{"[1, 1]"}, texts(commands(t, c.a, c.token, "SELECT log FROM items WHERE id = 2").Results[0]), "the write was not repeated")

			_, err = app.ImportCSVForTest(c.a, w.Token, io.MultiReader(strings.NewReader("id\n3\n"), onRead(func() { server.slow.Store(true) })),
				engine.Relation{Schema: c.p.Database, Name: "items", Kind: "r"})
			require.EqualError(t, err, "data row 1: Statement cancelled after timeout. Rows up to 1 may have been added. Importing again replaces them")
			server.slow.Store(false)

			server.drop()
			time.Sleep(500 * time.Millisecond) // The driver notices it by itself.
			require.Empty(t, run("SELECT id FROM items"), "it connects again to the same keyspace")
			require.NoError(t, server.listener.Close())
			server.drop()
			time.Sleep(500 * time.Millisecond)
			require.Contains(t, run("SELECT id FROM items"), "The connection was lost before the statement was sent")
		})
	}
}

// onRead runs at the end of a file.
type onRead func()

func (f onRead) Read([]byte) (int, error) {
	f()
	return 0, io.EOF
}

func Test_Cassandra_TLS(t *testing.T) {
	t.Parallel()
	for _, kind := range cassandraKinds {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c := newCassandra(t, kind)
			web := httptest.NewTLSServer(nil) // It has a certificate for 127.0.0.1.
			t.Cleanup(web.Close)
			server := newProxy(t, net.JoinHostPort(c.p.Host, strconv.Itoa(int(c.p.Port))), &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS12})
			c.p.ID = c.a.NewProfile().ID
			c.p.TLS = true
			c.p.Port = netip.MustParseAddrPort(server.listener.Addr().String()).Port()
			_, err := c.a.Test(c.p, c.password)
			require.ErrorContains(t, err, "TLS certificate verification failed")

			ca := filepath.Join(c.dir, "ca.crt")
			require.NoError(t, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw}), 0600))
			require.NoError(t, os.WriteFile(filepath.Join(c.dir, c.p.ID+".toml"), []byte("ca_file = '"+ca+"'\n"), 0600))
			_, err = c.a.Test(c.p, c.password)
			require.NoError(t, err)
			c.p.Host = "localhost"
			_, err = c.a.Test(c.p, c.password)
			require.ErrorContains(t, err, "TLS certificate verification failed", "the certificate is for another name")
		})
	}
}
