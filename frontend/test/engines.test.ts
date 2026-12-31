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

test('Vertica inserts one row at a time', () => {
  const into = 'INSERT INTO shop.t ("a ""b""") VALUES\n  ('
  for (const [type, value, written] of [
    ['numeric', '1.50', '1.50'],
    ['float', 'NaN', "'NaN'"],
    ['varbinary', '\\000\\377\\\\A', "'\\000\\377\\\\A'"],
    ['interval day to second', '1 02:00', "'1 02:00'"],
    ['bool', 't', "'t'"],
  ])
    assert.equal(
      insert('vertica', type, [value, null], 'SELECT * FROM shop.t LIMIT 50'),
      into + written + ');\n' + into + 'NULL);',
    )
})

test('CQL inserts one row at a time and names the whole key', () => {
  for (const [type, value, written] of [
    ['text', "it's", "'it''s'"],
    ['timestamp', '2024-01-02 01:04:05.678+0000', "'2024-01-02 01:04:05.678+0000'"],
    ['uuid', '123e4567-e89b-12d3-a456-426614174000', '123e4567-e89b-12d3-a456-426614174000'],
    ['blob', '0x00ff', '0x00ff'],
    ['set<text>', "{'a'}", "{'a'}"],
    ['boolean', 'true', 'true'],
  ]) {
    const into = 'INSERT INTO ks.t ("a ""b""") VALUES\n  ('
    assert.equal(
      insert('cassandra', type, [value, null], 'SELECT * FROM ks.t WHERE id = 1 ALLOW FILTERING'),
      into + written + ');\n' + into + 'NULL);',
    )
  }

  const drafts = (Names: string[], Keys: string[], Kind = 'r', Fields: string[] = []) =>
    engines.scylladb.drafts(
      { Schema: 'ks', Name: 'T', Kind, Columns: [] },
      { Names, Keys, DDL: '', Fields, Columns: [], Constraints: [], Indexes: [], Triggers: null },
    )
  assert.deepEqual(
    [...drafts(['"a"', '"b"', '"c"', '"d"'], ['"a"', '"b"'])],
    [
      ['SELECT', 'SELECT * FROM "ks"."T" LIMIT 50;'],
      ['INSERT', 'INSERT INTO "ks"."T" ("a", "b", "c", "d")\nVALUES (?, ?, ?, ?);'],
      ['UPDATE', 'UPDATE "ks"."T"\nSET "c" = ?,\n    "d" = ?\nWHERE "a" = ? AND "b" = ?;'],
      ['DELETE', 'DELETE FROM "ks"."T"\nWHERE "a" = ? AND "b" = ?;'],
    ],
  )
  assert.deepEqual([...drafts(['"a"'], ['"a"']).keys()], ['SELECT', 'INSERT', 'DELETE'])
  assert.deepEqual([...drafts(['"a"'], ['"a"'], 'm').keys()], ['SELECT'])
  const counters = drafts(['"a"', '"n"'], ['"a"'], 'r', ['"a" int', '"n" counter'])
  assert.deepEqual([...counters.keys()], ['SELECT', 'UPDATE', 'DELETE'])
  const shared = drafts(['"a"', '"n"'], ['"a"'], 'r', ['"a" int', '"n" counter STATIC'])
  assert.deepEqual([...shared.keys()], ['SELECT', 'UPDATE', 'DELETE'])
  assert.equal(shared.get('UPDATE'), counters.get('UPDATE'))
  assert.match(counters.get('UPDATE')!, /^UPDATE \S+\nSET "n" = "n" \+ \?\nWHERE "a" = \?;$/)
})
