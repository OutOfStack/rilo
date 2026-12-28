import { StreamLanguage } from '@codemirror/language'
import type { engine } from './api'
import { kindOf } from './complete.ts'
import type { Source } from './complete.ts'
import type { Scan } from './scope.ts'

const skipped = String.raw`\s+|//[^\n]*|/\*[^]*?\*/`
const TOKEN = new RegExp(
  String.raw`(?<skip>${skipped})|"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'|(?<open>["']|/\*)|[\w$.]+|[^]`,
  'y',
)

/** A command is one object. Anything else ends with its line, so the backend can explain it. */
export const scanMongoDB: Scan = function* (text) {
  let pos = 0,
    start = -1,
    end = 0,
    depth = 0
  while (pos < text.length) {
    TOKEN.lastIndex = pos
    const match = TOKEN.exec(text)!
    const [token] = match
    const { skip, open } = match.groups!
    const command = text[start] === '{'
    if (start >= 0 && !depth && (token === ';' || (command ? !skip : skip?.includes('\n')))) {
      const closed = token === ';' ? pos + 1 : command ? end : pos
      yield { from: start, to: end, end: closed, closed: true }
      start = -1
      if (token === ';') {
        pos++
        continue
      }
    }
    pos += token.length
    if (skip || (token === ';' && start < 0)) continue
    if (start < 0) start = pos - token.length
    if (open) break
    end = pos
    if ('{[('.includes(token)) depth++
    else if ('}])'.includes(token)) depth = Math.max(0, depth - 1)
  }
  if (start < 0) return
  const closed = pos === text.length && !depth && end > start
  yield { from: start, to: closed ? end : text.length, end: text.length, closed }
}

const words = (list: string) => list.trim().split(/\s+/)
// The commands of the first list take a collection as their value.
const onCollection = words(`aggregate collMod collStats count create createIndexes delete distinct
  drop dropIndexes find findAndModify insert listIndexes update validate`)
const commands = [
  ...onCollection,
  ...words(`buildInfo connectionStatus createUser currentOp dbStats dropDatabase dropUser explain
    getParameter hello killOp listCollections listDatabases ping renameCollection serverStatus
    updateUser usersInfo`),
]
const parameters = words(`allowDiskUse arrayFilters batchSize coll collation comment cursor deletes
  documents expireAfterSeconds explain filter from hint indexes key let limit maxTimeMS multi name
  new ordered partialFilterExpression pipeline projection q query remove skip sort u unique update
  updates upsert validationAction validationLevel validator verbosity viewOn`)
const operators = words(`$abs $add $addFields $addToSet $all $and $arrayElemAt $arrayToObject $avg
  $bucket $bucketAuto $ceil $collStats $concat $concatArrays $cond $convert $count $currentDate
  $currentOp $date $dateAdd $dateDiff $dateFromString $dateToString $dateTrunc $dayOfMonth
  $dayOfWeek $densify $divide $documents $each $elemMatch $eq $exists $exp $expr $facet $fill
  $filter $first $firstN $floor $function $geoIntersects $geoNear $geoWithin $getField $graphLookup
  $group $gt $gte $hour $ifNull $in $inc $indexOfArray $indexStats $isArray $isoWeek $jsonSchema
  $last $lastN $let $limit $literal $lookup $lt $lte $ltrim $map $match $max $maxN $merge
  $mergeObjects $min $minN $minute $mod $month $mul $multiply $ne $near $nin $nor $not
  $numberDecimal $numberDouble $numberInt $numberLong $objectToArray $oid $options $or $out
  $percentile $pop $position $pow $project $pull $pullAll $push $range $rank $redact $reduce $regex
  $regexFind $regexMatch $rename $replaceAll $replaceOne $replaceRoot $replaceWith $reverseArray
  $round $rtrim $sample $search $second $set $setField $setOnInsert $setUnion $setWindowFields $size
  $skip $slice $sort $sortArray $sortByCount $split $sqrt $strLenCP $substrCP $subtract $sum $switch
  $text $toBool $toDate $toDecimal $toDouble $toInt $toLong $toLower $toObjectId $toString $toUpper
  $trim $trunc $type $unionWith $unset $unwind $uuid $vectorSearch $week $where $year $zip`)

const known = new Set([...commands, ...operators])

/** JSON as MongoDB people write it, with comments and keys without quotes. */
export const language = StreamLanguage.define<{ comment: boolean; depth: number }>({
  name: 'mongodb',
  startState: () => ({ comment: false, depth: 0 }),
  token(stream, state) {
    if (state.comment || stream.match('/*')) {
      state.comment = !stream.match(/^.*?\*\//)
      if (state.comment) stream.skipToEnd()
      return 'comment'
    }
    if (stream.eatSpace()) return null
    if (stream.match(/^\/\/.*/)) return 'comment'
    const text = stream.match(/^("(?:[^"\\]|\\.)*"?|'(?:[^'\\]|\\.)*'?|[\w$.+-]+)/)
    if (Array.isArray(text)) {
      const [token] = text
      const quoted = /^["']/.test(token)
      if (stream.match(/^\s*:/, false))
        return known.has(quoted ? token.slice(1, -1) : token) ? 'keyword' : 'propertyName'
      if (quoted) return 'string'
      return /^(true|false|null)$/.test(token) ? 'bool' : /^[-+.\d]/.test(token) ? 'number' : null
    }
    const bracket = stream.next()!
    if ('{['.includes(bracket)) state.depth++
    else if ('}]'.includes(bracket)) state.depth = Math.max(0, state.depth - 1)
    return null
  },
  indent: (state, after, { unit }) =>
    unit * Math.max(0, state.depth - (/^\s*[}\]]/.test(after) ? 1 : 0)),
  languageData: {
    commentTokens: { line: '//', block: { open: '/*', close: '*/' } },
    indentOnInput: /^\s*[}\]]$/,
  },
})

// Keys whose value is the name of a collection.
const naming = [...onCollection, 'from', 'coll', 'viewOn', '$unionWith', '$out', '$merge']
const collectionNames = new RegExp(
  String.raw`(?<![\w$])["']?(?:${naming.map((n) => n.replace('$', String.raw`\$`)).join('|')})["']?\s*:\s*(["'])(.*?)\1`,
  'g',
)

/** Suggests commands, parameters and operators, and the collections and fields of the database. */
export function suggest(items: engine.Relation[]): Source {
  const option = (label: string, type: string, detail = '', boost = 0) => ({
    label,
    type,
    detail,
    boost,
  })
  type Option = ReturnType<typeof option>
  const collections = items.filter((o) => o.Kind).map((o) => option(o.Name, 'class', kindOf(o)))
  const plain = {
    command: commands.map((c) => option(c, 'keyword', 'command')),
    parameter: parameters.map((p) => option(p, 'keyword')),
    operator: operators.map((o) => option(o, 'function')),
  }
  return ({ state, pos, explicit }) => {
    const doc = state.doc.toString()
    let from = 0,
      to = doc.length
    for (const s of scanMongoDB(doc)) {
      if (s.from >= pos) break
      from = s.from
      if (s.to >= pos) to = s.to
    }
    // What is open at the cursor, with the key that each object or list belongs to.
    const open: { key: string; object: boolean }[] = []
    let key = '',
      last = '',
      partial = '',
      keys = 0
    for (const [token] of doc.slice(from, pos).matchAll(partOfCommand)) {
      partial = ''
      if (/^(\s|\/[/*])/.test(token)) {
        // Nothing is suggested in a comment that is still open.
        if (/^\/(\/|\*(?![^]*\*\/$))/.test(token) && doc.slice(from, pos).endsWith(token))
          return null
      } else if (token === '{' || token === '[') {
        open.push({ key: key || (open.at(-1)?.key ?? ''), object: token === '{' })
        key = ''
      } else if (token === '}' || token === ']') {
        open.pop()
        key = ''
      } else if (token === ',') key = ''
      else if (token === ':') {
        key = last
        keys++
      } else {
        partial = token
        last = token.replace(/^["']|["']$/g, '')
      }
    }
    const mark = /^["']/.exec(partial)?.[0] ?? ''
    // The text is finished once its closing quote is typed.
    if (mark && partial.length > 1 && partial.endsWith(mark)) return null
    if ((!partial && !explicit) || /^[-\d]/.test(partial) || !open.length) return null

    const names = new Set(Array.from(doc.slice(from, to).matchAll(collectionNames), (m) => m[2]))
    const fields = new Map<string, Option>()
    for (const o of items)
      if (names.has(o.Name))
        for (const name of o.Columns ?? [])
          if (!fields.has(name)) fields.set(name, option(name, 'property', o.Name, 1))

    const word = partial.slice(mark.length)
    const parent = open.at(-1)!
    const atKey = parent.object && !key
    if (!parent.object) key ||= parent.key
    let options: Option[]
    if (atKey) {
      options =
        !keys || parent.key === 'explain'
          ? plain.command
          : open.length === 1
            ? plain.parameter
            : [...fields.values(), ...plain.operator, ...plain.parameter]
    } else if (naming.includes(key)) options = collections
    // "$name" reads a field in an expression.
    else if (word.startsWith('$'))
      options = [...fields.values()].map((o) => ({ ...o, label: '$' + o.label }))
    else if (mark && ['key', 'hint', 'path', '$unset'].includes(key)) options = [...fields.values()]
    else return null
    if (!options.length) return null
    // The editor adds the closing quote by itself.
    const end = mark && doc[pos] === mark ? pos + 1 : pos
    const quote = (name: string) =>
      mark === "'"
        ? "'" +
          JSON.stringify(name).slice(1, -1).replaceAll('\\"', '"').replaceAll("'", "\\'") +
          "'"
        : JSON.stringify(name)
    return {
      from: pos - partial.length,
      to: end,
      options: options.map((o) => {
        const text = mark || !atKey ? quote(o.label) : bare(o.label)
        return mark ? { ...o, label: text, displayLabel: o.label } : { ...o, apply: text }
      }),
      // CodeMirror would look for both quotes of an empty text in the names.
      ...(mark && !word
        ? { filter: false }
        : { validFor: !mark ? /^[\w$]*$/ : mark === '"' ? /^"[^"]*"?$/ : /^'[^']*'?$/ }),
    }
  }
}
// Like TOKEN, but text that is still being typed is one token too.
const partOfCommand =
  /\s+|\/\/[^\n]*|\/\*(?:[^]*?\*\/|[^]*$)|"(?:[^"\\\n]|\\.)*"?|'(?:[^'\\\n]|\\.)*'?|[\w$]+|[^]/g

/** A key without quotes, if it can go without them. */
const bare = (name: string) => (/^[A-Za-z_$][\w$]*$/.test(name) ? name : JSON.stringify(name))

export const preview = (o: engine.Relation) => `{ find: ${JSON.stringify(o.Name)}, limit: 50 }`

/** Labelled commands. Those that write match no document until their filter is replaced. */
export function drafts(o: engine.Relation, d: engine.Details) {
  const name = JSON.stringify(o.Name)
  const queries = new Map([
    ['find', `{\n  find: ${name},\n  filter: {},\n  sort: { _id: -1 },\n  limit: 50\n}`],
    [
      'aggregate',
      `{\n  aggregate: ${name},\n  pipeline: [\n    { $match: {} },\n    { $group: { _id: null, count: { $sum: 1 } } }\n  ]\n}`,
    ],
  ])
  if (d.DDL) queries.set('create', d.DDL)
  if (o.Kind === 'v') return queries
  const values = (d.Names ?? []).filter((n) => n !== '_id').map((n) => bare(n) + ': null')
  const fields = values.length ? `{ ${values.join(', ')} }` : '{ name: null }'
  const nothing = '{ $expr: false } /* Matches nothing. Replace it with your filter. */'
  queries.set('insert', `{\n  insert: ${name},\n  documents: [\n    ${fields}\n  ]\n}`)
  queries.set(
    'update',
    `{\n  update: ${name},\n  updates: [{\n    q: ${nothing},\n    u: { $set: ${fields} },\n    multi: false\n  }]\n}`,
  )
  queries.set(
    'delete',
    `{\n  delete: ${name},\n  deletes: [{\n    q: ${nothing},\n    limit: 1\n  }]\n}`,
  )
  return queries
}
