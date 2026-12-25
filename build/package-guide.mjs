import { execFileSync } from 'node:child_process'
import { copyFileSync, mkdirSync } from 'node:fs'
import { join } from 'node:path'

// Wails runs post-build hooks inside build/bin.
const base = process.platform === 'darwin' ? 'Rilo.app/Contents/Resources' : '.'
const target = join(base, 'skills/rilo')
mkdirSync(target, { recursive: true })
copyFileSync('../../skills/rilo/SKILL.md', join(target, 'SKILL.md'))
// Wails signs the bundle before this hook. Adding a resource invalidates that seal.
if (process.platform === 'darwin')
  execFileSync('/usr/bin/codesign', ['--force', '--deep', '--sign', '-', 'Rilo.app'], { stdio: 'inherit' })
