import test from 'node:test'
import assert from 'node:assert/strict'
import { engines } from '../src/engines.ts'

const insert = (engine: string, Type: string, values: (string | null)[], query = '') =>
  engines[engine].insert!(
    [{ Name: 'a "b"', Type }],
    values.map((v) => [v]),
    query,
  )

test('rows copied as INSERT keep their values', () => {
  assert.equal(
    insert('', 'int4', ['1', '-2', null]),
    'INSERT INTO table_name ("a ""b""") VALUES\n  (1),\n  (-2),\n  (NULL);',
  )
  for (const [engine, type, value, written] of [
    ['', 'text', '1', "'1'"],
    ['', 'text', "it's \\n", "'it''s \\n'"],
    ['', 'float8', 'NaN', "'NaN'"],
    ['', 'float8', '1e-07', '1e-07'],
    ['', 'int4[]', '{1,2}', "'{1,2}'"],
    ['', 'bytea', '\\x00ff', "'\\x00ff'"],
    ['sqlite', 'blob', "X'00FF'", "X'00FF'"],
    ['sqlite', 'text', "X'00FF'", "'X''00FF'''"],
    ['sqlite', 'integer', '1; DROP', "'1; DROP'"],
    ['clickhouse', 'String', "it's \\n", "'it''s \\\\n'"],
    ['clickhouse', 'Nullable(UInt64)', '18446744073709551615', '18446744073709551615'],
  ])
    assert.ok(insert(engine, type, [value]).endsWith(`  (${written});`), type + ' ' + value)
  assert.equal(engines.mongodb.insert, undefined)
})

test('INSERT names the table only if the query returned whole rows of one', () => {
  const table = (query: string) => insert('', 'text', [], query).slice(12).split(' (')[0]
  for (const [query, name] of [
    ['SELECT * FROM items', 'items'],
    ['select *\nfrom "my schema"."a ""b""" LIMIT 50;', '"my schema"."a ""b"""'],
    ['SELECT * FROM s.items WHERE id = 1 ORDER BY id', 's.items'],
    ['SELECT * FROM items WHERE a UNION ALL SELECT * FROM old', 'table_name'],
    ['SELECT * FROM items WHERE a\nexcept SELECT * FROM old', 'table_name'],
    ['SELECT * FROM items i', 'table_name'],
    ['SELECT * FROM items, other', 'table_name'],
    ['SELECT * FROM items JOIN other USING (id)', 'table_name'],
    ['SELECT id FROM items', 'table_name'],
    ['SELECT * FROM generate_series(1, 2)', 'table_name'],
    ['SELECT * FROM ' + 'a'.repeat(5000) + ' x', 'table_name'],
  ])
    assert.equal(table(query), name, query.slice(0, 50))
})
