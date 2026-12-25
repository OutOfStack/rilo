import test from 'node:test'
import assert from 'node:assert/strict'
import { scope } from '../src/scope.ts'

test('selection wins, even across statements. Blank selection never runs nearby SQL', () => {
  const sql = 'select  1; select 2'
  assert.deepEqual(scope(sql, 2, 15), { from: 2, to: 15 })
  assert.equal(scope(sql, 6, 8), null)
})
test('statement boundaries follow PostgreSQL quoting and comments', () => {
  for (const q of [
    "select ';'",
    'select "a;b"',
    "select E'a\\';b'",
    'select /* ; /* nested */ */ 2',
    'do $body$begin perform 1; end$body$',
    'select 1 -- ;\n + 2',
  ]) {
    const sql = 'select 0;\n' + q + '; delete from log'
    const range = scope(sql, 12, 12)
    assert.equal(sql.slice(range.from, range.to), q)
  }
})
test('ambiguous and unfinished input', () => {
  for (const q of ["select '", 'select $$foo;', 'select /*', 'select (1', '   '])
    assert.equal(scope(q, 1, 1), null)
  assert.equal(scope('a;b', 2, 2), null)
})
