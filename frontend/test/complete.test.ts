import test from 'node:test'
import assert from 'node:assert/strict'
import { EditorState } from '@codemirror/state'
import { PostgreSQL, SQLite, sql } from '@codemirror/lang-sql'
import type { SQLDialect } from '@codemirror/lang-sql'
import { relations } from '../src/complete.ts'

const items = [
  { Schema: 'public', Name: 'items', Kind: 'r', Columns: ['id', 'name', 'Unit Price'] },
  { Schema: 'public', Name: 'order', Kind: 'r', Columns: ['total'] },
  { Schema: 'public', Name: 'Big "one"', Kind: 'v', Columns: ['big'] },
  { Schema: 'public', Name: 'a.b', Kind: 'r', Columns: [] },
  { Schema: 'billing', Name: 'items', Kind: 'm', Columns: ['amount'] },
  { Schema: 'billing', Name: 'customers', Kind: 'r', Columns: ['email'] },
  { Schema: 'Empty', Name: '', Kind: '', Columns: null },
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

test('nothing is suggested in empty space, text or comments', () => {
  for (const text of ['SELECT * FROM |', "SELECT 'it|", '-- it|', "SELECT 'items.|'"])
    assert.equal(inserts(text), null, text)
})
