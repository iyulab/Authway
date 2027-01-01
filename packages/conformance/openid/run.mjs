// Runs the OpenID Foundation's conformance suite against both editions of
// Authway and prints what it found, as the tables docs/CONFORMANCE.md holds.
//
//   node packages/conformance/openid/run.mjs [central] [dotnet]
//
// Needs Docker, openssl, Node 24 and an installed Chrome, Chromium or Edge.
// Environment: AUTHWAY_API_IMAGE, AUTHWAY_WEB_IMAGE, AUTHWAY_DOTNET_IMAGE (the
// images to test), SUITE_VERSION, OUT (where the suite's signed logs and
// results.json go), KEEP=1 (leave everything running; the suite is then at
// https://localhost.emobix.co.uk:8443), ONLY=<text> (modules whose name has it).
import { execFileSync } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { request } from 'node:https'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { launch, sleep } from './browser.mjs'
import { waitForLink } from '../src/mail.ts'

const root = resolve(import.meta.dirname, '../../..')
const SUITE = 'https://localhost.emobix.co.uk:8443'
const MAIL = 'http://127.0.0.1:9025'
const EDITIONS = {
  central: { title: 'Authway', base: 'https://central.authway.test:9443' },
  dotnet: { title: 'Authway.NET', base: 'https://dotnet.authway.test:9444' },
}
const basic = { server_metadata: 'discovery', client_registration: 'static_client' }
const PLANS = [
  { title: 'Config OP', name: 'oidcc-config-certification-test-plan' },
  { title: 'Basic OP', name: 'oidcc-basic-certification-test-plan', variant: basic },
  { title: 'RP-Initiated Logout OP', name: 'oidcc-rp-initiated-logout-certification-test-plan', variant: { response_type: 'code', client_registration: 'static_client' } },
  { title: 'Back-Channel Logout OP', name: 'oidcc-backchannel-rp-initiated-logout-certification-test-plan', variant: { response_type: 'code', client_registration: 'static_client' }, needs: 'backchannel_logout' },
]
const chosen = process.argv.slice(2).length ? process.argv.slice(2) : Object.keys(EDITIONS)
const out = resolve(process.env.OUT ?? 'openid-results')
mkdirSync(out, { recursive: true })

// ---- the stack --------------------------------------------------------------

const state = mkdtempSync(join(tmpdir(), 'authway-openid-stack-'))
const secret = () => randomBytes(32).toString('hex')
const adminKey = secret()
const env = {
  ...process.env,
  MSYS_NO_PATHCONV: '1',
  SUITE_VERSION: process.env.SUITE_VERSION ?? 'release-v5.3.7',
  AUTHWAY_API_IMAGE: process.env.AUTHWAY_API_IMAGE ?? 'ghcr.io/iyulab/authway-api:latest',
  AUTHWAY_WEB_IMAGE: process.env.AUTHWAY_WEB_IMAGE ?? 'ghcr.io/iyulab/authway-web:latest',
  AUTHWAY_DOTNET_IMAGE: process.env.AUTHWAY_DOTNET_IMAGE ?? 'ghcr.io/iyulab/authway-dotnet:latest',
  AUTHWAY_DOMAIN: 'central.authway.test:9443',
  AUTHWAY_TLS: '/certs/site.crt /certs/site.key',
  AUTHWAY_HTTP_PORT: '127.0.0.1:9080',
  AUTHWAY_HTTPS_PORT: '9443',
  AUTHWAY_EMAIL_SMTP_HOST: 'mail',
  AUTHWAY_EMAIL_SMTP_PORT: '1025',
  AUTHWAY_EMAIL_SMTP_SECURITY: 'none',
  AUTHWAY_EMAIL_FROM_EMAIL: 'noreply@authway.test',
  AUTHWAY_ADMIN_API_KEY: adminKey,
  AUTHWAY_DATABASE_PASSWORD: secret(),
  AUTHWAY_HYDRA_SECRETS_SYSTEM: secret(),
  AUTHWAY_HYDRA_TOKEN_HOOK_KEY: secret(),
  AUTHWAY_TOTP_ENCRYPTION_KEY: randomBytes(32).toString('base64'),
  AUTHWAY_JWT_ACCESS_TOKEN_SECRET: secret(),
  AUTHWAY_JWT_REFRESH_TOKEN_SECRET: secret(),
}
const compose = (...args) =>
  execFileSync('docker', ['compose', '--progress', 'quiet', '-p', 'authway-openid', '--project-directory', state,
    '-f', join(root, 'deploy/onprem/docker-compose.yml'), '-f', join(import.meta.dirname, 'compose.yml'), ...args],
  { env, stdio: ['ignore', 'ignore', 'inherit'] })

/** An authority of its own and one certificate for the three addresses, gone with the run. */
function certificates() {
  const certs = join(state, 'certs')
  mkdirSync(certs)
  const openssl = (...args) => execFileSync('openssl', args, { cwd: certs, env, stdio: ['ignore', 'ignore', 'pipe'] })
  writeFileSync(join(certs, 'names.ext'), 'subjectAltName=DNS:central.authway.test,DNS:dotnet.authway.test,DNS:localhost.emobix.co.uk\n')
  openssl('req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '2', '-subj', '/CN=authway-openid', '-keyout', 'ca.key', '-out', 'ca.crt')
  openssl('req', '-newkey', 'rsa:2048', '-nodes', '-subj', '/CN=authway.test', '-keyout', 'site.key', '-out', 'site.csr')
  openssl('x509', '-req', '-in', 'site.csr', '-CA', 'ca.crt', '-CAkey', 'ca.key', '-CAcreateserial', '-days', '2', '-extfile', 'names.ext', '-out', 'site.crt')
}

/** A request to one of the stack's addresses, which only this machine and the stack know. */
function call(method, url, { body, headers = {}, raw = false } = {}) {
  const text = body === undefined ? undefined : typeof body === 'string' ? body : JSON.stringify(body)
  return new Promise((done, failed) => {
    const req = request(url, {
      method,
      rejectUnauthorized: false,
      lookup: (_, options, found) => (options.all ? found(null, [{ address: '127.0.0.1', family: 4 }]) : found(null, '127.0.0.1', 4)),
      headers: { ...(text === undefined ? {} : { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(text) }), ...headers },
    }, (res) => {
      const chunks = []
      res.on('data', (chunk) => chunks.push(chunk))
      res.on('end', () => {
        const answer = Buffer.concat(chunks)
        if (res.statusCode >= 400) return failed(Object.assign(new Error(`${method} ${url}: ${res.statusCode} ${answer.toString().slice(0, 300)}`), { status: res.statusCode }))
        done(raw ? answer : answer.length ? JSON.parse(answer) : null)
      })
    })
    req.on('error', failed)
    req.end(text)
  })
}

async function until(what, ready) {
  for (let i = 0; i < 180; i++) {
    if (await ready().catch(() => false)) return
    await sleep(1000)
  }
  throw new Error(`${what} did not come up`)
}

// ---- what a run needs at a provider ------------------------------------------

/** The clients and the user the suite is given, made the way an administrator makes them. */
async function provision(key, { base }) {
  const admin = (method, path, body, tenant) =>
    call(method, `${base}${path}`, { body, headers: { Authorization: `Bearer ${adminKey}`, ...(tenant ? { 'X-Tenant-ID': tenant } : {}) } })
  const listed = await admin('GET', '/api/v1/tenants')
  const tenants = Array.isArray(listed) ? listed : listed.tenants
  const tenant = (tenants.find(({ slug }) => slug === 'default') ?? tenants[0]).id
  const capabilities = await call('GET', `${base}/api/v1/capabilities`)
  const discovery = await call('GET', `${base}/.well-known/openid-configuration`)

  const at = `${SUITE}/test/a/authway-${key}`
  const client = async (name, method, notified) => {
    const { client, credentials } = await admin('POST', '/api/v1/clients', {
      tenant_id: tenant, name, public: false, token_endpoint_auth_method: method,
      redirect_uris: [`${at}/callback`], post_logout_redirect_uris: [`${at}/post_logout_redirect`],
      ...(notified ? { backchannel_logout_uri: `${at}/backchannel_logout` } : {}),
      grant_types: ['authorization_code', 'refresh_token'],
      scopes: discovery.scopes_supported,
    }, tenant)
    return { client_id: client.client_id, client_secret: credentials.client_secret }
  }
  const user = { email: `someone@${key}.example.test`, password: `Cf-${randomBytes(9).toString('hex')}` }
  await admin('POST', '/api/v1/invitations', { email: user.email }, tenant)
  const token = (await waitForLink(MAIL, user.email, '/invitation/accept')).searchParams.get('token')
  await call('POST', `${base}/api/v1/invitations/accept`, { body: { token, password: user.password, name: 'Somebody' } })
  const config = {
    alias: `authway-${key}`,
    description: EDITIONS[key].title,
    server: { discoveryUrl: `${base}/.well-known/openid-configuration`, login_hint: user.email },
    client: await client('Conformance', 'client_secret_basic'),
    client2: await client('Conformance, second', 'client_secret_basic'),
    client_secret_post: await client('Conformance, secret in the body', 'client_secret_post'),
  }
  // Only the back-channel plan listens for a logout token: the others count one as a stray request.
  const notified = capabilities.backchannel_logout && { ...config, client: await client('Conformance, notified', 'client_secret_basic', true) }
  return { user, capabilities, config, notified }
}

// ---- the person at the browser -------------------------------------------------

const SCREEN = `(() => {
  const shown = (e) => e && !e.disabled && e.offsetParent !== null
  const at = location.pathname
  if (location.origin === ${JSON.stringify(SUITE)}) return document.readyState === 'complete' && (!at.endsWith('/callback') || document.querySelector('#submission_complete')) ? 'back' : 'busy'
  if (document.readyState !== 'complete') return 'busy'
  if (at === '/login' && shown(document.querySelector('#password')) && shown(document.querySelector('button[type=submit]'))) return 'login'
  if (at === '/consent' && shown(document.querySelector('#remember')) && shown([...document.querySelectorAll('button')].at(-1))) return 'consent'
  if (at === '/logout' && document.querySelectorAll('button').length > 2) return 'logout'
  if (at === '/passkey-offer' && shown([...document.querySelectorAll('button')].at(-1))) return 'offer'
  return 'page'
})()`

/** Goes where the suite sends the user and does what the screens ask, until the suite has them back or a page asks nothing. */
async function visit(page, url, user) {
  const pictures = {}
  await page.goto(url)
  let still = 0
  for (let i = 0; i < 300; i++) {
    await sleep(150)
    const screen = await page.evaluate(SCREEN)
    still = screen === 'page' ? still + 1 : 0
    if (screen === 'back') break
    if (still > 20) break
    if (screen === 'login') {
      pictures.login = await page.screenshot()
      await page.type('#email', user.email)
      await page.type('#password', user.password)
      await page.evaluate(`document.querySelector('button[type=submit]').click()`)
      await sleep(400)
    } else if (screen === 'consent' || screen === 'offer') {
      await page.evaluate(`[...document.querySelectorAll('button')].at(-1).click()`)
      await sleep(400)
    } else if (screen === 'logout') {
      // "Sign out" and "Stay signed in" come after the language menu.
      await page.evaluate(`[...document.querySelectorAll('button')].at(-2).click()`)
      await sleep(400)
    }
  }
  pictures.end = await page.screenshot()
  pictures.at = await page.evaluate('location.origin + location.pathname')
  return pictures
}

/** Runs one module of a plan, in a browser nobody has used. */
async function runModule(browser, plan, { testModule, variant }, user) {
  const query = new URLSearchParams({ test: testModule, plan, ...(variant ? { variant: JSON.stringify(variant) } : {}) })
  const { id } = await call('POST', `${SUITE}/api/runner?${query}`)
  const page = await browser.freshPage()
  const seen = new Set()
  let pictures
  try {
    const deadline = Date.now() + 180_000
    let idle = 0
    for (;;) {
      const { status, result } = await call('GET', `${SUITE}/api/info/${id}`)
      if (status === 'FINISHED' || status === 'INTERRUPTED') break
      if (Date.now() > deadline) throw new Error(`${testModule} is still ${status} (${result})`)
      if (status === 'CONFIGURED') await call('POST', `${SUITE}/api/runner/${id}`).catch(() => {})
      if (status === 'WAITING') {
        const { browser: asked } = await call('GET', `${SUITE}/api/runner/${id}`)
        const next = asked?.urlsWithMethod?.find(({ url }) => !seen.has(url)) ?? (asked?.urls ?? []).map((url) => ({ url, method: 'GET' })).find(({ url }) => !seen.has(url))
        if (next) {
          seen.add(next.url)
          await call('POST', `${SUITE}/api/runner/browser/${id}/visit?${new URLSearchParams({ url: next.url })}`)
          idle = 0
          pictures = await visit(page, next.method === 'POST' ? postPage(next.url) : next.url, user)
          continue
        }
        // The user is somewhere the suite cannot see: it asks for a picture, which a person judges.
        const wanted = (await call('GET', `${SUITE}/api/log/${id}/images`)).filter(({ upload }) => upload)
        // It asks for neither: the user was left where the application never hears of it.
        if (wanted.length) idle = 0
        else if (++idle > 150) throw new Error(`The user was left at ${pictures?.at}, and the application was told nothing`)
        for (const { upload, msg } of pictures ? wanted : []) {
          const body = (/login page|login for a second time/i.test(msg) && pictures.login) || pictures.end
          await call('POST', `${SUITE}/api/log/${id}/images/${upload}`, { body, headers: { 'Content-Type': 'text/plain' } })
        }
      }
      await sleep(300)
    }
  } finally {
    await page.close()
  }
  const { result } = await call('GET', `${SUITE}/api/info/${id}`)
  const log = await call('GET', `${SUITE}/api/log/${id}`)
  const said = (level) => log.filter((entry) => entry.result === level).map(({ src, msg, requirements }) => ({ src, msg, requirements }))
  return { module: testModule, variant, id, result, failures: said('FAILURE'), warnings: said('WARNING'), at: pictures?.at }
}

/** A page that sends the address's parameters as a form, for an authorization request the suite wants posted. */
function postPage(address) {
  const url = new URL(address)
  const html = (text) => text.replace(/[&"<>]/g, (c) => `&#${c.charCodeAt(0)};`)
  const fields = [...url.searchParams].map(([name, value]) => `<input type="hidden" name="${html(name)}" value="${html(value)}">`).join('')
  const page = `<form method="post" action="${html(url.origin + url.pathname)}">${fields}</form><script>document.forms[0].submit()</script>`
  return `data:text/html;base64,${Buffer.from(page).toString('base64')}`
}

// ---- the run --------------------------------------------------------------------

async function runEdition(browser, key) {
  const { user, config, notified, capabilities } = await provision(key, EDITIONS[key])
  const plans = []
  for (const { title, name, variant, needs } of PLANS) {
    if (needs && !capabilities[needs]) { plans.push({ title, name, offered: false }); continue }
    const query = new URLSearchParams({ planName: name, ...(variant ? { variant: JSON.stringify(variant) } : {}) })
    const plan = await call('POST', `${SUITE}/api/plan?${query}`, { body: needs === 'backchannel_logout' ? notified : config })
    const modules = []
    for (const module of plan.modules.filter(({ testModule }) => testModule.includes(process.env.ONLY ?? ''))) {
      const ran = await runModule(browser, plan.id, module, user).catch((error) => ({ module: module.testModule, result: 'NOT FINISHED', failures: [{ src: 'run.mjs', msg: error.message }], warnings: [] }))
      modules.push(ran)
      console.error(`${key.padEnd(8)}${ran.result.padEnd(13)}${ran.module}${ran.failures.map(({ src, msg }) => `\n${' '.repeat(21)}${src}: ${msg}`).join('')}`)
    }
    if (modules.length) writeFileSync(join(out, `${key}-${name}.zip`), await call('GET', `${SUITE}/api/plan/export/${plan.id}`, { raw: true }))
    plans.push({ title, name, variant, offered: true, modules })
  }
  return { edition: EDITIONS[key].title, plans }
}

const browsers = []
function takeDown() {
  if (process.env.KEEP) return console.error(`left running; its files are in ${state}`)
  compose('down', '-v', '--remove-orphans')
  rmSync(state, { recursive: true, force: true })
}
process.once('SIGINT', () => { takeDown(); process.exit(130) })

try {
  certificates()
  copyFileSync(join(root, 'configs/hydra.shared.env'), join(state, 'hydra.shared.env'))
  compose('up', '-d', '--quiet-pull')
  await Promise.all([
    until('The suite', () => call('GET', `${SUITE}/api/runner/available`)),
    ...Object.values(EDITIONS).map(({ title, base }) => until(title, () => call('GET', `${base}/.well-known/openid-configuration`))),
  ])
  // One browser each: a page behind another in the same browser is not drawn, and has no picture to take.
  for (const key of chosen) browsers.push(await launch([new URL(EDITIONS[key].base).hostname, new URL(SUITE).hostname]))
  const editions = await Promise.all(chosen.map((key, i) => runEdition(browsers[i], key)))
  const images = { suite: env.SUITE_VERSION, api: env.AUTHWAY_API_IMAGE, web: env.AUTHWAY_WEB_IMAGE, dotnet: env.AUTHWAY_DOTNET_IMAGE, browser: browsers[0].version }
  writeFileSync(join(out, 'results.json'), JSON.stringify({ images, editions }, null, 2))

  const RESULTS = ['PASSED', 'REVIEW', 'WARNING', 'SKIPPED', 'FAILED']
  console.log(`| Plan | Edition | ${RESULTS.map((r) => r[0] + r.slice(1).toLowerCase()).join(' | ')} |\n|---|---|${RESULTS.map(() => '---|').join('')}`)
  for (const { title } of PLANS) {
    for (const { edition, plans } of editions) {
      const { offered, modules } = plans.find((plan) => plan.title === title)
      const counts = RESULTS.map((r) => (r === 'FAILED' ? modules?.filter(({ result }) => !RESULTS.includes(result) || result === r) : modules?.filter(({ result }) => result === r))?.length)
      console.log(`| ${title} | ${edition} | ${offered ? counts.join(' | ') : `not offered${' |'.repeat(RESULTS.length - 1)}`} |`)
    }
  }
} finally {
  for (const browser of browsers) await browser.close()
  takeDown()
}
