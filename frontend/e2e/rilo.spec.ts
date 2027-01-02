// Every test ID matches a case in .agents/skills/ui-tests/SKILL.md.
import { execFileSync } from 'node:child_process'
import { existsSync, mkdirSync, readdirSync, readFileSync, rmdirSync, rmSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createServer as createTCPServer, type AddressInfo } from 'node:net'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import type { Locator, Page } from '@playwright/test'
import {
  call,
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
} from './app.ts'
import type { ConnectionOptions, Rilo, Server } from './app.ts'

const dialog = (page: Page) => page.locator('#modal')
const feedback = (page: Page) => page.locator('#feedback')
const alert = (page: Page) => page.locator('#grid [role=alert]')
const button = (scope: Page | Locator, name: string | RegExp) =>
  scope.getByRole('button', { name, exact: true })

/** Runs the text and returns the single value it selects. */
async function value(page: Page, sql: string) {
  await run(page, sql)
  return (await rows(page))[0][0]
}

/** Runs the text as a script. */
async function script(page: Page, text: string) {
  await write(page, text)
  await page.locator('#script').click()
  await button(dialog(page), 'Run script').click()
  await expect(page.locator('#count')).toHaveText(/\d+ ms/)
}

/** Opens the context menu of a cell and chooses an item. */
async function choose(page: Page, cell: string, item: string) {
  await page.getByRole('grid', { name: 'Query results' }).getByRole('gridcell', { name: cell, exact: true }).click({
    button: 'right',
  })
  await button(page.locator('#cellMenu'), item).click()
}

/** Inserts the highlighted suggestion. The list ignores keys for a moment after it opens. */
const accept = (page: Page, suggestions: Locator) =>
  expect(async () => {
    await page.keyboard.press('Enter')
    await expect(suggestions).toHaveCount(0, { timeout: 100 })
  }).toPass()

/** Saves the open connection form and waits for the connection. */
async function save(page: Page, engine: string, readOnly: boolean) {
  await dialog(page).getByLabel('Read-only mode').setChecked(readOnly)
  await button(dialog(page), 'Save & connect').click()
  await expect(dialog(page)).toBeHidden()
  await expect(page.locator('#status')).toContainText(engine)
}

async function disconnect(page: Page) {
  await page.locator('#profile').click()
  await button(dialog(page).locator('.row:has([aria-current=true])'), 'Disconnect…').click()
  await button(dialog(page), 'Disconnect').click()
}

test.describe('Connections', () => {
  test('CON-01 first launch is disconnected and new connections default to safe', async ({
    page,
  }) => {
    await expect(page.locator('#status')).toHaveText('Disconnected')
    await expect(page.locator('#activity')).toBeDisabled()
    await expect(page.locator('#databaseInfo')).toBeDisabled()
    await button(page, 'Add a connection').click()
    const form = dialog(page)
    const host = form.getByLabel('Host')
    await expect(host).toHaveValue('')
    await expect(host).toHaveAttribute('placeholder', 'e.g. 127.0.0.1')
    await button(form, 'Test connection').click()
    await expect(host).toBeFocused()
    expect(await host.evaluate((el: HTMLInputElement) => el.validity.valueMissing)).toBe(true)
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
    await page.emulateMedia({ colorScheme: 'light' })
    const warnings = hint.locator('.danger')
    await expect(warnings).toHaveCount(2)
    await expect(warnings.first()).toHaveCSS('color', 'rgb(148, 44, 53)')
    await form.getByLabel('Use TLS').check()
    await expect(hint).not.toContainText('TLS is off')
    await form.getByLabel('Environment (optional)').selectOption('Prod')
    await expect(alias).toHaveAttribute('placeholder', 'Prod · R/O · postgres @ 127.0.0.1')
    await expect(form.getByLabel('Read-only mode')).toBeChecked()
    await expect(hint).toContainText('Writes and imports are blocked')
    await expect(warnings).toHaveCount(0)
    await form.getByLabel('Use TLS').uncheck()
    await expect(warnings).toHaveText('TLS is off. Traffic is unencrypted.')
    await form.getByLabel('Use TLS').check()
    await form.getByLabel('Read-only mode').uncheck()
    await expect(warnings).toContainText('Writes enabled')
    await expect(warnings).toHaveCSS('color', 'rgb(148, 44, 53)')
    await expect(alias).toHaveAttribute('placeholder', 'Prod · postgres @ 127.0.0.1')
    await form.getByLabel('Use TLS').uncheck()
    await button(form, 'Save & connect').click()
    await expect(page.locator('#environment')).toHaveText('PROD')
    await expect(page.locator('#guard')).toHaveText('Writes enabled')
    await expect(page.locator('#guard')).toHaveCSS('color', 'rgb(148, 44, 53)')
    await page.emulateMedia({ colorScheme: 'dark' })
    await expect(page.locator('#guard')).toHaveCSS('color', 'rgb(246, 166, 171)')
    await expect(page.locator('#databases').getByLabel('Read-only')).toHaveCount(0)
    await disconnect(page)
    await button(page, 'Reconnect').click()
    await button(dialog(page), 'Edit connection').click()
    await expect(dialog(page).getByLabel('Read-only mode')).not.toBeChecked()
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
  ] as const)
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
    await button(dialog(page).locator('.list .row', { hasText: 'Two' }), 'Edit…').click()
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

  test('CON-14 databases can be reordered', async ({ page, rilo }) => {
    for (const alias of ['One', 'Two']) {
      const form = await fillConnection(page, rilo, { alias })
      await button(form, 'Save').click()
      await expect(page.locator('#heading')).toHaveText('Connections')
      await page.locator('#dismiss').click()
    }
    await connect(page, rilo, { alias: 'Three' })
    const names = page.locator('#databases .name')
    const row = (name: string) => page.locator('#databases button', { hasText: name })
    // The upper half of a row drops before it, the lower half after it.
    await row('Three').dragTo(row('One'), { targetPosition: { x: 60, y: 3 } })
    await expect(names).toHaveText(['Three', 'One', 'Two'])
    await row('Three').dragTo(row('One'), { targetPosition: { x: 60, y: 24 } })
    await expect(names).toHaveText(['One', 'Three', 'Two'])
    await expect(row('Three')).toBeFocused()
    await page.keyboard.press('Alt+ArrowDown')
    await expect(names).toHaveText(['One', 'Two', 'Three'])
    await page.keyboard.press('Alt+ArrowDown')
    await page.keyboard.press('Alt+ArrowUp')
    await expect(names).toHaveText(['One', 'Three', 'Two'])
    await expect(page.locator('#status')).toContainText('PostgreSQL')
    const saved = JSON.parse(readFileSync(join(rilo.profiles, 'profiles.json'), 'utf8'))
    expect(saved.map((p: { Alias: string }) => p.Alias)).toEqual(['One', 'Three', 'Two'])
  })

  test('CON-15 right-click edits, duplicates and deletes a database', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'One' })
    const names = page.locator('#databases .name')
    const menu = page.locator('#dbMenu')
    const open = (name: string) =>
      page.locator('#databases button', { hasText: name }).click({ button: 'right' })
    await open('One')
    await expect(menu.getByText('Disconnect to edit or delete.')).toBeVisible()
    await expect(button(menu, 'Edit connection…')).toBeDisabled()
    await expect(button(menu, 'Delete…')).toBeDisabled()
    await button(menu, 'Duplicate…').click()
    await expect(menu).toBeHidden()
    const alias = dialog(page).getByLabel('Alias (optional)')
    await expect(alias).toHaveValue('One copy')
    await button(dialog(page), 'Save').click()
    await expect(names).toHaveText(['One', 'One copy'])
    await page.locator('#dismiss').click()

    await open('One copy')
    await expect(menu.getByText('Disconnect to edit or delete.')).toBeHidden()
    await button(menu, 'Edit connection…').click()
    await alias.fill('Two')
    await button(dialog(page), 'Save').click()
    await expect(names).toHaveText(['One', 'Two'])
    await page.locator('#dismiss').click()

    await page.locator('#databases button', { hasText: 'Two' }).focus()
    await page.keyboard.press('Shift+F10')
    await expect(button(menu, 'Edit connection…')).toBeFocused()
    await button(menu, 'Delete…').click()
    await expect(page.locator('#heading')).toHaveText('Delete Two?')
    await expect(names).toHaveText(['One', 'Two'])
    await button(dialog(page), 'Delete connection').click()
    await expect(names).toHaveText(['One'])
    await expect(page.locator('#modal')).toBeHidden()
    await expect(page.locator('#status')).toContainText('PostgreSQL')
  })

  test('CON-16 switch and disconnect aliased databases without losing the target', async ({ page, rilo }) => {
    const alias = 'Orders - North America - Production'
    await connect(page, rilo, { alias, environment: 'Prod' })
    await connect(page, rilo, { alias: 'Orders - North America - Preview', environment: 'Test' })
    const row = page.locator('#databases button').first()
    const height = (await row.boundingBox())!.height
    await page.keyboard.press('Tab')
    await row.focus()
    await expect(row).toHaveAttribute('title', /Production.*127\.0\.0\.1/)
    expect(await row.evaluate((el) => getComputedStyle(el, '::after').content)).toContain('Production')
    expect((await row.boundingBox())!.height).toBe(height)
    await expect(row.locator('.badge')).toHaveCSS('font-size', '11px')
    await expect(row.locator('.tag')).toHaveCSS('font-size', '11px')
    await expect(row.locator('.name span')).toHaveText(['Orders', 'North America'])
    expect(await row.locator('.name span').last().evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await expect(page.locator('#databases .name').nth(1).locator('span')).toHaveText(['Orders', 'North America', 'Preview'])
    await expect(page.locator('#databases').getByLabel('Writes enabled')).toBeVisible()
    await page.locator('#databases button').nth(1).click()
    await expect(dialog(page)).toBeHidden()
    await page.locator('#profile').click()
    await expect(dialog(page).getByText(/Writes enabled/)).toBeVisible()
    await dialog(page).locator('.list button', { hasText: alias }).click()
    await expect(page.locator('#alias')).toHaveText(alias)
    const preview = page.locator('#databases button').nth(1)
    await preview.click({ button: 'right' })
    await button(page.locator('#dbMenu'), 'Disconnect…').click()
    await expect(dialog(page).locator('.target .tag')).toHaveText('TEST')
    await button(dialog(page), 'Disconnect').click()
    await expect(page.locator('#environment')).toHaveText('PROD')
    await preview.click()
    await expect(dialog(page).locator('.target .tag')).toHaveText('TEST')
    const warning = dialog(page).getByText('Writes enabled', { exact: true })
    await page.emulateMedia({ colorScheme: 'light' })
    await expect(warning).toHaveCSS('color', 'rgb(148, 44, 53)')
    await page.emulateMedia({ colorScheme: 'dark' })
    await expect(warning).toHaveCSS('color', 'rgb(246, 166, 171)')
  })

  test('CON-17 changing engines restores fields but not the password', async ({ page, rilo }) => {
    const form = await fillConnection(page, rilo, { alias: 'Staging', database: 'template1' })
    const kind = form.getByLabel('Engine')
    await kind.selectOption('SQLite')
    await form.getByLabel('Database file').fill('sample.db')
    await kind.selectOption('PostgreSQL')
    await expect(form.locator('#host')).toHaveValue('127.0.0.1')
    await expect(form.locator('#port')).toHaveValue(String(rilo.server.port))
    await expect(form.locator('#db')).toHaveValue('template1')
    await expect(form.locator('#user')).toHaveValue('postgres')
    await expect(form.locator('#password')).toHaveValue('')
    await expect(form.locator('#tls')).not.toBeChecked()
    await kind.selectOption('SQLite')
    await expect(form.getByLabel('Database file')).toHaveValue('sample.db')
  })

  test('CON-18 cancels a test or connection and retries a saved profile', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Current' })
    let attempts = 0
    const server = createTCPServer((socket) => {
      attempts++
      socket.on('error', () => {})
      socket.resume()
      if (attempts === 3) socket.destroy()
    })
    await new Promise<void>((ready) => server.listen(0, '127.0.0.1', ready))
    try {
      const port = (server.address() as AddressInfo).port
      const form = await fillConnection(page, rilo, { alias: 'Slow', port })
      await button(form, 'Test connection').click()
      await expect.poll(() => attempts).toBe(1)
      await expect(feedback(page)).toContainText('timeout')
      await page.keyboard.press('Escape')
      await expect(feedback(page)).toContainText('connection attempt cancelled', { timeout: 5000 })
      await expect(page.locator('#databases .name')).toHaveText(['Current'])
      await button(form, 'Save & connect').click()
      await expect.poll(() => attempts).toBe(2)
      await button(form, 'Cancel').click()
      await expect(feedback(page)).toContainText('Profile saved. Couldn’t connect — connection attempt cancelled')
      await button(form, 'Retry connection').click()
      await expect.poll(() => attempts).toBe(3)
      await expect(feedback(page)).toContainText('Profile saved. Couldn’t connect — connection failed')
      await expect(page.locator('#databases .name')).toHaveText(['Current', 'Slow'])
      await button(form, 'Close').click()
      expect(await value(page, 'SELECT 42')).toBe('42')
    } finally {
      server.close()
    }
  })

  test('CON-19 the picker holds its actions still while profiles scroll', async ({ page, rilo }) => {
    await page.setViewportSize({ width: 820, height: 620 })
    await connect(page, rilo, { alias: 'Production', environment: 'Prod' })
    for (let i = 0; i < 11; i++) {
      const form = await fillConnection(page, rilo, { alias: 'Test ' + i, environment: 'Test' })
      await button(form, 'Save').click()
      await expect(page.locator('#profiles')).toBeVisible()
      if (i !== 10) await button(dialog(page), 'Close').click()
    }
    const profiles = page.locator('#profiles')
    for (const selector of ['.tag', 'button:nth-child(2)', 'button:nth-child(3)']) {
      const edges = await profiles.locator(selector).evaluateAll((els) =>
        els.map((el) => Math.round(el.getBoundingClientRect().right)),
      )
      expect(edges).toHaveLength(12)
      expect(new Set(edges).size).toBe(1)
    }
    await profiles.locator('.row').last().scrollIntoViewIfNeeded()
    await expect(page.locator('#new')).toBeInViewport({ ratio: 1 })
    await expect(page.locator('#dismiss')).toBeInViewport({ ratio: 1 })
    const search = dialog(page).getByRole('searchbox', { name: 'Search connections' })
    const top = (await search.boundingBox())!.y
    await search.fill('unknown profile')
    const empty = profiles.getByRole('status')
    await expect(empty).toHaveText('No matching connections. Try another name, database or host.')
    const box = (await search.boundingBox())!
    expect((await empty.boundingBox())!.y - box.y - box.height).toBeLessThan(20)
    expect((await search.boundingBox())!.y).toBeCloseTo(top, 0)
    await search.fill('127.0.0.1')
    await expect(empty).toBeHidden()
    await expect(profiles.locator('.row:visible')).toHaveCount(12)
    await search.fill('postgres')
    await expect(profiles.locator('.row:visible')).toHaveCount(12)
    await search.fill('test ')
    const names = profiles.locator('.row:visible button:first-child')
    await expect(names).toHaveCount(11)
    await search.press('ArrowDown')
    await expect(names.first()).toBeFocused()
    await page.keyboard.press('ArrowDown')
    await expect(names.nth(1)).toBeFocused()
    await expect(names.nth(1)).toContainText('127.0.0.1:' + rilo.server.port)
    await expect(page.locator('#profileHint')).toContainText('postgres @ 127.0.0.1:')
    await page.keyboard.press('ArrowUp')
    await expect(names.first()).toBeFocused()
    await names.last().focus()
    const offset = await profiles.evaluate((el) => el.scrollTop)
    expect(offset).toBeGreaterThan(0)
    await page.keyboard.press('Tab')
    await page.keyboard.press('Enter')
    await expect(page.locator('#heading')).toHaveText('Edit connection')
    await page.locator('#name').fill('Unsaved edit')
    await button(dialog(page), 'Delete').click()
    await expect(button(dialog(page), 'Back to edit connection')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.locator('#name')).toHaveValue('Unsaved edit')
    await expect(button(dialog(page), 'Delete')).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(names.last()).toBeFocused()
    expect(await profiles.evaluate((el) => el.scrollTop)).toBeCloseTo(offset, 0)
    await expect(search).toHaveValue('test ')
    await button(profiles.locator('.row').last(), 'Duplicate').click()
    await button(dialog(page), 'Back to connections').click()
    await expect(names.last()).toBeFocused()
    await page.locator('#new').click()
    await expect(page.locator('#heading')).toHaveText('New connection')
    await page.keyboard.press('Escape')
    await expect(search).toBeFocused()
    await expect(search).toHaveValue('test ')
    await button(dialog(page), 'Close').click()
    await button(page, 'Search connections').click()
    await expect(search).toBeFocused()
    await search.fill('Test 10')
    await search.press('Enter')
    await expect(page.locator('#heading')).toHaveText('Connect to Test 10')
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
async function saveWithOptions(page: Page, rilo: Rilo, toml: string, options?: ConnectionOptions) {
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
    await connect(page, rilo, { alias: 'Orders', environment: 'Prod', readOnly: false })
    await write(page, 'SELECT 1 AS a;\nSELECT 2 AS b;')
    await button(page, 'Script…').click()
    await expect(dialog(page).locator('.target')).toContainText('PROD')
    await expect(dialog(page).locator('.target')).toContainText('127.0.0.1:' + rilo.server.port)
    await expect(dialog(page)).toContainText('Writes enabled')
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

  test('SQL-06 read-only mode runs several queries and blocks writes', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo, { readOnly: true })
    await run(page, 'DELETE FROM rilo_ui.items;')
    await expect(alert(page)).toContainText('Read-only mode blocks writes')
    await run(page, 'WITH gone AS (DELETE FROM rilo_ui.items RETURNING *) SELECT * FROM gone;')
    await expect(alert(page)).toContainText('25006')
    await write(page, "SELECT ';'; COMMIT; DELETE FROM rilo_ui.items;")
    await page.keyboard.press('Control+a')
    await run(page)
    await expect(alert(page)).toContainText('Statement 2: Read-only mode blocks writes')
    await write(page, 'SELECT 1; -- first\nSELECT 2;')
    await page.keyboard.press('Control+a')
    await run(page)
    await expect(alert(page)).toHaveCount(0)
    await expect(page.locator('#sets option')).toHaveText(['1 · SELECT 1', '2 · SELECT 1'])
    for (const [i, cell] of ['1', '2'].entries()) {
      await page.locator('#sets').selectOption({ index: i })
      expect(await rows(page)).toEqual([[cell]])
    }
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
    await expect(page.locator('#grid')).toHaveText('Waiting for the database…')
    // Give the server time to start the statement.
    await page.waitForTimeout(1000)
    const pending = await button(page, 'Cancel').evaluate((el: HTMLButtonElement) => {
      el.click()
      el.click()
      return { disabled: el.disabled, scope: document.querySelector('#scope')!.textContent }
    })
    expect(pending).toEqual({ disabled: true, scope: 'Cancelling…' })
    await expect(alert(page)).toHaveText('Statement cancelled by PostgreSQL.')
    expect(await value(page, 'SELECT 1;')).toBe('1')
  })

  test('SQL-10 query_timeout_seconds stops a long query', async ({ page, rilo }) => {
    await saveWithOptions(page, rilo, 'query_timeout_seconds = 1')
    await expect(page.locator('#modal')).toBeHidden()
    await run(page, 'SELECT pg_sleep(30);')
    await expect(alert(page)).toHaveText('Statement cancelled after timeout.')
  })

  test('SQL-11 Row limit bounds the preview', async ({ page, rilo }) => {
    await connect(page, rilo)
    const limit = page.getByLabel('Row limit')
    const count = page.locator('#count')
    await limit.focus()
    await expect(limit).toHaveAccessibleDescription(/next run or page in any tab/)
    await expect(page.locator('#limitHint')).toBeVisible()
    await expect(limit).toHaveValue('500')
    await run(page, 'SELECT * FROM generate_series(1, 501);')
    await expect(count).toHaveText(/^500 rows · \d+ ms · Preview limited$/)
    await expect(page.locator('#grid tbody tr')).toHaveCount(500)
    await limit.fill('501')
    await page.locator('#run').click()
    await expect(count).toHaveText(/^501 rows · \d+ ms$/)
    await limit.fill('99999')
    await limit.press('Tab')
    await expect(page.locator('#notice')).toHaveText('Row limit adjusted to 10000')
    await run(page, 'SELECT * FROM generate_series(1, 20000);')
    await expect(limit).toHaveValue('10000')
    await expect(count).toHaveText(/^10000 rows · \d+ ms · Preview limited$/)
    await limit.fill('')
    await limit.press('Tab')
    await expect(limit).toHaveValue('500')
    await expect(page.locator('#notice')).toHaveText('Row limit adjusted to 500')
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
      await expect(page.locator('#notice')).toHaveText('3 rows exported to ' + format)
    }
    rilo.pick('')
    await button(page, 'Export').click()
    await button(dialog(page), 'CSV').click()
    await expect(page.locator('#notice')).toBeEmpty()
    rilo.pick(join(rilo.dir, 'CSV', 'blocked.csv'))
    await button(page, 'Export').click()
    await button(dialog(page), 'CSV').click()
    await expect(page.locator('#heading')).toHaveText('Request failed')
    await expect(page.locator('#notice')).toBeEmpty()
  })

  test('SQL-17 exports all rows of a limited result', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    const file = join(rilo.dir, 'all')
    rilo.pick(file)
    const all = dialog(page).getByLabel('Export all rows')
    await run(page, 'CREATE TEMP TABLE mine AS SELECT generate_series(1, 12000) AS n;')
    // A selection can start with a comment.
    await write(page, '-- All of them\nSELECT n FROM mine ORDER BY n;')
    await page.keyboard.press('Control+A')
    await page.keyboard.press('Control+Enter')
    await expect(page.locator('#count')).toContainText('500 rows')
    // The export uses the query that ran and the session of the tab.
    await write(page, 'SELECT edited')
    await page.locator('#grid tbody td').first().click()
    await button(page, 'Export displayed').click()
    await expect(dialog(page)).toContainText('500 rows from a limited preview.')
    await all.check()
    await expect(page.locator('#exportScope')).toContainText('Your selection does not limit the export')
    await all.uncheck()
    await expect(page.locator('#exportScope')).toContainText('1 selected. Export includes all 500 displayed rows')
    await expect(page.locator('#exportScope')).toContainText('use Copy 1 row in Results')
    await all.check()
    await button(dialog(page), 'CSV').click()
    await expect(dialog(page)).toContainText('12000 rows exported to')
    const lines = readFileSync(file, 'utf8').trimEnd().split('\n')
    expect([lines.length, lines[0], lines.at(-1)]).toEqual([12001, 'n', '12000'])
    await button(dialog(page), 'Close').click()
    await expect(page.locator('#grid tbody tr')).toHaveCount(500)

    await run(page, 'SELECT n, pg_sleep(0.005) FROM generate_series(1, 600) n;')
    await button(page, 'Export').click()
    await all.check()
    await button(dialog(page), 'JSON Lines').click()
    await expect(page.locator('#count')).toContainText('Running…')
    await button(page, 'Cancel').click()
    await expect(dialog(page)).toContainText('no file was written. Statement cancelled')
    await button(dialog(page), 'Close').click()

    await run(
      page,
      'INSERT INTO rilo_ui.items SELECT n, n FROM generate_series(10, 999) n RETURNING id;',
    )
    await button(page, 'Export').click()
    await all.check()
    await button(dialog(page), 'CSV').click()
    await expect(dialog(page)).toContainText('Read-only mode blocks writes')
    await button(dialog(page), 'Close').click()
    expect(readFileSync(file, 'utf8').split('\n')).toHaveLength(12002)

    // Its rows can depend on the transaction. A complete result needs no second run.
    await run(page, 'BEGIN;')
    await run(page, 'SELECT generate_series(1, 501);')
    await button(page, 'Export').click()
    await expect(dialog(page)).toContainText('outside a transaction')
    await expect(all).toHaveCount(0)
    await button(dialog(page), 'Close').click()
    await run(page, 'ROLLBACK;')
    await run(page, 'SELECT 1;')
    await button(page, 'Export').click()
    await expect(dialog(page)).toContainText('1 rows.')
    await expect(all).toHaveCount(0)
  })

  test('SQL-18 shows a limited result in pages', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    const count = page.locator('#count')
    const previous = button(page, 'Previous rows')
    const next = button(page, 'Next rows')
    const shown = async () => {
      const all = await page.locator('#grid tbody tr').allInnerTexts()
      return [all[0], all.at(-1)]
    }
    await run(page, 'SELECT 1;')
    await expect(next).toBeHidden()
    await run(page, 'CREATE TEMP TABLE mine AS SELECT generate_series(1, 1200) AS n;')
    await run(page, 'SELECT n FROM mine ORDER BY n;')
    await expect(previous).toBeDisabled()
    await expect(page.locator('#rerun')).toBeVisible()
    await page.keyboard.press('Tab')
    await next.focus()
    await expect(page.locator('#pageHint')).toBeVisible()
    await expect(next).toHaveAccessibleDescription(/rows can repeat or be missing/)
    // The pages come from the query that ran, in the session of the tab.
    await write(page, 'SELECT edited')
    await next.click()
    await expect(count).toHaveText(/^Rows 501–1000 · \d+ ms · Preview limited$/)
    expect(await shown()).toEqual(['501\t501', '1000\t1000'])
    await next.click()
    await expect(count).toHaveText(/^Rows 1001–1200 · \d+ ms$/)
    expect(await shown()).toEqual(['1001\t1001', '1200\t1200'])
    await expect(next).toBeDisabled()
    await button(page, 'Export').click()
    await expect(dialog(page)).toContainText('200 rows from a limited preview.')
    await expect(dialog(page).getByLabel('Export all rows')).toBeVisible()
    await button(dialog(page), 'Close').click()
    await previous.click()
    await expect(count).toHaveText(/^Rows 501–1000 /)
    await previous.click()
    await expect(count).toHaveText(/^500 rows /)
    await expect(previous).toBeDisabled()

    await run(
      page,
      'INSERT INTO rilo_ui.items SELECT n, n FROM generate_series(10, 999) n RETURNING id;',
    )
    const grid = page.locator('#grid')
    await grid.locator('tbody tr').nth(450).scrollIntoViewIfNeeded()
    const offset = await grid.evaluate((el) => el.scrollTop)
    expect(offset).toBeGreaterThan(0)
    await next.click()
    const pageError = page.locator('#pageError')
    await expect(pageError).toContainText('Couldn’t load the page. Still showing 500 rows. Read-only mode blocks writes')
    await expect(pageError).toBeInViewport({ ratio: 1 })
    expect(await grid.evaluate((el) => el.scrollTop)).toBeCloseTo(offset, 0)
    await expect(page.locator('#grid tbody tr')).toHaveCount(500)
    await button(page, 'Hide results').click()
    await expect(pageError).toBeInViewport({ ratio: 1 })
    await button(page, 'Show results').click()
    expect(await value(page, 'SELECT count(*) FROM rilo_ui.items;')).toBe('993')
    await expect(pageError).toBeEmpty()

    await run(page, 'BEGIN;')
    await run(page, 'SELECT generate_series(1, 501);')
    await expect(next).toBeDisabled()
    await expect(next).toHaveAccessibleDescription(/outside a transaction/)
    await next.hover()
    await expect(page.locator('#pageHint')).toHaveText(/outside a transaction/)
    await expect(page.locator('#rerun')).toBeHidden()
    await run(page, 'ROLLBACK;')
    await run(page, 'SELECT generate_series(1, 501);')
    await disconnect(page)
    await expect(next).toHaveAccessibleDescription(/Reconnect and run the original query again/)
    await button(page, 'Export').click()
    await expect(dialog(page)).toContainText('Reconnect and run the original query again.')
  })

  test('SQL-19 retries the same selection and format after clipboard failure', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'SELECT generate_series(1, 4) AS id;')
    const sink = join(rilo.dir, 'dialog.copied')
    mkdirSync(sink)
    await page.locator('#grid tbody tr').nth(1).locator('td').nth(1).click()
    await page.keyboard.press('Shift+ArrowDown')
    await button(page, 'Copy 2 rows').click()
    await button(page, 'Copy 2 rows as CSV').click()
    await expect(dialog(page)).toContainText('Couldn’t copy 2 rows as CSV')
    await expect(dialog(page)).toContainText('Clipboard unavailable')
    const retry = button(dialog(page), 'Retry copy')
    await expect(retry).toBeFocused()
    rmdirSync(sink)
    await retry.click()
    await expect(dialog(page)).toBeHidden()
    expect(rilo.copied()).toBe('id\n2\n3\n')
    await expect(page.locator('#notice')).toHaveText('Copied 2 rows as CSV')
  })

  test('SQL-15 copies values and selected rows', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    await run(page, 'SELECT * FROM rilo_ui.items ORDER BY id;')
    await choose(page, 'bolt', 'Copy value')
    await expect.poll(() => rilo.copied()).toBe('bolt')
    await choose(page, 'gear', 'Copy row as CSV')
    await expect.poll(() => rilo.copied()).toBe("id,name,note\n3,gear,'=1+1\n")
    await page.locator('#grid td.null').click({ button: 'right' })
    await expect(button(page, 'Copy value')).toBeDisabled()
    await page.keyboard.press('Escape')

    const numbers = page.locator('#grid tbody td:first-child')
    const result = page.getByRole('grid', { name: 'Query results' })
    await expect(result).toHaveAttribute('aria-multiselectable', 'true')
    const selected = result.getByRole('row', { selected: true })
    await numbers.nth(0).click()
    await numbers.nth(2).click({ modifiers: ['Shift'] })
    await expect(selected).toHaveCount(3)
    await numbers.nth(1).click({ modifiers: ['ControlOrMeta'] })
    await expect(selected).toHaveCount(2)
    const copy = button(page, 'Copy 2 rows')
    await copy.press('Enter')
    await expect(copy).toHaveAttribute('aria-expanded', 'true')
    await expect(page.locator('#cellMenu button:visible')).toHaveText([
      'Copy 2 rows as CSV', 'Copy 2 rows as JSON Lines', 'Copy 2 rows as INSERT',
    ])
    await page.keyboard.press('ArrowDown')
    await expect(button(page, 'Copy 2 rows as JSON Lines')).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page.locator('#notice')).toHaveText('Copied 2 rows as JSON Lines')
    await expect(copy).toHaveAttribute('aria-expanded', 'false')
    await expect
      .poll(() => rilo.copied())
      .toBe('{"id":"1","name":"bolt","note":null}\n{"id":"3","name":"gear","note":"=1+1"}\n')
    await choose(page, 'gear', 'Copy 2 rows as INSERT')
    const insert =
      'INSERT INTO rilo_ui.items ("id", "name", "note") VALUES\n' +
      "  (1, 'bolt', NULL),\n  (3, 'gear', '=1+1');"
    await expect.poll(() => rilo.copied()).toBe(insert)
    // A row outside the selection is copied alone.
    await choose(page, 'nut', 'Copy row as CSV')
    await expect.poll(() => rilo.copied()).toBe('id,name,note\n2,nut,\n')
    await page.locator('#grid thead th').first().click()
    await expect(selected).toHaveCount(3)
    await run(page, 'DELETE FROM rilo_ui.items WHERE id <> 2;')
    await run(page, insert)
    await expect(page.locator('#grid')).toHaveText('INSERT 0 2')
    // The last clicked row of one result means nothing in the next.
    await run(page, 'SELECT generate_series(1, 5);')
    await numbers.nth(4).click()
    await run(page, 'SELECT generate_series(1, 6);')
    await numbers.nth(1).click({ modifiers: ['Shift'] })
    await expect(selected).toHaveCount(2)
  })

  test('SQL-16 opens the whole value of a cell', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(
      page,
      `SELECT '{"id":12345678901234567890,"tags":["a"]}'::json AS doc, repeat('long ', 200) AS note;`,
    )
    const cells = page.locator('#grid tbody td')
    await cells.nth(1).dblclick()
    await expect(page.locator('#heading')).toHaveText('doc')
    expect(await dialog(page).locator('pre').textContent()).toBe(
      '{\n  "id": 12345678901234567890,\n  "tags": [\n    "a"\n  ]\n}',
    )
    await button(dialog(page), 'Copy').click()
    await expect(dialog(page)).toBeHidden()
    expect(rilo.copied()).toBe('{"id":12345678901234567890,"tags":["a"]}')
    await cells.nth(1).click()
    await page.keyboard.press('ArrowRight')
    await expect(cells.nth(2)).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page.locator('#heading')).toHaveText('note')
    expect(await dialog(page).locator('pre').textContent()).toBe('long '.repeat(200))
  })

  test('SQL-14 suggests tables while typing', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    const editor = page.locator('.cm-content')
    const options = page.locator('.cm-tooltip-autocomplete li')
    await expect(page.locator('#tree .schema', { hasText: 'rilo_ui' })).toBeVisible()
    await write(page, '')
    await page.keyboard.type('SELECT * FROM ite')
    await expect(options.first()).toHaveText('itemsrilo_ui · table')
    // CodeMirror ignores Enter for a moment after the list opens.
    await page.waitForTimeout(100)
    await page.keyboard.press('Enter')
    await expect(editor).toHaveText('SELECT * FROM rilo_ui.items')
    await run(page)
    await expect(page.locator('#grid tbody tr')).toHaveCount(3)
    await write(page, '')
    // The editor closes the quote by itself.
    await page.keyboard.type('SELECT * FROM "ite')
    await expect(options.first()).toHaveText('itemsrilo_ui · table')
    await page.waitForTimeout(100)
    await page.keyboard.press('Enter')
    await expect(editor).toHaveText('SELECT * FROM rilo_ui."items"')
    await write(page, '')
    await page.keyboard.type('SELECT * FROM rilo_ui.')
    await expect(options).toHaveText(['itemstable', 'items_mvmaterialized view', 'items_viewview'])
    await write(page, '')
    await page.keyboard.type('SELECT * FROM rilo_ui.items x WHERE x.')
    await expect(options).toHaveText(['iditems', 'nameitems', 'noteitems'])
    await run(page, 'ALTER TABLE rilo_ui.items ADD weight int;')
    await write(page, 'UPDATE rilo_ui.items SET ')
    await page.keyboard.type('wei')
    await expect(options.first()).toHaveText('weightitems')
  })
})

test.describe('SQLite', () => {
  /** Creates a file with Node's own SQLite, so Rilo opens a database it did not write. */
  function database(rilo: Rilo) {
    const file = join(rilo.dir, 'shop.db')
    const db = new DatabaseSync(file)
    db.exec(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE, photo BLOB);
CREATE INDEX items_photo ON items (photo);
CREATE VIEW names AS SELECT name FROM items;
INSERT INTO items VALUES (1, 'bolt', NULL), (2, 'nut', x'00ff');`)
    db.close()
    return file
  }
  async function form(page: Page) {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    await dialog(page).getByLabel('Engine').selectOption('SQLite')
    return dialog(page)
  }
  async function open(page: Page, file: string, readOnly = false) {
    await (await form(page)).getByLabel('Database file').fill(file)
    await save(page, 'SQLite', readOnly)
  }

  test('LITE-06 connection search puts aliases first and explains file matches', async ({ page, rilo }) => {
    for (const [name, path] of [
      ['Inventory', join(rilo.dir, 'orders.db')],
      ['Analytics', join(rilo.dir, 'orders', 'sales.db')],
      ['Orders', join(rilo.dir, 'shop.db')],
    ]) {
      const editor = await form(page)
      await editor.getByLabel('Database file').fill(path)
      await editor.getByLabel('Alias (optional)').fill(name)
      await button(editor, 'Save').click()
      await expect(page.locator('#profiles')).toBeVisible()
      if (name !== 'Orders') await button(dialog(page), 'Close').click()
    }
    const search = dialog(page).getByRole('searchbox')
    const rows = page.locator('#profiles .row:visible')
    await search.fill('ORDERS')
    await expect(rows.locator('b')).toHaveText(['Orders', 'Inventory', 'Analytics'])
    await expect(rows.nth(1).locator('.match')).toHaveText('orders.db')
    await expect(rows.nth(2).locator('.match')).toHaveText(join(rilo.dir, 'orders', 'sales.db'))
    await search.press('ArrowDown')
    await expect(rows.first().locator('button').first()).toBeFocused()
    await page.keyboard.press('ArrowDown')
    await expect(rows.nth(1).locator('button').first()).toBeFocused()
    await search.fill('')
    await expect(rows.locator('b')).toHaveText(['Inventory', 'Analytics', 'Orders'])
    await expect(rows.locator('.match')).toHaveCount(0)
    await expect(rows.nth(1).locator('small')).toHaveText('sales.db · Read-only')
  })

  test('LITE-01 picks a file, tests it and connects without a password', async ({ page, rilo }) => {
    const file = database(rilo)
    const editor = await form(page)
    for (const name of ['Host', 'Port', 'Username', 'Password', 'Use TLS'])
      await expect(editor.getByLabel(name)).toHaveCount(0)
    await expect(editor.getByLabel('Read-only mode')).toBeChecked()
    await button(editor, 'Choose file…').click()
    await expect(editor.getByLabel('Database file')).toHaveValue('')
    rilo.pick(file)
    await button(editor, 'Choose file…').click()
    await expect(editor.getByLabel('Database file')).toHaveValue(file)
    await expect(editor.locator('#fileName')).toHaveText('shop.db')
    await editor.locator('#db').fill('C:\\' + 'very-long-directory\\'.repeat(4) + 'report.db')
    await expect(editor.locator('#fileName')).toHaveText('report.db')
    await editor.locator('#db').fill(file)
    await expect(editor.getByLabel('Alias (optional)')).toHaveAttribute(
      'placeholder',
      'R/O · shop.db',
    )
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText(/^Connected · SQLite 3\.\S+ · shop\.db · \d+ ms$/)
    await button(editor, 'Save & connect').click()
    await expect(page.locator('#alias')).toHaveText('shop.db')
    await expect(page.locator('#guard')).toHaveText('Read-only')
    await expect(page.locator('#status')).toHaveText(/^SQLite 3\.\S+ · .+shop\.db$/)
    await expect(page.locator('#databases').getByLabel('SQLite, connected')).toBeVisible()
    await expect(page.locator('#databases').getByLabel('Read-only')).toBeVisible()
    await expect(page.locator('#activity')).toBeDisabled()
    await run(page)
    expect((await rows(page))[0][0]).toMatch(/^3\./)
    await button(page, 'Database info').click()
    await expect(dialog(page).locator('tbody')).toContainText(/KB.*UTF-8/)
    await page.locator('#dismiss').click()
    await disconnect(page)
    await button(page, 'Reconnect').click()
    await expect(dialog(page).locator('#password')).toHaveCount(0)
    await button(dialog(page), 'Connect').click()
    await expect(page.locator('#status')).toContainText('SQLite')
  })

  test('LITE-02 a file that is not a database explains why', async ({ page, rilo }) => {
    const editor = await form(page)
    const text = join(rilo.dir, 'notes.db')
    writeFileSync(text, 'Only text. '.repeat(100))
    for (const [file, error] of [
      ['shop.db', 'choose a database file with its full path'],
      [join(rilo.dir, 'missing.db'), 'database file does not exist'],
      [text, 'not a SQLite database, or it is encrypted'],
    ]) {
      await editor.getByLabel('Database file').fill(file)
      await button(editor, 'Save & connect').click()
      await expect(feedback(page)).toContainText(error)
    }
    expect(existsSync(join(rilo.dir, 'missing.db'))).toBe(false)
  })

  test('LITE-03 browses, edits and imports', async ({ page, rilo }) => {
    await open(page, database(rilo))
    await expect(page.locator('#tree .object')).toHaveText(['items', 'namesV'])
    await page.getByRole('button', { name: 'items, table' }).dblclick()
    await expect(page.locator('#grid tbody tr')).toHaveCount(2)
    expect(await rows(page)).toEqual([
      ['1', 'bolt', 'NULL'],
      ['2', 'nut', "X'00FF'"],
    ])
    await choose(page, 'nut', 'Copy row as INSERT')
    await expect
      .poll(() => rilo.copied())
      .toBe(`INSERT INTO "main"."items" ("id", "name", "photo") VALUES\n  (2, 'nut', X'00FF');`)
    await button(page, 'Actions for items').click()
    await button(page, 'Details…').click()
    for (const text of ['"name" TEXT NOT NULL', 'PRIMARY KEY ("id")', 'CREATE INDEX items_photo'])
      await expect(dialog(page)).toContainText(text)
    await button(dialog(page), 'Close').click()
    await write(page, '')
    await page.keyboard.type('SELECT * FROM items x WHERE x.')
    await expect(page.locator('.cm-tooltip-autocomplete li')).toHaveText([
      'iditems',
      'nameitems',
      'photoitems',
    ])

    await run(page, 'BEGIN;')
    await run(page, 'DELETE FROM items;')
    await expect(page.locator('#grid')).toHaveText('DELETE 2')
    await button(page, 'Rollback').click()
    await expect(page.locator('#rollback')).toBeHidden()
    expect(await value(page, 'SELECT count(*) FROM items;')).toBe('2')

    const csv = join(rilo.dir, 'rows.csv')
    writeFileSync(csv, 'id,name\n3,gear\n4,\n')
    rilo.pick(csv)
    await button(page, 'Actions for items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText('2 rows appended')
    expect(rilo.asked()).toContain('shop.db / "main"."items"')
    await button(dialog(page), 'Close').click()
    writeFileSync(csv, 'name\nnew\nbolt\n')
    await button(page, 'Actions for items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText('data row 2: UNIQUE constraint failed: items.name')
    await button(dialog(page), 'Close').click()
    expect(await value(page, 'SELECT count(*) FROM items;')).toBe('4')
  })

  test('LITE-04 read-only mode leaves the file unchanged', async ({ page, rilo }) => {
    const file = database(rilo)
    const before = readFileSync(file)
    await open(page, file, true)
    for (const sql of ['DELETE FROM items;', 'WITH x AS (SELECT 1) DELETE FROM items;']) {
      await run(page, sql)
      await expect(alert(page)).toContainText('Read-only mode blocks writes')
    }
    expect(await value(page, 'SELECT count(*) FROM items;')).toBe('2')
    await button(page, 'Actions for items').click()
    await expect(button(page, 'Import CSV…')).toBeDisabled()
    expect(readFileSync(file).equals(before)).toBe(true)
  })

  test('LITE-05 runs a trigger as one statement and reports errors', async ({ page, rilo }) => {
    await open(page, database(rilo))
    await run(
      page,
      'CREATE TRIGGER t AFTER INSERT ON items BEGIN\n  SELECT 1;\n  UPDATE items SET photo = 1;\nEND;',
    )
    await expect(page.locator('#source')).toHaveText('L1–4')
    await expect(page.locator('#grid')).toHaveText('CREATE')
    await run(page, 'SELECT missing_column FROM items;')
    await expect(alert(page)).toHaveText('no such column: missing_column (position 8)')
    await write(
      page,
      'WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n;',
    )
    await page.locator('#run').click()
    await button(page, 'Cancel').click()
    await expect(alert(page)).toHaveText('Statement cancelled.')
  })
})

test.describe('ClickHouse', () => {
  test.skip(
    !!process.env.RILO_TEST_PORT && !process.env.RILO_TEST_CLICKHOUSE_PORT,
    'Needs a ClickHouse server',
  )

  async function form(page: Page, server: Server) {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('ClickHouse')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Use TLS').uncheck()
    await editor.getByLabel('HTTP port').fill(String(server.port))
    await editor.locator('#password').fill(server.password)
    return editor
  }
  async function open(page: Page, server: Server, readOnly = false) {
    await form(page, server)
    await save(page, 'ClickHouse', readOnly)
  }
  /** Recreates the rilo_ui database. */
  async function seedClickHouse(page: Page) {
    await script(
      page,
      `DROP DATABASE IF EXISTS rilo_ui SYNC;
CREATE DATABASE rilo_ui;
CREATE TABLE rilo_ui.items (id UInt32, name String, note Nullable(String)) ENGINE = MergeTree ORDER BY id;
INSERT INTO rilo_ui.items VALUES (1, 'bolt', NULL), (2, 'nut; it\\'s', '');
CREATE VIEW rilo_ui.names AS SELECT name FROM rilo_ui.items;`,
    )
    await expect(alert(page)).toHaveCount(0)
    await expect(page.locator('#sets option')).toHaveCount(5)
    await page.locator('#tree .schema').filter({ hasText: 'rilo_ui' }).click()
  }

  test('CH-01 offers the usual ports, tests and connects', async ({ page, clickhouse }) => {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('ClickHouse')
    await expect(editor.getByLabel('Database')).toHaveValue('default')
    await expect(editor.getByLabel('Username')).toHaveValue('default')
    const port = editor.getByLabel('HTTP port')
    await expect(port).toHaveValue('8443')
    await editor.getByLabel('Use TLS').uncheck()
    await expect(port).toHaveValue('8123')
    await editor.getByLabel('Use TLS').check()
    await expect(port).toHaveValue('8443')
    await port.fill(String(clickhouse.port))
    await editor.getByLabel('Use TLS').uncheck()
    await expect(port).toHaveValue(String(clickhouse.port))
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.locator('#password').fill(clickhouse.password)
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText(
      /^Connected · ClickHouse \d+\.\S+ · default as default · \d+ ms$/,
    )
    await button(editor, 'Save & connect').click()
    await expect(page.locator('#guard')).toHaveText('Read-only')
    await expect(page.locator('#status')).toHaveText(/^ClickHouse \d+\.\S+ · .+ · Unencrypted$/)
    await expect(page.locator('#databases').getByLabel('ClickHouse, connected')).toBeVisible()
    await run(page)
    expect((await rows(page))[0].slice(1)).toEqual(['default', 'default'])
    await button(page, 'Activity').click()
    await expect(dialog(page)).toContainText('Queries running on this server.')
    await page.locator('#dismiss').click()
    await button(page, 'Database info').click()
    await expect(dialog(page).locator('h3')).toHaveText([
      'Users',
      'Roles',
      'Grants',
      'Functions',
      'Disks',
      'Cluster nodes',
    ])
    // One long grant must not widen the window.
    expect(await page.locator('#body').evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0)
    await expect(dialog(page).locator('section', { hasText: 'Users' }).first()).toContainText(
      'default',
    )
  })

  test('CH-02 a failed connection explains why', async ({ page, clickhouse }) => {
    const editor = await form(page, clickhouse)
    await editor.locator('#password').fill('wrong')
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toContainText('authentication failed')
    await editor.locator('#password').fill(clickhouse.password)
    await editor.getByLabel('Database').fill('missing')
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toContainText('database does not exist')
    await editor.getByLabel('Use TLS').check()
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toContainText('usually 8443 with TLS or 8123 without')
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('CH-03 browses, suggests and imports', async ({ page, rilo, clickhouse }) => {
    await open(page, clickhouse)
    await seedClickHouse(page)
    await expect(page.locator('#tree .object')).toHaveText(['items', 'namesV'])
    await page.getByRole('button', { name: 'items, table' }).dblclick()
    await expect(page.locator('#grid tbody tr')).toHaveCount(2)
    expect(await rows(page)).toEqual([
      ['1', 'bolt', 'NULL'],
      ['2', "nut; it's", ''],
    ])
    await choose(page, "nut; it's", 'Copy row as INSERT')
    await expect
      .poll(() => rilo.copied())
      .toBe(`INSERT INTO "rilo_ui"."items" ("id", "name", "note") VALUES\n  (2, 'nut; it''s', '');`)
    await button(page, 'Actions for items').click()
    await button(page, 'Details…').click()
    for (const text of ['"note" Nullable(String)', 'ORDER BY (id)'])
      await expect(dialog(page)).toContainText(text)
    await button(dialog(page), 'Close').click()
    await button(page, 'Actions for items').click()
    await button(page, 'Generate SQL…').click()
    await button(dialog(page), 'UPDATE').click()
    await expect(page.locator('.cm-content')).toContainText('ALTER TABLE "rilo_ui"."items"UPDATE')
    await write(page, '')
    await page.keyboard.type('SELECT * FROM rilo_ui.items x WHERE x.')
    await expect(page.locator('.cm-tooltip-autocomplete li')).toHaveText([
      'iditems',
      'nameitems',
      'noteitems',
    ])

    const csv = join(rilo.dir, 'rows.csv')
    writeFileSync(csv, 'id,name\n3,"tab\there"\n4,\n')
    rilo.pick(csv)
    await button(page, 'Actions for items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText('2 rows appended')
    expect(rilo.asked()).toContain('without a transaction')
    await button(dialog(page), 'Close').click()
    writeFileSync(csv, 'id,name\n5,new\nx,bad\n')
    await button(page, 'Actions for items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText('data row 2: column id')
    await button(dialog(page), 'Close').click()
    expect(await value(page, 'SELECT count() FROM rilo_ui.items;')).toBe('4')
  })

  test('CH-04 read-only mode refuses every write', async ({ page, clickhouse }) => {
    await open(page, clickhouse, true)
    await run(page, 'CREATE TABLE refused (id Int8) ENGINE = Memory;')
    await expect(alert(page)).toContainText('Read-only mode blocks writes')
    for (const sql of [
      "WITH 1 AS x INSERT INTO FUNCTION null('a Int8') SELECT x;",
      'SET readonly = 0;',
    ]) {
      await run(page, sql)
      await expect(alert(page)).toContainText('READONLY')
    }
    expect(await value(page, 'SELECT 1 SETTINGS max_threads = 1;')).toBe('1')
  })

  test('CH-05 keeps settings in the tab, reports errors and cancels', async ({
    page,
    clickhouse,
  }) => {
    await open(page, clickhouse)
    await script(
      page,
      "SET max_threads = 3;\nSELECT getSetting('max_threads'); # it's set\nSELECT nope;\nSELECT 2;",
    )
    await expect(alert(page)).toHaveText(
      /^Statement 3: 47 · .+\(UNKNOWN_IDENTIFIER\)\. Earlier statements ran\.$/,
    )
    await expect(page.locator('#sets option')).toHaveText(['1 · SET', '2 · SELECT 1'])
    expect(await value(page, "SELECT getSetting('max_threads');")).toBe('3')
    await expect(page.locator('#commit')).toBeHidden()
    await write(page, 'SELECT sum(sipHash64(number)) FROM system.numbers;')
    await page.locator('#run').click()
    await button(page, 'Cancel').click()
    await expect(alert(page)).toHaveText('Statement cancelled.')
    expect(await value(page, "SELECT getSetting('max_threads');")).toBe('3')
  })
})

test.describe('MongoDB', () => {
  test.skip(
    !!process.env.RILO_TEST_PORT && !process.env.RILO_TEST_MONGODB_PORT,
    'Needs a MongoDB server',
  )

  async function form(page: Page, server: Server) {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('MongoDB')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(server.port))
    await editor.getByLabel('Database').fill('rilo_ui')
    await editor.getByLabel('Username').fill('root')
    await editor.locator('#password').fill(server.password)
    await editor.getByLabel('Use TLS').uncheck()
    return editor
  }
  async function open(page: Page, server: Server, readOnly = false) {
    await form(page, server)
    await save(page, 'MongoDB', readOnly)
  }
  /** Recreates the rilo_ui database. */
  async function seedMongoDB(page: Page) {
    await script(
      page,
      `{ dropDatabase: 1 }
{
  insert: "items", // The first insert creates the collection.
  documents: [
    { _id: 1, name: 'bolt', big: { $numberLong: "9007199254740993" }, note: null },
    { _id: 2, name: 'nut; it\\'s }' },
  ],
}
{ createIndexes: "items", indexes: [{ key: { name: 1 }, name: "by_name", unique: true }] };
{ create: "names", viewOn: "items", pipeline: [{ $project: { name: 1 } }] }`,
    )
    await expect(alert(page)).toHaveCount(0)
    await expect(page.locator('#sets option')).toHaveCount(4)
  }

  test('MDB-01 needs no username in the form, tests and connects', async ({ page, mongodb }) => {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('MongoDB')
    await expect(editor.getByLabel('Port')).toHaveValue('27017')
    await expect(editor.getByLabel('Database')).toHaveValue('test')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(mongodb.port))
    await editor.getByLabel('Use TLS').uncheck()
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText('the server requires a username and password')
    await editor.getByLabel('Username').fill('root')
    await editor.locator('#password').fill(mongodb.password)
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText(
      /^Connected · MongoDB \d+\.\S+ · test as root · \d+ ms$/,
    )
    await button(editor, 'Save & connect').click()
    await expect(page.locator('#guard')).toHaveText('Read-only')
    await expect(page.locator('#status')).toHaveText(/^MongoDB \d+\.\S+ · .+ · Unencrypted$/)
    await expect(page.locator('#databases').getByLabel('MongoDB, connected')).toBeVisible()
    await run(page)
    await expect(page.locator('#grid')).toContainText('"db": "test"')
    await button(page, 'Activity').click()
    await expect(dialog(page)).toContainText('Operations running on this server.')
    await page.locator('#dismiss').click()
    await button(page, 'Database info').click()
    await expect(dialog(page).locator('h3')).toHaveText(['Database', 'Users', 'Roles'])
    await expect(dialog(page)).toContainText('root @ admin')
  })

  test('MDB-02 a failed connection explains why', async ({ page, mongodb }) => {
    const editor = await form(page, mongodb)
    await editor.locator('#password').fill('wrong')
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toContainText('authentication failed. Check credentials')
    await editor.locator('#password').fill(mongodb.password)
    await editor.getByLabel('Use TLS').check()
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toContainText('Check host, port and Use TLS')
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('MDB-03 browses, suggests, generates and exports documents', async ({
    page,
    rilo,
    mongodb,
  }) => {
    await open(page, mongodb)
    await seedMongoDB(page)
    await expect(page.locator('#tree .object')).toHaveText(['items', 'namesV'])
    await page.getByRole('button', { name: 'items, collection' }).dblclick()
    await expect(page.locator('#count')).toHaveText(/^2 documents · /)
    expect((await rows(page))[0]).toEqual([
      '{\n  "_id": 1,\n  "name": "bolt",\n  "big": 9007199254740993,\n  "note": null\n}',
    ])
    await page.locator('#grid tbody td').nth(1).click({ button: 'right' })
    await expect(page.locator('#cellMenu button:visible')).toHaveText([
      'View value…',
      'Copy value',
      'Copy document as JSON Lines',
    ])
    await page.keyboard.press('Escape')
    await page.locator('#grid tbody td').nth(1).click()
    await page.keyboard.press('Control+a')
    await button(page, 'Copy 2 documents').click()
    await expect(page.locator('#cellMenu button:visible')).toHaveText(['Copy 2 documents as JSON Lines'])
    await page.keyboard.press('Escape')
    await page.locator('#exportData').click()
    await expect(page.locator('#exportScope')).toContainText('use Copy 2 documents in Results')
    await expect(button(dialog(page), 'CSV')).toHaveCount(0)
    const file = join(rilo.dir, 'items.jsonl')
    rilo.pick(file)
    await button(dialog(page), 'JSON Lines').click()
    await expect(page.locator('#notice')).toHaveText('2 documents exported to items.jsonl')
    await expect(() =>
      expect(readFileSync(file, 'utf8')).toBe(
        '{"_id":1,"name":"bolt","big":9007199254740993,"note":null}\n{"_id":2,"name":"nut; it\'s }"}\n',
      ),
    ).toPass()

    await button(page, 'Actions for items').click()
    await expect(button(page, 'Import CSV…')).toBeDisabled()
    await button(page, 'Details…').click()
    for (const text of ['note: null', '"name":"by_name","unique":true'])
      await expect(dialog(page)).toContainText(text)
    await button(dialog(page), 'Close').click()
    await button(page, 'Actions for items').click()
    await button(page, 'Generate command…').click()
    await button(dialog(page), 'delete').click()
    await run(page)
    await expect(page.locator('#grid')).toContainText('"n": 0')

    const suggestions = page.locator('.cm-tooltip-autocomplete li')
    await write(page, '')
    await page.keyboard.type('{ find: "')
    await expect(suggestions).toHaveText(['itemscollection', 'namesview'])
    await page.keyboard.type('it')
    await expect(suggestions).toHaveText(['itemscollection'])
    await accept(page, suggestions)
    await page.keyboard.type(', filter: { na')
    await expect(suggestions.first()).toHaveText('nameitems')
    await expect(page.locator('.cm-content')).toHaveText('{ find: "items", filter: { na}}')
  })

  test('MDB-04 read-only mode refuses every write', async ({ page, mongodb }) => {
    await open(page, mongodb, true)
    for (const command of [
      '{ insert: "refused", documents: [{ a: 1 }] }',
      '{ aggregate: 1, pipeline: [{ $documents: [{ a: 1 }] }, { $out: "refused" }] }',
    ]) {
      await run(page, command)
      await expect(alert(page)).toContainText('Read-only mode blocks writes')
    }
    await run(page, '{ count: "refused" }')
    await expect(page.locator('#grid')).toContainText('"n": 0')
  })

  test('MDB-05 runs the command at the cursor, reports errors and cancels', async ({
    page,
    mongodb,
  }) => {
    await open(page, mongodb)
    await seedMongoDB(page)
    await write(page, '{ ping: 1 }\n{\n  count: "items"\n}')
    await run(page)
    await expect(page.locator('#source')).toHaveText('L2–4')
    await expect(page.locator('#grid')).toContainText('"n": 2')
    await script(
      page,
      '{ ping: 1 }\n{ insert: "items", documents: [{ name: "bolt" }] }\n{ drop: "items" }',
    )
    await expect(alert(page)).toHaveText(
      /^Command 2: Write 1: 11000 · E11000 duplicate key .+ Earlier commands ran\.$/,
    )
    await run(page, 'db.items.find()')
    await expect(alert(page)).toContainText('Shell methods such as db.items.find() do not work.')
    await run(page, '{\n  count: "items",\n  query: { name: nope }\n}')
    await expect(alert(page)).toContainText('Invalid command. Line 3:')
    await write(
      page,
      `{ aggregate: "items", pipeline: [{ $match: { $expr: { $function: {
  body: "function() { sleep(20000); return true }", args: [], lang: "js" } } } }] }`,
    )
    await page.locator('#run').click()
    await button(page, 'Cancel').click()
    await expect(alert(page)).toHaveText('Statement cancelled.')
    await run(page, '{ count: "items" }')
    await expect(page.locator('#grid')).toContainText('"n": 2')
  })
})

test.describe('Cassandra', () => {
  test.skip(
    !!process.env.RILO_TEST_PORT && !process.env.RILO_TEST_CASSANDRA_PORT,
    'Needs a Cassandra server',
  )

  async function form(page: Page, server: Server) {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('Cassandra')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(server.port))
    await editor.getByLabel('Username').fill('cassandra')
    await editor.locator('#password').fill(server.password)
    await editor.getByLabel('Use TLS').uncheck()
    return editor
  }
  async function open(page: Page, server: Server, readOnly = false) {
    await form(page, server)
    await save(page, 'Cassandra', readOnly)
  }
  /** Recreates the rilo_ui keyspace. */
  async function seedCassandra(page: Page) {
    await script(
      page,
      `DROP KEYSPACE IF EXISTS rilo_ui;
CREATE KEYSPACE rilo_ui WITH replication = {'class': 'SimpleStrategy', 'replication_factor': 1};
USE rilo_ui;
CREATE TABLE items (id int, "Day" date, name text, tags set<text>, PRIMARY KEY (id, "Day"));
CREATE INDEX by_name ON items (name);
BEGIN BATCH // It's one statement.
  INSERT INTO items (id, "Day", name) VALUES (1, '2024-01-02', 'bolt');
  INSERT INTO items (id, "Day", name, tags) VALUES (1, '2024-01-03', 'nut; it''s', {'a', 'b'});
APPLY BATCH;
CREATE MATERIALIZED VIEW names AS SELECT name, id, "Day" FROM items
  WHERE name IS NOT NULL AND id IS NOT NULL AND "Day" IS NOT NULL PRIMARY KEY (name, id, "Day");`,
    )
    await expect(alert(page)).toHaveCount(0)
    await expect(page.locator('#sets option')).toHaveCount(7)
    await page.locator('#tree .schema').filter({ hasText: 'rilo_ui' }).click()
  }

  test('CAS-01 needs no username in the form, tests and connects', async ({ page, cassandra }) => {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    for (const engine of ['ScyllaDB', 'Cassandra']) {
      await editor.getByLabel('Engine').selectOption(engine)
      await expect(editor.getByLabel('Port')).toHaveValue('9042')
      await expect(editor.getByLabel('Keyspace')).toHaveValue('system')
    }
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(cassandra.port))
    await editor.getByLabel('Use TLS').uncheck()
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText('the server requires a username and password')
    await editor.getByLabel('Username').fill('cassandra')
    await editor.locator('#password').fill(cassandra.password)
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText(
      /^Connected · Cassandra \d+\.\S+ · system as cassandra · \d+ ms$/,
    )
    await button(editor, 'Save & connect').click()
    await expect(page.locator('#guard')).toHaveText('Read-only')
    await expect(page.locator('#status')).toHaveText(/^Cassandra \d+\.\S+ · .+ · Unencrypted$/)
    await expect(page.locator('#databases').getByLabel('Cassandra, connected')).toBeVisible()
    await run(page)
    await expect(page.locator('#grid tbody tr')).toHaveCount(1)
    await button(page, 'Activity').click()
    await expect(dialog(page)).toContainText('Clients connected to this node.')
    await expect(dialog(page)).toContainText('gocql')
    await page.locator('#dismiss').click()
    await button(page, 'Database info').click()
    await expect(dialog(page).locator('h3')).toHaveText([
      'Keyspaces',
      'Connected node',
      'Other nodes',
      'Roles',
      'Permissions',
    ])
  })

  test('CAS-02 a failed connection explains why', async ({ page, cassandra }) => {
    const editor = await form(page, cassandra)
    await editor.locator('#password').fill('wrong')
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toHaveText('Profile saved. Couldn’t connect — authentication failed Retry connection')
    await editor.locator('#password').fill(cassandra.password)
    await editor.getByLabel('Keyspace').fill('missing')
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toHaveText('Profile saved. Couldn’t connect — keyspace does not exist Retry connection')
    await editor.getByLabel('Use TLS').check()
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toContainText('Check host, port and Use TLS')
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('CAS-03 browses, suggests, generates and imports', async ({ page, rilo, cassandra }) => {
    await open(page, cassandra)
    await seedCassandra(page)
    await expect(page.locator('#tree .object')).toHaveText(['items', 'namesMV'])
    await page.getByRole('button', { name: 'items, table' }).dblclick()
    await expect(page.locator('#grid tbody tr')).toHaveCount(2)
    expect(await rows(page)).toEqual([
      ['1', '2024-01-02', 'bolt', 'NULL'],
      ['1', '2024-01-03', "nut; it's", "{'a', 'b'}"],
    ])
    await choose(page, "nut; it's", 'Copy row as INSERT')
    await expect
      .poll(() => rilo.copied())
      .toBe(
        `INSERT INTO "rilo_ui"."items" ("id", "Day", "name", "tags") VALUES\n  (1, '2024-01-03', 'nut; it''s', {'a', 'b'});`,
      )
    await button(page, 'Actions for items').click()
    await button(page, 'Details…').click()
    for (const text of ['PRIMARY KEY ("id", "Day")', 'CREATE INDEX by_name'])
      await expect(dialog(page)).toContainText(text)
    await button(dialog(page), 'Close').click()
    await button(page, 'Actions for items').click()
    await button(page, 'Generate CQL…').click()
    await button(dialog(page), 'DELETE').click()
    await expect(page.locator('.cm-content')).toContainText('WHERE "id" = ? AND "Day" = ?;')
    await run(page)
    await expect(alert(page)).toHaveText('Replace every ? and :name with a value.')

    const suggestions = page.locator('.cm-tooltip-autocomplete li')
    await write(page, '')
    await page.keyboard.type('SELECT * FROM rilo_ui.')
    await expect(suggestions).toHaveText(['itemstable', 'namesmaterialized view'])
    await page.keyboard.type('items WHERE Da')
    await expect(suggestions.first()).toHaveText('Dayitems')
    await accept(page, suggestions)
    await expect(page.locator('.cm-content')).toHaveText('SELECT * FROM rilo_ui.items WHERE "Day"')

    const csv = join(rilo.dir, 'rows.csv')
    writeFileSync(csv, 'id,Day,name,tags\n3,2024-01-02,,"[""x""]"\n1,2024-01-02,new,\n')
    rilo.pick(csv)
    await button(page, 'Actions for items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText('2 rows appended')
    expect(rilo.asked()).toContain('A row with an existing key replaces its values.')
    await button(dialog(page), 'Close').click()
    writeFileSync(csv, 'id,Day\n4,2024-01-02\nx,2024-01-02\n')
    await button(page, 'Actions for items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText('data row 2: 2200 · ')
    await button(dialog(page), 'Close').click()
    await run(page, 'SELECT name, tags FROM rilo_ui.items WHERE id IN (1, 3);')
    expect((await rows(page)).sort()).toEqual([
      ['', "{'x'}"],
      ['new', 'NULL'],
      ["nut; it's", "{'a', 'b'}"],
    ])
  })

  test('CAS-04 read-only mode refuses every write', async ({ page, cassandra }) => {
    await open(page, cassandra, true)
    for (const cql of [
      "CREATE KEYSPACE refused WITH replication = {'class': 'SimpleStrategy', 'replication_factor': 1};",
      'BEGIN BATCH DELETE FROM a.b WHERE id = 1; APPLY BATCH;',
    ]) {
      await run(page, cql)
      await expect(alert(page)).toContainText('Read-only mode blocks writes')
    }
    await run(page, 'DESCRIBE KEYSPACE system;')
    await expect(alert(page)).toHaveCount(0)
  })

  test('CAS-05 keeps the keyspace of USE in the tab and reports errors', async ({
    page,
    cassandra,
  }) => {
    await open(page, cassandra)
    await seedCassandra(page)
    await script(page, 'SELECT id FROM items;\nSELECT nope FROM items;\nDELETE FROM items WHERE id = 1;')
    await expect(alert(page)).toHaveText(/^Statement 2: 2200 · .+\. Earlier statements ran\.$/)
    await expect(page.locator('#sets option')).toHaveText(['1 · SELECT 2'])
    await run(page, 'USE missing;')
    await expect(alert(page)).toHaveText('Keyspace does not exist.')
    expect(await value(page, 'SELECT count(*) FROM items;')).toBe('2')
    await expect(page.locator('#commit')).toBeHidden()
  })
})

test.describe('Redis', () => {
  test.skip(
    !!process.env.RILO_TEST_PORT && !process.env.RILO_TEST_REDIS_PORT,
    'Needs a Redis server',
  )

  async function form(page: Page, server: Server) {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('Redis')
    // Rilo draws the form again for the engine.
    await expect(editor.getByLabel('Port')).toHaveValue('6379')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(server.port))
    await editor.getByLabel('Database').fill('15')
    await editor.locator('#password').fill(server.password)
    await editor.getByLabel('Use TLS').uncheck()
    return editor
  }
  async function open(page: Page, server: Server, readOnly = false) {
    await form(page, server)
    await save(page, 'Redis', readOnly)
  }
  /** Empties database 15 and adds three keys. */
  async function seedRedis(page: Page) {
    await script(
      page,
      `FLUSHDB
# It's a comment; the next text spans two lines.
SET note "bolt;
nut"
HSET user:1 name ann "full name" "Ann Lee"
RPUSH queue:jobs a b`,
    )
    await expect(alert(page)).toHaveCount(0)
    await expect(page.locator('#sets option')).toHaveCount(4)
  }

  test('RED-01 needs no username, tests and connects', async ({ page, redis }) => {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('Redis')
    await expect(editor.getByLabel('Port')).toHaveValue('6379')
    await expect(editor.getByLabel('Database')).toHaveValue('db0')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(redis.port))
    await editor.getByLabel('Use TLS').uncheck()
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText('the server requires a password')
    await editor.locator('#password').fill(redis.password)
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText(/^Connected · Redis \d+\.\S+ · db0 · \d+ ms$/)
    await button(editor, 'Save & connect').click()
    await expect(page.locator('#guard')).toHaveText('Read-only')
    await expect(page.locator('#status')).toHaveText(/^Redis \d+\.\S+ · .+ · Unencrypted$/)
    await expect(page.locator('#databases').getByLabel('Redis, connected')).toBeVisible()
    await run(page)
    await expect(page.locator('#grid')).toContainText('redis_version')
    await button(page, 'Activity').click()
    await expect(dialog(page)).toContainText('Clients connected to this server.')
    await expect(dialog(page).getByRole('cell', { name: 'Rilo', exact: true })).not.toHaveCount(0)
    await page.locator('#dismiss').click()
    await button(page, 'Database info').click()
    await expect(dialog(page).locator('h3')).toHaveText(['Server', 'Databases', 'Users', 'Modules'])
  })

  test('RED-02 a failed connection explains why', async ({ page, redis }) => {
    const editor = await form(page, redis)
    const connect = button(editor, 'Save & connect')
    await editor.locator('#password').fill('wrong')
    await connect.click()
    await expect(feedback(page)).toContainText('authentication failed')
    await editor.locator('#password').fill(redis.password)
    await editor.getByLabel('Database').fill('cache')
    await connect.click()
    await expect(feedback(page)).toContainText('enter a database number, such as 0 or db0')
    await editor.getByLabel('Database').fill('999')
    await connect.click()
    await expect(feedback(page)).toContainText('the server has no database with this number')
    await editor.getByLabel('Use TLS').check()
    await connect.click()
    await expect(feedback(page)).toContainText('Check host, port and Use TLS')
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('RED-03 browses, suggests, generates and exports keys', async ({ page, rilo, redis }) => {
    await open(page, redis)
    await seedRedis(page)
    for (const prefix of [/^queue:/, /^user:/])
      await page.locator('#tree').getByRole('button', { name: prefix }).click()
    await expect(page.locator('#tree .object')).toHaveText([
      'notestring',
      'queue:jobslist',
      'user:1hash',
    ])
    await page.getByRole('button', { name: 'note, string' }).dblclick()
    await expect(page.locator('#count')).toHaveText(/^1 rows · /)
    expect(await rows(page)).toEqual([['bolt;\nnut']])
    await page.getByRole('button', { name: 'user:1, hash' }).dblclick()
    await expect(page.locator('#count')).toHaveText(/^2 rows · /)
    expect(await rows(page)).toEqual([
      ['name', 'ann'],
      ['full name', 'Ann Lee'],
    ])
    await page.locator('#grid tbody td').nth(1).click({ button: 'right' })
    await expect(button(page.locator('#cellMenu'), 'Copy row as INSERT')).toBeHidden()
    await page.keyboard.press('Escape')
    await page.locator('#exportData').click()
    const file = join(rilo.dir, 'user.csv')
    rilo.pick(file)
    await button(dialog(page), 'CSV').click()
    await expect(() =>
      expect(readFileSync(file, 'utf8')).toBe('field,value\nname,ann\nfull name,Ann Lee\n'),
    ).toPass()

    await button(page, 'Actions for user:1').click()
    await expect(button(page, 'Import CSV…')).toBeDisabled()
    await button(page, 'Details…').click()
    await expect(dialog(page).locator('h3')).toHaveText(['Fields', 'Properties'])
    for (const text of ['full name', 'Type: hash', 'Expires: never', 'Length: 2'])
      await expect(dialog(page)).toContainText(text)
    await button(dialog(page), 'Close').click()
    await button(page, 'Actions for user:1').click()
    await button(page, 'Generate command…').click()
    await button(dialog(page), 'DEL').click()
    await expect(page.locator('.cm-content')).toContainText('# DEL user:1')

    const suggestions = page.locator('.cm-tooltip-autocomplete li')
    await write(page, 'h')
    await page.keyboard.type('ge')
    await expect(suggestions).toContainText(['HGET', 'HGETALL'])
    await page.keyboard.type('t us')
    await expect(suggestions).toHaveText(['user:1hash'])
    await accept(page, suggestions)
    await page.keyboard.type(' fu')
    await expect(suggestions).toHaveText(['full nameuser:1'])
    await accept(page, suggestions)
    await expect(page.locator('.cm-content')).toHaveText('hget user:1 "full name"')
    await run(page)
    expect(await rows(page)).toEqual([['Ann Lee']])
  })

  test('RED-04 read-only mode refuses writes and scripts', async ({ page, redis }) => {
    await open(page, redis, true)
    for (const command of ['SET refused 1', 'EVAL_RO "return 1" 0', 'CONFIG SET maxmemory 0']) {
      await run(page, command)
      await expect(alert(page)).toContainText('Read-only mode blocks writes')
    }
    await run(page, 'EXISTS refused')
    expect(await rows(page)).toEqual([['0']])
  })

  test('RED-05 runs the command at the cursor, commits, reports errors and cancels', async ({
    page,
    redis,
  }) => {
    await open(page, redis)
    await seedRedis(page)
    await write(page, 'PING\nGET note')
    await run(page)
    await expect(page.locator('#source')).toHaveText('L2')
    expect(await rows(page)).toEqual([['bolt;\nnut']])
    await script(page, 'PING\nLPUSH note 1\nDEL note')
    await expect(alert(page)).toHaveText(/^Command 2: WRONGTYPE .+ Earlier commands ran\.$/)
    await run(page, 'GET "note"s')
    await expect(alert(page)).toContainText('A quote is not closed')
    await run(page, 'MONITOR')
    await expect(alert(page)).toContainText('This command does not work in Rilo')

    await run(page, 'MULTI')
    await run(page, 'SET note new')
    await expect(page.locator('#grid')).toContainText('QUEUED')
    await button(page, 'Rollback').click()
    await expect(page.locator('#commit')).toBeHidden()
    await run(page, 'GET note')
    expect(await rows(page)).toEqual([['bolt;\nnut']])
    await script(page, 'MULTI\nSET note new')
    await button(page, 'Commit').click()
    await expect(page.locator('#commit')).toBeHidden()
    await run(page, 'GET note')
    expect(await rows(page)).toEqual([['new']])

    await write(page, 'BLPOP nothing 0')
    await page.locator('#run').click()
    await button(page, 'Cancel').click()
    await expect(alert(page)).toHaveText(
      'Statement cancelled. The server may still apply the command.',
    )
    await run(page, 'EXISTS note')
    expect(await rows(page)).toEqual([['1']])
  })
})

test.describe('Vertica', () => {
  test.skip(
    !!process.env.RILO_TEST_PORT && !process.env.RILO_TEST_VERTICA_PORT,
    'Needs a Vertica server',
  )

  async function form(page: Page, server: Server) {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('Vertica')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(server.port))
    await editor.getByLabel('Database').fill('rilo')
    await editor.locator('#password').fill(server.password)
    await editor.getByLabel('Use TLS').uncheck()
    return editor
  }
  async function open(page: Page, server: Server, readOnly = false) {
    await form(page, server)
    await save(page, 'Vertica', readOnly)
  }
  /** Recreates the rilo_ui schema. */
  async function seedVertica(page: Page) {
    await script(
      page,
      `DROP SCHEMA IF EXISTS rilo_ui CASCADE;
CREATE SCHEMA rilo_ui;
SET SEARCH_PATH TO rilo_ui;
CREATE TABLE Items (id INT PRIMARY KEY, "Unit Price" NUMERIC(10,2), number VARCHAR(20));
INSERT INTO items VALUES (1, 1.50, 'it''s; fine');
INSERT INTO items VALUES (2, 12345678.90, NULL);
CREATE VIEW names AS SELECT id, number FROM items;
CREATE SEQUENCE ids;
CREATE FUNCTION twice(x INT) RETURN INT AS BEGIN RETURN x * 2; END;`,
    )
    await expect(alert(page)).toHaveCount(0)
    await expect(page.locator('#sets option')).toHaveCount(9)
    await page.locator('#tree .schema').filter({ hasText: 'rilo_ui' }).click()
  }

  test('VER-01 suggests its defaults, tests and connects', async ({ page, vertica }) => {
    await page.getByRole('button', { name: 'New connection', exact: true }).click()
    const editor = dialog(page)
    await editor.getByLabel('Engine').selectOption('Vertica')
    await expect(editor.getByLabel('Port')).toHaveValue('5433')
    await expect(editor.getByLabel('Username')).toHaveValue('dbadmin')
    await editor.getByLabel('Host').fill('127.0.0.1')
    await editor.getByLabel('Port').fill(String(vertica.port))
    await editor.getByLabel('Database').fill('rilo')
    await editor.locator('#password').fill(vertica.password)
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText('the server does not offer TLS')
    await editor.getByLabel('Use TLS').uncheck()
    await button(editor, 'Test connection').click()
    await expect(feedback(page)).toHaveText(
      /^Connected · Vertica \d+\.\S+ · rilo as dbadmin · \d+ ms$/,
    )
    await button(editor, 'Save & connect').click()
    await expect(page.locator('#guard')).toHaveText('Read-only')
    await expect(page.locator('#status')).toHaveText(/^Vertica \d+\.\S+ · .+ · Unencrypted$/)
    await expect(page.locator('#databases').getByLabel('Vertica, connected')).toBeVisible()
    await run(page)
    expect(await rows(page)).toEqual([['rilo', 'dbadmin']])
    await button(page, 'Activity').click()
    await expect(dialog(page)).toContainText('Current client sessions visible to your user.')
    await expect(dialog(page).locator('tbody')).toContainText('Rilo')
    await page.locator('#dismiss').click()
    await button(page, 'Database info').click()
    await expect(dialog(page).locator('h3')).toHaveText([
      'Database',
      'Nodes',
      'Users',
      'Roles',
      'Grants',
      'Resource pools',
    ])
    await expect(
      dialog(page).locator('section', { has: page.getByRole('heading', { name: 'Users' }) }),
    ).toContainText('dbadmin')
  })

  test('VER-02 a failed connection explains why', async ({ page, vertica }) => {
    const editor = await form(page, vertica)
    await editor.locator('#password').fill('wrong')
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toHaveText(
      'Profile saved. Couldn’t connect — authentication failed (28000). Check credentials and access rules Retry connection',
    )
    await editor.locator('#password').fill(vertica.password)
    await editor.getByLabel('Database').fill('missing')
    await button(editor, 'Save & connect').click()
    await expect(feedback(page)).toHaveText('Profile saved. Couldn’t connect — database does not exist Retry connection')
    await expect(page.locator('#status')).toHaveText('Disconnected')
  })

  test('VER-03 browses, suggests, generates and imports', async ({ page, rilo, vertica }) => {
    await open(page, vertica)
    await seedVertica(page)
    await expect(page.locator('#tree .object')).toHaveText(['Items', 'namesV'])
    await page.getByRole('button', { name: 'Items, table' }).dblclick()
    await expect(page.locator('#grid tbody tr')).toHaveCount(2)
    expect((await rows(page)).sort()).toEqual([
      ['1', '1.50', "it's; fine"],
      ['2', '12345678.90', 'NULL'],
    ])
    await choose(page, "it's; fine", 'Copy row as INSERT')
    await expect
      .poll(() => rilo.copied())
      .toBe(
        `INSERT INTO "rilo_ui"."Items" ("id", "Unit Price", "number") VALUES\n  (1, 1.50, 'it''s; fine');`,
      )
    await button(page, 'Actions for Items').click()
    await button(page, 'Details…').click()
    await expect(dialog(page).locator('h3')).toHaveText(['Columns', 'Constraints', 'Projections'])
    for (const text of ['PRIMARY KEY (id)', 'Items_super superprojection'])
      await expect(dialog(page)).toContainText(text)
    await button(dialog(page), 'Close').click()
    await button(page, 'Actions for Items').click()
    await button(page, 'Generate SQL…').click()
    await button(dialog(page), 'UPDATE').click()
    await expect(page.locator('.cm-content')).toContainText('"Unit Price" = ?')
    await run(page)
    await expect(alert(page)).toHaveText('Replace every ? with a value.')

    const suggestions = page.locator('.cm-tooltip-autocomplete li')
    await write(page, '')
    await page.keyboard.type('SELECT * FROM RILO_UI.')
    await expect(suggestions).toHaveText(['Itemstable', 'namesview'])
    await page.keyboard.type('items WHERE num')
    await expect(suggestions.first()).toHaveText('numberItems')
    await accept(page, suggestions)
    await expect(page.locator('.cm-content')).toHaveText(
      'SELECT * FROM RILO_UI.items WHERE "number"',
    )

    const csv = join(rilo.dir, 'rows.csv')
    writeFileSync(csv, 'id,number\n3,\n4,"a\nb"\n')
    rilo.pick(csv)
    await button(page, 'Actions for Items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText('2 rows appended')
    await button(dialog(page), 'Close').click()
    writeFileSync(csv, 'id\n5\nx\n')
    await button(page, 'Actions for Items').click()
    await button(page, 'Import CSV…').click()
    await expect(dialog(page)).toContainText(
      "data row 2: Invalid integer format 'x' for column 1 (id)",
    )
    await button(dialog(page), 'Close').click()
    await run(page, 'SELECT id, LENGTH(number) FROM rilo_ui.items WHERE id > 2 ORDER BY id;')
    expect(await rows(page)).toEqual([
      ['3', '0'],
      ['4', '3'],
    ])
  })

  test('VER-04 read-only mode refuses every write', async ({ page, vertica }) => {
    await open(page, vertica, true)
    await run(page, 'CREATE SCHEMA refused;')
    await expect(alert(page)).toContainText('Read-only mode blocks writes')
    await run(page, 'SELECT 1 INTO TABLE public.refused;')
    await expect(alert(page)).toContainText('Cannot issue this command in a read-only transaction')
    expect(await value(page, 'WITH x AS (SELECT 7) SELECT * FROM x;')).toBe('7')
  })

  test('VER-05 keeps transactions open and reports errors', async ({ page, vertica }) => {
    await open(page, vertica)
    await seedVertica(page)
    await script(page, 'BEGIN;\nDELETE FROM items;\nSELECT nope;\nCOMMIT;')
    await expect(alert(page)).toHaveText(
      'Statement 3: 42703 · Column "nope" does not exist. Earlier statements ran.',
    )
    await expect(page.locator('#sets option')).toHaveText(['1 · BEGIN', '2 · DELETE 2'])
    await expect(page.locator('#commit')).toBeVisible()
    await button(page, 'Rollback').click()
    await expect(page.locator('#commit')).toBeHidden()
    expect(await value(page, 'SELECT SUM(twice(id)) FROM items;')).toBe('6')
    await run(page, "COPY items FROM LOCAL 'C:/data.csv';")
    await expect(alert(page)).toContainText('Files of this computer are not sent to the server.')
    await write(
      page,
      `SELECT COUNT(*) FROM v_catalog.system_columns a, v_catalog.system_columns b, v_catalog.system_columns c
WHERE a.ordinal_position * b.ordinal_position + c.ordinal_position = 0;`,
    )
    await page.locator('#run').click()
    await button(page, 'Cancel').click()
    await expect(alert(page)).toHaveText('Statement cancelled.')
    expect(await value(page, 'SELECT COUNT(*) FROM items;')).toBe('2')
    await run(page, 'BEGIN;')
    await expect(page.locator('#commit')).toBeVisible()
    await run(page, 'TRUNCATE TABLE items;')
    await expect(page.locator('#commit')).toBeHidden()
  })
})

test.describe('Objects', () => {
  test.beforeEach(({ page, rilo }) => seed(page, rilo))

  const object = (page: Page, name: string) =>
    page.locator('#tree .object').filter({ hasText: name })
  async function find(page: Page, text: string) {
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

  test('OBJ-10 lists functions, sequences, types and triggers', async ({ page, rilo }) => {
    await seed(
      page,
      rilo,
      `CREATE FUNCTION rilo_ui.touch() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN new; END';
CREATE TRIGGER stamp BEFORE UPDATE ON rilo_ui.items FOR EACH ROW EXECUTE FUNCTION rilo_ui.touch();
CREATE SEQUENCE rilo_ui.tickets;
CREATE TYPE rilo_ui.mood AS ENUM ('sad', 'ok');`,
    )
    await connect(page, rilo)
    await page.locator('#tree .schema', { hasText: 'rilo_ui' }).click()
    // Their groups start closed, so the tables stay easy to find.
    await expect(object(page, '')).toHaveCount(3)
    await expect(page.locator('#tree .kind')).toHaveText(['Functions1', 'Sequences1', 'Types1'])
    await page.locator('#tree .kind', { hasText: 'Functions' }).click()
    await page.getByRole('button', { name: 'touch(), function', exact: true }).dblclick()
    await expect(page.locator('#heading')).toHaveText('rilo_ui.touch()')
    await expect(dialog(page).locator('pre')).toContainText('CREATE OR REPLACE FUNCTION')
    await button(dialog(page), 'Open in new tab').click()
    await expect(page.locator('#tabs .active')).toContainText('touch()')
    await expect(page.locator('.cm-content')).toContainText('BEGIN RETURN new; END')
    await expect(page.locator('#count')).toBeEmpty()

    await find(page, 'mood')
    await button(page, 'Actions for mood').click()
    await expect(page.locator('#actions button:visible')).toHaveText(['Details…'])
    await button(page, 'Details…').click()
    await expect(dialog(page)).toContainText("CREATE TYPE rilo_ui.mood AS ENUM ('sad', 'ok');")
    await button(dialog(page), 'Close').click()
    await find(page, 'rilo_ui.items')
    await button(page, 'Actions for items').click()
    await button(page, 'Details…').click()
    await expect(dialog(page)).toContainText('TRIGGER stamp BEFORE UPDATE')
  })

  test('OBJ-03 Generate SQL opens drafts that cannot change rows', async ({ page, rilo }) => {
    await connect(page, rilo)
    for (const [kind, sql] of [
      ['UPDATE', 'WHERE 1 = 0;'],
      ['DELETE', /DELETE FROM "rilo_ui"\."items"\s*WHERE 1 = 0;/],
      ['INSERT', 'VALUES ($1, $2, $3);'],
      ['DDL', 'CREATE TABLE "rilo_ui"."items"'],
    ] as const) {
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
    ] as const) {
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

  test('OBJ-06 the list follows schema changes and schemas collapse', async ({ page, rilo }) => {
    await connect(page, rilo)
    const schema = page.locator('#tree .schema', { hasText: 'rilo_ui' })
    await schema.click()
    await expect(object(page, 'items')).toHaveCount(3)
    await run(page, 'CREATE TABLE rilo_ui.fresh (id int);')
    await expect(object(page, 'fresh')).toBeVisible()
    await run(page, 'BEGIN;')
    await run(page, 'DROP TABLE rilo_ui.fresh;')
    await expect(page.locator('#grid')).toHaveText('DROP TABLE')
    await expect(object(page, 'fresh')).toBeVisible()
    await button(page, 'Commit').click()
    await expect(object(page, 'fresh')).toHaveCount(0)
    // Another program changes the schema.
    await seed(page, rilo, 'CREATE TABLE rilo_ui.other (id int);')
    await expect(object(page, 'other')).toHaveCount(0)
    await button(page, 'Refresh objects').click()
    await expect(object(page, 'other')).toBeVisible()
    await schema.click()
    await expect(object(page, 'other')).toHaveCount(0)
  })

  test('OBJ-07 Activity lists the sessions Rilo opened and refreshes', async ({ page, rilo }) => {
    await connect(page, rilo)
    await run(page, 'SELECT 1;')
    await button(page, 'Activity').click()
    await expect(page.locator('#heading')).toHaveText('Activity · postgres')
    await expect(dialog(page).locator('tbody tr', { hasText: 'Rilo' }).first()).toBeVisible()
    // Rilo's own session is always 0 seconds in its state, but not connected for 0 seconds.
    await expect(dialog(page).locator('thead')).toContainText(/connected.*state.*in state/)
    await expect(dialog(page).locator('th button')).toHaveCount(0)
    await expect(async () => {
      await button(dialog(page), 'Refresh').click()
      const own = dialog(page).locator('tbody tr', { hasText: 'active' }).first()
      await expect(own).toContainText(/00:00:0[1-9]/, { timeout: 500 })
    }).toPass()

    const other = await call(page, 'NewProfile')
    const { port, password } = rilo.server
    Object.assign(other, { Host: '127.0.0.1', Port: port, Username: 'postgres', TLS: false })
    const { Token } = await call(page, 'Connect', other, password, '')
    const out = await call(page, 'Run', Token, 'other', '1', ['SELECT pg_backend_pid()'], 500)
    const session = dialog(page).getByRole('cell', { name: out.Results[0].Rows[0][0], exact: true })
    await expect(session).toHaveCount(0)
    await button(dialog(page), 'Refresh').click()
    await expect(session).toBeVisible()
    await expect(button(dialog(page), 'Refresh')).toBeFocused()
    await call(page, 'Disconnect', Token)
    await button(dialog(page), 'Refresh').click()
    await expect(session).toHaveCount(0)
  })

  test('OBJ-09 Database info lists the extensions and roles', async ({ page, rilo }) => {
    await connect(page, rilo)
    await button(page, 'Database info').click()
    await expect(page.locator('#heading')).toHaveText('Database info · postgres')
    const part = (name: string) => dialog(page).locator('section', { hasText: name })
    await expect(part('Database').first().locator('tbody')).toContainText(/postgres.*UTF8.*[kM]B/)
    await expect(part('Extensions').locator('tbody')).toContainText('plpgsql')
    await expect(part('Roles').locator('tbody')).toContainText(/postgres.*yes.*SUPERUSER/)
    await expect(dialog(page).locator('th button')).toHaveCount(0)
  })

  test('OBJ-08 Import CSV appends rows, or none if the file is wrong', async ({ page, rilo }) => {
    await connect(page, rilo)
    const file = join(rilo.dir, 'rows.csv')
    rilo.pick(file)
    async function load(csv: string) {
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
  const closeActive = (page: Page) => button(page.locator('#tabs .active'), /^Close tab /).click()
  const pid = 'SELECT pg_backend_pid();'
  const saved = (dir: string) =>
    readdirSync(dir).map((name) => readFileSync(join(dir, name), 'utf8'))

  test('TAB-01 each tab and database keeps its own session and results', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'First' })
    const first = await value(page, pid)
    await button(page, 'New query').click()
    const second = await value(page, pid)
    await connect(page, rilo, {
      alias: 'Second',
      database: 'template1',
      environment: 'Test',
    })
    const third = await value(page, pid)
    // A tab names its engine, and its environment or else its host.
    await expect(tab(page, 'First').first()).toHaveText('PG First · 127.0.0.1 · Query 1')
    await expect(tab(page, 'Second')).toHaveText('PG Second TEST · Query 3')
    const current = page.locator('#tabs button[aria-current=true]')
    await expect(current).toContainText('Query 3')
    await expect(button(tab(page, 'Second'), 'Close tab Query 3 · Second')).toBeVisible()
    expect(await value(page, 'SELECT current_database();')).toBe('template1')
    expect(new Set([first, second, third]).size).toBe(3)
    await expect(page.locator('#databases .connected')).toHaveCount(2)
    await page.locator('#databases button', { hasText: 'First' }).click()
    await expect(page.locator('#alias')).toHaveText('First')
    await expect(current).toContainText('Query 2')
    expect(await rows(page)).toEqual([[second]])
    await tab(page, 'First').first().getByRole('button').first().click()
    expect(await rows(page)).toEqual([[first]])
    expect(await value(page, pid)).toBe(first)
    expect(await value(page, 'SELECT current_database();')).toBe('postgres')
  })

  test('TAB-06 keeps keyboard selection and scroll per result until a new run', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Orders' })
    await script(page, 'SELECT generate_series(1, 500); SELECT generate_series(1, 5);')
    const sets = page.locator('#sets')
    await sets.selectOption('0')
    const grid = page.locator('#grid')
    const selected = grid.locator('tr[aria-selected=true] td:first-child')
    await grid.locator('tbody tr').nth(299).locator('td').nth(1).click()
    await page.keyboard.press('Shift+Space')
    await expect(selected).toHaveText(['300'])
    await page.emulateMedia({ colorScheme: 'light' })
    await expect(selected).toHaveCSS('color', 'rgb(86, 97, 118)')
    await expect(grid.locator('th span').first()).toHaveCSS('color', 'rgb(96, 109, 132)')
    await page.emulateMedia({ colorScheme: 'dark' })
    await expect(selected).toHaveCSS('color', 'rgb(157, 168, 189)')
    await page.keyboard.press('Shift+ArrowDown')
    await expect(selected).toHaveText(['300', '301'])
    await expect(button(page, 'Copy 2 rows')).toBeVisible()
    await button(page, 'Export displayed').click()
    await expect(dialog(page)).toContainText('2 selected. Export includes all 500 displayed rows')
    await expect(page.locator('#exportScope')).toContainText('use Copy 2 rows in Results')
    await button(dialog(page), 'Close').click()
    await page.locator('#toggleResults').press('Tab')
    await page.keyboard.press('Shift+ArrowUp')
    await expect(selected).toHaveText(['300'])
    const offset = () => grid.evaluate((el) => el.scrollTop)
    const top = await offset()
    expect(top).toBeGreaterThan(0)
    await sets.selectOption('1')
    await expect(selected).toHaveCount(0)
    await sets.selectOption('0')
    expect(await offset()).toBe(top)
    await connect(page, rilo, { alias: 'Inventory' })
    await button(page, 'Hide results').click()
    await page.locator('#databases button', { hasText: 'Orders' }).click()
    await button(page, 'Show results').click()
    await expect(selected).toHaveText(['300'])
    expect(await offset()).toBe(top)
    await page.locator('#toggleResults').press('Tab')
    await expect(grid.locator('tbody tr').nth(299).locator('td').nth(1)).toBeFocused()
    await page.keyboard.press('ArrowDown')
    const cell = grid.locator('tbody tr').nth(300).locator('td').nth(1)
    await expect(cell).toBeFocused()
    await page.keyboard.press('Escape')
    await expect(cell).toBeFocused()
    await expect(selected).toHaveCount(0)
    await expect(page.locator('#selection')).toBeEmpty()
    await page.keyboard.press('Shift+Tab')
    const all = button(grid, 'Select all displayed rows')
    await expect(all).toBeFocused()
    await page.keyboard.press('Space')
    await expect(selected).toHaveCount(500)
    await expect(all).toHaveAttribute('aria-pressed', 'true')
    await page.keyboard.press('Enter')
    await expect(selected).toHaveCount(0)
    await page.keyboard.press('Tab')
    await expect(cell).toBeFocused()
    await page.keyboard.press('Shift+ArrowDown')
    await expect(selected).toHaveText(['301', '302'])
    await page.keyboard.press('Escape')
    await page.keyboard.press('Control+a')
    await page.keyboard.press('Control+a')
    await expect(selected).toHaveCount(500)
    await page.keyboard.press('Escape')
    await expect(selected).toHaveCount(0)
    await page.keyboard.press('Shift+Tab')
    await page.keyboard.press('Shift+Tab')
    await expect(page.locator('#toggleResults')).toBeFocused()
    await run(page, 'SELECT generate_series(1, 500);')
    await expect(selected).toHaveCount(0)
    expect(await offset()).toBe(0)
    await page.locator('#toggleResults').focus()
    await grid.evaluate((el) => {
      el.scrollTop = 199 * el.querySelector('tbody tr')!.getBoundingClientRect().height
    })
    await page.keyboard.press('Tab')
    await expect(grid.locator('tbody tr').nth(199).locator('td').nth(1)).toBeFocused()
    await page.keyboard.press('Shift+ArrowDown')
    await expect(selected).toHaveText(['200', '201'])
    await page.keyboard.press('Escape')
    await grid.locator('tbody tr').nth(5).locator('td').first().click()
    await page.keyboard.press('Shift+ArrowDown')
    await expect(selected).toHaveText(['6', '7'])
  })

  test('TAB-02 closing a tab confirms and rolls back its transaction', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo)
    await button(page, 'New query').click()
    await run(page, 'BEGIN;')
    await run(page, 'DELETE FROM rilo_ui.items;')
    await button(tab(page, 'TX'), /^Close tab /).click()
    await expect(dialog(page)).toContainText('The open transaction in this tab will roll back')
    await button(dialog(page), 'Close').click()
    await expect(page.locator('#tabs .tab')).toHaveCount(2)
    await button(tab(page, 'TX'), /^Close tab /).click()
    await button(dialog(page), 'Roll back and close').click()
    await expect(page.locator('#tabs .tab')).toHaveCount(1)
    expect(await value(page, 'SELECT count(*) FROM rilo_ui.items;')).toBe('3')
    await button(page, 'New query').click()
    await closeActive(page)
    await expect(page.locator('#tabs .tab')).toHaveCount(1)
    await expect(dialog(page)).toBeHidden()
  })

  test('TAB-03 tabs that do not fit are listed behind an arrow', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Many' })
    const more = button(page, /more tabs?$/)
    const list = page.locator('#tabList')
    const shown = page.locator('#tabs .tab:visible')
    await expect(more).toBeHidden()
    for (let i = 1; i < 12; i++) await button(page, 'New query').click()
    await expect(page.locator('#tabs .active')).toBeInViewport({ ratio: 1 })
    await expect(page.locator('#tabs .active')).toContainText('Query 12')
    const hidden = 12 - (await shown.count())
    expect(hidden).toBeGreaterThan(0)
    await expect(more).toHaveText(hidden + ' more')
    await expect(page.locator('#tabs + #moreTabs')).toBeVisible()
    // The row cannot scroll, so no tab may be cut off.
    expect(
      await page.locator('#tabs').evaluate((el) => {
        el.scrollTo(50, 50)
        return [el.scrollLeft, el.scrollTop]
      }),
    ).toEqual([0, 0])
    for (const tab of await shown.all()) await expect(tab).toBeInViewport({ ratio: 1 })
    await more.click()
    await expect(list.getByRole('button')).toHaveCount(hidden)
    await list.getByRole('button', { name: /Many · 127\.0\.0\.1 · Query 2$/ }).click()
    await expect(list).toBeHidden()
    await expect(page.locator('#tabs .active')).toHaveText('PG Many · 127.0.0.1 · Query 2')
    await expect(page.locator('#tabs .active')).toBeInViewport({ ratio: 1 })
    const before = await shown.count()
    await more.click()
    await expect(list).toBeVisible()
    await page.setViewportSize({ width: 1000, height: 840 })
    await expect(list).toBeHidden()
    await expect.poll(() => shown.count()).toBeLessThan(before)
    await page.setViewportSize({ width: 1280, height: 840 })
    await expect(shown).toHaveCount(before)
    while (await more.isVisible()) await closeActive(page)
    await expect(shown).toHaveCount(await page.locator('#tabs .tab').count())
  })

  test('TAB-04 a renamed tab keeps its name after a restart', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Names' })
    await write(page, 'SELECT 1;')
    // The window is a new page after the restart.
    const active = () => page.locator('#tabs .active')
    await active().getByRole('button').first().dblclick()
    await expect(dialog(page).getByLabel('Name')).toHaveValue('Query 1')
    await dialog(page).getByLabel('Name').fill('Sales: May/June')
    await page.keyboard.press('Enter')
    await expect(dialog(page)).toBeHidden()
    await expect(active()).toContainText('· Sales: May/June')
    await expect(button(active(), 'Close tab Sales: May/June · Names')).toBeVisible()
    await button(page, 'New query').click()
    await active().click({ button: 'right' })
    await button(page.locator('#tabMenu'), 'Close').click()
    await expect(page.locator('#tabs .tab')).toHaveCount(1)
    await rilo.quit()
    expect(readdirSync(join(rilo.profiles, 'drafts'))).toEqual([
      expect.stringMatching(/_Sales%3A May%2FJune\.sql$/),
    ])
    await rilo.start()
    await expect(active()).toContainText('· Sales: May/June')
    await active().click({ button: 'right' })
    await button(page.locator('#tabMenu'), 'Rename…').click()
    await dialog(page).getByLabel('Name').fill('<b>Later')
    await button(dialog(page), 'Rename').click()
    await expect(active()).toContainText('· <b>Later')
    await rilo.quit()
    expect(readdirSync(join(rilo.profiles, 'drafts'))).toEqual([
      expect.stringMatching(/_%3Cb%3ELater\.sql$/),
    ])
  })

  test('TAB-05 closed tabs can be found, reopened and deleted', async ({ page, rilo }) => {
    await seed(page, rilo)
    await connect(page, rilo, { alias: 'First' })
    const list = page.locator('#closedList')
    const items = list.locator('.list .row')
    // An unused starter query and a preview are not worth keeping.
    await button(page, 'New query').click()
    await closeActive(page)
    await page.keyboard.press('Control+p')
    await page.keyboard.insertText('rilo_ui.items')
    await page.getByRole('button', { name: 'items, table' }).dblclick()
    await expect(page.locator('#tabs .tab')).toHaveCount(2)
    await expect(page.locator('#count')).toHaveText(/3 rows/)
    await closeActive(page)
    await button(page, 'Closed tabs').click()
    await expect(list).toHaveText('Tabs with SQL appear here after you close them.')
    await button(dialog(page), 'Close').click()

    await write(page, 'SELECT 1 AS monthly_sales;')
    // Nobody can edit the tab while a slow disk still moves its file.
    let answer = () => {}
    const slow = new Promise<void>((resolve) => (answer = resolve))
    await page.route('**/wails/runtime**', async (route) => {
      await slow
      await route.continue()
    })
    await closeActive(page)
    await expect(page.locator('#tabs .tab')).toHaveCount(0)
    answer()
    await connect(page, rilo, { alias: 'Second' })
    await write(page, 'SELECT 2 AS stock;')
    await page.locator('#tabs .active').getByRole('button').first().dblclick()
    await dialog(page).getByLabel('Name').fill('Stock report')
    await button(dialog(page), 'Rename').click()
    await closeActive(page)

    // Opening a database without tabs offers its closed ones first.
    await page.locator('#databases button', { hasText: 'Second' }).click()
    await expect(page.locator('#heading')).toHaveText('Closed tabs')
    await expect(list.locator('h3')).toHaveText(['Second', 'Other connections'])
    await expect(items).toHaveText([/^Stock report.*SELECT 2 AS stock;/, /monthly_sales.*First/])
    await dialog(page).getByLabel('Find closed tab').fill('MONTHLY')
    await expect(items).toHaveCount(1)
    await dialog(page).getByLabel('Find closed tab').fill('')
    await items.first().getByRole('button').first().click()
    await expect(dialog(page)).toBeHidden()
    // It takes the place of the unused starter query.
    await expect(page.locator('#tabs .tab')).toHaveCount(1)
    await expect(page.locator('#tabs .active')).toContainText('Stock report')
    await expect(page.locator('.cm-content')).toHaveText('SELECT 2 AS stock;')

    await button(page, 'Closed tabs').click()
    await expect(items).toHaveCount(1)
    await items.getByRole('button', { name: /^Delete/ }).click()
    await expect(items).toContainText('Delete forever')
    await page.keyboard.press('Tab')
    await expect(items).not.toContainText('Delete forever')
    await items.getByRole('button', { name: /^Delete/ }).click()
    await items.getByRole('button', { name: /^Delete/ }).click()
    await expect(items).toHaveCount(0)
    const closed = join(rilo.profiles, 'drafts', 'closed')
    expect(readdirSync(closed)).toEqual([])
    await button(dialog(page), 'Close').click()

    // A tab whose SQL cannot be kept stays open.
    rmSync(closed, { recursive: true })
    writeFileSync(closed, '')
    await closeActive(page)
    await expect(dialog(page)).toContainText('closed')
    await button(dialog(page), 'Close').click()
    await expect(page.locator('#tabs .active')).toContainText('Stock report')
    await expect(page.locator('.cm-content')).toHaveText('SELECT 2 AS stock;')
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
    await closeActive(page)
    await expect(page.locator('#tabs .tab')).toHaveCount(0)
    await expect.poll(() => readdirSync(folder)).toEqual(['closed'])
    expect(readdirSync(join(folder, 'closed'))).toEqual([file])
  })

  test('DRF-06 quitting right after closing a tab keeps its SQL', async ({ page, rilo }) => {
    await connect(page, rilo)
    await write(page, 'SELECT 1 AS last_words;')
    let hold = () => {}
    const held = new Promise<void>((resolve) => (hold = resolve))
    await page.route('**/wails/runtime**', async (route) => {
      if (route.request().postData()?.includes('last_words')) {
        hold()
        await new Promise((resolve) => setTimeout(resolve, 1000))
      }
      await route.continue()
    })
    await closeActive(page)
    await expect(page.locator('#tabs .tab')).toHaveCount(0)
    await held
    await rilo.quit()
    const closed = join(rilo.profiles, 'drafts', 'closed')
    const [file] = readdirSync(closed)
    expect(readFileSync(join(closed, file), 'utf8')).toBe('SELECT 1 AS last_words;')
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

  test('SET-03 the theme follows the system unless one is chosen', async ({ page, rilo }) => {
    const [light, dark] = ['rgb(255, 255, 255)', 'rgb(27, 31, 42)']
    const background = (color: string) =>
      expect(page.locator('body')).toHaveCSS('background-color', color)
    const choose = async (theme: string) => {
      await button(page, 'Settings').click()
      await dialog(page).getByLabel('Theme').selectOption(theme)
      await button(dialog(page), 'Save settings').click()
      await expect(dialog(page)).toBeHidden()
    }
    await page.emulateMedia({ colorScheme: 'dark' })
    await background(dark)
    await page.emulateMedia({ colorScheme: 'light' })
    await background(light)
    await choose('Dark')
    await background(dark)
    await rilo.quit()
    await rilo.start()
    await page.emulateMedia({ colorScheme: 'light' })
    await background(dark)
    await choose('Light')
    await page.emulateMedia({ colorScheme: 'dark' })
    await background(light)
    await choose('System')
    await background(dark)
  })

  const height = async (page: Page, selector: string) => (await page.locator(selector).boundingBox())!.height

  test('LAY-01 the dividers resize from the keyboard', async ({ page }) => {
    const results = page.getByRole('separator', { name: 'Results height' })
    const before = await height(page, '#grid')
    await results.press('ArrowUp')
    await expect(results).toHaveAttribute('aria-valuenow', '65')
    expect(await height(page, '#grid')).toBeGreaterThan(before)
    await results.dblclick()
    await expect(results).toHaveAttribute('aria-valuenow', '60')
    const side = page.getByRole('separator', { name: 'Object browser width' })
    await side.press('ArrowRight')
    await expect(side).toHaveAttribute('aria-valuenow', '250')
  })

  test('LAY-06 drag and reset the split between Databases and Objects', async ({ page, rilo }) => {
    await page.setViewportSize({ width: 820, height: 620 })
    await connect(page, rilo, { alias: 'Orders' })
    const divider = page.getByRole('separator', { name: 'Databases height' })
    const before = await height(page, '#databases')
    const tree = await height(page, '#tree')
    const drag = async (dy: number) => {
      const box = (await divider.boundingBox())!
      const x = box.x + box.width / 2
      const y = box.y + box.height / 2
      await page.mouse.move(x, y)
      await page.mouse.down()
      await page.mouse.move(x, y + dy, { steps: 4 })
      await page.mouse.up()
    }
    await drag(140)
    expect(await height(page, '#databases')).toBeCloseTo(before + 140, 0)
    expect(await height(page, '#tree')).toBeCloseTo(tree - 140, 0)
    await divider.press('ArrowUp')
    expect(await height(page, '#databases')).toBeLessThan(before + 140)
    await divider.press('ArrowDown')
    expect(await height(page, '#databases')).toBeCloseTo(before + 140, 0)
    await expect(divider).toHaveAttribute('aria-valuetext', /% for Databases/)
    await page.setViewportSize({ width: 1280, height: 840 })
    expect(await height(page, '#databases')).toBeGreaterThan(before + 140)
    await drag(530)
    expect(await height(page, '#tree')).toBeGreaterThanOrEqual(54)
    await expect(page.locator('#filter')).toBeInViewport({ ratio: 1 })
    await divider.dblclick()
    expect(await height(page, '#databases')).toBeCloseTo(before, 0)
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

  test('LAY-04 compact window keeps controls, warnings and feedback reachable', async ({ page, rilo }) => {
    await connect(page, rilo, { alias: 'Orders - North America - Production', environment: 'Prod' })
    await button(page, 'New query').click()
    await run(page, 'SELECT generate_series(1, 501);')
    await page.setViewportSize({ width: 820, height: 620 })
    await page.emulateMedia({ colorScheme: 'light' })
    await expect(page.locator('#newTab')).toHaveAttribute('title', 'New query')
    await expect(page.locator('#moreTabs')).toHaveText('1 more')
    await expect(page.locator('#moreTabs')).toHaveAccessibleName('1 more tab')
    await expect(page.locator('#run')).toHaveAttribute('title', /Ctrl\+Enter/)
    await expect(page.locator('#target')).toContainText('127.0.0.1')
    await page.locator('#limit').focus()
    const hint = (await page.locator('#limitHint').boundingBox())!
    expect(hint.y + hint.height).toBeLessThanOrEqual((await page.locator('.resultbar').boundingBox())!.y + 1)
    await page.locator('#limit').blur()
    await expect(page.locator('.cm-gutters')).toHaveCSS('color', 'rgb(86, 97, 118)')
    for (const id of ['settings', 'toggleResults', 'moreTabs', 'script', 'exportData', 'nextPage']) {
      const control = page.locator('#' + id)
      await expect(control).toBeInViewport({ ratio: 1 })
      await control.click({ trial: true })
    }
    await button(page, 'Settings').click()
    await expect(dialog(page)).toBeVisible()
    await page.keyboard.press('Escape')
    const side = page.getByRole('separator', { name: 'Object browser width' })
    for (let i = 0; i < 11; i++) await side.press('ArrowRight')
    await expect(page.locator('#toggleResults')).toBeInViewport({ ratio: 1 })
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(820)
    await page.emulateMedia({ colorScheme: 'dark' })
    const form = await fillConnection(page, rilo, { password: 'wrong' })
    await form.getByLabel('Host').focus()
    await expect(page.locator('#hint')).toContainText(/TLS is off.*Writes enabled/)
    await expect(page.locator('#hint .danger').last()).toHaveCSS('color', 'rgb(246, 166, 171)')
    for (const id of ['remember', 'name', 'env', 'hint', 'test', 'save', 'connect']) {
      await expect(form.locator('#' + id)).toBeInViewport({ ratio: 1 })
    }
    for (const id of ['filter', 'host', 'name']) {
      const color = await page.locator('#' + id).evaluate((el) => getComputedStyle(el, '::placeholder').color)
      expect(color).toBe('rgb(157, 168, 189)')
    }
    await button(form, 'Test connection').click()
    await expect(feedback(page)).toContainText('authentication failed')
    await expect(feedback(page)).toBeInViewport({ ratio: 1 })
    await expect(form.locator('#connect')).toBeInViewport({ ratio: 1 })
  })

  test('LAY-05 row numbers and the selection button stay visible across wide results', async ({ page, rilo }) => {
    await connect(page, rilo)
    await page.setViewportSize({ width: 820, height: 620 })
    await run(page, "SELECT i, repeat('x', 55), repeat('y', 55), i FROM generate_series(1, 50) i")
    const grid = page.locator('#grid')
    const row = grid.locator('tbody tr').nth(25)
    const number = row.locator('td').first()
    const all = button(grid, 'Select all displayed rows')
    const left = (await all.boundingBox())!.x
    await row.locator('td').last().click()
    await page.keyboard.press('Shift+Space')
    expect(await grid.evaluate((el) => el.scrollLeft)).toBeGreaterThan(0)
    expect((await all.boundingBox())!.x).toBeCloseTo(left, 0)
    expect((await number.boundingBox())!.x).toBeCloseTo(left, 0)
    await expect(number).toBeInViewport({ ratio: 1 })
    await expect(row).toHaveAttribute('aria-selected', 'true')
    await expect(number).toHaveCSS('background-color', await row.locator('td').last().evaluate((el) => getComputedStyle(el).backgroundColor))
    await page.keyboard.press('ArrowLeft')
    await page.keyboard.press('ArrowLeft')
    const gutter = (await number.boundingBox())!
    expect((await grid.locator('td:focus').boundingBox())!.x).toBeGreaterThanOrEqual(gutter.x + gutter.width - 1)
  })

  test('LAY-03 the results hide, come back at their height and open for an error', async ({
    page,
    rilo,
  }) => {
    await connect(page, rilo)
    const grid = page.locator('#grid')
    await page.getByRole('separator', { name: 'Results height' }).press('ArrowUp')
    const [editor, results] = [await height(page, '#editor'), await height(page, '#grid')]
    await button(page, 'Hide results').click()
    await expect(grid).toBeHidden()
    expect(await height(page, '#editor')).toBeGreaterThan(editor + results)
    await run(page, 'SELECT 1')
    await expect(page.locator('#count')).toHaveText(/^1 rows · /)
    await expect(grid).toBeHidden()
    await button(page, 'Show results').click()
    expect(await height(page, '#grid')).toBe(results)
    await button(page, 'Hide results').click()
    await run(page, 'SELECT nope')
    await expect(alert(page)).toBeVisible()
    await expect(button(page, 'Hide results')).toBeVisible()
  })
})

test.describe('About', () => {
  // Stands in for GitHub. The test build has version 0.0.0.
  let release = { status: 200, tag: '' }
  const github = createServer((_, res) => {
    res.statusCode = release.status
    res.end(JSON.stringify({ tag_name: release.tag }))
  })
  test.beforeAll(async () => {
    await new Promise<void>((done) => github.listen(0, '127.0.0.1', done))
    const { port } = github.address() as AddressInfo
    process.env.RILO_TEST_RELEASE_URL = 'http://127.0.0.1:' + port
  })
  test.afterAll(() => {
    delete process.env.RILO_TEST_RELEASE_URL
    github.close()
  })

  test('ABT-01 shows the version and checks for updates', async ({ page, rilo }) => {
    await button(page, 'About').click()
    const about = dialog(page)
    await expect(about).toContainText('Development build · MIT License')
    const check = button(about, 'Check for updates')
    const state = about.getByRole('status')
    const download = button(about, 'Open download page')

    release = { status: 403, tag: '' }
    await check.click()
    await expect(state).toContainText('cannot check for updates: GitHub answered 403')
    await expect(download).toBeHidden()

    release = { status: 200, tag: 'v0.0.0' }
    await check.click()
    await expect(state).toHaveText('Rilo is up to date.')
    await expect(download).toBeHidden()

    release.tag = 'v9.1.0'
    await check.click()
    await expect(state).toHaveText('Rilo 9.1.0 is available.')
    await download.click()
    await expect
      .poll(() => rilo.opened())
      .toBe('https://github.com/OutOfStack/rilo/releases/latest')
    await button(about, 'Open GitHub page').click()
    await expect.poll(() => rilo.opened()).toBe('https://github.com/OutOfStack/rilo')
  })
})
