import { Cassandra, PostgreSQL, SQLite, sql } from '@codemirror/lang-sql'
import type { SQLDialect } from '@codemirror/lang-sql'
import type { Extension } from '@codemirror/state'
import type { engine, profiles } from './api'
import { ClickHouse, keyword } from './clickhouse.ts'
import { quote, relations, name as sqlName } from './complete.ts'
import type { Source } from './complete.ts'
import * as mongo from './mongodb.ts'
import * as keys from './redis.ts'
import { scanCQL, scanClickHouse, scanSQL, scanVertica, split } from './scope.ts'
import type { Scan } from './scope.ts'
import { Vertica } from './vertica.ts'

/** Everything that differs between database engines in the interface. */
export interface Engine {
  name: string
  badge: string
  /** The database is a local file without a host, user, password or TLS. */
  file?: boolean
  /** Values of a new connection that differ from PostgreSQL. */
  defaults: Partial<profiles.Profile>
  portLabel: string
  /** What the server calls a database, if it has another name. */
  databaseLabel?: string
  /** The server may accept connections without a username. */
  anonymous?: boolean
  /** The usual ports with and without TLS, if they differ. */
  ports?: [tls: string, plain: string]
  /** What to know before turning off read-only mode. */
  writes: string
  /** What the editor of a tab holds. */
  text: string
  /** The action that drafts a query. */
  generate: string
  /** The query in the first tab of a connection. */
  starter: string
  /** Other headings for the parts of Details. An empty one hides its part. */
  headings?: Partial<Record<'Columns' | 'Constraints' | 'Indexes', string>>
  /** Objects are keys, shown with their type. */
  keys?: boolean
  /** The most objects that the backend lists, and what to show if there can be more. */
  listed?: [limit: number, note: string]
  /** What the Activity dialog lists. Without it, the button is disabled. */
  activity?: string
  /** What to know about the lists in Database info. */
  info: string
  /** Finds the statements in the text of a tab. */
  scan: Scan
  /** Divides a run into the parts that the backend expects. */
  statements(text: string, guard: boolean): string[]
  /** Highlights the text and offers the suggestions of source. */
  editor(source: Source): Extension
  suggest(items: engine.Relation[], defaultSchema: string): Source
  qualified(o: engine.Relation): string
  preview(o: engine.Relation): string
  /** Runs that can change the object list. */
  alters: RegExp
  /** Labelled drafts for Generate. */
  drafts(o: engine.Relation, d: engine.Details): Map<string, string>
  /** Writes rows of a result as INSERT. The query that returned them can name the table. */
  insert?(columns: engine.Column[], rows: engine.Result['Rows'], query: string): string
}

export const isNumeric = (type: string) =>
  /^((nullable|lowcardinality)\()*((big|small|tiny|u)?int(eger|\d+)?|varint|counter|numeric|decimal\d*|real|double|b?float\d*|oid)\b/i.test(
    type,
  )

const postgres: Engine = {
  name: 'PostgreSQL',
  badge: 'PG',
  defaults: {},
  portLabel: 'Port',
  writes: 'Writes enabled. Statements outside a transaction commit automatically.',
  text: 'SQL',
  generate: 'Generate SQL',
  starter: 'SELECT current_database(), current_user;',
  activity:
    'Current client sessions visible to your role. Rilo uses a separate session for metadata.',
  info: 'Extensions belong to this database, roles to the whole server. Built-in pg_ roles show only as memberships.',
  scan: scanSQL,
  // In read-only mode, each statement gets its own transaction.
  statements: (text, guard) => (guard ? split(text) : [text]),
  ...language(PostgreSQL),
}

const sqlite: Engine = {
  ...postgres,
  name: 'SQLite',
  badge: 'SL',
  file: true,
  defaults: { Database: '' },
  starter: 'SELECT sqlite_version();',
  activity: undefined,
  info: 'SQLite has no users, roles or extensions to list.',
  // The backend separates them itself.
  statements: (text) => [text],
  ...language(SQLite),
}

const clickhouse: Engine = {
  name: 'ClickHouse',
  badge: 'CH',
  defaults: { Port: 8443, Database: 'default', Username: 'default' },
  portLabel: 'HTTP port',
  ports: ['8443', '8123'],
  writes: 'Writes enabled. ClickHouse cannot roll them back.',
  text: 'SQL',
  generate: 'Generate SQL',
  starter: 'SELECT version(), currentUser(), currentDatabase();',
  activity: 'Queries running on this server.',
  info: 'As the connected server knows them. Your user may not see every user, role and grant.',
  scan: scanClickHouse,
  // The server accepts only one at a time.
  statements: (text) => split(text, scanClickHouse),
  ...language(ClickHouse),
}

const mongodb: Engine = {
  name: 'MongoDB',
  badge: 'MO',
  defaults: { Port: 27017, Database: 'test' },
  portLabel: 'Port',
  anonymous: true,
  writes: 'Writes enabled. Rilo cannot roll them back.',
  text: 'commands',
  generate: 'Generate command',
  starter: '{ dbStats: 1 }',
  activity: 'Operations running on this server. Without the privilege inprog, only your own.',
  info: 'Users of every database, and roles created in this database or in admin. Both need extra privileges.',
  scan: mongo.scanMongoDB,
  statements: (text) => split(text, mongo.scanMongoDB),
  editor: (source) => [mongo.language, mongo.language.data.of({ autocomplete: source })],
  suggest: mongo.suggest,
  qualified: (o) => o.Name,
  preview: mongo.preview,
  // The first insert or upsert into a collection creates it.
  alters:
    /\b(create|createIndexes|collMod|drop|dropDatabase|renameCollection|insert|upsert)\b|\$(out|merge)\b/,
  drafts: mongo.drafts,
}

const cassandra: Engine = {
  name: 'Cassandra',
  badge: 'CA',
  defaults: { Port: 9042, Database: 'system' },
  portLabel: 'Port',
  databaseLabel: 'Keyspace',
  anonymous: true,
  writes: 'Writes enabled. Rilo cannot roll them back.',
  text: 'CQL',
  generate: 'Generate CQL',
  starter: 'SELECT cluster_name, release_version FROM system.local;',
  activity: 'Clients connected to this node. Rilo appears too.',
  info: 'As the connected node knows them. Your user may not see every role and permission.',
  scan: scanCQL,
  // The server accepts only one at a time.
  statements: (text) => split(text, scanCQL),
  ...language(Cassandra),
}

const scylladb: Engine = { ...cassandra, name: 'ScyllaDB', badge: 'SC' }

const vertica: Engine = {
  name: 'Vertica',
  badge: 'VE',
  defaults: { Port: 5433, Database: '', Username: 'dbadmin' },
  portLabel: 'Port',
  writes:
    'Writes enabled. Statements outside a transaction commit automatically. CREATE, ALTER, DROP and TRUNCATE also commit an open transaction.',
  text: 'SQL',
  generate: 'Generate SQL',
  starter: 'SELECT current_database(), current_user();',
  headings: { Indexes: 'Projections' },
  activity:
    'Current client sessions visible to your user. Rilo uses a separate session for metadata.',
  info: 'As the connected node knows them. Your user may not see every user, role and grant.',
  scan: scanVertica,
  // The server accepts only one at a time.
  statements: (text) => split(text, scanVertica),
  ...language(Vertica),
}

const redis: Engine = {
  name: 'Redis',
  badge: 'RE',
  defaults: { Port: 6379, Database: 'db0' },
  portLabel: 'Port',
  anonymous: true,
  writes: 'Writes enabled. Rilo cannot roll them back.',
  text: 'commands',
  generate: 'Generate command',
  starter: 'INFO server',
  headings: { Columns: 'Fields', Constraints: '', Indexes: 'Properties' },
  keys: true,
  listed: [
    10_000,
    'Rilo lists up to 10,000 keys. To choose which, set key_pattern in the advanced file.',
  ],
  activity: 'Clients connected to this server. Rilo appears too.',
  info: 'Databases without keys are not listed. Your user may not see every part.',
  scan: keys.scanRedis,
  statements: (text) => split(text, keys.scanRedis),
  editor: (source) => [keys.language, keys.language.data.of({ autocomplete: source })],
  suggest: keys.suggest,
  qualified: (o) => o.Name,
  preview: keys.preview,
  alters: keys.alters,
  drafts: keys.drafts,
}

/** The keys are the values of Profile.Engine. */
export const engines: Record<string, Engine> = {
  '': postgres,
  sqlite,
  clickhouse,
  mongodb,
  cassandra,
  scylladb,
  vertica,
  redis,
}

export const engineOf = (p?: profiles.Profile) => engines[p?.Engine ?? ''] ?? postgres

// Only this query is sure to return the columns of one table. A set operation can add rows of another.
// ponytail: such a word in a text or comment also gives table_name, which the user can replace.
const name = `(?:${sqlName.source})`
const wholeTable = RegExp(
  `^\\s*select\\s+\\*\\s+from\\s+(${name}(?:\\.${name})*)\\s*(?:;|$|\\b(?:where|order|limit)\\b(?![^]*\\b(?:union|intersect|except)\\b))`,
  'iu',
)

function language(dialect: SQLDialect) {
  const clickhouse = dialect === ClickHouse
  const cql = dialect === Cassandra
  // An INSERT of these engines accepts only one row. They also use ? for a parameter.
  const single = cql || dialect === Vertica
  function literal(value: string | null, type: string) {
    if (value === null) return 'NULL'
    // The backend sends all other types as CQL writes them.
    if (cql && !/^(ascii|text|inet|date|time|timestamp)$/.test(type)) return value
    if (isNumeric(type) && /^-?\d+(\.\d+)?(e[+-]?\d+)?$/i.test(value)) return value
    // ponytail: a text of this form in a BLOB column becomes a BLOB. The backend would have to send the type of each value.
    if (dialect === SQLite && /^(blob)?$/.test(type) && /^X'[\dA-F]*'$/.test(value)) return value
    return quote(value, clickhouse, "'")
  }
  const qualified = (o: engine.Relation) =>
    quote(o.Schema, clickhouse) + '.' + quote(o.Name, clickhouse)
  const preview = (o: engine.Relation) => 'SELECT * FROM ' + qualified(o) + ' LIMIT 50;'
  return {
    editor: (source: Source) => [
      sql({ dialect, keywordCompletion: clickhouse ? keyword : undefined }),
      dialect.language.data.of({ autocomplete: source }),
    ],
    suggest: (items: engine.Relation[], schema: string) => relations(items, schema, dialect),
    qualified,
    preview,
    alters: /\b(create|alter|drop|rename|attach|detach)\b/i,
    insert(columns: engine.Column[], rows: engine.Result['Rows'], query: string) {
      const into = `INSERT INTO ${wholeTable.exec(query)?.[1] ?? 'table_name'} (${columns.map((c) => quote(c.Name, clickhouse)).join(', ')}) VALUES\n`
      const values = rows!.map(
        (row) => '  (' + row!.map((v, i) => literal(v, columns[i].Type)).join(', ') + ')',
      )
      return into + values.join(single ? ';\n' + into : ',\n') + ';'
    },
    drafts(o: engine.Relation, d: engine.Details) {
      const name = qualified(o)
      const queries = new Map([['SELECT', preview(o)]])
      if (d.DDL) queries.set('DDL', d.DDL)
      if (['r', 'p'].includes(o.Kind) && d.Names?.length) {
        const marker = (i: number) => (single ? '?' : '$' + (i + 1))
        // Only an engine that needs the whole key in WHERE, and cannot change it, sends one.
        const keys = d.Keys ?? []
        const where = keys.map((n) => n + ' = ?').join(' AND ') || '1 = 0'
        const set = d.Names.filter((n) => !keys.includes(n))
        // CQL can only add to a counter. Such a table has no other columns besides its key.
        const counters = cql && d.Fields?.some((f) => / counter( STATIC)?$/.test(f))
        if (!counters)
          queries.set(
            'INSERT',
            `INSERT INTO ${name} (${d.Names.join(', ')})\nVALUES (${d.Names.map((_, i) => marker(i)).join(', ')});`,
          )
        // In SQLite, false can be the name of a column.
        if (set.length)
          queries.set(
            'UPDATE',
            `${clickhouse ? `ALTER TABLE ${name}\nUPDATE` : `UPDATE ${name}\nSET`} ${set.map((n, i) => `${n} = ${counters ? n + ' + ' : ''}${marker(i)}`).join(',\n    ')}\nWHERE ${where};`,
          )
        queries.set('DELETE', 'DELETE FROM ' + name + '\nWHERE ' + where + ';')
      }
      return queries
    },
  }
}
