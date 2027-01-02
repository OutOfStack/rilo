package app_test

import (
	"bytes"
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

// mongodbApp returns a profile for a new database on a disposable server and its password.
func mongodbApp(t *testing.T) (*app.App, profiles.Profile, string, string) {
	t.Helper()
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_MONGODB_PORT"), 10, 16)
	if err != nil {
		t.Skip("set RILO_TEST_MONGODB_PORT to the port of a disposable MongoDB server")
	}
	password := os.Getenv("RILO_TEST_MONGODB_PASSWORD")
	dir := t.TempDir()
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := profiles.Profile{ID: a.NewProfile().ID, Engine: profiles.MongoDB, Host: "127.0.0.1", Port: uint16(port), Username: "root"}
	p.Database = "rilo_" + strings.ToLower(p.ID)
	t.Cleanup(func() {
		admin := p
		admin.ID = a.NewProfile().ID
		c, e := a.Connect(admin, password, "")
		require.NoError(t, e)
		_, e = a.Run(c.Token, "drop", "test", []string{"{ dropDatabase: 1 }"}, 1)
		require.NoError(t, e)
	})
	return a, p, password, dir
}

// commands runs them in one tab and requires that they succeed.
func commands(t *testing.T, a *app.App, token string, statements ...string) engine.Outcome {
	t.Helper()
	out, err := a.Run(token, "a", "test", statements, 500)
	require.NoError(t, err)
	require.Empty(t, out.Error)
	require.Equal(t, "I", out.Tx)
	return out
}

func Test_MongoDB_Connect(t *testing.T) {
	t.Parallel()
	a, p, password, dir := mongodbApp(t)
	for _, tc := range []struct {
		change func(*profiles.Profile)
		pass   string
		want   string
	}{
		{func(*profiles.Profile) {}, "incorrect", "authentication failed"},
		{func(p *profiles.Profile) { p.Username = "" }, "", "requires a username"},
		{func(p *profiles.Profile) { p.TLS = true }, password, "Use TLS"},
		{func(p *profiles.Profile) { p.Port = 1 }, password, "Check host, port and Use TLS"},
		{func(p *profiles.Profile) { p.Host = "missing.invalid" }, password, "srv = true"},
	} {
		bad := p
		tc.change(&bad)
		start := time.Now()
		_, err := a.Test(bad, tc.pass)
		require.ErrorContains(t, err, tc.want)
		require.NotContains(t, err.Error(), "incorrect")
		if bad.Host == p.Host { // How long a failed host lookup takes depends on the network.
			require.Less(t, time.Since(start), 5*time.Second, "a wrong setting must not wait for the timeout")
		}
	}
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	require.Regexp(t, `^\d+\.\d+\.\d+`, w.Info.Version)
	require.Equal(t, engine.Info{Version: w.Info.Version, User: "root", Database: p.Database, Schema: p.Database, Latency: w.Info.Latency}, w.Info)

	p.ID = a.NewProfile().ID
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("[mongodb]\nauth_source = \"elsewhere\"\n"), 0600))
	_, err = a.Test(p, password)
	require.ErrorContains(t, err, "authentication failed")
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("[mongodb]\nsrv = true\n"), 0600))
	p.Host = "missing.host.invalid"
	start := time.Now()
	_, err = a.Test(p, password)
	require.Less(t, time.Since(start), 10*time.Second, "the lookup must respect the connect timeout")
	require.ErrorContains(t, err, "SRV records")
}

func Test_MongoDB_Commands(t *testing.T) {
	t.Parallel()
	a, p, password, _ := mongodbApp(t)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	out := commands(t, a, w.Token,
		`{ insert: "items", documents: [
 { _id: 1, big: { $numberLong: "9007199254740993" }, price: { $numberDecimal: "1.10" }, half: 2.0, at: { $date: "2024-01-02T03:04:05.678Z" }, none: null },
 { _id: 2, "10": "b", "9": "a", note: "it's {x}" },
] }`,
		`{ find: "items", sort: { _id: 1 } }`,
		`{ aggregate: "items", pipeline: [{ $count: "n" }] }`,
		`{ aggregate: "items", pipeline: [{ $count: "n" }], explain: true }`,
		`{ find: "items", $db: "admin" }`,
		`{ find: "items", maxTimeMS: 5000 }`)
	require.JSONEq(t, `{"n": 2, "ok": 1.0}`, *out.Results[0].Rows[0][0])
	require.Equal(t, "find 2", out.Results[1].Tag)
	require.True(t, out.Results[1].Documents)
	//nolint:testifylint // JSONEq ignores the order and rounds large integers.
	require.Equal(t, "{\n  \"_id\": 1,\n  \"big\": 9007199254740993,\n  \"price\": {\n    \"$numberDecimal\": \"1.10\"\n  },\n  \"half\": 2.0,\n  \"at\": {\n    \"$date\": \"2024-01-02T03:04:05.678Z\"\n  },\n  \"none\": null\n}", *out.Results[1].Rows[0][0])
	require.JSONEq(t, `{"n": 2}`, *out.Results[2].Rows[0][0])
	require.Equal(t, "aggregate", out.Results[3].Tag)
	require.Empty(t, out.Results[4].Rows, "$db reads another database")
	var file bytes.Buffer
	require.NoError(t, app.ExportRows(&file, out.Results[1], "jsonl"))
	lines := strings.Split(file.String(), "\n")
	require.Len(t, lines, 3)
	require.JSONEq(t, `{"_id":2,"10":"b","9":"a","note":"it's {x}"}`, lines[1])
	require.Less(t, strings.Index(lines[1], `"10"`), strings.Index(lines[1], `"9"`), "fields keep their order")

	run := func(limit int, statements ...string) engine.Outcome {
		result, e := a.Run(w.Token, "a", "test", statements, limit)
		require.NoError(t, e)
		return result
	}
	// The server must not prepare more documents than Rilo shows.
	require.Empty(t, run(1, `{ profile: 2 }`, `{ find: "items" }`, `{ aggregate: "items", pipeline: [] }`, `{ profile: 0 }`).Error)
	sent := commands(t, a, w.Token, `{ find: "system.profile", filter: { $or: [{ "command.find": "items" }, { "command.aggregate": "items" }] }, sort: { ts: 1 } }`).Results[0].Rows
	require.Len(t, sent, 2)
	require.Regexp(t, `"batchSize": 2\b`, *sent[0][0])
	require.Regexp(t, `"batchSize": 2\b`, *sent[1][0])
	// The second document fails and the others are stored.
	out = run(500, `{ insert: "items", documents: [{ _id: 3 }, { _id: 1 }, { _id: 4 }], ordered: false }`, `{ drop: "items" }`)
	require.Regexp(t, `^Command 1: Write 2: 11000 · E11000 duplicate key .+\.$`, out.Error)
	require.Contains(t, *out.Results[0].Rows[0][0], `"n": 2`)
	out = run(500, `{ count: "items" }`, `{ nope: 1 }`)
	require.Equal(t, "Command 2: 59 · no such command: 'nope'. Earlier commands ran.", out.Error)
	require.JSONEq(t, `{"n": 4, "ok": 1.0}`, *out.Results[0].Rows[0][0])
	require.Contains(t, run(500, `{ find: "items", filter: { x: nope } }`).Error, "Invalid command. Line 1:")
	require.Contains(t, run(500, `{ find: "items", filter: { $nope: 1 } }`).Error, "unknown top level operator: $nope")

	// The reply of bulkWrite is a success even if a write fails. Version 8.0 added it.
	if major, _, _ := strings.Cut(w.Info.Version, "."); major != "7" {
		out = run(500, `{ bulkWrite: 1, ops: [{ insert: 0, document: { _id: 5 } }, { insert: 0, document: { _id: 5 } }],
 nsInfo: [{ ns: "`+p.Database+`.items" }], $db: "admin" }`, `{ drop: "items" }`)
		require.Regexp(t, `^Command 1: Write 2: 11000 · E11000 duplicate key .+\.$`, out.Error)
		require.Contains(t, *out.Results[0].Rows[0][0], `"nInserted": 1`)
		require.Contains(t, *run(500, `{ count: "items" }`).Results[0].Rows[0][0], `"n": 5,`, "the drop did not run")
	}

	commands(t, a, w.Token, `{ aggregate: 1, pipeline: [{ $documents: { $map: { input: { $range: [0, 3000] }, in: { n: "$$this", x: "text" } } } }, { $out: "many" }] }`)
	for _, limit := range []int{1, 500, 2999, 3000} {
		out = run(limit, `{ find: "many" }`)
		require.Empty(t, out.Error)
		require.Len(t, out.Results[0].Rows, limit)
		require.Equal(t, limit < 3000, out.Results[0].Truncated)
	}
}

func Test_MongoDB_StopsWrites(t *testing.T) {
	t.Parallel()
	a, p, password, _ := mongodbApp(t)
	stopsWrites(t, a, p, password, "root Rilo update")
}

// A user without any privilege about operations can stop their own.
func Test_MongoDB_LimitedUserStopsWrites(t *testing.T) {
	t.Parallel()
	a, p, password, dir := mongodbApp(t)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	stopsWrites(t, a, limitedUser(t, a, w.Token, dir, p, "readWrite"), "readWrite", "Rilo update")
}

// limitedUser returns a profile for a new user with one role, which is also the name and the password.
func limitedUser(t *testing.T, a *app.App, token, dir string, p profiles.Profile, role string) profiles.Profile {
	t.Helper()
	commands(t, a, token, `{ createUser: "`+role+`", pwd: "`+role+`", roles: [{ role: "`+role+`", db: "`+p.Database+`" }] }`)
	t.Cleanup(func() { commands(t, a, token, `{ dropUser: "`+role+`" }`) })
	p.ID, p.Username = a.NewProfile().ID, role
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("[mongodb]\nauth_source = \""+p.Database+"\"\n"), 0600))
	return p
}

func stopsWrites(t *testing.T, a *app.App, p profiles.Profile, password, operation string) {
	t.Helper()
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	commands(t, a, w.Token, `{ aggregate: 1, pipeline: [{ $documents: { $map: { input: { $range: [0, 200] }, in: { _id: "$$this" } } } }, { $out: "slow" }] }`)
	done := make(chan engine.Outcome)
	go func() {
		out, _ := a.Run(w.Token, "b", "slow", []string{`{ update: "slow", updates: [{ q: {}, multi: true, u: [{ $set: {
 done: { $function: { body: "function() { sleep(100); return true }", args: [], lang: "js" } } } }] }] }`}, 1)
		done <- out
	}()
	changed := func() string {
		return *commands(t, a, w.Token, `{ count: "slow", query: { done: true } }`).Results[0].Rows[0][0]
	}
	require.Eventually(t, func() bool { return !strings.Contains(changed(), `"n": 0,`) }, 10*time.Second, 50*time.Millisecond)
	activity, err := a.Activity(w.Token)
	require.NoError(t, err)
	require.Empty(t, activity.Error)
	require.Len(t, activity.Results[0].Columns, 7)
	found := ""
	for _, row := range activity.Results[0].Rows {
		if row[5] != nil && *row[5] == p.Database+".slow" {
			require.Regexp(t, `^\d+$`, *row[3])
			found = *row[2] + " " + *row[4]
			if row[0] != nil {
				found = *row[0] + " " + found
			}
		}
	}
	require.Equal(t, operation, found)
	a.Cancel(w.Token, "b", "slow")
	require.Equal(t, "Statement cancelled. MongoDB keeps the changes it already made.", (<-done).Error)
	before := changed()
	require.NotContains(t, before, `"n": 200,`, "nothing was left to stop")
	time.Sleep(time.Second)
	require.Equal(t, before, changed(), "the server must stop too")
}

func Test_MongoDB_ReadOnly(t *testing.T) {
	t.Parallel()
	a, p, password, _ := mongodbApp(t)
	p.Guard = true
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	for _, command := range []string{
		`{ insert: "items", documents: [{ a: 1 }] }`,
		`{ aggregate: 1, pipeline: [{ $documents: [{ a: 1 }] }, { $out: "items" }] }`,
		`{ create: "items" }`,
	} {
		out, e := a.Run(w.Token, "a", "test", []string{command}, 1)
		require.NoError(t, e)
		require.Contains(t, out.Error, "Read-only mode blocks writes")
	}
	list, err := a.Catalog(w.Token)
	require.NoError(t, err)
	require.Equal(t, []engine.Relation{{Schema: p.Database}}, list, "nothing was created")
}

func Test_MongoDB_Catalog(t *testing.T) {
	t.Parallel()
	a, p, password, _ := mongodbApp(t)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	commands(t, a, w.Token,
		`{ create: "items", validator: { $jsonSchema: { required: ["name"] } } }`,
		`{ insert: "items", documents: [{ _id: 1, name: "bolt", size: 1 }, { _id: 2, name: "nut", size: "L", address: { city: "x" } }] }`,
		`{ createIndexes: "items", indexes: [{ key: { name: 1, size: -1 }, name: "by_name", unique: true }] }`,
		`{ create: "names", viewOn: "items", pipeline: [{ $project: { name: 1 } }] }`,
		`{ create: "Empty one" }`)
	list, err := a.Catalog(w.Token)
	require.NoError(t, err)
	require.Equal(t, []engine.Relation{
		{Schema: p.Database, Name: "Empty one", Kind: "c", Columns: []string{}},
		{Schema: p.Database, Name: "items", Kind: "c", Columns: []string{"_id", "name", "size", "address"}},
		{Schema: p.Database, Name: "names", Kind: "v", Columns: []string{"_id", "name"}},
	}, list)
	d, err := a.Details(w.Token, list[1])
	require.NoError(t, err)
	require.Equal(t, []string{"_id: int", "name: string", "size: int | string", "address: object"}, d.Columns)
	require.Equal(t, []string{"_id", "name", "size", "address"}, d.Names)
	require.Len(t, d.Constraints, 1)
	require.JSONEq(t, `{"$jsonSchema": {"required": ["name"]}}`, d.Constraints[0])
	require.Equal(t, []string{`{"key":{"_id":1},"name":"_id_"}`, `{"key":{"name":1,"size":-1},"name":"by_name","unique":true}`}, d.Indexes)

	// The generated commands create the same collection again.
	create, indexes, _ := strings.Cut(d.DDL, "\n\n")
	commands(t, a, w.Token, `{ drop: "items" }`, create, indexes)
	again, err := a.Details(w.Token, list[1])
	require.NoError(t, err)
	require.Equal(t, d.DDL, again.DDL)
	view, err := a.Details(w.Token, list[2])
	require.NoError(t, err)
	require.Contains(t, view.DDL, `"viewOn": "items"`)
	_, err = a.Details(w.Token, engine.Relation{Name: "gone"})
	require.ErrorContains(t, err, "no longer exists")
	_, err = app.ImportCSVForTest(a, w.Token, strings.NewReader("a\n1\n"), list[1])
	require.Error(t, err)
}

//nolint:paralleltest // It would slow down the other tests.
func Test_MongoDB_SlowViews(t *testing.T) {
	a, p, password, _ := mongodbApp(t)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	commands(t, a, w.Token, `{ aggregate: 1, pipeline: [{ $documents: { $map: { input: { $range: [0, 200] }, in: { _id: "$$this" } } } }, { $out: "items" }] }`)
	statements := make([]string, 60)
	for i := range statements {
		statements[i] = `{ create: "slow` + strconv.Itoa(i) + `", viewOn: "items", pipeline: [{ $match: { $expr: { $function: {
 body: "function() { sleep(100); return true }", args: [], lang: "js" } } } }] }`
	}
	commands(t, a, w.Token, statements...)
	start := time.Now()
	list, err := a.Catalog(w.Token)
	require.NoError(t, err)
	require.Less(t, time.Since(start), 7*time.Second)
	require.Len(t, list, 61)
}

// A user with the role read has no access to the operations of others.
func Test_MongoDB_LimitedUser(t *testing.T) {
	t.Parallel()
	a, p, password, dir := mongodbApp(t)
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	commands(t, a, w.Token, `{ insert: "items", documents: [{ name: "bolt" }] }`)
	c, err := a.Connect(limitedUser(t, a, w.Token, dir, p, "read"), "read", "")
	require.NoError(t, err)
	list, err := a.Catalog(c.Token)
	require.NoError(t, err)
	require.Equal(t, []string{"_id", "name"}, list[0].Columns)
	_, err = a.Details(c.Token, list[0])
	require.NoError(t, err)
	activity, err := a.Activity(c.Token)
	require.NoError(t, err)
	require.Empty(t, activity.Error)
	commands(t, a, w.Token, `{ createRole: "auditor", privileges: [], roles: ["read"] }`)
	defer commands(t, a, w.Token, `{ dropRole: "auditor" }`)
	info := databaseInfo(t, a, w.Token)
	require.Equal(t, []string{"Database", "Users", "Roles"}, info.names)
	require.Regexp(t, "^"+p.Database+`\|1\|0\|1\|0\|\d+\|1\|\d+$`, info.rows["Database"])
	require.Contains(t, info.rows["Users"], "root|admin|root @ admin")
	require.Contains(t, info.rows["Users"], "read|"+p.Database+"|read @ "+p.Database)
	require.Contains(t, info.rows["Roles"], "auditor|"+p.Database+"|read @ "+p.Database)
	info = databaseInfo(t, a, c.Token)
	require.Contains(t, info.rows["Database"], p.Database)
	require.Contains(t, info.errors["Users"], "13 · not authorized")
	require.Contains(t, info.errors["Roles"], "13 · not authorized")
	out, err := a.Run(c.Token, "a", "test", []string{`{ insert: "items", documents: [{ a: 1 }] }`}, 1)
	require.NoError(t, err)
	require.Contains(t, out.Error, "13 · not authorized")
}
