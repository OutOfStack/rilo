package redis

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	errQuote = errors.New("a quote is not closed, or text follows it without a space")
	errEmpty = errors.New("the command is empty")
)

// parse splits a command into its arguments by the rules of redis-cli. Text in quotes can span lines.
func parse(text string) ([]string, error) {
	var args []string
	space := func(i int) bool { return i >= len(text) || strings.IndexByte(" \t\r\n\v\f", text[i]) >= 0 }
	for i := 0; ; {
		for i < len(text) && space(i) {
			i++
		}
		if i == len(text) {
			break
		}
		var arg []byte
		for !space(i) {
			c := text[i]
			i++
			if c != '"' && c != '\'' {
				arg = append(arg, c)
				continue
			}
			for {
				if i >= len(text) {
					return nil, errQuote
				}
				if text[i] == c {
					i++
					break
				}
				var size int
				arg, size = unescape(arg, text[i:], c)
				i += size
			}
			if !space(i) {
				return nil, errQuote
			}
		}
		args = append(args, string(arg))
	}
	if len(args) == 0 {
		return nil, errEmpty
	}
	return args, nil
}

var escapes = map[byte]byte{'n': '\n', 'r': '\r', 't': '\t', 'b': '\b', 'a': '\a'}

// unescape appends the first character of text and returns how many bytes it took.
func unescape(arg []byte, text string, quote byte) ([]byte, int) {
	if text[0] != '\\' || len(text) < 2 || quote == '\'' && text[1] != '\'' {
		return append(arg, text[0]), 1
	}
	if text[1] == 'x' && len(text) >= 4 {
		if n, err := strconv.ParseUint(text[2:4], 16, 8); err == nil {
			return append(arg, byte(n)), 4
		}
	}
	if c, ok := escapes[text[1]]; ok {
		return append(arg, c), 2
	}
	return append(arg, text[1]), 2
}

// quote writes any bytes the way redis-cli does. parse reads them back.
func quote(s string) string {
	b := []byte{'"'}
	for i := range len(s) {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c == '\n':
			b = append(b, `\n`...)
		case c == '\r':
			b = append(b, `\r`...)
		case c == '\t':
			b = append(b, `\t`...)
		case c < ' ' || c > '~':
			const digits = "0123456789abcdef"
			b = append(b, '\\', 'x', digits[c>>4], digits[c&15])
		default:
			b = append(b, c)
		}
	}
	return string(append(b, '"'))
}

func control(r rune) bool { return r < ' ' || r == 0x7f }

// printable returns a value as it is, or quoted if it holds binary data.
func printable(s string) string {
	binary := func(r rune) bool { return control(r) && !strings.ContainsRune("\t\n\r", r) }
	if utf8.ValidString(s) && !strings.ContainsFunc(s, binary) {
		return s
	}
	return quote(s)
}

// nameOf returns the name of a key or field for the object list. A name that starts with a quote is always quoted.
func nameOf(key string) string {
	if key != "" && utf8.ValidString(key) && !strings.HasPrefix(key, `"`) && !strings.ContainsFunc(key, control) {
		return key
	}
	return quote(key)
}

// keyOf is the reverse of nameOf.
func keyOf(name string) string {
	if strings.HasPrefix(name, `"`) {
		if args, err := parse(name); err == nil && len(args) == 1 {
			return args[0]
		}
	}
	return name
}

// command splits one of Rilo's own commands and replaces each ? with the next argument.
func command(fixed string, args ...string) []string {
	words := strings.Fields(fixed)
	for i, word := range words {
		if word == "?" {
			words[i], args = args[0], args[1:]
		}
	}
	return words
}

// set reads names of one or two words, separated by commas.
func set(list string) map[string]bool {
	names := make(map[string]bool)
	for name := range strings.SplitSeq(list, ",") {
		names[strings.Join(strings.Fields(name), " ")] = true
	}
	return names
}

// Commands that only read. Others may write, also those that a newer server or a module adds. The flags that the
// server reports cannot replace this list. They call FT.CONFIG and CF.COMPACT reads, which change settings and data.
// Scripts are missing, because even EVAL_RO can run commands such as SLOWLOG RESET.
var reads = set(`PING, ECHO, TIME, SELECT, READONLY, READWRITE, INFO, DBSIZE, LASTSAVE, ROLE, LOLWUT,
 MULTI, EXEC, DISCARD, WATCH, UNWATCH,
 KEYS, SCAN, RANDOMKEY, EXISTS, TYPE, TTL, PTTL, EXPIRETIME, PEXPIRETIME, DUMP, SORT_RO, DIGEST,
 GET, MGET, GETRANGE, SUBSTR, STRLEN, LCS, GETBIT, BITCOUNT, BITPOS, BITRANGEINTARRAY, BITFIELD_RO, PFCOUNT,
 HGET, HMGET, HGETALL, HKEYS, HVALS, HLEN, HEXISTS, HSTRLEN, HSCAN, HRANDFIELD, HTTL, HPTTL, HEXPIRETIME, HPEXPIRETIME,
 LRANGE, LINDEX, LLEN, LPOS,
 ARCOUNT, ARGET, ARGETRANGE, ARGREP, ARINFO, ARLASTITEMS, ARLEN, ARMGET, ARNEXT, AROP, ARSCAN,
 SMEMBERS, SCARD, SISMEMBER, SMISMEMBER, SRANDMEMBER, SSCAN, SINTER, SINTERCARD, SUNION, SUNIONCARD, SDIFF, SDIFFCARD,
 STTL, SPTTL, SEXPIRETIME, SPEXPIRETIME,
 ZRANGE, ZRANGEBYSCORE, ZRANGEBYLEX, ZREVRANGE, ZREVRANGEBYSCORE, ZREVRANGEBYLEX, ZCARD, ZCOUNT, ZLEXCOUNT, ZSCORE, ZMSCORE,
 ZRANK, ZREVRANK, ZRANDMEMBER, ZSCAN, ZINTER, ZINTERCARD, ZUNION, ZDIFF,
 GEODIST, GEOHASH, GEOPOS, GEOSEARCH, GEORADIUS_RO, GEORADIUSBYMEMBER_RO,
 XRANGE, XREVRANGE, XLEN, XREAD, XPENDING, XINFO STREAM, XINFO GROUPS, XINFO CONSUMERS, XINFO HELP,
 VCARD, VDIM, VEMB, VGETATTR, VINFO, VISMEMBER, VLINKS, VRANDMEMBER, VRANGE, VSIM,
 JSON.GET, JSON.MGET, JSON.TYPE, JSON.STRLEN, JSON.ARRLEN, JSON.ARRINDEX, JSON.OBJLEN, JSON.OBJKEYS, JSON.RESP,
 FT.SEARCH, FT.AGGREGATE, FT.HYBRID, FT.INFO, FT._LIST, FT.EXPLAIN, FT.EXPLAINCLI, FT.PROFILE, FT.TAGVALS, FT.SPELLCHECK, FT.SYNDUMP, FT.DICTDUMP,
 FT.GET, FT.MGET, FT.ALIASLIST, FT.SUGGET, FT.SUGLEN,
 TS.GET, TS.MGET, TS.RANGE, TS.REVRANGE, TS.MRANGE, TS.MREVRANGE, TS.NRANGE, TS.NREVRANGE, TS.READ, TS.INFO, TS.QUERYINDEX, TS.QUERYLABELS,
 BF.EXISTS, BF.MEXISTS, BF.INFO, BF.CARD, BF.SCANDUMP, CF.EXISTS, CF.MEXISTS, CF.COUNT, CF.INFO, CF.SCANDUMP, CMS.QUERY, CMS.INFO, TOPK.QUERY, TOPK.COUNT, TOPK.LIST, TOPK.INFO,
 TDIGEST.QUANTILE, TDIGEST.CDF, TDIGEST.MIN, TDIGEST.MAX, TDIGEST.INFO, TDIGEST.RANK, TDIGEST.REVRANK, TDIGEST.BYRANK, TDIGEST.BYREVRANK, TDIGEST.TRIMMED_MEAN,
 OBJECT ENCODING, OBJECT FREQ, OBJECT IDLETIME, OBJECT REFCOUNT, OBJECT HELP,
 MEMORY USAGE, MEMORY STATS, MEMORY DOCTOR, MEMORY MALLOC-STATS, MEMORY HELP,
 CLIENT LIST, CLIENT INFO, CLIENT ID, CLIENT GETNAME, CLIENT TRACKINGINFO, CLIENT HELP,
 CONFIG GET, CONFIG HELP, ACL LIST, ACL USERS, ACL GETUSER, ACL WHOAMI, ACL CAT, ACL DRYRUN, ACL HELP,
 COMMAND, COMMAND COUNT, COMMAND DOCS, COMMAND INFO, COMMAND LIST, COMMAND GETKEYS, COMMAND GETKEYSANDFLAGS, COMMAND HELP,
 SLOWLOG GET, SLOWLOG LEN, SLOWLOG HELP, LATENCY LATEST, LATENCY HISTORY, LATENCY DOCTOR, LATENCY GRAPH, LATENCY HISTOGRAM, LATENCY HELP,
 CLUSTER INFO, CLUSTER NODES, CLUSTER SLOTS, CLUSTER SHARDS, CLUSTER MYID, CLUSTER KEYSLOT, CLUSTER COUNTKEYSINSLOT, CLUSTER GETKEYSINSLOT, CLUSTER HELP,
 PUBSUB CHANNELS, PUBSUB NUMSUB, PUBSUB NUMPAT, PUBSUB SHARDCHANNELS, PUBSUB SHARDNUMSUB, PUBSUB HELP,
 MODULE LIST, MODULE HELP, FUNCTION LIST, FUNCTION STATS, FUNCTION DUMP, FUNCTION HELP, SCRIPT EXISTS, SCRIPT HELP`)

// Commands that would leave the connection without one reply per command, or with another user or protocol.
var unusable = set(`SUBSCRIBE, PSUBSCRIBE, SSUBSCRIBE, UNSUBSCRIBE, PUNSUBSCRIBE, SUNSUBSCRIBE, MONITOR,
 SYNC, PSYNC, REPLCONF, HELLO, AUTH, RESET, QUIT, CLIENT REPLY, CLIENT TRACKING, CLIENT CACHING, SCRIPT DEBUG`)

// in looks up a command by its name, or by its first two words.
func in(names map[string]bool, args []string) bool {
	name := strings.ToUpper(args[0])
	// COMMAND itself reads, but its subcommands must be known too.
	if len(args) > 1 && (name == "COMMAND" || !names[name]) {
		name += " " + strings.ToUpper(args[1])
	}
	return names[name]
}
