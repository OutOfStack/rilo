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

// redisApp returns a profile for an empty database of a disposable server and its password.
// Tests run in parallel, so each needs another number.
func redisApp(t *testing.T, database string) (*app.App, profiles.Profile, string, string) {
	t.Helper()
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_REDIS_PORT"), 10, 16)
	if err != nil {
		t.Skip("set RILO_TEST_REDIS_PORT to the port of a disposable Redis server")
	}
	password := os.Getenv("RILO_TEST_REDIS_PASSWORD")
	dir := t.TempDir()
	a := app.New(profiles.Store{Dir: dir})
	t.Cleanup(func() { _ = a.ServiceShutdown() })
	p := profiles.Profile{ID: a.NewProfile().ID, Engine: profiles.Redis, Host: "127.0.0.1", Port: uint16(port), Database: database}
	flush := func() {
		admin := p
		admin.ID = a.NewProfile().ID
		c, e := a.Connect(admin, password, "")
		require.NoError(t, e)
		commands(t, a, c.Token, "FLUSHDB")
		require.NoError(t, a.Disconnect(c.Token))
	}
	flush()
	t.Cleanup(flush)
	return a, p, password, dir
}

func Test_Redis_Connect(t *testing.T) {
	t.Parallel()
	a, p, password, _ := redisApp(t, "db1")
	for _, tc := range []struct {
		change func(*profiles.Profile)
		pass   string
		want   string
	}{
		{func(*profiles.Profile) {}, "incorrect", "authentication failed"},
		{func(p *profiles.Profile) { p.Username = "nobody" }, password, "authentication failed"},
		{func(*profiles.Profile) {}, "", "the server requires a password"},
		{func(p *profiles.Profile) { p.Database = "99999" }, password, "no database with this number"},
		{func(p *profiles.Profile) { p.Database = "main" }, password, "enter a database number"},
		{func(p *profiles.Profile) { p.TLS = true }, password, "Use TLS"},
		{func(p *profiles.Profile) { p.Port = 1 }, password, "Check host, port and Use TLS"},
		{func(p *profiles.Profile) { p.Host = "missing.invalid" }, password, "host lookup failed"},
	} {
		bad := p
		tc.change(&bad)
		_, err := a.Test(bad, tc.pass)
		require.ErrorContains(t, err, tc.want)
		require.NotContains(t, err.Error(), "incorrect")
	}
	for _, username := range []string{"", "default"} {
		p.Username = username
		info, err := a.Test(p, password)
		require.NoError(t, err)
		require.Regexp(t, `^\d+\.\d+\.\d+`, info.Version)
		require.Equal(t, engine.Info{Version: info.Version, User: username, Database: "db1", Schema: "db1", Latency: info.Latency}, info)
	}
}

func Test_Redis_Commands(t *testing.T) {
	t.Parallel()
	a, p, password, _ := redisApp(t, "2")
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	out := commands(t, a, w.Token,
		`SET text "two\nlines"`, `GET text`, `GET missing`, `INCRBY n 9007199254740993`,
		`HSET item name bolt size 5 "b\xff" "\x00"`, `HGETALL item`, `HRANDFIELD item 1 WITHVALUES`,
		`ZADD scores 1.5 b 1 a`, `ZRANGE scores 0 -1 WITHSCORES`, `ZRANGE scores 0 -1`,
		`XADD log 1-1 a 1 b "x y"`, `XRANGE log - +`, `XREAD STREAMS log 0`, `LRANGE none 0 -1`)
	require.Equal(t, "OK", out.Results[0].Tag)
	require.Equal(t, []engine.Column{}, out.Results[0].Columns, "the page fails on null")
	require.Equal(t, []string{"two\nlines"}, texts(out.Results[1]))
	require.Equal(t, []string{"<nil>"}, texts(out.Results[2]))
	require.Equal(t, []string{"9007199254740993"}, texts(out.Results[3]))
	require.Equal(t, []string{"name|bolt", "size|5", `"b\xff"|"\x00"`}, texts(out.Results[5]))
	require.Equal(t, []engine.Column{{Name: "field", Type: "string"}, {Name: "value", Type: "string"}}, out.Results[5].Columns)
	require.Len(t, out.Results[6].Columns, 2)
	require.Equal(t, []string{"a|1", "b|1.5"}, texts(out.Results[8]))
	require.Equal(t, []string{"a", "b"}, texts(out.Results[9]))
	require.Equal(t, []string{`1-1|["a","1","b","x y"]`}, texts(out.Results[11]))
	require.Equal(t, []string{`log|[["1-1",["a","1","b","x y"]]]`}, texts(out.Results[12]))
	require.Empty(t, out.Results[13].Rows)
	require.Len(t, out.Results[13].Columns, 1)
	var file bytes.Buffer
	require.NoError(t, app.ExportRows(&file, out.Results[5], "jsonl"))
	require.JSONEq(t, `{"field":"name","value":"bolt"}`, strings.Split(file.String(), "\n")[0])

	run := func(limit int, statements ...string) engine.Outcome {
		result, e := a.Run(w.Token, "a", "test", statements, limit)
		require.NoError(t, e)
		return result
	}
	out = run(500, `GET n`, `LPUSH text 1`, `DEL n`)
	require.Equal(t, "Command 2: WRONGTYPE Operation against a key holding the wrong kind of value. Earlier commands ran.", out.Error)
	require.Len(t, out.Results, 1)
	require.Contains(t, run(500, `NOPE`).Error, "ERR unknown command 'NOPE'")
	require.Contains(t, run(500, `GET "a`).Error, "A quote is not closed")
	require.Contains(t, run(500, `MONITOR`).Error, "does not work in Rilo")

	// A long reply is read to its end, so the next command gets its own.
	commands(t, a, w.Token, `EVAL "for i = 1, 30000 do redis.call('RPUSH', KEYS[1], i) end" 1 many`)
	for _, limit := range []int{1, 500, 10_000} {
		out = run(limit, `LRANGE many 0 -1`, `LLEN many`)
		require.Empty(t, out.Error)
		require.Len(t, out.Results[0].Rows, limit)
		require.True(t, out.Results[0].Truncated)
		require.Equal(t, []string{"30000"}, texts(out.Results[1]))
	}
}

func Test_Redis_Transactions(t *testing.T) {
	t.Parallel()
	a, p, password, _ := redisApp(t, "3")
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	run := func(tab string, statements ...string) engine.Outcome {
		out, e := a.Run(w.Token, tab, "test", statements, 500)
		require.NoError(t, e)
		return out
	}
	out := run("a", "MULTI", "SET n 1", "LRANGE n 0 1", "GET n")
	require.Empty(t, out.Error)
	require.Equal(t, "T", out.Tx)
	require.Equal(t, "QUEUED", out.Results[1].Tag)
	require.ErrorContains(t, a.Disconnect(w.Token), "open transactions")
	require.Contains(t, run("a", "SELECT 4").Error, "Run SELECT outside MULTI")
	out = run("a", "COMMIT")
	require.Empty(t, out.Error)
	require.Equal(t, "I", out.Tx)
	require.Equal(t, []string{"OK", "(error) WRONGTYPE Operation against a key holding the wrong kind of value", "1"}, texts(out.Results[0]))

	for command, queued := range map[string]bool{"MULTI": true, "WATCH n": true, "MULTI extra": false, "WATCH": false} {
		out = run("a", "MULTI", "GET n", command)
		require.Contains(t, out.Error, "Command 3: ERR")
		require.Equal(t, map[bool]string{true: "T", false: "E"}[queued], out.Tx, command)
		out = run("a", "EXEC")
		require.Equal(t, "I", out.Tx)
		if queued {
			require.Empty(t, out.Error, command)
			require.Equal(t, []string{"1"}, texts(out.Results[0]))
		} else {
			require.Contains(t, out.Error, "EXECABORT", command)
		}
	}

	require.Equal(t, "E", run("a", "MULTI", "SET n").Tx)
	out = run("a", "EXEC")
	require.Contains(t, out.Error, "EXECABORT")
	require.Equal(t, "I", out.Tx)
	require.Equal(t, "I", run("a", "MULTI", "SET n 5", "ROLLBACK").Tx)
	require.Equal(t, []string{"1"}, texts(run("a", "GET n").Results[0]))

	require.Empty(t, run("a", "WATCH n").Error)
	require.Empty(t, run("b", "SET n 2").Error)
	out = run("a", "MULTI", "SET n 3", "EXEC")
	require.Equal(t, "Command 3: A watched key changed, so EXEC ran nothing. Earlier commands ran.", out.Error)
	require.Equal(t, "I", out.Tx)

	// SELECT stays in its tab, also after the connection was lost.
	require.Empty(t, run("a", "SELECT 4", "SET only 4").Error)
	id := texts(run("a", "CLIENT ID").Results[0])[0]
	require.Empty(t, run("b", "CLIENT KILL ID "+id).Error)
	require.Equal(t, "Connection lost. The next run connects again.", run("a", "GET only").Error)
	require.Equal(t, []string{"4"}, texts(run("a", "GET only").Results[0]))
	require.Equal(t, []string{"<nil>"}, texts(run("b", "GET only").Results[0]))
	require.Empty(t, run("a", "FLUSHDB").Error)
}

func Test_Redis_CancelsBlockedCommand(t *testing.T) {
	t.Parallel()
	a, p, password, _ := redisApp(t, "5")
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	for _, command := range []string{"BLPOP queue 0", "XREAD BLOCK 0 STREAMS queue $"} {
		done := make(chan engine.Outcome)
		go func() {
			out, _ := a.Run(w.Token, "a", "slow", []string{command}, 1)
			done <- out
		}()
		verb := strings.ToLower(strings.Fields(command)[0])
		require.Eventually(t, func() bool {
			activity, e := a.Activity(w.Token)
			require.NoError(t, e)
			require.Empty(t, activity.Error)
			for _, row := range activity.Results[0].Rows {
				if *row[3] == "Rilo" && *row[4] == "5" && *row[7] == verb {
					return true
				}
			}
			return false
		}, 10*time.Second, 50*time.Millisecond)
		start := time.Now()
		a.Cancel(w.Token, "a", "slow")
		require.Contains(t, (<-done).Error, "Statement cancelled.")
		require.Less(t, time.Since(start), 2*time.Second)
		commands(t, a, w.Token, "PING")
	}
}

func Test_Redis_ReadOnly(t *testing.T) {
	t.Parallel()
	a, p, password, _ := redisApp(t, "6")
	p.Guard = true
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	out, err := a.Run(w.Token, "a", "test", []string{"MULTI", "SET a 1"}, 1)
	require.NoError(t, err)
	require.Contains(t, out.Error, "Command 2: Read-only mode blocks writes")
	require.Equal(t, []string{"0"}, texts(commands(t, a, w.Token, "EXEC", "EXISTS a").Results[1]))
	commands(t, a, w.Token, "GET a", "CONFIG GET maxmemory", "SCAN 0")
}

func Test_Redis_Catalog(t *testing.T) {
	t.Parallel()
	a, p, password, dir := redisApp(t, "7")
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	list, err := a.Catalog(w.Token)
	require.NoError(t, err)
	require.Equal(t, []engine.Relation{{Schema: "db7"}}, list)
	commands(t, a, w.Token, "SET plain 1", "HSET user:1 name ann age 5", `RPUSH "user:a b" 1 2`, `SADD "bin\xff" 1`, `ZADD user:top 1 a`,
		"XADD log * a 1", "EXPIRE user:1 100", `SET "" empty`)
	list, err = a.Catalog(w.Token)
	require.NoError(t, err)
	none := []string{}
	require.Equal(t, []engine.Relation{
		{Schema: "db7", Name: `""`, Kind: "string", Columns: none},
		{Schema: "db7", Name: `"bin\xff"`, Kind: "set", Columns: none},
		{Schema: "db7", Name: "log", Kind: "stream", Columns: none},
		{Schema: "db7", Name: "plain", Kind: "string", Columns: none},
		{Schema: "user:", Name: "user:1", Kind: "hash", Columns: []string{"age", "name"}},
		{Schema: "user:", Name: "user:a b", Kind: "list", Columns: none},
		{Schema: "user:", Name: "user:top", Kind: "zset", Columns: none},
	}, list)
	d, err := a.Details(w.Token, list[4])
	require.NoError(t, err)
	require.Equal(t, []string{"age", "name"}, d.Columns)
	require.Regexp(t, `^Type: hash,Expires: in 1m\d+s,Encoding: listpack,Memory: \d+ bytes,Length: 2$`, strings.Join(d.Indexes, ","))
	for _, i := range []int{0, 1} {
		d, err = a.Details(w.Token, list[i])
		require.NoError(t, err)
		require.Equal(t, "Expires: never", d.Indexes[1])
		require.Equal(t, []string{list[i].Kind}, d.Fields)
	}
	_, err = a.Details(w.Token, engine.Relation{Name: "gone"})
	require.ErrorContains(t, err, "no longer exists")
	_, err = app.ImportCSVForTest(a, w.Token, strings.NewReader("a\n1\n"), list[4])
	require.Error(t, err)

	commands(t, a, w.Token, `EVAL "for i = 1, 200 do redis.call('HSET', KEYS[1], 'f' .. i, i) end" 1 big`,
		`EVAL "for i = 1, 12000 do redis.call('SET', 'many:' .. i, i) end" 0`)
	d, err = a.Details(w.Token, engine.Relation{Name: "big"})
	require.NoError(t, err)
	require.Len(t, d.Names, 50)
	require.Equal(t, "… and 150 more", d.Columns[50])
	list, err = a.Catalog(w.Token)
	require.NoError(t, err)
	require.Len(t, list, 10_000)

	p.ID = a.NewProfile().ID
	require.NoError(t, os.WriteFile(filepath.Join(dir, p.ID+".toml"), []byte("[redis]\nkey_pattern = \"user:*\"\n"), 0600))
	w, err = a.Connect(p, password, "")
	require.NoError(t, err)
	list, err = a.Catalog(w.Token)
	require.NoError(t, err)
	require.Len(t, list, 3)
}

// A user who may read only some keys still gets a list.
func Test_Redis_LimitedUser(t *testing.T) {
	t.Parallel()
	a, p, password, _ := redisApp(t, "8")
	w, err := a.Connect(p, password, "")
	require.NoError(t, err)
	commands(t, a, w.Token, "HSET user:1 name ann", "HSET secret:1 name bob",
		"ACL SETUSER rilo_limited on >limited ~user:* +@read +select +ping +client -@dangerous +keys")
	defer commands(t, a, w.Token, "ACL DELUSER rilo_limited")
	info := databaseInfo(t, a, w.Token)
	require.Equal(t, []string{"Server", "Databases", "Users", "Modules"}, info.names)
	require.Contains(t, info.rows["Server"], "redis_version|"+w.Info.Version)
	require.Contains(t, info.rows["Databases"], "db8|2|0")
	require.Regexp(t, `(?m)^rilo_limited\|on.*\|-@all .*\|~user:\*\|`, info.rows["Users"])
	require.NotContains(t, info.rows["Users"], "#", "password hashes stay out")

	p.ID, p.Username = a.NewProfile().ID, "rilo_limited"
	c, err := a.Connect(p, "limited", "")
	require.NoError(t, err)
	list, err := a.Catalog(c.Token)
	require.NoError(t, err)
	require.Equal(t, []engine.Relation{
		{Schema: "secret:", Name: "secret:1", Kind: "key", Columns: []string{}},
		{Schema: "user:", Name: "user:1", Kind: "hash", Columns: []string{"name"}},
	}, list)
	info = databaseInfo(t, a, c.Token)
	for _, name := range info.names {
		require.Contains(t, info.errors[name], "NOPERM", name)
	}
	out, err := a.Run(c.Token, "a", "test", []string{"SET user:1 x"}, 1)
	require.NoError(t, err)
	require.Contains(t, out.Error, "NOPERM")
	commands(t, a, w.Token, "ACL SETUSER rilo_limited -select")
	_, err = a.Test(p, "limited")
	require.EqualError(t, err, "the server rejected connection (NOPERM)")
}
