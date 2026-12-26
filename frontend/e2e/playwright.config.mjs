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
  use: { screenshot: 'only-on-failure' },
})
