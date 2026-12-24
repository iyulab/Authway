// Compares two hosts that serve the same static screens, before one takes the
// other's place: the pages people arrive at, what they load, and the headers
// that protect them. It only reads.
//
//   node scripts/deploy/verify/compare-static-hosts.mjs <now> <next>
//   (addresses such as https://login.example.com)
//
// Ends with 1 when the next host would do less than the one now. Different
// file names under /assets/ mean the two carry different builds: deploy the
// same commit to both first.
const [now, next] = process.argv.slice(2).map((a) => a.replace(/\/$/, ''))
if (!now || !next) {
  console.error('usage: compare-static-hosts.mjs <now> <next>')
  process.exit(2)
}

const pages = ['/', '/login?flow=x', '/consent?flow=x', '/sign-up?flow=x', '/magic-link?token=x', '/verify-email?token=x', '/reset-password?token=x', '/invitation/accept?token=x', '/confirm-address?flow=x', '/no-such-page']
const protective = ['content-security-policy', 'x-frame-options', 'x-content-type-options', 'referrer-policy', 'strict-transport-security']

const read = async (base, path) => {
  const res = await fetch(base + path, { redirect: 'manual' })
  const body = await res.text()
  return { status: res.status, type: (res.headers.get('content-type') ?? '').split(';')[0], headers: res.headers, assets: [...body.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)].map((m) => m[1]).sort() }
}

let worse = 0
const differ = (where, a, b) => {
  worse++
  console.log(`✗ ${where}: now ${a || '—'}, next ${b || '—'}`)
}

const seen = await Promise.all(pages.map(async (p) => [p, await read(now, p), await read(next, p)]))
for (const [path, a, b] of seen) {
  if (a.status !== b.status) differ(`${path} status`, a.status, b.status)
  if (a.type !== b.type) differ(`${path} type`, a.type, b.type)
}
const [, a, b] = seen[1]
for (const name of protective) {
  const [had, has] = [a.headers.get(name), b.headers.get(name)]
  if (had && !has) differ(name, had, has)
  else console.log(`  ${name}: now ${had ?? '—'}, next ${has ?? '—'}`)
}
if (String(a.assets) !== String(b.assets)) differ('build', a.assets.join(' '), b.assets.join(' '))
for (const asset of b.assets) {
  const res = await read(next, asset)
  if (res.status !== 200 || res.type === 'text/html') differ(`${asset} on next`, 'a file', `${res.status} ${res.type}`)
}
console.log(worse ? `${worse} difference(s) to settle first` : 'next can take the place of now')
process.exitCode = worse ? 1 : 0
