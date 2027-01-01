import test from 'node:test'
import assert from 'node:assert/strict'
import { scanCQL, scanClickHouse, scanVertica, scope, split } from '../src/scope.ts'

test('selection wins, even across statements. Blank selection never runs nearby SQL', () => {
  const sql = 'select  1; select 2'
  assert.deepEqual(scope(sql, 2, 15), { from: 2, to: 15 })
  assert.equal(scope(sql, 6, 8), null)
})
test('statement boundaries follow quoting, comments and bodies', () => {
  for (const q of [
    "select ';'",
    'select "a;b"',
    "select E'a\\';b'",
    'select /* ; /* nested */ */ 2',
    'do $body$begin perform 1; end$body$',
    'select 1 -- ;\n + 2',
    'create temp trigger t after insert on a begin select case when 1 then 2 end; select 3; end',
    'create table trigger (begin int)',
    'create function f() returns int language sql begin atomic select 1; select 2; end',
    'create function begin() returns int as $$ select 1; $$ language sql',
  ]) {
    const sql = 'select 0;\n' + q + '; delete from log'
    const range = scope(sql, 12, 12)!
    assert.equal(sql.slice(range.from, range.to), q)
  }
})
test('SQLite trigger bodies stay whole', () => {
  for (const head of [
    'create /* a */ trigger',
    'CREATE -- b\n TEMP TRIGGER',
    'explain query plan create trigger',
  ]) {
    const q =
      head +
      ' t after insert on items begin select case 1 when 1 then 2 end; delete from items; end'
    const caret = q.indexOf('delete') + 1
    assert.deepEqual(scope(q + '; select 1', caret, caret), { from: 0, to: q.length })
  }
})
test('Vertica function bodies stay whole', () => {
  const q =
    'create or replace function f(begin int) return int as begin return case when 1 then 2 end; end'
  assert.deepEqual(split(q + '; select 1', scanVertica), [q, 'select 1'])
})
test('ClickHouse text, names and comments follow its own rules', () => {
  for (const q of [
    "select 'a\\';b'",
    "select 'it''s; fine'",
    'select "a\\";b", `c;\\`d`',
    'select $x$a;b$x$',
    "select 1 # it's;\n + 2",
    'select 1 // ;\n + 2',
    "select '\\\\'",
  ]) {
    assert.deepEqual(split(q + '; select 3', scanClickHouse), [q, 'select 3'], q)
    assert.deepEqual(scope(q + '; select 3', 1, 1, scanClickHouse), { from: 0, to: q.length })
  }
  assert.equal(scope('select `a; select 2', 1, 1, scanClickHouse), null)
  for (const comment of ['// c', '# c', '#! c'])
    assert.deepEqual(scope('select 1;' + comment, 9, 9, scanClickHouse), { from: 0, to: 8 })
})
test('CQL batches stay whole, and its text and comments follow its own rules', () => {
  for (const q of [
    'BEGIN BATCH INSERT INTO t (a) VALUES (1); DELETE FROM t WHERE a = 2; APPLY BATCH',
    'begin unlogged batch using timestamp 1 update t set batch = 1 where a = 1; apply batch',
    'BEGIN /* ; */ COUNTER BATCH UPDATE t SET n = n + 1 WHERE a = 1; APPLY\nBATCH',
    'SELECT batch, begin FROM t',
    "SELECT 'it''s; \\' FROM t",
    'SELECT "a"";b" FROM t',
    "SELECT $$it's; $ fine$$ FROM t",
    "SELECT a // it's;\n FROM t",
    'SELECT a /* /* ; */ FROM t',
  ]) {
    assert.deepEqual(split(q + '; SELECT 3', scanCQL), [q, 'SELECT 3'], q)
    assert.deepEqual(scope(q + '; SELECT 3', 1, 1, scanCQL), { from: 0, to: q.length })
  }
  assert.equal(scope('BEGIN BATCH DELETE FROM t WHERE a = 1; SELECT 1', 1, 1, scanCQL), null)
})
test('ambiguous and unfinished input', () => {
  for (const q of ["select '", 'select $$foo;', 'select /*', 'select (1', '   '])
    assert.equal(scope(q, 1, 1), null)
  assert.equal(scope('a;b', 2, 2), null)
})
test('splitting drops surrounding comments and keeps unfinished text', () => {
  const sql = "/* a */ select ';' ;; -- b\n select 2; -- c"
  assert.deepEqual(split(sql), ["select ';'", 'select 2'])
  assert.deepEqual(split("select 1; select 'x; select 2"), ['select 1', "select 'x; select 2"])
  assert.deepEqual(split('select 1; /* x'), ['select 1', '/* x'])
  assert.deepEqual(split(' -- only a comment'), [])
})
