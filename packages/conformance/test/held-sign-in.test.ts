import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { waitForLink } from '../src/mail.js'
import { Provider, type TestClient, type TestUser } from '../src/provider.js'
import { randomToken } from '../src/pkce.js'

const config = loadConfig()
const provider = new Provider(config)

// A new password ends every session. A browser may hold an answer it has not
// acted on yet, though: to the sign-in, to the consent, or the code. Acting on
// it after the password was replaced must not sign it in after all.
describe('a sign-in held back while the password is replaced', () => {
  let app: TestClient
  let user: TestUser
  const subs: string[] = []

  beforeAll(async () => {
    app = await provider.createPublicClient()
  })

  // An account each: the mailbox then holds one reset link.
  beforeEach(async () => {
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subs) await provider.deleteUser(sub)
    if (app) await provider.deleteClient(app)
  })

  const post = async (path: string, body: unknown) => {
    const res = await fetch(`${config.api}${path}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    })
    expect(res.status, await res.clone().text()).toBe(200)
  }

  const replacePassword = async () => {
    await post('/api/v1/email/forgot-password', { email: user.email, client_id: app.clientId })
    const token = (await waitForLink(config.mailApi, user.email, '/reset-password')).searchParams.get('token')!
    const password = `Held-${randomToken(8)}`
    await post('/api/v1/email/reset-password', { token, new_password: password })
    user = { ...user, password }
  }

  for (const at of ['sign-in', 'consent', 'code'] as const) {
    it(`does not count once released, held at the ${at}`, async () => {
      // Held for nothing, it goes on.
      const plain = await provider.continueLogin({ ...(await provider.startLogin(app)), holding: { at, meanwhile: async () => {} } }, user)
      if (plain.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(plain)}`)
      subs.push(plain.sub)

      let replaced = false
      const attempt = await provider.startLogin(app)
      const meanwhile = async () => {
        await replacePassword()
        replaced = true
      }
      const outcome = await provider.continueLogin({ ...attempt, holding: { at, meanwhile } }, user).catch(() => undefined)
      expect(replaced).toBe(true)
      expect(outcome?.kind).not.toBe('code')
      if (at !== 'code') expect(await provider.isSignedIn(attempt.browser, app)).toBe(false)

      // The browser is not locked out: signing in with the new password works.
      const again = await provider.continueLogin(await provider.startLogin(app, undefined, attempt.browser, { prompt: 'login' }), user)
      expect(again.kind, JSON.stringify(again)).toBe('code')
    })
  }
})
