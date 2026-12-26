import { spawn } from 'node:child_process'
import { createInterface } from 'node:readline'

// Wails v2 always prints its sponsorship footer, even on failed builds.
const build = spawn(process.argv[2], ['build'], { stdio: ['inherit', 'pipe', 'inherit'] })
build.on('error', (err) => console.error(err.message))
build.on('close', (code) => {
  process.exitCode = code ?? 1
})

for await (const line of createInterface({ input: build.stdout })) {
  if (line.includes('If Wails is useful to you') || line.includes('github.com/sponsors/leaanthony')) continue
  console.log(line)
}
