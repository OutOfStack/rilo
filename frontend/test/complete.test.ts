import test from 'node:test'
import assert from 'node:assert/strict'
import { EditorState } from '@codemirror/state'
import { Cassandra, PostgreSQL, SQLite, sql } from '@codemirror/lang-sql'
import type { SQLDialect } from '@codemirror/lang-sql'
import { ClickHouse, keyword } from '../src/clickhouse.ts'
import { quote, relations } from '../src/complete.ts'
import { Vertica } from '../src/vertica.ts'

const items = [
  { Schema: 'public', Name: 'items', Kind: 'r', Columns: ['id', 'name', 'Unit Price'] },
  { Schema: 'public', Name: 'order', Kind: 'r', Columns: ['total'] },
  { Schema: 'public', Name: 'Big "one"', Kind: 'v', Columns: ['big'] },
  { Schema: 'public', Name: 'a.b', Kind: 'r', Columns: [] },
  { Schema: 'billing', Name: 'items', Kind: 'm', Columns: ['amount'] },
  { Schema: 'billing', Name: 'customers', Kind: 'r', Columns: ['email'] },
  { Schema: 'Empty', Name: '', Kind: '', Columns: null },
  // These are listed, but a query cannot select from them.
  { Schema: 'public', Name: 'add(a integer)', Kind: 'function', Columns: [] },
  { Schema: 'public', Name: 'items_id_seq', Kind: 'sequence', Columns: [] },
  { Schema: 'public', Name: 'mood', Kind: 'type', Columns: [] },
]
/** What each suggestion at the | would insert, or null without suggestions. */
function inserts(text: string, dialect: SQLDialect = PostgreSQL, list = items) {
  const pos = text.indexOf('|')
  const state = EditorState.create({ doc: text.replace('|', ''), extensions: sql({ dialect }) })
  const context = { state, pos, explicit: false } as Parameters<ReturnType<typeof relations>>[0]
  const result = relations(list, 'public', dialect)(context)
  assert.ok(!result || !('then' in result))
  return result && result.options.map((o) => o.apply).sort()
}
/** The text after accepting the suggestion called label. */
function accept(text: string, label: string) {
  const pos = text.indexOf('|')
  const doc = text.replace('|', '')
  const state = EditorState.create({ doc, extensions: sql({ dialect: PostgreSQL }) })
  const context = { state, pos, explicit: false } as Parameters<ReturnType<typeof relations>>[0]
  const result = relations(items, 'public', PostgreSQL)(context)
  assert.ok(result && !('then' in result))
  const o = result.options.find((x) => (x.displayLabel ?? x.label) === label)!
  return doc.slice(0, result.from) + String(o.apply) + doc.slice(result.to ?? pos)
}
const tables = [
  '"Big ""one"""',
  '"Empty"',
  '"a.b"',
  '"order"',
  'billing',
  'billing.customers',
  'billing.items',
  'items',
  'public',
]
const columns = ['"Unit Price"', 'id', 'name']
const without = (text: string) => inserts(text)!.filter((o) => !tables.includes(o as string))

test('tables of every schema are suggested, quoted only where needed', () => {
  assert.deepEqual(inserts('SELECT * FROM i|'), tables)
  const list = [{ Schema: 'public', Name: 'Album', Kind: 'r', Columns: ['Title'] }]
  assert.deepEqual(inserts('SELECT * FROM a|', SQLite, list), ['Album', 'public'])
  assert.deepEqual(inserts('SELECT x.| FROM ALBUM x', SQLite, list), ['Title'])
})

test('a dot limits suggestions to that schema, table or alias', () => {
  assert.deepEqual(inserts('SELECT * FROM billing.|'), ['customers', 'items'])
  assert.deepEqual(inserts('SELECT * FROM billing.it|'), ['customers', 'items'])
  assert.equal(inserts('SELECT * FROM missing.|'), null)
  assert.deepEqual(inserts('SELECT * FROM items WHERE items.|'), columns)
  assert.deepEqual(inserts('SELECT * FROM billing.items WHERE items.|'), ['amount'])
  assert.deepEqual(inserts('SELECT items.| FROM billing.items'), ['amount'])
  assert.deepEqual(inserts('SELECT billing.items.| FROM billing.items'), ['amount'])
  assert.deepEqual(inserts('SELECT "order".| FROM "order"'), ['total'])
})

test('aliases work before and after the cursor, in any case, and when they are keywords', () => {
  assert.deepEqual(inserts('SELECT x.| FROM items x'), columns)
  assert.deepEqual(inserts('SELECT * FROM ITEMS AS X WHERE x.i|'), columns)
  assert.deepEqual(inserts('SELECT * FROM billing.customers c WHERE c.|'), ['email'])
  assert.deepEqual(inserts('SELECT * FROM items i JOIN billing.items b ON b.|'), ['amount'])
  assert.deepEqual(inserts('SELECT (SELECT c.| FROM billing.customers c)'), ['email'])
  assert.deepEqual(inserts('SELECT * FROM "order" o WHERE "x" = o.|'), ['total'])
})

test('columns come from the tables of this statement only', () => {
  assert.deepEqual(without('SELECT n| FROM items'), columns)
  assert.deepEqual(without('UPDATE items SET n|'), columns)
  assert.deepEqual(without('INSERT INTO items (n|'), columns)
  assert.deepEqual(without('SELECT 1 FROM items i WHERE n|'), [...columns, 'i'].sort())
  assert.deepEqual(without('SELECT 1 FROM items; SELECT n|'), [])
  assert.deepEqual(without('SELECT * FROM items JOIN i|'), [])
  assert.deepEqual(without('SELECT customers, n| FROM items'), columns)
  assert.deepEqual(without('INSERT INTO items (customers, n|'), columns)
  assert.deepEqual(without('SELECT n| FROM -- all\n /* of */ items'), columns)
  for (const text of [
    'SELECT substring(customers FROM customers), n| FROM items',
    'SELECT n| FROM items WHERE name IS DISTINCT FROM customers',
  ])
    assert.deepEqual(without(text), columns, text)
  assert.deepEqual(
    without('SELECT n| FROM items JOIN "order" USING (customers)'),
    [...columns, 'total'].sort(),
  )
  const update = 'UPDATE items SET name = c.| FROM billing.customers AS c'
  assert.deepEqual(inserts(update), ['email'])
  assert.deepEqual(inserts('WITH u AS (' + update + ') SELECT 1'), ['email'])
  const joined = 'FROM (items i JOIN billing.customers c ON i.id = c.id)'
  assert.deepEqual(inserts('SELECT i.| ' + joined), columns)
  assert.deepEqual(inserts('SELECT c.| ' + joined), ['email'])
  assert.deepEqual(without('SELECT n| FROM "order" a, billing.customers AS b'), [
    'a',
    'b',
    'email',
    'total',
  ])
})

test('an open quote keeps the name quoted', () => {
  assert.equal(accept('SELECT "U|" FROM items', 'Unit Price'), 'SELECT "Unit Price" FROM items')
  assert.equal(accept('SELECT * FROM "c|"', 'customers'), 'SELECT * FROM billing."customers"')
  assert.equal(accept('SELECT * FROM billing.c|;', 'customers'), 'SELECT * FROM billing.customers;')
  assert.equal(inserts('SELECT "Unit Price"| FROM items'), null)
  assert.deepEqual(inserts('SELECT * FROM billing."i|"'), ['"customers"', '"items"'])
})

test('Vertica names ignore case and need quotes for its own reserved words', () => {
  const list = [
    { Schema: 'public', Name: 'Orders', Kind: 'r', Columns: ['Id', 'number', 'Unit Price'] },
    { Schema: 'Shop', Name: 'match', Kind: 'v', Columns: ['total'] },
  ]
  const suggest = (text: string) => inserts(text, Vertica, list)
  const columns = ['"Unit Price"', '"number"', 'Id']
  assert.deepEqual(suggest('SELECT * FROM o|'), ['Orders', 'Shop', 'Shop."match"', 'public'])
  assert.deepEqual(suggest('SELECT x.| FROM PUBLIC.orders x'), columns)
  assert.deepEqual(suggest('SELECT x.| FROM "ORDERS" AS x'), columns)
  assert.deepEqual(suggest('SELECT * FROM SHOP.|'), ['"match"'])
  // These words follow a table and are not its alias.
  for (const text of ['TIMESERIES ts', 'MINUS SELECT', 'WHERE']) {
    const options = suggest(`SELECT n| FROM Orders ${text}`)!
    assert.ok(!options.includes(text.split(' ')[0].toLowerCase()), text)
    assert.ok(options.includes('Id'), text)
  }
  assert.ok(suggest('UPDATE Orders SET n|')!.includes('Id'))
})

test('ClickHouse names keep their case and can stand in backticks', () => {
  const list = [
    { Schema: 'public', Name: 'Events', Kind: 'r', Columns: ['userId', 'a\\b', 'final'] },
    { Schema: 'public', Name: 'events', Kind: 'r', Columns: ['id'] },
  ]
  const suggest = (text: string) => inserts(text, ClickHouse, list)
  const columns = ['"a\\\\b"', '"final"', 'userId']
  assert.deepEqual(suggest('SELECT * FROM e|'), ['Events', 'events', 'public'])
  assert.deepEqual(suggest('SELECT x.| FROM Events x'), columns)
  assert.deepEqual(suggest('SELECT x.| FROM events x'), ['id'])
  assert.equal(suggest('SELECT x.| FROM EVENTS x'), null)
  assert.deepEqual(suggest('SELECT `Events`.| FROM `public`.`Events`'), columns)
  assert.deepEqual(suggest('SELECT `u|` FROM Events')!.slice(0, 2), ['`Events`', '`a\\\\b`'])
  // These words follow a table and are not its alias.
  for (const text of [
    'FINAL',
    'PREWHERE id',
    'SAMPLE 0.1',
    'GLOBAL JOIN public p ON 1',
    'SETTINGS',
  ])
    assert.ok(!suggest(`SELECT i| FROM events ${text}`)!.includes(text.split(' ')[0].toLowerCase()))
  assert.equal(quote('it\\"s', true), '"it\\\\""s"')
  assert.equal(keyword('uint64', 'type').label, 'UInt64')
})

test('CQL has neither aliases nor names of a table before a column', () => {
  const list = [
    { Schema: 'public', Name: 'events', Kind: 'r', Columns: ['id', 'userId', '_ts', 'key', 'token'] },
    { Schema: 'public', Name: 'default', Kind: 'r', Columns: [] },
    { Schema: 'Shop', Name: 'orders', Kind: 'm', Columns: ['total'] },
  ]
  const suggest = (text: string) => inserts(text, Cassandra, list)
  const names = ['"Shop"', '"Shop".orders', '"default"', 'events', 'public']
  const fields = ['"_ts"', '"token"', '"userId"', 'id', 'key']
  assert.deepEqual(suggest('SELECT * FROM e|'), names)
  assert.deepEqual(suggest('SELECT * FROM "Shop".o|'), ['orders'])
  assert.equal(suggest('SELECT * FROM shop.o|'), null)
  for (const text of [
    'SELECT i| FROM events',
    'SELECT i| FROM PUBLIC.EVENTS PER PARTITION LIMIT 1',
    'SELECT * FROM events WHERE i|',
    'INSERT INTO events (i|',
    'UPDATE events USING TTL 5 SET i|',
    'BEGIN BATCH DELETE FROM events WHERE i|',
  ])
    assert.deepEqual(suggest(text), [...names, ...fields].sort(), text)
  assert.equal(suggest('SELECT events.| FROM events'), null)
  assert.equal(suggest('SELECT x.| FROM events x'), null)
  assert.ok(suggest('SELECT "u|" FROM events')!.includes('"userId"'))
})

test('nothing is suggested in empty space, text or comments', () => {
  for (const text of ['SELECT * FROM |', "SELECT 'it|", '-- it|', "SELECT 'items.|'"])
    assert.equal(inserts(text), null, text)
})
