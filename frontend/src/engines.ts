import { PostgreSQL, SQLite, sql } from '@codemirror/lang-sql'
import type { SQLDialect } from '@codemirror/lang-sql'
import type { Extension } from '@codemirror/state'
import type { engine, profiles } from './api'
import { ClickHouse, keyword } from './clickhouse.ts'
import { quote, relations } from './complete.ts'
import type { Source } from './complete.ts'
import * as mongo from './mongodb.ts'
import { scanClickHouse, scanSQL, split } from './scope.ts'
import type { Scan } from './scope.ts'

/** Everything that differs between database engines in the interface. */
export interface Engine {
  name: string
  badge: string
  /** The database is a local file without a host, user, password or TLS. */
  file?: boolean
  /** Values of a new connection that differ from PostgreSQL. */
  defaults: Partial<profiles.Profile>
  portLabel: string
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
  /** What the Activity dialog lists. Without it, the button is disabled. */
  activity?: string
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
}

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

/** The keys are the values of Profile.Engine. */
export const engines: Record<string, Engine> = {
  '': postgres,
  sqlite,
  clickhouse,
  mongodb,
}

export const engineOf = (p?: profiles.Profile) => engines[p?.Engine ?? ''] ?? postgres

function language(dialect: SQLDialect) {
  const clickhouse = dialect === ClickHouse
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
    drafts(o: engine.Relation, d: engine.Details) {
      const name = qualified(o)
      const queries = new Map([['SELECT', preview(o)]])
      if (d.DDL) queries.set('DDL', d.DDL)
      if (['r', 'p'].includes(o.Kind) && d.Names?.length) {
        queries.set(
          'INSERT',
          `INSERT INTO ${name} (${d.Names.join(', ')})\nVALUES (${d.Names.map((_, i) => '$' + (i + 1)).join(', ')});`,
        )
        // In SQLite, false can be the name of a column.
        queries.set(
          'UPDATE',
          `${clickhouse ? `ALTER TABLE ${name}\nUPDATE` : `UPDATE ${name}\nSET`} ${d.Names.map((n, i) => n + ' = $' + (i + 1)).join(',\n    ')}\nWHERE 1 = 0;`,
        )
        queries.set('DELETE', 'DELETE FROM ' + name + '\nWHERE 1 = 0;')
      }
      return queries
    },
  }
}
