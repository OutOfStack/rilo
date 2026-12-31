import test from 'node:test'
import assert from 'node:assert/strict'
import { EditorState } from '@codemirror/state'
import { engines } from '../src/engines.ts'
import { drafts, scanMongoDB, suggest } from '../src/mongodb.ts'
import { scope, split } from '../src/scope.ts'

test('every command is one statement, with or without semicolons', () => {
  const commands = [
    `{ find: "a", filter: { s: "} // ;", t: '\\'}' } }`,
    '{ // }\n  insert: "b", /* } */\n  documents: [{ x: 1 }]\n}',
    '{ ping: 1 }',
  ]
  for (const between of ['', ' ', ';', ' ; ', '\n\n', '\n// { drop: "a" }\n'])
    assert.deepEqual(split(commands.join(between), scanMongoDB), commands, between)
  const text = commands.join('\n\n') + '\n'
  const at = (pos: number) => {
    const r = scope(text, pos, pos, scanMongoDB)
    return r && text.slice(r.from, r.to)
  }
  assert.equal(at(0), commands[0])
  assert.equal(at(commands[0].length), commands[0])
  assert.equal(at(commands[0].length + 1), null)
  assert.equal(at(text.indexOf('documents')), commands[1])
  assert.equal(at(text.length), commands[2])
})

test('unfinished commands do not run, and shell methods stay whole for the error', () => {
  for (const text of ['{ find: "a"', '{ find: "a }', '{ find: 1 /* }', '  ', '// { ping: 1 }'])
    assert.equal(scope(text, 1, 1, scanMongoDB), null, text)
  const shell = 'db.items.find({\n a: 1 })'
  assert.deepEqual(split(shell + '\n{ ping: 1 }', scanMongoDB), [shell, '{ ping: 1 }'])
  assert.deepEqual(split('{ ping: 1 } { find: "a', scanMongoDB), ['{ ping: 1 }', '{ find: "a'])
})

const items = [
  { Schema: 'shop', Name: 'items', Kind: 'c', Columns: ['_id', 'name', 'unit price'] },
  { Schema: 'shop', Name: 'order-log', Kind: 'c', Columns: ['total'] },
  { Schema: 'shop', Name: 'names', Kind: 'v', Columns: ['name'] },
]
/** The text after accepting the suggestion called label, or all labels without one. */
function complete(text: string, label?: string) {
  const pos = text.indexOf('|')
  const doc = text.replace('|', '')
  const state = EditorState.create({ doc })
  const context = { state, pos, explicit: false } as Parameters<ReturnType<typeof suggest>>[0]
  const result = suggest(items)(context)
  assert.ok(!result || !('then' in result))
  if (!result) return null
  assert.equal(result.filter, /["']\|/.test(text) ? false : undefined)
  if (!label) return result.options.map((o) => o.displayLabel ?? o.label)
  const o = result.options.find((x) => (x.displayLabel ?? x.label) === label)
  assert.ok(o, label)
  return doc.slice(0, result.from) + (o.apply ?? o.label) + doc.slice(result.to ?? pos)
}

test('commands come first, then collections', () => {
  assert.equal(complete('{ f| }', 'find'), '{ find }')
  assert.equal(complete('{ "f|" }', 'find'), '{ "find" }')
  assert.equal(complete('{ explain: { f| } }', 'find'), '{ explain: { find } }')
  assert.deepEqual(complete('{ find: "|" }'), ['items', 'order-log', 'names'])
  assert.equal(complete('{ find: o| }', 'order-log'), '{ find: "order-log" }')
  assert.equal(complete("{ find: 'o|' }", 'order-log'), "{ find: 'order-log' }")
  const lookup = '{ aggregate: "items", pipeline: [{ $lookup: { from: "|" } }] }'
  assert.deepEqual(complete(lookup), ['items', 'order-log', 'names'])
  assert.ok(complete('{ find: "items", f| }')!.includes('filter'))
})

test('fields come from the collections that the command names', () => {
  const filter = '{ find: "items", filter: { u| } }'
  assert.deepEqual(complete(filter)!.slice(0, 4), ['_id', 'name', 'unit price', '$abs'])
  assert.equal(complete(filter, 'unit price'), '{ find: "items", filter: { "unit price" } }')
  assert.equal(
    complete('{ ping: 1 } ' + filter, 'name'),
    '{ ping: 1 } { find: "items", filter: { name } }',
  )
  assert.ok(!complete('{ find: "names", filter: { u| } }')!.includes('unit price'))
  const group = '{ aggregate: "items", pipeline: [{ $group: { _id: "$n|" } }] }'
  assert.deepEqual(complete(group), ['$_id', '$name', '$unit price'])
  assert.equal(complete(group, '$name'), group.replace('$n|', '$name'))
  assert.deepEqual(complete('{ aggregate: "items", pipeline: [{ $unset: ["n|"] }] }'), [
    '_id',
    'name',
    'unit price',
  ])
})

test('nothing is suggested in values, comments or outside a command', () => {
  for (const text of [
    '{ find: "items", filter: { name: "b|" } }',
    '{ find: "items" } // fi|',
    '{ find: "items", /* fi| */ }',
    '{ find: "items", limit: 5| }',
    '{ find: "items"| }',
    'db.f|',
    '{ | }',
  ])
    assert.equal(complete(text), null, text)
})

test('drafts that write match nothing', () => {
  const o = { ...items[0], Name: 'it"s' }
  const d = {
    Names: ['_id', 'name', 'unit price'],
    DDL: '{ "create": "it\\"s" }',
    Fields: [],
    Keys: null,
    Columns: [],
    Constraints: [],
    Indexes: [],
    Triggers: null,
  }
  const all = drafts(o, d)
  assert.deepEqual([...all.keys()], ['find', 'aggregate', 'create', 'insert', 'update', 'delete'])
  for (const [label, text] of all) assert.deepEqual(split(text, scanMongoDB), [text], label)
  assert.match(all.get('insert')!, /insert: "it\\"s"[^]*\{ name: null, "unit price": null \}/)
  for (const label of ['update', 'delete']) assert.match(all.get(label)!, /q: \{ \$expr: false \}/)
  assert.deepEqual([...drafts(items[2], d).keys()], ['find', 'aggregate', 'create'])
})

test('commands that can create a collection reload the list', () => {
  const { alters } = engines.mongodb
  for (const text of [
    '{ insert: "a", documents: [{}] }',
    '{ update: "a", updates: [{ q: {}, u: {}, upsert: true }] }',
    '{ aggregate: "a", pipeline: [{ $out: "b" }] }',
    '{ aggregate: "a", pipeline: [{ "$merge": "b" }] }',
  ])
    assert.match(text, alters)
  assert.doesNotMatch('{ find: "a", filter: { inserted: true } }', alters)
})
