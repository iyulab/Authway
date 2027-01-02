// What the checks of a deployment share: its settings, a temporary tenant to work in, a person who signs in
// with a one-time ticket, and browsers that are cookie jars. They go through the API only, so they need no
// access to the deployment's database, and they print no secret.
import fs from 'node:fs'

const unquote = (value) => value.trim().replace(/^["']|["']$/g, '')

/** The settings the deploy scripts use for a target (staging or prod). */
export function settingsOf(target) {
  if (!['staging', 'prod'].includes(target)) throw new Error('name the target: staging or prod')
  const text = fs.readFileSync(new URL(`../../${target}/.env`, import.meta.url), 'utf8')
  const env = Object.fromEntries(
    text
      .split(/\r?\n/)
      .map((line) => line.match(/^([A-Z_0-9]+)=(.*)$/))
      .filter(Boolean)
      .map(([, name, value]) => [name, unquote(value)]),
  )
  return { api: env.API_URL.replace(/\/$/, ''), issuer: env.HYDRA_ISSUER.replace(/\/$/, ''), adminKey: env.ADMIN_API_KEY }
}

const json = async (url, init) => (await fetch(url, init)).json()
const post = (url, body) =>
  json(url, { method: 'POST', ...(body ? { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) } : {}) })

/** What a server announces. One that scales to nothing takes a while to wake, and answers 503 until then. */
async function announced(base) {
  for (let attempt = 1; ; attempt++) {
    const res = await fetch(`${base}/.well-known/openid-configuration`).catch((e) => ({ ok: false, status: e.message }))
    if (res.ok) return res.json()
    if (attempt === 8) throw new Error(`${base} announces nothing: ${res.status}`)
    await new Promise((resolve) => setTimeout(resolve, 5000))
  }
}

export const claimsOf = (token) => JSON.parse(Buffer.from(token.split('.')[1], 'base64url'))

/** A browser as the servers see one: cookies per host, and redirects followed by hand. */
class Browser {
  jars = new Map()

  constructor(deployment) {
    this.deployment = deployment
  }

  async fetch(url) {
    const host = new URL(url).host
    const jar = this.jars.get(host) ?? new Map()
    this.jars.set(host, jar)
    const cookie = [...jar].map(([name, value]) => `${name}=${value}`).join('; ')
    const res = await fetch(this.deployment.routed(url), { redirect: 'manual', headers: { cookie } })
    for (const set of res.headers.getSetCookie()) {
      const [name, ...value] = set.split(';')[0].split('=')
      const gone = /max-age=(0|-\d+)\b/i.test(set) || /expires=thu, 01 jan 1970/i.test(set)
      if (gone) jar.delete(name)
      else jar.set(name, value.join('='))
    }
    return res
  }

  /** Follows redirects to the application's address, a screen that asks (?flow=) or the last page. */
  async go(url, back) {
    for (let hop = 0; hop < 15; hop++) {
      const to = (await this.fetch(url)).headers.get('location')
      if (!to) return url
      url = new URL(to, url).href
      if (url.startsWith(back) || /[?&]flow=/.test(url)) return url
    }
    throw new Error('too many redirects')
  }
}

export const flowOf = (url) => encodeURIComponent(new URL(url).searchParams.get('flow'))

/** One check's place in a deployment. Everything it makes is removed by `check`. */
class Deployment {
  stamp = Date.now().toString(36) + Math.random().toString(36).slice(2, 6)
  made = []

  constructor({ api, issuer, adminKey }) {
    Object.assign(this, { api, issuer, adminKey })
  }

  step(name, ok, more = '') {
    console.log(`${ok ? 'ok  ' : 'FAIL'} ${name} ${more}`.trimEnd())
    if (!ok) process.exitCode = 1
  }

  async admin(method, path, body) {
    const res = await fetch(this.api + path, {
      method,
      headers: {
        Authorization: `Bearer ${this.adminKey}`,
        ...(this.tenant ? { 'X-Tenant-ID': this.tenant } : {}),
        ...(body ? { 'Content-Type': 'application/json' } : {}),
      },
      body: body && JSON.stringify(body),
    })
    const text = await res.text()
    if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text.slice(0, 250)}`)
    return text ? JSON.parse(text) : {}
  }

  async open(name) {
    // The issuer's host may hand some addresses to the API (docs/DEPLOYMENT.md, "Discovery document"). Where
    // nothing does, the check asks the API itself, which is what an application there is told to do.
    const [own, atIssuer] = await Promise.all([this.api, this.issuer].map(announced))
    this.meta = own
    this.edge = JSON.stringify(own) === JSON.stringify(atIssuer)
    this.tenant = (await this.admin('POST', '/api/v1/tenants', { name: `Deploy check ${name}`, slug: `deploy-check-${this.stamp}` })).id
    this.person = (
      await this.admin('POST', '/api/v1/users', { email: `deploy-check-${this.stamp}@example.test`, name: 'Deploy check', account_kind: 'person' })
    ).user.id
    this.made.push(['tenants', this.tenant], ['users', this.person])
  }

  routed(url) {
    const handed = ['/oauth2/auth', '/oauth2/sessions/logout']
    return !this.edge && url.startsWith(this.issuer) && handed.includes(new URL(url).pathname) ? this.api + url.slice(this.issuer.length) : url
  }

  browser() {
    return new Browser(this)
  }

  /** A public application of the tenant. */
  async application(name, back, more = {}) {
    const answer = await this.admin('POST', '/api/v1/clients', {
      tenant_id: this.tenant,
      name: `Deploy check ${name}`,
      public: true,
      skip_consent: true,
      redirect_uris: [back],
      allowed_origins: [new URL(back).origin],
      grant_types: ['authorization_code', 'refresh_token'],
      scopes: ['openid', 'email', 'profile', 'offline_access'],
      ...more,
    })
    this.made.push(['clients', answer.client.id])
    const secret = answer.credentials?.client_secret ?? answer.client_secret ?? answer.client.client_secret
    return { recordId: answer.client.id, id: answer.client.client_id, secret, back }
  }

  /** Answers the screen that asks who it is, with a one-time ticket for the person. */
  async identify(browser, at, client) {
    const { ticket } = await this.admin('POST', `/api/v1/users/${this.person}/sign-in-tickets`, { client_id: client.id })
    const { redirect_to: on } = await post(`${this.api}/api/v1/login-flows/${flowOf(at)}/ticket`, { ticket })
    return browser.go(on, client.back)
  }

  async token(form) {
    const res = await fetch(this.meta.token_endpoint, { method: 'POST', body: new URLSearchParams(form) })
    return [res.status, await res.json()]
  }

  authorize(client, more = {}) {
    const query = { client_id: client.id, response_type: 'code', redirect_uri: client.back, state: crypto.randomUUID(), nonce: crypto.randomUUID() }
    return `${this.meta.authorization_endpoint}?${new URLSearchParams({ ...query, ...more })}`
  }

  /** Signs the person in to an application; `asked` says whether a screen asked who it is. */
  async signIn(browser, client, more = {}) {
    const verifier = Buffer.from(crypto.getRandomValues(new Uint8Array(32))).toString('base64url')
    const digest = await crypto.subtle.digest('SHA-256', new TextEncoder().encode(verifier))
    const pkce = { code_challenge: Buffer.from(digest).toString('base64url'), code_challenge_method: 'S256' }
    let at = await browser.go(this.authorize(client, { scope: 'openid email offline_access', ...pkce, ...more }), client.back)
    const asked = /[?&]flow=/.test(at)
    if (asked) at = await this.identify(browser, at, client)
    const answer = new URL(at).searchParams
    if (!answer.get('code')) throw new Error(`no code: ${answer.get('error')}`)
    const [status, body] = await this.token({
      grant_type: 'authorization_code',
      client_id: client.id,
      ...(client.secret ? { client_secret: client.secret } : {}),
      code: answer.get('code'),
      redirect_uri: client.back,
      code_verifier: verifier,
    })
    if (status !== 200) throw new Error(`token: ${status} ${body.error}`)
    return { ...body, asked, client }
  }

  async answerLogout(at, body) {
    return post(`${this.api}/api/v1/logout-flows/${flowOf(at)}`, body)
  }

  async clean() {
    for (const [kind, id] of this.made.reverse()) {
      await this.admin('DELETE', `/api/v1/${kind}/${id}`).catch((e) => this.step(`removes what it made: ${e.message}`, false))
    }
    this.tenant = undefined
    const left = JSON.stringify(await this.admin('GET', '/api/v1/tenants?limit=500'))
    this.step('nothing is left', !left.includes(this.stamp))
  }
}

/** Runs a check named on the command line: `node <check>.mjs staging|prod`. */
export async function check(name, run) {
  const deployment = new Deployment(settingsOf(process.argv[2]))
  try {
    await deployment.open(name)
    await run(deployment)
  } catch (e) {
    deployment.step(`stopped: ${e.message}`, false)
  }
  await deployment.clean().catch((e) => deployment.step(`cleaning up: ${e.message}`, false))
}
