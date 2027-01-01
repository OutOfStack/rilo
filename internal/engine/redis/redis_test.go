package redis_test

import (
	"bufio"
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/outofstack/rilo/internal/engine"
	"github.com/outofstack/rilo/internal/engine/redis"
	"github.com/outofstack/rilo/internal/profiles"
	"github.com/stretchr/testify/require"
)

func Test_Parse_FollowsRedisCLI(t *testing.T) {
	t.Parallel()
	for text, want := range map[string][]string{
		"GET a":                     {"GET", "a"},
		"  GET\t a \r\n":            {"GET", "a"},
		`SET "a b" 'it\'s \n'`:      {"SET", "a b", `it's \n`},
		`SET a "\x00\xFF\n\"\\\q"`:  {"SET", "a", "\x00\xff\n\"\\q"},
		`SET a "\xzz"`:              {"SET", "a", "xzz"},
		`SET a ""`:                  {"SET", "a", ""},
		`SET a\xff б;`:              {"SET", `a\xff`, "б;"},
		`SET pre"fix "`:             {"SET", "prefix "},
		"EVAL \"return 1\n-- a\" 0": {"EVAL", "return 1\n-- a", "0"},
	} {
		args, _, _, err := redis.ParseForTest(text)
		require.NoError(t, err, text)
		require.Equal(t, want, args, text)
	}
	for _, text := range []string{`GET "a`, `GET 'a`, `GET "a"b`, `GET 'a'b`, `GET "a\"`, "", " \n"} {
		_, _, _, err := redis.ParseForTest(text)
		require.Error(t, err, text)
	}
}

func Test_Name_IsReversible(t *testing.T) {
	t.Parallel()
	for key, want := range map[string]string{
		"user:1": "user:1", "a b": "a b", "it's": "it's", `a\xff`: `a\xff`, "ключ": "ключ",
		"": `""`, `"a"`: `"\"a\""`, "a\nb": `"a\nb"`, "\xff\x00\\": `"\xff\x00\\"`, "\xd0\xba\xff": `"\xd0\xba\xff"`,
	} {
		name, back := redis.NameForTest(key)
		require.Equal(t, want, name)
		require.Equal(t, key, back)
	}
}

func Test_ReadOnly_AllowsOnlyKnownReads(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"get a", "Config Get maxmemory", "COMMAND", "command docs get", "XINFO STREAM s", "ARGET a 0", "JSON.GET a $", "MULTI"} {
		_, allowed, refused, err := redis.ParseForTest(text)
		require.NoError(t, err)
		require.True(t, allowed, text)
		require.False(t, refused, text)
	}
	for _, text := range []string{
		"SET a 1", "GETEX a EX 1", "GETDEL a", "SORT a STORE b", "GEORADIUS a 1 1 1 m STORE b", "BITFIELD a SET u8 0 1", "XREADGROUP GROUP g c STREAMS s >",
		"CONFIG", "CONFIG SET maxmemory 1", "config rewrite", "COMMAND NEW", "CLIENT KILL ID 1", "ACL LOG RESET", "SLOWLOG RESET", "SCRIPT FLUSH", "MEMORY PURGE",
		"FT.CONFIG SET TIMEOUT 1", "CF.COMPACT f", "FT.CURSOR DEL i 1", "TS.ADD a * 1", "JSON.SET a $ 1", "EVAL 'return 1' 0", "EVAL_RO 'return 1' 0", "FCALL_RO f 0", "FLUSHALL", "PUBLISH a b", "NEWCOMMAND a", "'GET a'",
	} {
		_, allowed, _, err := redis.ParseForTest(text)
		require.NoError(t, err)
		require.False(t, allowed, text)
	}
	for _, text := range []string{"subscribe a", "MONITOR", "AUTH a", "hello 2", "RESET", "client reply off", "CLIENT TRACKING on"} {
		_, allowed, refused, err := redis.ParseForTest(text)
		require.NoError(t, err)
		require.True(t, refused, text)
		require.False(t, allowed, text)
	}
}

// The server must not know any command on the list as a write.
func Test_Redis_KnowsNoWriteOnTheList(t *testing.T) {
	t.Parallel()
	port, err := strconv.ParseUint(os.Getenv("RILO_TEST_REDIS_PORT"), 10, 16)
	if err != nil {
		t.Skip("set RILO_TEST_REDIS_PORT to the port of a disposable Redis server")
	}
	c, _, err := redis.Connect(t.Context(), profiles.Target{
		Host: "127.0.0.1", Port: uint16(port), Database: "0", ConnectSeconds: 5, QuerySeconds: 5,
		Password: os.Getenv("RILO_TEST_REDIS_PASSWORD"),
	})
	require.NoError(t, err)
	defer c.Close(t.Context())
	known := 0
	for _, name := range redis.ReadsForTest() {
		out := run(t, c, "COMMAND INFO "+strings.ReplaceAll(name, " ", "|"))
		require.Empty(t, out.Error)
		if info := out.Results[0].Rows[0][0]; info != nil {
			known++
			require.NotContains(t, *info, `"write"`, name)
		}
	}
	require.Greater(t, known, 80)
}

// fakeServer answers each command with the next reply. An empty one closes the connection.
func fakeServer(t *testing.T, replies ...string) profiles.Target {
	t.Helper()
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			in := bufio.NewReader(conn)
			for {
				// Every command is an array of texts.
				head, e := in.ReadString('\n')
				if e != nil {
					break
				}
				for range 2 * int(head[1]-'0') {
					_, _ = in.ReadString('\n')
				}
				if strings.HasPrefix(head, "*5") || strings.HasPrefix(head, "*4") { // HELLO 3 SETNAME Rilo
					_, _ = conn.Write([]byte("%1\r\n$7\r\nversion\r\n$3\r\n8.0\r\n"))
					continue
				}
				if len(replies) == 0 || replies[0] == "" {
					replies = replies[min(1, len(replies)):]
					break
				}
				_, _ = conn.Write([]byte(replies[0]))
				replies = replies[1:]
			}
			_ = conn.Close()
		}
	}()
	address, _ := listener.Addr().(*net.TCPAddr)
	return profiles.Target{
		Host: "127.0.0.1", Port: uint16(address.Port), Database: "0", ConnectSeconds: 5, QuerySeconds: 5,
	}
}

func run(t *testing.T, c *redis.Conn, statement string) engine.Outcome {
	t.Helper()
	return c.Run(t.Context(), []string{statement}, engine.NewPreview(500), false)
}

func Test_Replies_KeepOrderAndText(t *testing.T) {
	t.Parallel()
	c, info, err := redis.Connect(t.Context(), fakeServer(t,
		// A message that the server sends by itself, and attributes of the reply.
		">2\r\n+invalidate\r\n*1\r\n$1\r\na\r\n|1\r\n+ttl\r\n:1\r\n%2\r\n$1\r\nz\r\n,1.10\r\n$1\r\na\r\n*3\r\n:1\r\n_\r\n,inf\r\n",
		"*3\r\n*2\r\n$1\r\na\r\n,1\r\n*2\r\n$1\r\nb\r\n,2.5\r\n:7\r\n",
		"*2\r\n:1\r\n|1\r\n+ttl\r\n*1\r\n:60\r\n:2\r\n", // Attributes of an item do not count as an item.
		"*-1\r\n", "*0\r\n", "%0\r\n", "#t\r\n", "(12345678901234567890\r\n",
		"=14\r\ntxt:one\r\n\r\ntwo\r\n", "$4\r\n\xff\"\r\n\r\n",
	))
	require.NoError(t, err)
	require.Equal(t, "8.0", info.Version)
	defer c.Close(t.Context())
	for _, tc := range []struct {
		columns, rows string
	}{
		{"field string,value double", `z|1.10 a|[1,null,"inf"]`},
		{"item string,value double", "a|1 b|2.5 7|NULL"},
		{"value integer", "1 2"},
		{"value ", "NULL"}, {"value ", ""}, {"field ,value ", ""},
		{"value boolean", "true"}, {"value integer", "12345678901234567890"},
		{"value string", "one  two"}, {"value string", `"\xff\"\r\n"`},
	} {
		out := run(t, c, "ANY")
		require.Empty(t, out.Error)
		columns, rows := make([]string, 0, 2), make([]string, 0, 3)
		for _, column := range out.Results[0].Columns {
			columns = append(columns, column.Name+" "+column.Type)
		}
		for _, row := range out.Results[0].Rows {
			var cells []string
			for _, v := range row {
				if v == nil {
					cells = append(cells, "NULL")
				} else {
					cells = append(cells, *v)
				}
			}
			rows = append(rows, strings.Join(cells, "|"))
		}
		require.Equal(t, tc.columns, strings.Join(columns, ","))
		require.Equal(t, tc.rows, strings.Join(rows, " "))
	}
}

func Test_LostConnection_IsReportedAndReplaced(t *testing.T) {
	t.Parallel()
	c, _, err := redis.Connect(t.Context(), fakeServer(t,
		"", "+OK\r\n", // SET fails, and then works on a new connection.
		"+OK\r\n", "+QUEUED\r\n", "", "+OK\r\n", "", "+OK\r\n", // MULTI, SET, EXEC, MULTI, SET
		"+OK\r\n", "", "+PONG\r\n", // WATCH, GET, PING
		"?\r\n", "$3\r\nabcXY", "$999999999999\r\nshort", // Invalid replies.
	))
	require.NoError(t, err)
	defer c.Close(t.Context())
	lost := "Connection lost. The next run connects again."
	require.Equal(t, lost+" The server may still apply the command.", run(t, c, "SET a 1").Error)
	require.Empty(t, run(t, c, "SET a 1").Error)
	require.Equal(t, "T", run(t, c, "MULTI").Tx)
	require.Equal(t, "T", run(t, c, "SET a 1").Tx)
	out := run(t, c, "COMMIT")
	require.Equal(t, lost+" The server may still apply the command.", out.Error)
	require.Equal(t, "I", out.Tx)
	require.Equal(t, "T", run(t, c, "MULTI").Tx)
	require.Equal(t, lost+" The open MULTI is gone, and nothing in it ran.", run(t, c, "SET a 1").Error)
	require.Empty(t, run(t, c, "SET a 1").Error)
	require.Empty(t, run(t, c, "WATCH a").Error)
	require.Equal(t, lost, run(t, c, "GET a").Error)
	require.Contains(t, run(t, c, "MULTI").Error, "WATCH with it", "MULTI must not go on without WATCH")
	require.Equal(t, "PONG", run(t, c, "PING").Results[0].Tag)
	require.Equal(t, "The server sent an invalid reply.", run(t, c, "GET a").Error)
	require.Contains(t, run(t, c, "MONITOR").Error, "does not work in Rilo", "also while there is no connection")
	require.Equal(t, "The server sent an invalid reply.", run(t, c, "GET a").Error)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	require.Equal(t, "Statement cancelled after timeout.", c.Run(ctx, []string{"GET a"}, engine.NewPreview(1), false).Error)
}

func Test_Cancelled_SendsNothing(t *testing.T) {
	t.Parallel()
	c, _, err := redis.Connect(t.Context(), fakeServer(t, "+first\r\n"))
	require.NoError(t, err)
	defer c.Close(t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for range 100 {
		require.Equal(t, "Statement cancelled.", c.Run(ctx, []string{"DEL a"}, engine.NewPreview(1), false).Error)
	}
	require.Equal(t, "first", run(t, c, "PING").Results[0].Tag)
}
