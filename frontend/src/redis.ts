import { StreamLanguage } from '@codemirror/language'
import type { engine } from './api'
import { kindOf, replaced } from './complete.ts'
import type { Source } from './complete.ts'
import type { Scan } from './scope.ts'

// The quotes of redis-cli. In single quotes, a backslash escapes only the quote.
const quoted = String.raw`"(?:[^"\\]|\\[^])*"|'(?:[^'\\]|\\'|\\(?!'))*'`
const TOKEN = new RegExp(String.raw`${quoted}|(?<open>["'])|[^"'\n]+`, 'y')
// Other spaces, such as a no-break space, belong to a name.
const SPACE = ' \t\r\n\v\f'
const GAP = /(?:[ \t\r\n\v\f]|#[^\n]*)*/y

/** A command ends with its line, unless the line ends inside quotes. Lines that start with # are comments. */
export const scanRedis: Scan = function* (text) {
  let pos = 0
  while (true) {
    GAP.lastIndex = pos
    const from = pos + GAP.exec(text)![0].length
    if (from === text.length) return
    pos = from
    while (pos < text.length && text[pos] !== '\n') {
      TOKEN.lastIndex = pos
      const match = TOKEN.exec(text)!
      if (match.groups!.open) {
        yield { from, to: text.length, end: text.length, closed: false }
        return
      }
      pos += match[0].length
    }
    let to = pos
    while (SPACE.includes(text[to - 1])) to--
    yield { from, to, end: pos, closed: true }
  }
}

const list = (names: string) => names.split(',').map((n) => n.trim().replace(/\s+/g, ' '))
const reading = list(`BITCOUNT, BITPOS, CLIENT INFO, CLIENT LIST, CLUSTER INFO, CLUSTER NODES,
  COMMAND DOCS, CONFIG GET, DBSIZE, DISCARD, DUMP, ECHO, EXEC, EXISTS, EXPIRETIME, FT.AGGREGATE,
  FT.INFO, FT.SEARCH, FT._LIST, FUNCTION LIST, GEODIST, GEOPOS, GEOSEARCH, GET, GETBIT, GETRANGE,
  HEXISTS, HGET, HGETALL, HKEYS, HLEN, HMGET, HRANDFIELD, HSCAN, HSTRLEN, HTTL, HVALS, INFO,
  ACL GETUSER, ACL LIST, ACL USERS, ACL WHOAMI, JSON.ARRLEN, JSON.GET, JSON.MGET, JSON.OBJKEYS,
  JSON.TYPE, KEYS, LATENCY DOCTOR, LATENCY LATEST, LCS, LINDEX, LLEN, LPOS, LRANGE, MEMORY DOCTOR,
  MEMORY STATS, MEMORY USAGE, MGET, MODULE LIST, MULTI, OBJECT ENCODING, OBJECT FREQ,
  OBJECT IDLETIME, PFCOUNT, PING, PTTL, PUBSUB CHANNELS, PUBSUB NUMSUB, RANDOMKEY, ROLE, SCAN,
  SCARD, SDIFF, SELECT, SINTER, SINTERCARD, SISMEMBER, SLOWLOG GET, SLOWLOG LEN, SMEMBERS,
  SMISMEMBER, SORT_RO, SRANDMEMBER, SSCAN, STRLEN, SUNION, TIME, TS.GET, TS.INFO, TS.RANGE,
  TS.REVRANGE, TTL, TYPE, UNWATCH, VCARD, VINFO, VSIM, WATCH, XINFO CONSUMERS, XINFO GROUPS,
  XINFO STREAM, XLEN, XPENDING, XRANGE, XREAD, XREVRANGE, ZCARD, ZCOUNT, ZDIFF, ZINTER, ZMSCORE,
  ZRANDMEMBER, ZRANGE, ZRANK, ZREVRANK, ZSCAN, ZSCORE, ZUNION`)
const writing = list(`APPEND, BITFIELD, BITOP, BLMOVE, BLMPOP, BLPOP, BRPOP, BZMPOP, BZPOPMAX,
  BZPOPMIN, COPY, DECR, DECRBY, DEL, EVAL, EVALSHA, EXPIRE, EXPIREAT, FCALL, FLUSHALL, FLUSHDB,
  GEOADD, GEOSEARCHSTORE, GETDEL, GETEX, GETSET, HDEL, HEXPIRE, HINCRBY, HINCRBYFLOAT, HMSET,
  HPERSIST, HSET, HSETNX, INCR, INCRBY, INCRBYFLOAT, JSON.ARRAPPEND, JSON.DEL, JSON.MERGE,
  JSON.NUMINCRBY, JSON.SET, LINSERT, LMOVE, LMPOP, LPOP, LPUSH, LPUSHX, LREM, LSET, LTRIM, MOVE,
  MSET, MSETNX, PERSIST, PEXPIRE, PFADD, PFMERGE, PSETEX, RENAME, RENAMENX, RESTORE, RPOP,
  RPOPLPUSH, RPUSH, RPUSHX, SADD, SDIFFSTORE, SET, SETBIT, SETEX, SETNX, SETRANGE, SINTERSTORE,
  SMOVE, SORT, SPOP, SREM, SUNIONSTORE, SWAPDB, TS.ADD, TS.CREATE, TS.DEL, UNLINK, VADD, VREM,
  XACK, XADD, XAUTOCLAIM, XCLAIM, XDEL, XGROUP CREATE, XGROUP DESTROY, XREADGROUP, XTRIM, ZADD,
  ZDIFFSTORE, ZINCRBY, ZINTERSTORE, ZMPOP, ZPOPMAX, ZPOPMIN, ZRANGESTORE, ZREM, ZREMRANGEBYRANK,
  ZREMRANGEBYSCORE, ZUNIONSTORE`)
const other = list(`CLIENT KILL, CONFIG RESETSTAT, CONFIG REWRITE, CONFIG SET, FT.CREATE,
  FT.DROPINDEX, FUNCTION DELETE, FUNCTION LOAD, PUBLISH, SCRIPT FLUSH, SCRIPT LOAD, SLOWLOG RESET`)

/** Commands, each with its subcommands. */
const commands = new Map<string, string[]>()
for (const name of [...reading, ...writing, ...other]) {
  const [command, sub] = name.split(' ')
  commands.set(command, [...(commands.get(command) ?? []), ...(sub ? [sub] : [])])
}

export const alters = new RegExp(
  String.raw`^\s*(${writing.join('|').replaceAll('.', '\\.')})\b`,
  'im',
)

const keyless = new Set(
  list(`DBSIZE, DISCARD, ECHO, EVAL, EVALSHA, EXEC, FCALL, FLUSHALL, FLUSHDB, FT._LIST,
  FT.AGGREGATE, FT.CREATE, FT.DROPINDEX, FT.INFO, FT.SEARCH, INFO, KEYS, MULTI, PING, PUBLISH,
  RANDOMKEY, ROLE, SCAN, SELECT, SWAPDB, TIME, UNWATCH`),
)
const onlyKeys = new Set(
  list(`BITOP, BLPOP, BRPOP, COPY, DEL, EXISTS, JSON.MGET, LCS, LMOVE, MGET, PFCOUNT, PFMERGE, RENAME,
  RENAMENX, SDIFF, SDIFFSTORE, SINTER, SINTERSTORE, SMOVE, SUNION, SUNIONSTORE, UNLINK, WATCH, ZDIFF,
  ZINTER, ZUNION`),
)
// These take a value after each field.
const withValues = new Set(list('HSET, HMSET, HSETNX, HINCRBY, HINCRBYFLOAT'))

/** Highlights commands, texts, numbers and comments. */
export const language = StreamLanguage.define<{
  quote: string
  first: boolean
}>({
  name: 'redis',
  startState: () => ({ quote: '', first: true }),
  token(stream, state) {
    if (!state.quote) {
      if (stream.sol()) state.first = true
      if (stream.eatSpace()) return null
      if (state.first && stream.match(/^#.*/)) return 'comment'
      if (!/["']/.test(stream.peek()!)) {
        const word = stream.match(/^[^\s"']+/) as RegExpMatchArray
        const { first } = state
        state.first = false
        return first ? 'keyword' : /^-?\d+(\.\d+)?$/.test(word[0]) ? 'number' : null
      }
      state.quote = stream.next()!
      state.first = false
    }
    for (let c = stream.next(); c; c = stream.next()) {
      if (c === '\\' && (state.quote === '"' || stream.peek() === "'")) stream.next()
      else if (c === state.quote) {
        state.quote = ''
        break
      }
    }
    return 'string'
  },
  languageData: { commentTokens: { line: '#' } },
})

// The backend already quotes names with binary data or control characters.
const inQuotes = (name: string) => (name.startsWith('"') ? name : JSON.stringify(name))
const written = (name: string) => (/^[^\s"']+$/.test(name) ? name : inQuotes(name))

// Like quoted, but text that is still being typed counts too.
const ARGUMENT = /(?:"(?:[^"\\]|\\[^])*"?|'(?:[^'\\]|\\'|\\(?!'))*'?|[^\s"'])+/g

/** Suggests commands, their subcommands, the listed keys and the fields of a hash. */
export function suggest(items: engine.Relation[]): Source {
  const option = (label: string, type: string, detail = '') => ({
    label,
    type,
    detail,
  })
  const names = [...commands.keys()].map((c) => option(c, 'keyword'))
  const keys = items.filter((o) => o.Kind).map((o) => option(o.Name, 'class', kindOf(o)))

  function candidates(words: string[]) {
    const at = words.length
    if (!at) return names
    const name = words[0].toUpperCase()
    const subcommands = commands.get(name) ?? []
    if (subcommands.length) {
      if (at === 1) return subcommands.map((s) => option(s, 'keyword', name))
      return at === 2 && /^(OBJECT|MEMORY|XINFO|XGROUP)$/.test(name) ? keys : []
    }
    if (name === 'XREAD' || name === 'XREADGROUP')
      return words.some((w) => w.toUpperCase() === 'STREAMS') ? keys : []
    if (keyless.has(name)) return []
    if (at === 1 || onlyKeys.has(name)) return keys
    if (!name.startsWith('H') || (withValues.has(name) && at % 2)) return []
    const key = words[1]
    const hash = items.find(
      (o) => o.Kind && [o.Name, inQuotes(o.Name), `'${o.Name}'`].includes(key),
    )
    return (hash?.Columns ?? []).map((f) => option(f, 'property', hash!.Name))
  }

  return ({ state, pos, explicit }) => {
    const doc = state.doc.toString()
    let from = pos
    for (const s of scanRedis(doc)) {
      if (s.from > pos) break
      if (s.end >= pos) from = s.from
    }
    const line = state.doc.lineAt(pos)
    // Text that belongs to no command is a comment.
    if (from === pos && state.sliceDoc(line.from, pos).trim()) return null
    const text = doc.slice(from, pos)
    const words: string[] = text.match(ARGUMENT) ?? []
    const partial = words.length && text.endsWith(words.at(-1)!) ? words.pop()! : ''
    if (!partial && !explicit) return null
    const mark = /^["']/.exec(partial)?.[0] ?? ''
    // The text is finished once its closing quote is typed.
    if (/["']/.test(partial.slice(1))) return null
    const options = candidates(words)
    if (!options.length) return null
    return {
      ...replaced(doc, pos, partial, /^[^\s"']*$/),
      options: options.map((o) =>
        mark
          ? {
              ...o,
              label: o.label.startsWith('"') ? o.label : mark + o.label + mark,
              displayLabel: o.label,
              apply: inQuotes(o.label),
            }
          : { ...o, apply: written(o.label) },
      ),
    }
  }
}

/** Shows the value of a key, or up to 50 parts of a larger one. */
export function preview(o: engine.Relation) {
  const key = written(o.Name)
  switch (o.Kind) {
    case 'string':
      return 'GET ' + key
    case 'hash':
      // A smaller hash comes whole. Reading a huge one with HGETALL would block the server.
      return `HRANDFIELD ${key} 50 WITHVALUES`
    case 'list':
      return `LRANGE ${key} 0 49`
    case 'set':
      return `SRANDMEMBER ${key} 50`
    case 'zset':
      return `ZRANGE ${key} 0 49 WITHSCORES`
    case 'stream':
      return `XREVRANGE ${key} + - COUNT 50`
    case 'ReJSON-RL':
      return 'JSON.GET ' + key
    case 'TSDB-TYPE':
      return `TS.REVRANGE ${key} - + COUNT 50`
    case 'vectorset':
      return 'VINFO ' + key
    default:
      return 'TYPE ' + key
  }
}

/** Labelled commands. Those that write are comments until the user edits them. */
export function drafts(o: engine.Relation, d: engine.Details) {
  const key = written(o.Name)
  const fields = (d.Names ?? []).map(written)
  const field = fields[0] ?? 'field'
  const reads = [preview(o), 'TTL ' + key]
  if (fields.length) reads.push(`HMGET ${key} ${fields.join(' ')}`)
  const changes: Record<string, string[]> = {
    string: [`SET ${key} "value" KEEPTTL`],
    hash: [`HSET ${key} ${field} "value"`, `HDEL ${key} ${field}`],
    list: [`RPUSH ${key} "value"`, `LPOP ${key}`],
    set: [`SADD ${key} "member"`, `SREM ${key} "member"`],
    zset: [`ZADD ${key} 1 "member"`, `ZREM ${key} "member"`],
    stream: [`XADD ${key} * field "value"`],
    'ReJSON-RL': [`JSON.SET ${key} $ '{}'`],
  }
  const command = (text: string) => text.split(' ')[0]
  return new Map([
    ...reads.map((text): [string, string] => [command(text), text]),
    ...[...(changes[o.Kind] ?? []), `EXPIRE ${key} 3600`, 'DEL ' + key].map(
      (text): [string, string] => [
        command(text),
        '# This writes. Check it, then remove the # from the next line to run it.\n# ' + text,
      ],
    ),
  ])
}
