// Walks a deployment as applications do, through its API and its issuer, all checks at once:
//   node scripts/deploy/verify/verify-deployment.mjs staging|prod [check ...]
// Each check makes a temporary tenant and removes it. It needs no access to the database.
import { spawn } from 'node:child_process'
import { fileURLToPath } from 'node:url'

const [target, ...named] = process.argv.slice(2)
if (!['staging', 'prod'].includes(target)) {
  console.error('usage: verify-deployment.mjs staging|prod [protocol] [sign-out] [roles] [sdk]')
  process.exit(2)
}
const checks = named.length ? named : ['protocol', 'sign-out', 'roles', 'sdk']

const run = (check) =>
  new Promise((resolve) => {
    let said = ''
    const child = spawn(process.execPath, [fileURLToPath(new URL(`deployed/${check}.mjs`, import.meta.url)), target])
    for (const stream of [child.stdout, child.stderr]) stream.on('data', (part) => (said += part))
    child.on('close', (code) => {
      console.log(`== ${check}\n${said}`)
      resolve(code === 0)
    })
  })

const passed = await Promise.all(checks.map(run))
console.log(`${passed.filter(Boolean).length} of ${checks.length} checks passed on ${target}`)
process.exitCode = passed.every(Boolean) ? 0 : 1
