import test from 'node:test'
import assert from 'node:assert/strict'
import { EditorState } from '@codemirror/state'
import { ensureSyntaxTree } from '@codemirror/language'
import { engines } from '../src/engines.ts'
import { kindOf } from '../src/complete.ts'
import { drafts, language, preview, scanRedis, suggest } from '../src/redis.ts'
import { scope, split } from '../src/scope.ts'

test('every line is one command, unless it ends inside quotes', () => {
  const commands = [
    'SET a "two\n# lines \\" \\\\"',
    "SET b 'it\\'s \\x'",
    'GET c;',
    'EVAL "return 1" 0',
  ]
  for (const between of ['\n', '\r\n', ' \n\n  ', '\n# DEL "a\n'])
    assert.deepEqual(split(commands.join(between), scanRedis), commands, between)
  const text = 'GET a  \n  # note\nSET b "\n\n"\n'
  const at = (pos: number) => {
    const r = scope(text, pos, pos, scanRedis)
    return r && text.slice(r.from, r.to)
  }
  assert.equal(at(0), 'GET a')
  assert.equal(at(7), 'GET a')
  assert.equal(at(12), null)
  assert.equal(at(text.indexOf('"') + 2), 'SET b "\n\n"')
  assert.deepEqual(split(' \n# only a comment', scanRedis), [])
  // The server would delete another key without the no-break space.
  assert.deepEqual(split('DEL a\u00a0 \n\u00a0', scanRedis), ['DEL a\u00a0', '\u00a0'])
})

test('a command with an open quote does not run', () => {
  for (const text of ['GET "a', "SET a it's fine\nDEL b", 'GET "a\\"', "GET 'a\\'"])
    assert.equal(scope(text, 1, 1, scanRedis), null, text)
  assert.deepEqual(split('PING\nGET "a\nDEL b', scanRedis), ['PING', 'GET "a\nDEL b'])
})

const key = (Name: string, Kind: string, Columns: string[] = []) => ({
  Schema: 'db0',
  Name,
  Kind,
  Columns,
})
const items = [
  key('user:1', 'hash', ['age', 'full name']),
  key('a b', 'list'),
  key('"\\xff"', 'string'),
  key('it\'s "x"', 'hash', ['f']),
]
/** The text after accepting the suggestion called label, or all labels without one. */
function complete(text: string, label?: string, explicit = false) {
  const pos = text.indexOf('|')
  const doc = text.slice(0, pos) + text.slice(pos + 1)
  const state = EditorState.create({ doc })
  const context = { state, pos, explicit } as Parameters<ReturnType<typeof suggest>>[0]
  const result = suggest(items)(context)
  assert.ok(!result || !('then' in result))
  if (!result) return null
  const name = (o: (typeof result.options)[0]) => o.displayLabel ?? o.label
  if (!label) return result.options.map(name)
  const o = result.options.find((x) => name(x) === label)
  assert.ok(o, label)
  return doc.slice(0, result.from) + (o.apply ?? o.label) + doc.slice(result.to ?? pos)
}

test('commands come first, then subcommands or keys', () => {
  assert.equal(complete('ge|', 'GET'), 'GET')
  assert.equal(complete('GET a\n  hg|\nGET b', 'HGETALL'), 'GET a\n  HGETALL\nGET b')
  assert.deepEqual(complete('config g|'), ['GET', 'RESETSTAT', 'REWRITE', 'SET'])
  const names = items.map((o) => o.Name)
  for (const text of ['get u|', 'DEL a u|', 'OBJECT ENCODING u|', 'XREAD COUNT 1 STREAMS u|'])
    assert.deepEqual(complete(text), names, text)
  assert.deepEqual(complete('GET |', undefined, true), names)
})

test('keys are quoted only if they need it', () => {
  assert.equal(complete('GET u|', 'user:1'), 'GET user:1')
  assert.equal(complete('GET u|', 'a b'), 'GET "a b"')
  assert.equal(complete('GET "|"', 'user:1'), 'GET "user:1"')
  assert.equal(complete('GET "a b|', 'a b'), 'GET "a b"')
  assert.equal(complete("GET 'a|'", 'a b'), 'GET "a b"')
  assert.equal(complete('GET u|', '"\\xff"'), 'GET "\\xff"')
  assert.equal(complete('GET "|"', '"\\xff"'), 'GET "\\xff"')
  assert.equal(complete('GET i|', 'it\'s "x"'), 'GET "it\'s \\"x\\""')
})

test('fields come from the hash that the command names', () => {
  for (const text of ['HGET user:1 a|', 'hmget "user:1" x a|', "HSET 'user:1' age 5 f|"])
    assert.deepEqual(complete(text), ['age', 'full name'], text)
  assert.equal(complete('HGET user:1 f|', 'full name'), 'HGET user:1 "full name"')
  assert.deepEqual(complete('HGET "it\'s \\"x\\"" a|'), ['f'])
})

test('nothing is suggested for values, comments and unknown keys', () => {
  for (const text of [
    'HSET user:1 age 5|',
    'HGET other a|',
    'SET user:1 a|',
    'GET "user:1"|',
    '# GE|',
    'PING u|',
    'XREAD COUNT u|',
    'GET |',
    '|',
  ])
    assert.equal(complete(text), null, text)
})

test('previews read at most 50 parts of a key', () => {
  for (const [o, text] of [
    [items[0], 'HRANDFIELD user:1 50 WITHVALUES'],
    [items[1], 'LRANGE "a b" 0 49'],
    [items[2], 'GET "\\xff"'],
    [key('z', 'zset'), 'ZRANGE z 0 49 WITHSCORES'],
    [key('other', 'MBbloom--'), 'TYPE other'],
  ] as const)
    assert.equal(preview(o), text)
  assert.equal(kindOf(items[0]), 'hash')
})

test('drafts that write do nothing until they are edited', () => {
  const d = {
    Names: ['age', 'full name'],
    DDL: '',
    Fields: [],
    Keys: null,
    Columns: [],
    Constraints: [],
    Indexes: [],
    Triggers: null,
  }
  const all = drafts(items[0], d)
  assert.deepEqual([...all.keys()], ['HRANDFIELD', 'TTL', 'HMGET', 'HSET', 'HDEL', 'EXPIRE', 'DEL'])
  assert.equal(all.get('HMGET'), 'HMGET user:1 age "full name"')
  for (const [label, text] of all) {
    const writes = engines.redis.alters.test(label)
    assert.equal(split(text, scanRedis).length, writes ? 0 : 1, label)
  }
  assert.ok(all.get('HSET')!.endsWith('\n# HSET user:1 age "value"'))
})

test('commands that can add or remove a key reload the list', () => {
  const { alters } = engines.redis
  for (const text of [
    'set a 1',
    'GET a\n  DEL a',
    'XGROUP CREATE s g $ MKSTREAM',
    'JSON.SET a $ 1',
  ])
    assert.match(text, alters, text)
  for (const text of ['GET set', 'SETTINGS', 'HGETALL a', 'CONFIG SET a 1'])
    assert.doesNotMatch(text, alters, text)
})

test('the editor highlights commands, texts over several lines and comments', () => {
  const doc = '# note\nset a "x\n# y" 5\nGET b'
  const state = EditorState.create({ doc, extensions: language })
  const found: string[] = []
  ensureSyntaxTree(state, doc.length)!.iterate({
    enter: (n) => void (n.node.firstChild ?? found.push(n.name + ' ' + doc.slice(n.from, n.to))),
  })
  assert.deepEqual(found, [
    'comment # note',
    'keyword set',
    'string "x',
    'string # y"',
    'number 5',
    'keyword GET',
  ])
})
