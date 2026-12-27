import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { createPkce, randomToken } from '../src/pkce.js'
import type { Browser } from '../src/browser.js'
import { Provider, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const admin = new Provider(config)

// A browser keeps one session, and it is someone's. A person who comes to
// sign in on a browser that holds another person's session — in the same
// tenant, or in another one — must get in on their first answer. An
// authorization server accepts a login that reuses a session only for the
// session's own user, so a sign-in shown on such a request is lost and asked for
// a second time: the right password is accepted and the person is back at the
// form.
describe('signing in on a browser that holds another person’s session', () => {
  let app: TestClient
  let first: TestUser
  let second: TestUser
  const subs = new Set<string>()

  beforeAll(async () => {
    app = await admin.createPublicClient()
    first = await admin.inviteAndAccept()
    second = await admin.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subs) await admin.deleteUser(sub)
    if (app) await admin.deleteClient(app)
  })

  it('signs in the next person, when the application asks to sign in anew, on the first answer', async () => {
    const earlier = await admin.login(app, first)
    expect(earlier.kind, JSON.stringify(earlier)).toBe('code')
    if (earlier.kind !== 'code') return
    subs.add(earlier.sub)

    const attempt = await admin.startLogin(app, undefined, earlier.browser, { prompt: 'login' })
    const outcome = await admin.continueLogin(attempt, second)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    subs.add(outcome.sub)
    expect(outcome.sub).not.toBe(earlier.sub)
  })
})

describe.skipIf(!(await admin.offers('multi_tenant')))('signing in to a tenant on a browser that holds a session of another', () => {
  let tenantId: string
  let other: Provider
  let appHere: TestClient
  let appThere: TestClient
  let here: TestUser
  let there: TestUser
  const subsHere = new Set<string>()
  const subsThere = new Set<string>()

  beforeAll(async () => {
    const res = await admin.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance other tenant', slug: `conformance-other-${randomToken(4).toLowerCase()}` }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    tenantId = ((await res.json()) as { id: string }).id
    other = new Provider({ ...config, tenantId })
    appHere = await admin.createPublicClient()
    appThere = await other.createPublicClient()
    here = await admin.inviteAndAccept()
    there = await other.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subsHere) await admin.deleteUser(sub)
    for (const sub of subsThere) await other.deleteUser(sub)
    if (appHere) await admin.deleteClient(appHere)
    if (appThere) await other.deleteClient(appThere)
    if (tenantId) await admin.admin(`/api/v1/tenants/${tenantId}`, { method: 'DELETE' })
  })

  it('signs the person in on the first answer', async () => {
    const earlier = await admin.login(appHere, here)
    expect(earlier.kind, JSON.stringify(earlier)).toBe('code')
    if (earlier.kind !== 'code') return
    subsHere.add(earlier.sub)

    // The session is of no use to this application: it asks the person to sign in.
    const attempt = await other.startLogin(appThere, undefined, earlier.browser)
    const outcome = await other.continueLogin(attempt, there)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    subsThere.add(outcome.sub)
    expect(outcome.sub).not.toBe(earlier.sub)
  })

  it('tells an application that asked for no prompt that sign-in is required', async () => {
    const earlier = await admin.login(appHere, here)
    expect(earlier.kind, JSON.stringify(earlier)).toBe('code')
    if (earlier.kind !== 'code') return
    subsHere.add(earlier.sub)

    const silent = await other.silentAuthorize(earlier.browser, appThere)
    expect(silent).toEqual({ kind: 'error', error: 'login_required' })
  })
})

// Where the deployment stands in front of the issuer's browser endpoints, a
// browser holds one session per tenant: signing in to one leaves the others.
describe.skipIf(!config.sessionPerTenant || !(await admin.offers('multi_tenant')))('a browser signed in to two tenants', () => {
  let tenantId: string
  let other: Provider
  let appHere: TestClient
  let appThere: TestClient
  let here: TestUser
  let there: TestUser
  const subsHere = new Set<string>()
  const subsThere = new Set<string>()

  beforeAll(async () => {
    const res = await admin.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance second tenant', slug: `conformance-second-${randomToken(4).toLowerCase()}` }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    tenantId = ((await res.json()) as { id: string }).id
    other = new Provider({ ...config, tenantId })
    appHere = await admin.createPublicClient({ skipConsent: true })
    appThere = await other.createPublicClient({ skipConsent: true })
    here = await admin.inviteAndAccept()
    there = await other.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subsHere) await admin.deleteUser(sub)
    for (const sub of subsThere) await other.deleteUser(sub)
    if (appHere) await admin.deleteClient(appHere)
    if (appThere) await other.deleteClient(appThere)
    if (tenantId) await admin.admin(`/api/v1/tenants/${tenantId}`, { method: 'DELETE' })
  })

  const about = (idToken: string | undefined) => {
    const { sub, sid, auth_time, amr } = JSON.parse(Buffer.from(idToken!.split('.')[1], 'base64url').toString()) as Record<string, unknown>
    return { sub, sid, auth_time, amr }
  }
  /** Signs in to both, and answers what each sign-in was. */
  const both = async () => {
    const first = await admin.login(appHere, here)
    if (first.kind !== 'code') throw new Error(JSON.stringify(first))
    subsHere.add(first.sub)
    const second = await other.continueLogin(await other.startLogin(appThere, undefined, first.browser), there)
    if (second.kind !== 'code') throw new Error(JSON.stringify(second))
    subsThere.add(second.sub)
    return { browser: first.browser, first: first.tokens.id_token!, second: second.tokens.id_token! }
  }
  const silently = async (provider: Provider, browser: Browser, app: TestClient) => {
    const outcome = await provider.silentAuthorize(browser, app)
    return outcome.kind === 'code' ? about(outcome.tokens.id_token) : outcome.error
  }

  it('stays signed in to both, each as the sign-in it was', async () => {
    const { browser, first, second } = await both()
    for (let turn = 0; turn < 2; turn++) {
      expect(await silently(admin, browser, appHere)).toEqual(about(first))
      expect(await silently(other, browser, appThere)).toEqual(about(second))
    }
  })

  it('signs out of the one the application names, and out of every one when none is named', async () => {
    const { browser, first, second } = await both()
    await other.rpInitiatedLogout(browser, second)
    expect(await silently(other, browser, appThere)).toBe('login_required')
    expect(await silently(admin, browser, appHere)).toEqual(about(first))

    const again = await both()
    await admin.logoutInBrowser(again.browser)
    expect(await silently(admin, again.browser, appHere)).toBe('login_required')
    expect(await silently(other, again.browser, appThere)).toBe('login_required')
  })

  it('does not let a sign-in to one end the session of the other', async () => {
    const { browser, second } = await both()
    // Whoever controls the screen of one tenant's sign-in sees where the browser
    // goes next, and could send it there as another tenant's application.
    const attempt = await admin.startLogin(appHere, undefined, browser, { prompt: 'login' })
    const answer = (await (await admin.submitPassword(browser, attempt.flow, here)).json()) as { redirect_to: string }
    const swapped = new URL(answer.redirect_to)
    const target = new URL(await other.authorizeUrl(appThere, ['openid', 'profile', 'email'], createPkce()))
    for (const name of ['client_id', 'redirect_uri']) swapped.searchParams.set(name, target.searchParams.get(name)!)
    const res = await browser.fetch(swapped.toString())
    expect(new URL(res.headers.get('location')!, swapped).searchParams.get('error')).toBeTruthy()

    expect(await silently(other, browser, appThere)).toEqual(about(second))
  })

  it('answers an authorization request that is posted like one that is not', async () => {
    const { browser } = await both()
    const url = new URL(await other.authorizeUrl(appThere, ['openid', 'profile', 'email'], createPkce(), { prompt: 'none' }))
    const res = await browser.fetch(`${config.issuer}/oauth2/auth`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: url.searchParams.toString(),
    })
    expect(res.status).toBe(303)
    const next = new URL(res.headers.get('location')!, config.issuer)
    expect(next.origin + next.pathname).toBe(`${config.issuer}/oauth2/auth`)
    expect(Object.fromEntries(next.searchParams)).toEqual(Object.fromEntries(url.searchParams))
  })
})
