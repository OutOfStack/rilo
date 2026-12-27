import { syntaxTree } from '@codemirror/language'
import { SQLite, keywordCompletionSource } from '@codemirror/lang-sql'
import type { SQLDialect } from '@codemirror/lang-sql'
import type { EditorState } from '@codemirror/state'
import type { engine } from './api'

export type Source = ReturnType<typeof keywordCompletionSource>

// Reserved in PostgreSQL 18 (pg_get_keywords) or SQLite 3, so a table needs quotes to have such a name.
const reserved = new Set(
  `add all alter analyse analyze and any array as asc asymmetric authorization autoincrement
  between binary both case cast check collate collation column commit concurrently constraint
  create cross current_catalog current_date current_role current_schema current_time
  current_timestamp current_user default deferrable delete desc distinct do drop else end escape
  except exists false fetch for foreign freeze from full grant group having ilike in index
  initially inner insert intersect into is isnull join lateral leading left like limit localtime
  localtimestamp natural not nothing notnull null offset on only or order outer overlaps placing
  primary raise references returning right select session_user set similar some symmetric
  system_user table tablesample then to trailing transaction true union unique update user using
  values variadic verbose when where window with`.split(/\s+/),
)

/** Quotes a name, whether it needs it or not. */
export const quote = (name: string) => '"' + name.replaceAll('"', '""') + '"'

export const kindOf = (o: engine.Relation) =>
  o.Kind === 'v' ? 'view' : o.Kind === 'm' ? 'materialized view' : 'table'

const sources = new WeakMap<engine.Relation[], Source>()

/** Suggests schemas, tables and views, and the columns of the tables that the statement names. */
export function relations(items: engine.Relation[], defaultSchema: string, dialect: SQLDialect) {
  let source = sources.get(items)
  if (!source) sources.set(items, (source = build(items, defaultSchema, dialect)))
  return source
}

function build(items: engine.Relation[], defaultSchema: string, dialect: SQLDialect): Source {
  // PostgreSQL folds unquoted names to lower case. SQLite ignores case.
  const fold = (name: string) => (dialect === SQLite ? name.toLowerCase() : name)
  const written = (name: string) =>
    /^[a-z_][a-z_\d]*$/.test(fold(name)) && !reserved.has(fold(name)) ? name : quote(name)
  /** Reads a name as written in SQL. */
  const parse = (text: string) =>
    text[0] === '"' ? fold(text.slice(1, -1).replaceAll('""', '"')) : text.toLowerCase()
  const option = (label: string, type: string, detail: string, boost = 0, prefix = '') => ({
    label,
    type,
    detail,
    apply: prefix + written(label),
    boost,
    prefix,
  })
  type Option = ReturnType<typeof option>

  const schemas = new Map<string, Option[]>()
  const top: Option[] = []
  for (const o of items) {
    let tables = schemas.get(fold(o.Schema))
    if (!tables) {
      schemas.set(fold(o.Schema), (tables = []))
      top.push(option(o.Schema, 'namespace', 'schema'))
    }
    if (!o.Kind) continue
    const self = option(o.Name, 'class', kindOf(o))
    tables.push(self)
    top.push(
      o.Schema === defaultSchema
        ? self
        : option(o.Name, 'class', o.Schema + ' · ' + kindOf(o), 0, written(o.Schema) + '.'),
    )
  }
  /** Finds a table by its path. Without a schema, the one in the default schema wins. */
  function find(path: string[]) {
    const [table, schema] = [...path].reverse()
    const found = items.filter(
      (o) =>
        o.Kind && fold(o.Name) === table && (schema === undefined || fold(o.Schema) === schema),
    )
    return found.find((o) => o.Schema === defaultSchema) ?? found[0]
  }
  const columns = (o: engine.Relation) =>
    (o.Columns ?? []).map((name) => option(name, 'property', o.Name, 1))

  /** Tables that the statement around pos names, by their alias or name. */
  function used(state: EditorState, pos: number) {
    const tables = new Map<string, engine.Relation>()
    let node = syntaxTree(state).resolveInner(pos, -1)
    while (node.name !== 'Statement') {
      if (!node.parent) return tables
      node = node.parent
    }
    const text = (n: { from: number; to: number }) => state.sliceDoc(n.from, n.to)
    // Many keywords, such as c or name, are also valid names.
    const named = (n: typeof node | null) =>
      n &&
      (n.name.endsWith('Identifier') ||
        (/^(Keyword|Type|Builtin)$/.test(n.name) && !reserved.has(text(n).toLowerCase())))
    function visit(parent: typeof node, clause = '') {
      let last = clause,
        query = false
      for (let n = parent.firstChild; n; n = n.nextSibling) {
        if (n.name === '(' || n.name.endsWith('Comment')) continue
        const word = text(n).toLowerCase()
        const expected = beforeTable.test(clause) && (last === clause || last === ',')
        // Joins can be in parentheses. USING (a, b) after a join lists columns.
        if (n.name === 'Parens') visit(n, expected && clause !== 'using' ? clause : '')
        else if (n.name === 'Keyword' && word !== 'as' && reserved.has(word)) {
          query ||= /^(select|update|delete)$/.test(word)
          // Not the FROM of substring(a FROM b) or IS DISTINCT FROM.
          clause = word === 'from' && (!query || last === 'distinct') ? '' : word
        }
        // The name being typed is not a table yet.
        else if (expected && named(n) && !(n.from < pos && n.to >= pos)) {
          const table = find((text(n).match(name) ?? []).map(parse))
          let next = n.nextSibling
          if (next && text(next).toLowerCase() === 'as') next = next.nextSibling
          const key = next && named(next) && !text(next).includes('.') ? parse(text(next)) : ''
          const label = key || (table ? fold(table.Name) : '')
          if (table && !tables.has(label)) tables.set(label, table)
        }
        last = word
      }
    }
    visit(node)
    return tables
  }

  return ({ state, pos, explicit }) => {
    const node = syntaxTree(state).resolveInner(pos, -1)
    if (/String|Comment/.test(node.name)) return null
    const text = state.sliceDoc(Math.max(0, pos - 300), pos)
    const quoted = node.name === 'QuotedIdentifier'
    // The name is finished once its closing quote is typed.
    if (quoted && !explicit && pos === node.to && pos - node.from > 1 && text.endsWith('"'))
      return null
    const from = quoted ? node.from : pos - /[\p{L}\w$]*$/u.exec(text)![0].length
    const before = state.sliceDoc(Math.max(0, from - 300), from)
    const [prefix] = parents.exec(before)!
    if (!prefix && from === pos && !explicit) return null
    const tables = used(state, pos)
    const path = (prefix.match(name) ?? []).map(parse)
    let options: Option[]
    if (path.length) {
      const table = (path.length === 1 && tables.get(path[0])) || find(path)
      const schema = path.length === 1 && schemas.get(path[0])
      options = [...(schema || []), ...(table ? columns(table) : [])]
      if (!options.length) return null
    } else {
      options = [...top]
      // Only a table can follow these words.
      const last = /(\w+)\s+$/.exec(before)?.[1]
      if (!last || !beforeTable.test(last))
        for (const [alias, table] of tables) {
          options.push(...columns(table))
          if (alias !== fold(table.Name)) options.push(option(alias, 'constant', table.Name, 1))
        }
    }
    if (!quoted) return { from, options, validFor: /^[\p{L}\w$]*$/u }
    // The editor adds the closing quote by itself.
    const to = state.sliceDoc(pos, pos + 1) === '"' ? pos + 1 : pos
    return {
      from,
      to,
      options: options.map((o) => {
        const label = quote(o.label)
        return { ...o, label, displayLabel: o.label, apply: o.prefix + label }
      }),
      validFor: /^"[^"]*"?$/,
    }
  }
}
const beforeTable = /^(from|join|into|update|table|only|lateral|using)$/i
// One name in SQL, and the dotted names before the one that is being typed.
const name = /"(?:[^"]|"")*"|[\p{L}\w$]+/gu
const parents = /(?:(?:"(?:[^"]|"")*"|[\p{L}\w$]+)\s*\.\s*)*$/u
