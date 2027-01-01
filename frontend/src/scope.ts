// Exact execution scope: a non-blank selection as is, otherwise the statement at the caret.
// The returned statement excludes its semicolon and any surrounding comments.
// These hold statements without quotes. PostgreSQL triggers have no body.
const SQLITE_TRIGGER = /^(explain (query plan )?)?create (temp(orary)? )?trigger /i
const VERTICA_FUNCTION = /^create (or replace )?function /i
const COMMENT_MARK = /\/\*|\*\//g

// Doubled quotes ('' and "") simply lex as two adjacent tokens, except in E strings.
// E strings also handle backslash escapes and continuation across newlines.
const TOKEN = tokens(
  String.raw`--[^\r\n]*`,
  [
    String.raw`[eE]'[^'\\]*(?:(?:\\[\s\S]|''|'[ \t\f\v]*(?:--[^\r\n]*)?[\r\n](?:[ \t\r\n\f\v]|--[^\r\n]*[\r\n])*')[^'\\]*)*'(?!')`,
    String.raw`(?![eE]')(?:'[^']*'|"[^"]*")`,
  ],
  String.raw`[eE]?'|"`,
)
// All three quotes of ClickHouse support backslash escapes.
const CLICKHOUSE_TOKEN = tokens(
  String.raw`(?:--|//|#[ !])[^\r\n]*`,
  ["'", '"', '`'].map((q) => String.raw`${q}[^${q}\\]*(?:\\[\s\S][^${q}\\]*)*${q}`),
  String.raw`['"\x60]`,
)

// Quotes are only ever doubled.
const CQL_TOKEN = tokens(
  String.raw`(?:--|//)[^\r\n]*`,
  [`'[^']*'`, `"[^"]*"`],
  String.raw`['"]`,
)
const CQL_BATCH = /^begin (unlogged |counter )?batch $/i

function tokens(comment: string, quoted: string[], open: string) {
  const tag = String.raw`\$(?:[A-Za-z_\x80-\uffff][\w\x80-\uffff]*)?\$`
  return new RegExp(
    [
      String.raw`(?<skip>[ \t\r\n\f\v]+|${comment})`,
      ...quoted,
      String.raw`(?<tag>${tag})[\s\S]*?\k<tag>`,
      `(?<open>${open}|${tag})`,
      String.raw`(?<word>[\w\x80-\uffff][\w$\x80-\uffff]*)`,
      String.raw`[\s\S]`,
    ].join('|'),
    'y',
  )
}

interface Statement {
  from: number
  to: number
  end: number // After the semicolon.
  closed: boolean // False for unterminated quotes, comments, parentheses and bodies.
}

/** Finds the statements of a text in order. */
export type Scan = (text: string) => Iterable<Statement>
export const scanSQL: Scan = (sql) => scan(sql, TOKEN)
export const scanClickHouse: Scan = (sql) => scan(sql, CLICKHOUSE_TOKEN)

export const scanCQL: Scan = (cql) => scan(cql, CQL_TOKEN, true)
export const scanVertica: Scan = (sql) => scan(sql, TOKEN, false, VERTICA_FUNCTION)

function* scan(
  sql: string,
  pattern: RegExp,
  cql = false,
  body = SQLITE_TRIGGER,
): Generator<Statement> {
  let pos = 0
  let start = -1
  let end = -1
  let parens = 0
  let atomic = 0 // BEGIN ATOMIC ... END and body nesting, including CASE ... END inside it
  let batch = false // BEGIN BATCH ... APPLY BATCH
  let previous = ''
  let head = '' // The first tokens of the statement without comments.
  const unfinished = () => ({
    from: start < 0 ? pos : start,
    to: sql.length,
    end: sql.length,
    closed: false,
  })

  while (pos < sql.length) {
    if (sql.startsWith('/*', pos)) {
      COMMENT_MARK.lastIndex = pos
      let level = 0
      do {
        const mark = COMMENT_MARK.exec(sql)
        if (!mark) {
          yield unfinished()
          return
        }
        // Comments do not nest in CQL.
        level += mark[0] === '*/' ? -1 : cql && level ? 0 : 1
      } while (level > 0)
      pos = COMMENT_MARK.lastIndex
      continue
    }

    pattern.lastIndex = pos
    const match = pattern.exec(sql)!
    const token = match[0]
    const { skip, open, word } = match.groups!
    const tokenStart = pos
    pos += token.length

    if (skip) continue
    if (open) {
      if (start < 0) start = tokenStart
      yield unfinished()
      return
    }

    if (token === ';' && parens === 0 && atomic === 0 && !batch) {
      if (start >= 0) yield { from: start, to: end, end: pos, closed: true }
      start = -1
      previous = ''
      head = ''
      continue
    }

    if (start < 0) start = tokenStart
    end = pos
    if (head.length < 60) head += token + ' '

    if (token === '(') parens++
    else if (token === ')') parens = Math.max(0, parens - 1)

    const keyword = word?.toLowerCase() ?? ''
    if (atomic > 0) {
      if (keyword === 'case') atomic++
      else if (keyword === 'end') atomic--
    } else if (previous === 'begin' && keyword === 'atomic') atomic = 1
    else if (keyword === 'begin' && !parens && body.test(head)) atomic = 1
    if (cql && keyword === 'batch' && CQL_BATCH.test(head)) batch = true
    else if (keyword === 'batch' && previous === 'apply') batch = false
    previous = keyword
  }

  if (start < 0) return
  if (parens || atomic || batch) yield unfinished()
  else yield { from: start, to: end, end: pos, closed: true }
}

export function scope(
  sql: string,
  from: number,
  to: number,
  statements = scanSQL,
): { from: number; to: number } | null {
  if (from !== to) return sql.slice(from, to).trim() ? { from, to } : null
  let found: { from: number; to: number } | null = null
  for (const s of statements(sql)) {
    // A caret squeezed between two statements (a;|b) belongs to neither.
    if (found) return s.from === from ? null : found
    if (from > s.end) continue
    // A caret before the start is in the gap between statements.
    if (!s.closed || from < s.from) return null
    found = { from: s.from, to: s.to }
  }
  return found
}

/** Every statement in order. Unfinished text is kept last, so the database can report it. */
export const split = (sql: string, statements = scanSQL) =>
  Array.from(statements(sql), (s) => sql.slice(s.from, s.to))
