import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { Browser } from '../src/browser.js'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { Provider, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

const laptop = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36'
const phone = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Mobile/15E148 Safari/604.1'

// A person who wonders whether a device they no longer have is still signed in
// looks here: each browser once, by name and time and nothing that tells where.
describe.skipIf(!(await provider.offers('signed_in_devices')))('a user sees where they are signed in', () => {
  let app: TestClient
  let tool: TestClient
  let account: TestClient
  let user: TestUser
  let sub: string

  const signIn = async (client: TestClient, browser: Browser, extra: Record<string, string> = {}): Promise<string> => {
    const outcome = await provider.continueLogin(await provider.startLogin(client, undefined, browser, extra), user)
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    sub = outcome.sub
    return outcome.tokens.access_token
  }

  const list = async (token?: string): Promise<{ status: number; body: { code?: string; devices: Record<string, unknown>[] } }> => {
    const res = await fetch(`${config.api}/api/v1/users/signed-in-devices`, { headers: token ? { Authorization: `Bearer ${token}` } : {} })
    await conform('GET', '/api/v1/users/signed-in-devices', res.clone())
    return { status: res.status, body: (await res.json()) as never }
  }

  beforeAll(async () => {
    app = await provider.createPublicClient({ redirectUri: 'https://site.example.test/callback' })
    // Installed on the device: called back there.
    tool = await provider.createPublicClient({ redirectUri: 'http://127.0.0.1:47821/callback' })
    account = await provider.accountClient(app)
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    if (sub) await provider.deleteUser(sub)
    for (const client of [app, tool]) if (client) await provider.deleteClient(client)
  })

  it('lists each browser once, this one first, with its name and the time', async () => {
    const before = Date.now() - 60_000
    await signIn(app, new Browser(phone))
    const atHome = new Browser(laptop)
    await signIn(app, atHome)
    const token = await signIn(account, atHome, { prompt: 'login' })

    const { status, body } = await list(token)
    expect(status).toBe(200)
    expect(body.devices.map(({ browser, system, current }) => ({ browser, system, current }))).toEqual([
      { browser: 'Chrome', system: 'Windows', current: true },
      { browser: 'Safari', system: 'iPhone', current: false },
    ])
    for (const device of body.devices) {
      expect(Date.parse(String(device.signed_in_at))).toBeGreaterThan(before)
      expect(Object.keys(device).sort()).toEqual(['browser', 'current', 'signed_in_at', 'system'])
    }
  })

  it('tells no other application, and no one without a token', async () => {
    const elsewhere = await list(await signIn(app, new Browser(laptop)))
    expect(elsewhere).toMatchObject({ status: 403, body: { code: 'account_application_required' } })
    expect((await list()).status).toBe(401)
  })

  it('no longer lists a browser that signed out, unless an installed tool goes on there', async () => {
    const [gone, kept] = [new Browser(phone), new Browser(phone)]
    await signIn(app, gone)
    await signIn(tool, kept)
    const token = await signIn(account, new Browser(laptop))
    const phones = async () => (await list(token)).body.devices.filter((d) => d.system === 'iPhone').length
    const before = await phones()
    await provider.logoutInBrowser(gone)
    expect(await phones()).toBe(before - 1)
    await provider.logoutInBrowser(kept)
    expect(await phones()).toBe(before - 1)
  })
})
