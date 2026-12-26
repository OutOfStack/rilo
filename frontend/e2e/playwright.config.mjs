import { defineConfig } from '@playwright/test'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

export default defineConfig({
  testDir: '.',
  // Outside the project, because sync clients such as Dropbox lock new files.
  outputDir: join(tmpdir(), 'rilo-ui-results'),
  // The tests share one port and one database.
  workers: 1,
  timeout: 60_000,
  expect: { timeout: 10_000 },
  forbidOnly: !!process.env.CI,
  reporter: 'list',
  // Installed Edge uses the same engine as WebView2 and needs no browser download.
  use: { channel: 'msedge', viewport: { width: 1280, height: 840 }, screenshot: 'only-on-failure' },
})
