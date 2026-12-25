// Exact execution scope: a non-blank selection as is, otherwise the statement at the caret.
// The returned statement excludes its semicolon and any surrounding comments.
const COMMENT_MARK = /\/\*|\*\//g

// Doubled quotes ('' and "") simply lex as two adjacent tokens, except in E strings.
// E strings also handle backslash escapes and continuation across newlines.
const TOKEN = new RegExp(
  [
    String.raw`(?<skip>[ \t\r\n\f\v]+|--[^\r\n]*)`,
    String.raw`[eE]'[^'\\]*(?:(?:\\[\s\S]|''|'[ \t\f\v]*(?:--[^\r\n]*)?[\r\n](?:[ \t\r\n\f\v]|--[^\r\n]*[\r\n])*')[^'\\]*)*'(?!')`,
    String.raw`(?![eE]')(?:'[^']*'|"[^"]*")`,
    String.raw`(?<tag>\$(?:[A-Za-z_\x80-\uffff][\w\x80-\uffff]*)?\$)[\s\S]*?\k<tag>`,
    String.raw`(?<open>[eE]?'|"|\$(?:[A-Za-z_\x80-\uffff][\w\x80-\uffff]*)?\$)`,
    String.raw`(?<word>[\w\x80-\uffff][\w$\x80-\uffff]*)`,
    String.raw`[\s\S]`,
  ].join('|'),
  'y',
)

export function scope(sql: string, from: number, to: number): { from: number; to: number } | null {
  if (from !== to) return sql.slice(from, to).trim() ? { from, to } : null

  let pos = 0
  let start = -1
  let end = -1
  let parens = 0
  let atomic = 0 // BEGIN ATOMIC ... END nesting, including CASE ... END inside it
  let previous = ''

  while (pos < sql.length) {
    if (sql.startsWith('/*', pos)) {
      COMMENT_MARK.lastIndex = pos
      let level = 0
      do {
        const mark = COMMENT_MARK.exec(sql)
        if (!mark) return null
        level += mark[0] === '/*' ? 1 : -1
      } while (level > 0)
      pos = COMMENT_MARK.lastIndex
      continue
    }

    TOKEN.lastIndex = pos
    const match = TOKEN.exec(sql)!
    const token = match[0]
    const { skip, open, word } = match.groups!
    const tokenStart = pos
    pos += token.length

    if (skip) continue
    if (open) return null // unterminated string, identifier or dollar quote

    if (token === ';' && parens === 0 && atomic === 0) {
      if (start >= 0 && from <= pos) {
        // A caret squeezed between two statements (a;|b) belongs to neither.
        const touchesNext =
          from === pos && !/^(?:$|[ \t\r\n\f\v;]|--|\/\*)/.test(sql.slice(pos, pos + 2))
        return touchesNext ? null : { from: start, to: end }
      }
      start = -1
      previous = ''
      continue
    }

    if (start < 0) {
      if (from < tokenStart) return null // caret is in the gap before this statement
      start = tokenStart
    }
    end = pos

    if (token === '(') parens++
    else if (token === ')') parens = Math.max(0, parens - 1)

    const keyword = word?.toLowerCase() ?? ''
    if (atomic > 0) {
      if (keyword === 'case') atomic++
      else if (keyword === 'end') atomic--
    } else if (previous === 'begin' && keyword === 'atomic') atomic = 1
    previous = keyword
  }

  return start >= 0 && parens === 0 && atomic === 0 ? { from: start, to: end } : null
}
