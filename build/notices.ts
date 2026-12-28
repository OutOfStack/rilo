// Prints the licenses of everything compiled into Rilo for this operating system.
import { execFileSync } from 'node:child_process'
import { readdirSync, readFileSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'

const go = (...args: string[]) => execFileSync('go', args, { encoding: 'utf8' }).trim()
const notices = new Map<string, string>()

function add(name: string, dir: string): boolean {
  const files = readdirSync(dir).filter((file) => /^(licen[cs]e|copying|notice)(\.(md|txt))?$/i.test(file))
  for (const file of files) notices.set(join(dir, file), name)
  return files.some((file) => !/^notice/i.test(file))
}

function mustAdd(name: string, dir: string) {
  if (!add(name, dir)) throw new Error(`${name} has no license file in ${dir}`)
}

mustAdd('Go', go('env', 'GOROOT'))

const format = '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}|{{.Dir}}|{{$.Dir}}{{end}}{{end}}'
for (const line of go('list', '-deps', '-tags', 'production', '-f', format, '.').split(/\r?\n/)) {
  if (!line) continue
  const [name, root, dir] = line.split('|')
  mustAdd(name, root)
  // Code copied into a module can have its own license.
  for (let at = dir; at !== root; at = dirname(at)) add(`${name} (${at.slice(root.length + 1).replaceAll('\\', '/')})`, at)
}

const frontend = resolve(import.meta.dirname, '../frontend')
const { packages } = JSON.parse(readFileSync(join(frontend, 'package-lock.json'), 'utf8'))
for (const [path, { dev, version }] of Object.entries<{ dev?: boolean; version: string }>(packages)) {
  // The Wails runtime has no license file. It is part of Wails, listed above.
  if (!path || dev || path === 'node_modules/@wailsio/runtime') continue
  mustAdd(`${path.replace(/^.*node_modules\//, '')} ${version}`, join(frontend, path))
}

const rule = '='.repeat(80)
console.log('Rilo includes the following third-party software.')
for (const [file, name] of notices) {
  console.log(`\n${rule}\n${name}\n${rule}\n\n${readFileSync(file, 'utf8').replaceAll('\r\n', '\n').trim()}`)
}
