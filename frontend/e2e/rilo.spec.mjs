// Every test ID matches a case in .agents/skills/ui-tests/SKILL.md.
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import {
  close,
  connect,
  expect,
  fillConnection,
  rows,
  run,
  seed,
  tab,
  test,
  write,
} from './app.mjs'

const dialog = (page) => page.locator('#modal')
const feedback = (page) => page.locator('#feedback')
const alert = (page) => page.locator('#grid [role=alert]')
const button = (scope, name) => scope.getByRole('button', { name, exact: true })

/** Runs the text and returns the single value it selects. */
async function value(page, sql) {
  await run(page, sql)
  return (await rows(page))[0][0]
}

async function disconnect(page) {
  await page.locator('#profile').click()
  await button(dialog(page), 'Disconnect').click()
}

test.describe('Connections', () => {
  test('CON-01 first launch is disconnected and new connections default to safe', async ({
    page,
  }) => {
    await expect(page.locator('#status')).toHaveText('Disconnected')
    await expect(page.locator('#activity')).toBeDisabled()
    await button(page, 'Add a connection').click()
    const form = dialog(page)
    await expect(form.getByLabel('Port')).toHaveValue('5432')
    await expect(form.getByLabel('Database')).toHaveValue('postgres')
    await expect(form.getByLabel('Use TLS')).toBeChecked()
    await expect(form.getByLabel('Read-only mode')).toBeChecked()
    await expect(form.getByLabel('Remember password in OS vault')).not.toBeChecked()
  })

  test('CON-02 checkboxes and environment update the form', async ({ page, rilo }) => {
    const form = await fillConnection(page, rilo)
    const hint = page.locator('#hint')
    const alias = form.getByLabel('Alias (optional)')
    await expect(alias).toHaveAttribute('placeholder', 'postgres @ 127.0.0.1')
    await expect(hint).toHaveText(/TLS is off.*Writes enabled/)
    await form.getByLabel('Use TLS').check()
    await expect(hint).not.toContainText('TLS is off')
    await form.getByLabel('Environment (optional)').selectOption('Prod')
    await expect(alias).toHaveAttribute('placeholder', 'Prod · postgres @ 127.0.0.1')
    await expect(form.getByLabel('Read-only mode')).toBeChecked()
    await expect(form.getByLabel('Read-only mode')).toBeDisabled()
    await expect(hint).toContainText('Writes and imports are blocked')
    await form.getByLabel('Environment (optional)').selectOption('Test')
    await expect(form.getByLabel('Read-only mode')).toBeEnabled()
  })

  test('CON-03 Test connection reports the server without saving', async ({ page, rilo }) => {
    const form = await fillConnection(page, rilo)
    await button(form, 'Test connection').click()
    await expect(feedback(page)).toHaveText(
      /Connected · PostgreSQL .+ · postgres as postgres · \d+ ms/,
    )
    await button(form, 'Close').click()
    await expect(button(page, 'Add a connection')).toBeVisible()
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('CON-04 Save & connect shows the target and its safety state', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Inventory', environment: 'Prod' })
    await expect(page.locator('#alias')).toHaveText('Inventory')
    await expect(page.locator('#environment')).toHaveText('PROD')
    await expect(page.locator('#guard')).toHaveText('Read-only')
    await expect(page.locator('#status')).toHaveText(
      /PostgreSQL .+ · 127\.0\.0\.1:\d+ · Unencrypted/,
    )
    await expect(page.locator('#databases').getByLabel('PostgreSQL, connected')).toBeVisible()
    await run(page)
    expect(await rows(page)).toEqual([['postgres', 'postgres']])
  })

  for (const [name, options, error] of [
    ['wrong password', { password: 'wrong' }, 'authentication failed (28P01)'],
    ['missing database', { database: 'rilo_missing' }, 'database does not exist'],
    ['TLS against a server without it', { tls: true }, 'Check host, port and server TLS support'],
    ['closed port', { port: 1 }, 'connection failed. Check host and port'],
  ])
    test('CON-05 a failed connection explains why: ' + name, async ({ page, rilo }) => {
      const form = await fillConnection(page, rilo, options)
      await button(form, 'Save & connect').click()
      await expect(feedback(page)).toContainText(error)
      await expect(button(form, 'Save & connect')).toBeEnabled()
      await expect(page.locator('#status')).toHaveText('Disconnected')
    })

  test('CON-06 save, duplicate, reject a repeated alias, delete', async ({ page, rilo }) => {
    const form = await fillConnection(page, rilo, { alias: 'One', readOnly: true })
    await button(form, 'Save').click()
    await expect(page.locator('#heading')).toHaveText('Connections')
    await button(dialog(page), 'Duplicate').click()
    const alias = dialog(page).getByLabel('Alias (optional)')
    await expect(alias).toHaveValue('One copy')
    await alias.fill('one')
    await button(dialog(page), 'Save').click()
    await expect(feedback(page)).toContainText('connection name already in use')
    await alias.fill('Two')
    await button(dialog(page), 'Save').click()
    await expect(page.locator('#databases .name')).toHaveText(['One', 'Two'])
    await dialog(page).locator('.list button', { hasText: 'Two' }).click()
    await button(dialog(page), 'Delete').click()
    await button(dialog(page), 'Delete connection').click()
    await expect(page.locator('#databases .name')).toHaveText(['One'])
  })

  test('CON-07 a remembered password works until TLS changes', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Vault', remember: true })
    expect(readFileSync(join(rilo.profiles, 'profiles.json'), 'utf8')).not.toContain(
      rilo.server.password,
    )
    await disconnect(page)
    await button(page, 'Reconnect').click()
    await expect(page.locator('#password')).toHaveAttribute('placeholder', 'Saved in OS vault')
    await button(dialog(page), 'Connect').click()
    await expect(page.locator('#status')).toContainText('PostgreSQL')
    await disconnect(page)
    await button(page, 'Reconnect').click()
    await button(dialog(page), 'Edit connection').click()
    await dialog(page).getByLabel('Use TLS').check()
    await button(dialog(page), 'Save').click()
    await expect(feedback(page)).toContainText('enter the password for this target')
  })

  test('CON-08 disconnect keeps the tab and reconnect resumes it', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'SELECT 42 AS answer;')
    await disconnect(page)
    await expect(page.locator('#target')).toHaveText('Disconnected')
    await expect(page.locator('#run')).toBeDisabled()
    await expect(page.locator('.cm-content')).toHaveText('SELECT 42 AS answer;')
    expect(await rows(page)).toEqual([['42']])
    await button(page, 'Reconnect').click()
    await page.locator('#password').fill(rilo.server.password)
    await button(dialog(page), 'Connect').click()
    await expect(page.locator('#modal')).toBeHidden()
    expect(await value(page, 'SELECT 43;')).toBe('43')
  })

  test('CON-09 an open transaction blocks Disconnect', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'BEGIN;')
    await disconnect(page)
    await expect(dialog(page)).toContainText('finish open transactions before disconnecting')
    await button(dialog(page), 'Close').click()
    await button(page, 'Rollback').click()
    await expect(page.locator('#rollback')).toBeHidden()
    await disconnect(page)
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('CON-12 a failed Save & connect keeps the working password', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Vault', remember: true })
    await disconnect(page)
    await button(page, 'Reconnect').click()
    await button(dialog(page), 'Edit connection').click()
    await page.locator('#password').fill('wrong')
    await button(dialog(page), 'Save & connect').click()
    await expect(feedback(page)).toContainText('authentication failed (28P01)')
    await button(dialog(page), 'Close').click()
    await button(page, 'Reconnect').click()
    await button(dialog(page), 'Connect').click()
    await expect(page.locator('#status')).toContainText('PostgreSQL')
  })

  test('CON-13 pointing a connection elsewhere clears its old results', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Moved' })
    await run(page)
    await disconnect(page)
    await button(page, 'Reconnect').click()
    await button(dialog(page), 'Edit connection').click()
    await dialog(page).getByLabel('Database').fill('template1')
    await button(dialog(page), 'Save').click()
    await expect(page.locator('#heading')).toHaveText('Connections')
    await expect(page.locator('#count')).toBeEmpty()
    await expect(page.locator('#grid tbody tr')).toHaveCount(0)
    await expect(page.locator('.cm-content')).toContainText('current_database()')
  })

  test('CON-10 idle_timeout_minutes disconnects an idle database', async ({ page, rilo }) => {
    test.setTimeout(150_000)
    await saveWithOptions(page, rilo, 'idle_timeout_minutes = 1')
    await expect(page.locator('#status')).toContainText('PostgreSQL')
    await expect(page.locator('#status')).toHaveText('Disconnected', { timeout: 100_000 })
    await expect(page.locator('#reconnect')).toBeVisible()
  })

  test('CON-11 an invalid advanced file names the problem', async ({ page, rilo }) => {
    await saveWithOptions(page, rilo, 'connect_timeout_seconds = 0')
    await expect(feedback(page)).toContainText('connect timeout must be 1–60 seconds')
  })
})

test.describe('TLS', () => {
  test.skip(!!process.env.RILO_TEST_PORT, 'Needs a container configured for TLS')

  test('TLS-01 without TLS, a server that requires it says to turn it on', async ({
    page,
    rilo,
    tlsServer,
  }) => {
    const form = await fillConnection(page, rilo, { port: tlsServer.port, tls: false })
    await button(form, 'Save & connect').click()
    await expect(feedback(page)).toContainText('The server may require TLS. Turn on Use TLS')
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('TLS-02 an untrusted certificate is refused', async ({ page, rilo, tlsServer }) => {
    const form = await fillConnection(page, rilo, { port: tlsServer.port, tls: true })
    await button(form, 'Save & connect').click()
    await expect(feedback(page)).toContainText('TLS certificate verification failed')
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('TLS-03 ca_file makes the connection encrypted and verified', async ({
    page,
    rilo,
    tlsServer,
  }) => {
    await saveWithOptions(page, rilo, `ca_file = '${tlsServer.ca}'`, {
      port: tlsServer.port,
      tls: true,
    })
    await expect(page.locator('#status')).toContainText('TLS verified')
    const sql = 'SELECT ssl FROM pg_stat_ssl WHERE pid = pg_backend_pid();'
    expect(await value(page, sql)).toBe('t')
  })

  test('TLS-04 a wrong password over TLS blames the password', async ({
    page,
    rilo,
    tlsServer,
  }) => {
    const { port, ca } = tlsServer
    await saveWithOptions(page, rilo, `ca_file = '${ca}'`, { port, tls: true })
    await expect(page.locator('#status')).toContainText('TLS verified')
    await disconnect(page)
    await button(page, 'Reconnect').click()
    await page.locator('#password').fill('wrong')
    await button(dialog(page), 'Connect').click()
    await expect(feedback(page)).toContainText('authentication failed (28P01)')
    await expect(feedback(page)).not.toContainText('TLS')
  })
})

// "Edit advanced file" opens Notepad, so write the TOML file it would edit.
async function saveWithOptions(page, rilo, toml, options) {
  const form = await fillConnection(page, rilo, options)
  await button(form, 'Save').click()
  await expect(page.locator('#heading')).toHaveText('Connections')
  const [profile] = JSON.parse(readFileSync(join(rilo.profiles, 'profiles.json'), 'utf8'))
  writeFileSync(join(rilo.profiles, profile.ID + '.toml'), toml)
  await button(dialog(page), 'Close').click()
  await page.locator('#databases button').click()
  await page.locator('#password').fill(rilo.server.password)
  await button(dialog(page), 'Connect').click()
}

test.describe('Queries', () => {
  test('SQL-01 runs exactly the selected text', async ({ page, rilo }) => {
    await connect(page, rilo)
    await write(page, 'SELECT 1 AS a;\nSELECT 2 AS b;\nSELECT 3 AS c;')
    await page.keyboard.press('Control+Home')
    await page.keyboard.press('ArrowDown')
    await page.keyboard.press('Shift+End')
    await expect(page.locator('#scope')).toHaveText('Run selection · L2')
    await run(page)
    expect(await rows(page)).toEqual([['2']])
    await expect(page.locator('#sets')).toBeHidden()
  })

  test('SQL-02 runs the statement at the cursor', async ({ page, rilo }) => {
    await connect(page, rilo)
    await write(page, "SELECT ';' AS a;\nSELECT\n  2 AS b;")
    await expect(page.locator('#scope')).toHaveText('Run statement · L2–3')
    await run(page)
    expect(await rows(page)).toEqual([['2']])
    await expect(page.locator('#source')).toHaveText('L2–3')
  })

  test('SQL-03 previews and runs a whole script', async ({ page, rilo }) => {
    await connect(page, rilo)
    await write(page, 'SELECT 1 AS a;\nSELECT 2 AS b;')
    await button(page, 'Run script preview').click()
    await expect(dialog(page).locator('pre')).toHaveText('SELECT 1 AS a;\nSELECT 2 AS b;')
    await button(dialog(page), 'Run script').click()
    const sets = page.getByLabel('Statement result')
    await expect(sets.locator('option')).toHaveText(['1 · SELECT 1', '2 · SELECT 1'])
    expect(await rows(page)).toEqual([['1']])
    await sets.selectOption({ index: 1 })
    expect(await rows(page)).toEqual([['2']])
  })

  test('SQL-04 Earlier SQL shows the query behind the grid', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'SELECT 1 AS before;')
    await write(page, 'SELECT 2 AS after;')
    await page.locator('#source').click()
    await expect(page.locator('#source')).toHaveText('Earlier SQL')
    await expect(dialog(page).locator('pre')).toHaveText('SELECT 1 AS before')
    await expect(page.locator('.cm-content')).toHaveText('SELECT 2 AS after;')
  })

  test('SQL-05 shows PostgreSQL errors with code and position', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'SELECT missing_column;')
    await expect(alert(page)).toHaveText(
      '42703 · column "missing_column" does not exist (position 8)',
    )
    await expect(page.locator('#exportData')).toBeDisabled()
  })

  test('SQL-06 read-only mode blocks writes and multiple statements', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo, { readOnly: true })
    await run(page, 'DELETE FROM rilo_ui.items;')
    await expect(alert(page)).toContainText('Read-only mode blocks writes')
    await run(page, 'WITH gone AS (DELETE FROM rilo_ui.items RETURNING *) SELECT * FROM gone;')
    await expect(alert(page)).toContainText('25006')
    await write(page, 'SELECT 1; SELECT 2;')
    await page.keyboard.press('Control+a')
    await run(page)
    await expect(alert(page)).toContainText('Read-only mode runs one query at a time')
    expect(await value(page, 'SELECT count(*) FROM rilo_ui.items;')).toBe('3')
  })

  test('SQL-07 commits and rolls back explicit transactions', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    const target = page.locator('#target')
    for (const [end, left] of [
      ['Rollback', '3'],
      ['Commit', '0'],
    ]) {
      await run(page, 'BEGIN;')
      await expect(target).toHaveText('Transaction open')
      await expect(tab(page, 'TX')).toBeVisible()
      await run(page, 'DELETE FROM rilo_ui.items;')
      await expect(page.locator('#grid')).toHaveText('DELETE 3')
      await button(page, end).click()
      await expect(page.locator('#commit')).toBeHidden()
      expect(await value(page, 'SELECT count(*) FROM rilo_ui.items;')).toBe(left)
    }
  })

  test('SQL-08 a failed transaction only offers Rollback', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'BEGIN;')
    await run(page, 'SELECT 1/0;')
    await expect(page.locator('#target')).toHaveText('Transaction failed')
    await expect(page.locator('#commit')).toBeHidden()
    await button(page, 'Rollback').click()
    await expect(page.locator('#rollback')).toBeHidden()
    expect(await value(page, 'SELECT 1;')).toBe('1')
  })

  test('SQL-09 Cancel interrupts a running query', async ({ page, rilo }) => {
    await connect(page, rilo)
    await write(page, 'SELECT pg_sleep(30);')
    await page.locator('#run').click()
    await expect(page.locator('#grid')).toHaveText('Waiting for PostgreSQL…')
    // Give the server time to start the statement.
    await page.waitForTimeout(1000)
    await button(page, 'Cancel').click()
    await expect(alert(page)).toHaveText('Statement cancelled by PostgreSQL.')
    expect(await value(page, 'SELECT 1;')).toBe('1')
  })

  test('SQL-10 query_timeout_seconds stops a long query', async ({ page, rilo }) => {
    await saveWithOptions(page, rilo, 'query_timeout_seconds = 1')
    await expect(page.locator('#modal')).toBeHidden()
    await run(page, 'SELECT pg_sleep(30);')
    await expect(alert(page)).toHaveText('Statement cancelled after timeout.')
  })

  test('SQL-11 limits the preview to 500 rows', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'SELECT * FROM generate_series(1, 501);')
    await expect(page.locator('#count')).toHaveText(/^500 rows · \d+ ms · Preview limited$/)
    await expect(page.locator('#grid tbody tr')).toHaveCount(500)
  })

  test('SQL-12 distinguishes NULL and escapes HTML', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, "SELECT NULL::text AS n, '' AS e, 'NULL' AS t, '<b>x</b>' AS h;")
    expect(await rows(page)).toEqual([['NULL', '', 'NULL', '<b>x</b>']])
    await expect(page.locator('#grid td.null')).toHaveCount(1)
  })

  test('SQL-13 exports the loaded rows to CSV and JSON Lines files', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    await run(page, 'SELECT id, note FROM rilo_ui.items ORDER BY id;')
    for (const [format, content] of [
      ['CSV', "id,note\n1,\n2,\n3,'=1+1\n"],
      ['JSON Lines', '{"id":"1","note":null}\n{"id":"2","note":""}\n{"id":"3","note":"=1+1"}\n'],
    ]) {
      const file = join(rilo.dir, format)
      rilo.pick(file)
      await button(page, 'Export').click()
      await expect(dialog(page)).toContainText('3 rows.')
      await button(dialog(page), format).click()
      await expect.poll(() => existsSync(file) && readFileSync(file, 'utf8')).toBe(content)
    }
  })
})

test.describe('Objects', () => {
  test.beforeEach(({ page, rilo }) => seed(page, rilo))

  const object = (page, name) => page.locator('#tree .object').filter({ hasText: name })
  async function find(page, text) {
    await page.keyboard.press('Control+p')
    await expect(page.locator('#filter')).toBeFocused()
    await page.keyboard.insertText(text)
  }

  test('OBJ-01 finds and previews an object from the keyboard', async ({ page, rilo }) => {
    await connect(page, rilo)
    await find(page, 'rilo_ui.items')
    await expect(page.locator('#tree .object')).toHaveCount(3)
    await expect(page.getByRole('button', { name: 'items, table' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'items_view, view' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'items_mv, materialized view' })).toBeVisible()
    await page.keyboard.press('Enter')
    await page.keyboard.press('Enter')
    await expect(page.locator('.cm-content')).toHaveText(
      'SELECT * FROM "rilo_ui"."items" LIMIT 50;',
    )
    await expect(page.locator('#grid tbody tr')).toHaveCount(3)
    await find(page, 'no such object')
    await expect(page.locator('#tree')).toHaveText('No matching objects')
  })

  test('OBJ-02 Details lists columns, constraints and indexes', async ({ page, rilo }) => {
    await connect(page, rilo)
    await find(page, 'rilo_ui.items')
    await button(page, 'Actions for items').click()
    await button(page, 'Details…').click()
    await expect(page.locator('#heading')).toHaveText('"rilo_ui"."items"')
    const [columns, constraints, indexes] = await dialog(page).locator('pre').allTextContents()
    expect(columns).toMatch(/id.*integer[\s\S]*name.*text[\s\S]*note.*text/)
    expect(constraints).toContain('PRIMARY KEY (id)')
    expect(indexes).toContain('items_name')
  })

  test('OBJ-03 Generate SQL opens drafts that cannot change rows', async ({ page, rilo }) => {
    await connect(page, rilo)
    for (const [kind, sql] of [
      ['UPDATE', 'WHERE false;'],
      ['DELETE', /DELETE FROM "rilo_ui"\."items"\s*WHERE false;/],
      ['INSERT', 'VALUES ($1, $2, $3);'],
      ['DDL', 'CREATE TABLE "rilo_ui"."items"'],
    ]) {
      await find(page, 'rilo_ui.items')
      await button(page, 'Actions for items').click()
      await button(page, 'Generate SQL…').click()
      await button(dialog(page), kind).click()
      await expect(page.locator('.cm-content')).toContainText(sql)
      await expect(page.locator('#count')).toBeEmpty()
    }
  })

  test('OBJ-04 Copy schema copies names and types only', async ({ page, rilo }) => {
    await connect(page, rilo)
    await find(page, 'rilo_ui.items')
    await button(page, 'Actions for items').click()
    await button(page, 'Copy schema…').click()
    await button(dialog(page), 'Copy').click()
    await expect(dialog(page)).toBeHidden()
    const copied = rilo.copied()
    expect(copied).toMatch(/^"rilo_ui"\."items" \(\n[\s\S]*integer[\s\S]*\n\)$/)
    expect(copied).not.toContain('bolt')
  })

  test('OBJ-05 Import CSV is offered only for writable tables', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Writable' })
    for (const [name, enabled] of [
      ['items', true],
      ['items_view', false],
      ['items_mv', false],
    ]) {
      await find(page, 'rilo_ui.items')
      await button(page, 'Actions for ' + name).click()
      await expect(page.locator('#importData')).toBeEnabled({ enabled })
      await page.keyboard.press('Escape')
    }
    await connect(page, rilo, { alias: 'Guarded', readOnly: true })
    await find(page, 'rilo_ui.items')
    await button(page, 'Actions for items').click()
    await expect(page.locator('#importData')).toBeDisabled()
  })

  test('OBJ-06 Refresh shows new objects and schemas collapse', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'CREATE TABLE rilo_ui.fresh (id int);')
    await expect(page.locator('#grid')).toHaveText('CREATE TABLE')
    await page.locator('#tree .schema', { hasText: 'rilo_ui' }).click()
    await expect(object(page, 'items')).toHaveCount(3)
    await expect(object(page, 'fresh')).toHaveCount(0)
    await button(page, 'Refresh objects').click()
    await expect(object(page, 'fresh')).toBeVisible()
    await page.locator('#tree .schema', { hasText: 'rilo_ui' }).click()
    await expect(object(page, 'fresh')).toHaveCount(0)
  })

  test('OBJ-07 Activity lists the sessions Rilo opened', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'SELECT 1;')
    await button(page, 'Activity').click()
    await expect(page.locator('#heading')).toHaveText('Activity · postgres')
    await expect(dialog(page).locator('tbody tr', { hasText: 'Rilo' }).first()).toBeVisible()
  })

  test('OBJ-08 Import CSV appends rows, or none if the file is wrong', async ({ page, rilo }) => {
    await connect(page, rilo)
    const file = join(rilo.dir, 'rows.csv')
    rilo.pick(file)
    async function load(csv) {
      writeFileSync(file, csv)
      await find(page, 'rilo_ui.items')
      await button(page, 'Actions for items').click()
      await button(page, 'Import CSV…').click()
    }
    await load('id,name,note\n4,cog,\n5,"a, b",hi\n')
    await expect(dialog(page)).toContainText('2 rows appended to "rilo_ui"."items"')
    expect(rilo.asked()).toContain(
      `Append to postgres @ 127.0.0.1:${rilo.server.port} / postgres / "rilo_ui"."items"?`,
    )
    expect(rilo.asked()).toContain('First row: 4 | cog | ')
    await button(dialog(page), 'Close').click()
    await run(page, 'SELECT * FROM rilo_ui.items WHERE id > 3 ORDER BY id;')
    // The empty field is an empty string, not NULL.
    expect(await rows(page)).toEqual([
      ['4', 'cog', ''],
      ['5', 'a, b', 'hi'],
    ])
    await load('id,name\n6,ok\n4,repeated\n')
    await expect(dialog(page)).toContainText('data row 2')
    await expect(dialog(page)).toContainText('duplicate key')
    await button(dialog(page), 'Close').click()
    expect(await value(page, 'SELECT count(*) FROM rilo_ui.items;')).toBe('5')
  })
})

test.describe('Tabs, drafts and settings', () => {
  const pid = 'SELECT pg_backend_pid();'
  const saved = (dir) => readdirSync(dir).map((name) => readFileSync(join(dir, name), 'utf8'))

  test('TAB-01 each tab and database keeps its own session and results', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'First' })
    const first = await value(page, pid)
    await button(page, 'New query').click()
    const second = await value(page, pid)
    await connect(page, rilo, { alias: 'Second', database: 'template1' })
    const third = await value(page, pid)
    expect(await value(page, 'SELECT current_database();')).toBe('template1')
    expect(new Set([first, second, third]).size).toBe(3)
    await expect(page.locator('#databases .connected')).toHaveCount(2)
    await page.locator('#databases button', { hasText: 'First' }).click()
    await expect(page.locator('#alias')).toHaveText('First')
    expect(await rows(page)).toEqual([[second]])
    await tab(page, 'First').first().getByRole('button').first().click()
    expect(await rows(page)).toEqual([[first]])
    expect(await value(page, pid)).toBe(first)
    expect(await value(page, 'SELECT current_database();')).toBe('postgres')
  })

  test('TAB-02 closing a tab confirms and rolls back its transaction', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    await button(page, 'New query').click()
    await run(page, 'BEGIN;')
    await run(page, 'DELETE FROM rilo_ui.items;')
    await button(tab(page, 'TX'), 'Close tab').click()
    await expect(dialog(page)).toContainText('Any open transaction in this tab will roll back')
    await button(dialog(page), 'Close').click()
    await expect(page.locator('#tabs .tab')).toHaveCount(2)
    await button(tab(page, 'TX'), 'Close tab').click()
    await button(dialog(page), 'Discard and close').click()
    await expect(page.locator('#tabs .tab')).toHaveCount(1)
    expect(await value(page, 'SELECT count(*) FROM rilo_ui.items;')).toBe('3')
    await button(page, 'New query').click()
    await button(page.locator('#tabs .active'), 'Close tab').click()
    await expect(page.locator('#tabs .tab')).toHaveCount(1)
    await expect(dialog(page)).toBeHidden()
  })

  test('DRF-01 quitting saves the SQL and restarting restores it offline', async ({
    page,
    rilo,
  }) => {
    await connect(page, rilo, { alias: 'Drafts' })
    await run(page, "SELECT 'kept — ünïcode';")
    await expect(page.locator('#saveState')).toHaveText('Unsaved')
    await rilo.quit()
    const folder = join(rilo.profiles, 'drafts')
    const [file, ...others] = readdirSync(folder)
    expect(others).toEqual([])
    expect(readFileSync(join(folder, file), 'utf8')).toBe("SELECT 'kept — ünïcode';")
    await rilo.start()
    await expect(page.locator('.cm-content')).toHaveText("SELECT 'kept — ünïcode';")
    await expect(page.locator('#status')).toHaveText('Disconnected')
    await expect(page.locator('#count')).toBeEmpty()
    await button(page.locator('#tabs .active'), 'Close tab').click()
    await button(dialog(page), 'Discard and close').click()
    await expect(page.locator('#tabs .tab')).toHaveCount(0)
    expect(readdirSync(folder)).toEqual([])
  })

  test('DRF-02 a failed save on quit offers to keep working or quit', async ({ page, rilo }) => {
    // A file where the drafts folder belongs makes every save fail.
    mkdirSync(rilo.profiles, { recursive: true })
    writeFileSync(join(rilo.profiles, 'drafts'), '')
    await connect(page, rilo)
    await write(page, 'SELECT 1;')
    await close(page)
    await expect(page.locator('#heading')).toHaveText('SQL drafts could not be saved')
    await button(dialog(page), 'Close').click()
    await expect(page.locator('.cm-content')).toHaveText('SELECT 1;')
    await expect(page.locator('#saveState')).toHaveText('Autosave failed')
    await close(page)
    const exited = rilo.exited()
    await button(dialog(page), 'Quit without saving').click()
    await exited
  })

  test('DRF-03 saves changed tabs every three minutes', async ({ page, rilo }) => {
    await page.clock.install()
    await page.reload()
    await expect(page.locator('#databases button').first()).toBeVisible()
    await connect(page, rilo)
    await write(page, 'SELECT 3;')
    const folder = join(rilo.profiles, 'drafts')
    expect(existsSync(folder)).toBe(false)
    await page.clock.fastForward('03:00')
    await expect(page.locator('#saveState')).toBeEmpty()
    expect(saved(folder)).toEqual(['SELECT 3;'])
  })

  test('DRF-04 one unwritable draft does not stop the others from saving', async ({
    page,
    rilo,
  }) => {
    await connect(page, rilo)
    await write(page, 'SELECT 1;')
    await button(page, 'New query').click()
    await write(page, 'SELECT 2;')
    await rilo.quit()
    await rilo.start()
    const folder = join(rilo.profiles, 'drafts')
    const [first, second] = readdirSync(folder)
    // A folder in place of the file makes saving that tab fail.
    rmSync(join(folder, first))
    mkdirSync(join(folder, first))
    for (const [index, sql] of ['SELECT 10;', 'SELECT 20;'].entries()) {
      await page.locator('#tabs .tab').nth(index).getByRole('button').first().click()
      await write(page, sql)
    }
    await page.waitForTimeout(250)
    await close(page)
    await expect(page.locator('#heading')).toHaveText('SQL drafts could not be saved')
    expect(readFileSync(join(folder, second), 'utf8')).toBe('SELECT 20;')
  })

  test('DRF-05 lists drafts it cannot open and restores the rest', async ({ page, rilo }) => {
    await connect(page, rilo)
    await write(page, 'SELECT 1;')
    await button(page, 'New query').click()
    await write(page, 'SELECT 2;')
    await rilo.quit()
    const [first] = readdirSync(join(rilo.profiles, 'drafts'))
    execFileSync('icacls', [join(rilo.profiles, 'drafts', first), '/deny', '*S-1-1-0:(RD)'])
    await rilo.start()
    await expect(page.locator('#heading')).toHaveText('Some SQL drafts could not be opened')
    await expect(dialog(page).locator('pre')).toHaveText(first)
    await expect(page.locator('.cm-content')).toHaveText('SELECT 2;')
  })

  test('SET-01 can disconnect the previous database, and remembers the choice', async ({
    page,
    rilo,
  }) => {
    const option = () =>
      dialog(page).getByLabel('Disconnect the previous database when connecting to another')
    await button(page, 'Settings').click()
    await expect(option()).not.toBeChecked()
    await expect(page.locator('#folderPath')).toHaveText(join(rilo.profiles, 'drafts'))
    await option().check()
    await button(dialog(page), 'Save settings').click()
    await connect(page, rilo, { alias: 'First' })
    await connect(page, rilo, { alias: 'Second' })
    await expect(page.locator('#databases .connected .name')).toHaveText(['Second'])
    await expect(tab(page, 'First')).toHaveClass(/offline/)
    await rilo.quit()
    await rilo.start()
    await button(page, 'Settings').click()
    await expect(option()).toBeChecked()
  })

  test('SET-02 SQL files are saved in the chosen folder', async ({ page, rilo }) => {
    const before = join(rilo.profiles, 'drafts')
    const chosen = join(rilo.dir, 'My SQL')
    mkdirSync(chosen)
    await connect(page, rilo)
    await write(page, 'SELECT 1;')
    await rilo.quit()
    expect(saved(before)).toEqual(['SELECT 1;'])

    await rilo.start()
    await button(page, 'Settings').click()
    rilo.pick('')
    await button(dialog(page), 'Choose folder…').click()
    await expect(page.locator('#folderPath')).toHaveText(before)
    rilo.pick(chosen)
    await button(dialog(page), 'Choose folder…').click()
    await expect(page.locator('#folderPath')).toHaveText(chosen)
    expect(saved(chosen)).toEqual([])
    await button(dialog(page), 'Save settings').click()
    await expect(dialog(page)).toBeHidden()
    expect(saved(chosen)).toEqual(['SELECT 1;'])

    await write(page, 'SELECT 2;')
    await rilo.quit()
    expect(saved(chosen)).toEqual(['SELECT 2;'])
    expect(saved(before)).toEqual(['SELECT 1;'])
    await rilo.start()
    await expect(page.locator('.cm-content')).toHaveText('SELECT 2;')
  })

  test('LAY-01 the dividers resize from the keyboard', async ({ page }) => {
    const results = page.getByRole('separator', { name: 'Results height' })
    const height = async () => (await page.locator('#grid').boundingBox()).height
    const before = await height()
    await results.press('ArrowUp')
    await expect(results).toHaveAttribute('aria-valuenow', '65')
    expect(await height()).toBeGreaterThan(before)
    await results.dblclick()
    await expect(results).toHaveAttribute('aria-valuenow', '60')
    const side = page.getByRole('separator', { name: 'Object browser width' })
    await side.press('ArrowRight')
    await expect(side).toHaveAttribute('aria-valuenow', '250')
  })

  test('LAY-02 the window buttons work, also over a dialog', async ({ page, rilo }) => {
    // The page keeps its emulated size, but outerWidth is the real window's.
    const width = () => page.evaluate(() => outerWidth)
    const normal = await width()
    const toggle = async () => {
      await button(page, 'Maximize').click()
      await expect.poll(width).toBeGreaterThan(normal)
      await button(page, 'Restore').click()
      await expect.poll(width).toBe(normal)
      await expect(button(page, 'Maximize')).toBeVisible()
    }
    await toggle()
    await page.locator('#settings').click()
    await toggle()
    await page.keyboard.press('Escape')
    await expect(dialog(page)).toBeHidden()
    await rilo.quit()
  })
})
