import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { Provider, type LoginOutcome, type TestClient, type TestUser, type Tokens } from '../src/provider.js'

const provider = new Provider(loadConfig())
const SCOPES = ['openid', 'profile', 'email', 'offline_access']

type SignedIn = Extract<LoginOutcome, { kind: 'code' }>

// A person signs in on several devices, and each stays signed in by itself.
// Signing out in a browser is about that browser: what was given in its session
// ends, on every web application, and nothing else does. The applications here
// do not ask for consent, so from the second sign-in on the provider remembers
// the answer; a remembered one must end like any other.
describe('what a sign-out in a browser ends', () => {
  let site: TestClient
  let other: TestClient
  let tool: TestClient
  let user: TestUser
  let sub: string | undefined

  beforeAll(async () => {
    const web = (host: string) => provider.createPublicClient({ skipConsent: true, scopes: SCOPES, redirectUri: `https://${host}.example.test/callback` })
    site = await web('site')
    other = await web('other')
    // Installed on the device: called back there.
    tool = await provider.createPublicClient({ skipConsent: true, scopes: SCOPES, redirectUri: 'http://127.0.0.1:47821/callback' })
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    if (sub) await provider.deleteUser(sub)
    for (const client of [site, other, tool]) if (client) await provider.deleteClient(client)
  })

  const signIn = async (client: TestClient, who = user): Promise<SignedIn> => {
    const outcome = await provider.login(client, who, { scopes: SCOPES })
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    sub = outcome.sub
    return outcome
  }
  const works = async (client: TestClient, tokens: Tokens): Promise<{ access: boolean; refresh: boolean }> => ({
    access: (await provider.userinfo(tokens.access_token)).status === 200,
    refresh: (await provider.refresh(client, tokens.refresh_token!)).status === 200,
  })
  const ENDED = { access: false, refresh: false }
  const GOES_ON = { access: true, refresh: true }

  it('is what was given in it, on every web application; other devices and installed tools go on', async () => {
    const elsewhere = await signIn(site)
    const here = await signIn(site)
    const again = await provider.reauthorize(here.browser, site, SCOPES)
    const neighbour = await provider.reauthorize(here.browser, other, SCOPES)
    const installed = await provider.reauthorize(here.browser, tool, SCOPES)

    await provider.rpInitiatedLogout(here.browser, here.tokens.id_token!)

    expect(await works(site, here.tokens), 'the application that signed out').toEqual(ENDED)
    expect(await works(site, again), 'the same, authorized again').toEqual(ENDED)
    expect(await works(other, neighbour), 'another web application of the browser').toEqual(ENDED)
    expect(await works(tool, installed), 'a tool that signed in with the browser').toEqual(GOES_ON)
    expect(await works(site, elsewhere.tokens), 'another device').toEqual(GOES_ON)
    expect(await provider.isSignedIn(here.browser, site)).toBe(false)
    expect(await provider.isSignedIn(elsewhere.browser, site)).toBe(true)
  })

  it('reaches what was given before they signed in again in the same browser', async () => {
    const first = await signIn(site)
    const neighbour = await provider.reauthorize(first.browser, other, SCOPES)
    const again = await provider.continueLogin(await provider.startLogin(site, SCOPES, first.browser, { prompt: 'login' }), user)
    if (again.kind !== 'code') throw new Error(`Signing in again failed: ${JSON.stringify(again)}`)
    await provider.rpInitiatedLogout(first.browser, again.tokens.id_token!)
    expect(await works(site, again.tokens), 'the last sign-in').toEqual(ENDED)
    expect(await works(site, first.tokens), 'the first').toEqual(ENDED)
    expect(await works(other, neighbour), 'another application of the first').toEqual(ENDED)
  })

  it('includes an installed tool when the tool is what signs out', async () => {
    const here = await signIn(tool)
    const elsewhere = await signIn(tool)
    await provider.rpInitiatedLogout(here.browser, here.tokens.id_token!)
    expect(await works(tool, here.tokens)).toEqual(ENDED)
    expect(await works(tool, elsewhere.tokens)).toEqual(GOES_ON)
  })

  it('is recorded with the application that asked and how far it went', async () => {
    const here = await signIn(site)
    await provider.rpInitiatedLogout(here.browser, here.tokens.id_token!)
    const everywhere = await signIn(site)
    expect((await provider.logout(everywhere.tokens.access_token)).status).toBe(200)

    let scopes: unknown[] = []
    for (let i = 0; i < 40 && !scopes.includes('everywhere'); i++) {
      if (i > 0) await new Promise((r) => setTimeout(r, 250))
      const res = await provider.admin(`/api/v1/audit/logs?action=user.logout&resource_id=${here.sub}&limit=20`)
      const { logs } = (await res.json()) as { logs: { details: string }[] }
      const said = logs.map((l) => JSON.parse(l.details || '{}') as { scope?: string; client_id?: string })
      scopes = said.map((d) => d.scope)
      const session = said.find((d) => d.scope === 'session' && d.client_id === site.clientId)
      if (scopes.includes('everywhere')) expect(session).toBeDefined()
    }
    expect(scopes).toContain('everywhere')
  })

  it('is everything when they sign out everywhere: other devices and installed tools too', async () => {
    const elsewhere = await signIn(site)
    const installed = await signIn(tool)
    const here = await signIn(site)
    expect((await provider.logout(here.tokens.access_token)).status).toBe(200)
    expect(await works(site, here.tokens)).toEqual(ENDED)
    expect(await works(site, elsewhere.tokens)).toEqual(ENDED)
    expect(await works(tool, installed.tokens)).toEqual(ENDED)
  })

  it('and a changed password ends the other devices, whose consent was remembered', async () => {
    await signIn(site)
    const elsewhere = await signIn(site)
    const here = await signIn(site)
    const res = await fetch(`${provider.config.api}/api/v1/users/password`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${here.tokens.access_token}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ current_password: user.password, new_password: 'Cf-changed-password-1' }),
    })
    await conform('POST', '/api/v1/users/password', res.clone())
    expect(res.status, await res.clone().text()).toBe(200)
    expect(await works(site, elsewhere.tokens)).toEqual(ENDED)
  })
})
