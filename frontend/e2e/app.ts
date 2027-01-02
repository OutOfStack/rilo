// Starts the real Rilo backend and disposable database servers for the UI tests.
import { test as base, expect, chromium } from '@playwright/test'
import type { Browser, Page } from '@playwright/test'
import { execFileSync, spawn } from 'node:child_process'
import type { ChildProcess } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:net'
import type { AddressInfo } from 'node:net'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

export interface Server {
  port: number
  password: string
  stop(): void
}

export interface Rilo {
  server: Server
  page: Page
  dir: string
  profiles: string
  pick(path: string): void
  asked(): string
  copied(): string
  opened(): string
  start(): Promise<void>
  exited(): Promise<void>
  quit(): Promise<void>
}

export interface ConnectionOptions {
  port?: number
  database?: string
  password?: string
  alias?: string
  environment?: string
  tls?: boolean
  readOnly?: boolean
  remember?: boolean
}

const root = resolve(fileURLToPath(import.meta.url), '../../..')
const sleep = (ms: number) => new Promise((done) => setTimeout(done, ms))

function engine() {
  for (const name of ['podman', 'docker']) {
    try {
      execFileSync(name, ['info'], { stdio: 'ignore' })
      return name
    } catch {}
  }
  throw Error('Start Podman or Docker, or set RILO_TEST_PORT to a disposable PostgreSQL.')
}

const password = 'rilo-disposable'
interface Image {
  run: string[]
  password?: string
  port: string
  /** The address of the server, if it is not the one of the container. */
  ip?: string
  ready(ip: string): string[]
  /** Connects standard input and output to the server. The default is nc. */
  pipe?(ip: string, port: string): string[]
}
/** For images without nc. */
const bashPipe = (ip: string, port: string) => [
  'bash',
  '-c',
  `exec 3<>/dev/tcp/${ip}/${port} 4<&0; cat <&4 >&3 & cat <&3; kill $!`,
]
const images = {
  postgres: {
    run: ['-e', 'POSTGRES_PASSWORD=' + password, 'docker.io/library/postgres:18-alpine'],
    port: '5432',
    ready: (ip: string) => ['pg_isready', '-h', ip],
  },
  clickhouse: {
    run: [
      '-e',
      'CLICKHOUSE_PASSWORD=' + password,
      'docker.io/clickhouse/clickhouse-server:26.8-alpine',
    ],
    port: '8123',
    ready: (ip: string) => ['wget', '-qO', '/dev/null', `http://${ip}:8123/ping`],
  },
  mongodb: {
    run: [
      '-e',
      'MONGO_INITDB_ROOT_USERNAME=root',
      '-e',
      'MONGO_INITDB_ROOT_PASSWORD=' + password,
      'docker.io/library/mongo:9.0',
    ],
    port: '27017',
    ready: (ip: string) => ['mongosh', '--quiet', '--host', ip, '--eval', 'db.hello().ok'],
    pipe: bashPipe,
  },
  cassandra: {
    // The image starts without passwords, permissions and materialized views.
    run: [
      '-e',
      'MAX_HEAP_SIZE=512M',
      '-e',
      'HEAP_NEWSIZE=128M',
      'docker.io/library/cassandra:5.0',
      'sh',
      '-c',
      `sed -i 's/AllowAllAuthenticator/PasswordAuthenticator/; s/AllowAllAuthorizer/CassandraAuthorizer/
        s/^materialized_views_enabled: false/materialized_views_enabled: true/' /etc/cassandra/cassandra.yaml
       exec docker-entrypoint.sh cassandra -f`,
    ],
    password: 'cassandra',
    port: '9042',
    ready: (ip: string) => ['cqlsh', '-u', 'cassandra', '-p', 'cassandra', ip, '-e', 'LIST ROLES'],
    pipe: bashPipe,
  },
  redis: {
    run: ['docker.io/library/redis:8-alpine', 'redis-server', '--requirepass', password],
    port: '6379',
    ready: (ip: string) => ['redis-cli', '-e', '-h', ip, '-a', password, 'PING'],
  },
  vertica: {
    // The image has only the server. The database is created without Vertica's cluster tools.
    run: [
      '--user',
      '5000:5000',
      '--entrypoint',
      'bash',
      'docker.io/opentext/vertica-k8s:25.3.0-8-minimal',
      '-c',
      `set -e
       node=v_rilo_node0001 catalog=/tmp/rilo/catalog/v_rilo_node0001_catalog
       mkdir -p /tmp/rilo/catalog /tmp/rilo/data
       vertica=/opt/vertica
       $vertica/bin/bootstrap-catalog -C rilo -D $catalog -n $node -H 127.0.0.1 -p 5433 -c 127.0.0.1 -T \
         -U dbadmin -a ${password} -A password -S /tmp/rilo/data \
         -L $vertica/config/licensing/vertica_community_edition.license.key
       $vertica/bin/vertica -D $catalog -C rilo -n $node -h 127.0.0.1 -p 5433 -P 4803 -Y ipv4 >/dev/null
       exec sleep infinity`,
    ],
    port: '5433',
    ip: '127.0.0.1',
    ready: (ip: string) =>
      `/opt/vertica/bin/vsql -h ${ip} -d rilo -U dbadmin -w ${password} -c COMMIT`.split(' '),
    pipe: bashPipe,
  },
} satisfies Record<string, Image>

async function container(id = 'rilo-ui-test', kind: keyof typeof images = 'postgres') {
  const cli = engine()
  const image: Image = images[kind]
  const remove = () => execFileSync(cli, ['rm', '-f', id], { stdio: 'ignore' })
  try {
    // An interrupted run leaves its container behind.
    remove()
  } catch {}
  execFileSync(cli, ['run', '-d', '--name', id, ...image.run], {
    stdio: ['ignore', 'ignore', 'inherit'],
  })
  try {
    // The image trusts container loopback, so connect to its own address to require the password.
    const ip =
      image.ip ??
      execFileSync(cli, ['exec', id, 'hostname', '-i'], { encoding: 'utf8' }).trim().split(' ')[0]
    await expect(() =>
      execFileSync(cli, ['exec', id, ...image.ready(ip)], { stdio: 'ignore' }),
    ).toPass({ timeout: 150_000, intervals: [500] })
    // Published ports are unreachable from Windows on some Podman setups. Tunnel through exec instead.
    const tunnel = createServer((socket) => {
      const pipe = image.pipe?.(ip, image.port) ?? ['nc', ip, image.port]
      const nc = spawn(cli, ['exec', '-i', id, ...pipe], {
        stdio: ['pipe', 'pipe', 'ignore'],
      })
      socket.pipe(nc.stdin)
      nc.stdout.pipe(socket)
      nc.on('close', () => socket.destroy())
      nc.stdin.on('error', () => {})
      socket.on('error', () => {})
      socket.on('close', () => nc.kill())
    })
    await new Promise<void>((done) => tunnel.listen(0, '127.0.0.1', done))
    return {
      port: (tunnel.address() as AddressInfo).port,
      password: image.password ?? password,
      sh: (script: string, input?: Buffer) =>
        execFileSync(cli, ['exec', '-i', id, 'sh', '-c', script], { input }),
      stop: () => (tunnel.close(), remove()),
    }
  } catch (err) {
    remove()
    throw err
  }
}

// A second server that accepts only TLS, with a certificate no system trusts.
async function tlsContainer() {
  const db = await container('rilo-ui-test-tls')
  const dir = mkdtempSync(join(tmpdir(), 'rilo-ui-cert-'))
  const stop = () => (db.stop(), rmSync(dir, { recursive: true, force: true }))
  try {
    const goroot = execFileSync('go', ['env', 'GOROOT'], { encoding: 'utf8' }).trim()
    const generate = join(goroot, 'src/crypto/tls/generate_cert.go')
    execFileSync('go', ['run', generate, '--host', '127.0.0.1', '--ca'], {
      cwd: dir,
      stdio: 'ignore',
    })
    for (const [from, to] of [
      ['cert.pem', 'server.crt'],
      ['key.pem', 'server.key'],
    ])
      db.sh(
        `cat > $PGDATA/${to} && chown postgres $PGDATA/${to} && chmod 600 $PGDATA/${to}`,
        readFileSync(join(dir, from)),
      )
    db.sh(
      `sed -i 's/^host all all all/hostssl all all all/' $PGDATA/pg_hba.conf
       grep -q '^hostssl all all all' $PGDATA/pg_hba.conf
       echo 'ssl = on' >> $PGDATA/postgresql.conf
       kill -HUP 1`,
    )
    // The reload is asynchronous.
    await sleep(1000)
    return { port: db.port, password: db.password, ca: join(dir, 'cert.pem'), stop }
  } catch (err) {
    stop()
    throw err
  }
}

/** Closes the window as a user does. */
export const close = (page: Page) => page.locator('#closeWindow').click()

/** Calls a Go method on the backend, bypassing the UI. */
export function call(page: Page, method: string, ...args: unknown[]) {
  // The page has no global runtime, so send its HTTP request. The numbers are in @wailsio/runtime.
  return page.evaluate(
    async (body) => {
      const response = await fetch('/wails/runtime', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', 'x-wails-window-name': 'main' },
        body: JSON.stringify(body),
      })
      const text = await response.text()
      if (!response.ok) throw Error(text)
      return response.headers.get('Content-Type')?.includes('json') ? JSON.parse(text) : text
    },
    {
      object: 0,
      method: 0,
      args: {
        'call-id': 'test' + Math.random(),
        methodName: 'github.com/outofstack/rilo/internal/app.App.' + method,
        args,
      },
    },
  )
}

/** One database per run: prefix_PORT names an existing one, otherwise start a container. */
const database =
  (prefix: string, start: () => Promise<Server>) =>
  // oxlint-disable-next-line no-empty-pattern -- Playwright requires a destructured argument.
  async ({}, use: (db: Server) => Promise<void>) => {
    const port = process.env[prefix + '_PORT']
    const db = port
      ? { port: Number(port), password: process.env[prefix + '_PASSWORD'] ?? '', stop() {} }
      : await start()
    await use(db)
    db.stop()
  }

export const test = base.extend<
  { rilo: Rilo },
  {
    server: Server
    tlsServer: Server & { ca: string }
    clickhouse: Server
    mongodb: Server
    cassandra: Server
    redis: Server
    vertica: Server
  }
>({
  clickhouse: [
    database('RILO_TEST_CLICKHOUSE', () => container('rilo-ui-test-clickhouse', 'clickhouse')),
    { scope: 'worker', timeout: 180_000 },
  ],
  mongodb: [
    database('RILO_TEST_MONGODB', () => container('rilo-ui-test-mongodb', 'mongodb')),
    { scope: 'worker', timeout: 180_000 },
  ],
  cassandra: [
    database('RILO_TEST_CASSANDRA', () => container('rilo-ui-test-cassandra', 'cassandra')),
    { scope: 'worker', timeout: 180_000 },
  ],
  redis: [
    database('RILO_TEST_REDIS', () => container('rilo-ui-test-redis', 'redis')),
    { scope: 'worker', timeout: 180_000 },
  ],
  vertica: [
    database('RILO_TEST_VERTICA', () => container('rilo-ui-test-vertica', 'vertica')),
    { scope: 'worker', timeout: 180_000 },
  ],
  // Started only for the tests that ask for it.
  tlsServer: [
    // oxlint-disable-next-line no-empty-pattern -- Playwright requires a destructured argument.
    async ({}, use) => {
      const db = await tlsContainer()
      await use(db)
      db.stop()
    },
    { scope: 'worker', timeout: 180_000 },
  ],
  server: [database('RILO_TEST', () => container()), { scope: 'worker', timeout: 180_000 }],
  // A fresh Rilo per test. Profiles, drafts and WebView2 data stay in a temporary folder.
  rilo: [
    async ({ server }, use) => {
      const dir = mkdtempSync(join(tmpdir(), 'rilo-ui-'))
      // expect.poll stops at an error, so a file that Rilo has not written yet is empty.
      const read = (name: string) =>
        existsSync(join(dir, name)) ? readFileSync(join(dir, name), 'utf8') : ''
      let child!: ChildProcess
      let page: Page
      const rilo: Rilo = {
        server,
        // Restarting Rilo opens a new webview, so look the page up on every use.
        page: new Proxy({} as Page, {
          get(_, key) {
            const value = Reflect.get(page, key)
            return typeof value === 'function' ? value.bind(page) : value
          },
        }),
        dir,
        profiles: join(dir, 'profiles'),
        // Answers the next native file or folder dialog. See internal/app/dialogs_uitest.go.
        pick: (path: string) => writeFileSync(join(dir, 'dialog'), path),
        asked: () => readFileSync(join(dir, 'dialog.asked'), 'utf8'),
        copied: () => read('dialog.copied'),
        opened: () => read('dialog.opened'),
        async start() {
          // DevTools of this webview, see uitest.go. A fixed port could reach a Rilo left over from another run.
          const probe = createServer()
          await new Promise<void>((done) => probe.listen(0, '127.0.0.1', done))
          const { port } = probe.address() as AddressInfo
          probe.close()
          child = spawn(join(root, 'build/ui-test/Rilo.exe'), {
            env: {
              ...process.env,
              RILO_DATA_DIR: dir,
              RILO_TEST_DIALOG: join(dir, 'dialog'),
              RILO_TEST_CDP_PORT: String(port),
              APPDATA: join(dir, 'webview'),
            },
            stdio: 'ignore',
          })
          let browser: Browser | void = undefined
          for (let i = 0; !browser; i++) {
            if (child.exitCode !== null) throw Error('Rilo exited at startup.')
            browser = await chromium
              .connectOverCDP('http://127.0.0.1:' + port)
              .catch(async (err) => {
                if (i === 100) throw err
                await sleep(100)
              })
          }
          const [context] = browser.contexts()
          page = context.pages()[0] ?? (await context.waitForEvent('page'))
          await page.setViewportSize({ width: 1280, height: 840 })
          await expect(page.locator('#databases button').first()).toBeVisible()
          // Chromium drops input that arrives before the first paint.
          await page.waitForFunction(() => performance.getEntriesByType('paint').length)
        },
        exited: () => new Promise((done) => child.once('exit', () => done())),
        // Closes the way a user does, so Rilo flushes the drafts first.
        async quit() {
          const exited = rilo.exited()
          await close(page)
          await exited
        },
      }
      try {
        await rilo.start()
        await use(rilo)
      } finally {
        // End WebView2 too. It keeps files in the temporary folder open.
        if (child.exitCode === null)
          try {
            execFileSync('taskkill', ['/pid', String(child.pid), '/t', '/f'], { stdio: 'ignore' })
          } catch {} // It exited in the meantime.
        // Remembered passwords live in the real OS vault, so remove the ones this test saved.
        const list = join(rilo.profiles, 'profiles.json')
        const saved: { ID: string; Remember: boolean }[] = existsSync(list)
          ? JSON.parse(readFileSync(list, 'utf8'))
          : []
        for (const p of saved.filter((p) => p.Remember))
          try {
            execFileSync('cmdkey', ['/delete:Rilo:' + p.ID], { stdio: 'ignore' })
          } catch {}
        // After a normal quit, WebView2 still writes files for a moment. Node's own retries miss new ones.
        await expect(() => rmSync(dir, { recursive: true, force: true })).toPass({
          timeout: 15_000,
          intervals: [250],
        })
      }
    },
    { auto: true },
  ],
  page: ({ rilo }, use) => use(rilo.page),
})

// Recreates the rilo_ui schema through Rilo's own backend, so no psql is needed.
export async function seed(page: Page, { server: { port, password } }: Rilo, extra = '') {
  const p = await call(page, 'NewProfile')
  Object.assign(p, {
    Host: '127.0.0.1',
    Port: port,
    Username: 'postgres',
    TLS: false,
    Guard: false,
  })
  const c = await call(page, 'Connect', p, password, '')
  const out = await call(
    page,
    'Run',
    c.Token,
    'seed',
    '1',
    [
      `DROP SCHEMA IF EXISTS rilo_ui CASCADE;
CREATE SCHEMA rilo_ui;
CREATE TABLE rilo_ui.items (id int PRIMARY KEY, name text NOT NULL, note text);
CREATE INDEX items_name ON rilo_ui.items (name);
INSERT INTO rilo_ui.items VALUES (1, 'bolt', NULL), (2, 'nut', ''), (3, 'gear', '=1+1');
CREATE VIEW rilo_ui.items_view AS SELECT id, name FROM rilo_ui.items;
CREATE MATERIALIZED VIEW rilo_ui.items_mv AS SELECT count(*) AS total FROM rilo_ui.items;
${extra}`,
    ],
    500,
  )
  await call(page, 'Disconnect', c.Token)
  if (out.Error) throw Error(out.Error)
}

/** Fills the new connection form and leaves it open. */
export async function fillConnection(page: Page, { server }: Rilo, o: ConnectionOptions = {}) {
  await page.getByRole('button', { name: 'New connection', exact: true }).click()
  const form = page.getByRole('dialog', { name: 'New connection' })
  await form.getByLabel('Host').fill('127.0.0.1')
  await form.getByLabel('Port').fill(String(o.port ?? server.port))
  await form.getByLabel('Database').fill(o.database ?? 'postgres')
  await form.getByLabel('Username').fill('postgres')
  await form.locator('#password').fill(o.password ?? server.password)
  await form.getByLabel('Alias (optional)').fill(o.alias ?? '')
  await form.getByLabel('Environment (optional)').selectOption(o.environment ?? '')
  await form.getByLabel('Use TLS').setChecked(o.tls ?? false)
  // Leave the default of Prod alone unless the test sets it.
  if (o.environment !== 'Prod' || o.readOnly !== undefined)
    await form.getByLabel('Read-only mode').setChecked(o.readOnly ?? false)
  await form.getByLabel('Remember password in OS vault').setChecked(o.remember ?? false)
  return form
}

export async function connect(page: Page, rilo: Rilo, o?: ConnectionOptions) {
  const form = await fillConnection(page, rilo, o)
  await form.getByRole('button', { name: 'Save & connect' }).click()
  await expect(page.locator('#modal')).toBeHidden()
  await expect(page.locator('#status')).toContainText('PostgreSQL')
}

/** Replaces the SQL in the open tab. The cursor ends at the end of the text. */
export async function write(page: Page, sql: string) {
  const editor = page.getByRole('textbox', { name: 'SQL editor' })
  await editor.click()
  await editor.press('Control+a')
  await page.keyboard.insertText(sql)
}

/** Runs the statement at the cursor and waits for its result. */
export async function run(page: Page, sql?: string) {
  if (sql) await write(page, sql)
  await page.keyboard.press('Control+Enter')
  await expect(page.locator('#count')).toHaveText(/\d+ ms/)
  await expect(page.locator('#scope')).not.toHaveText('Running…')
}

/** Grid contents without the row numbers. */
export const rows = (page: Page) =>
  page
    .locator('#grid tbody tr')
    .evaluateAll((list: HTMLTableRowElement[]) =>
      list.map((tr) => [...tr.cells].slice(1).map((c) => c.textContent)),
    )

export const tab = (page: Page, name: string) =>
  page.locator('#tabs .tab').filter({ hasText: name })

export { expect }
