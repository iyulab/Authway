import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { Authenticator } from '../src/authenticator.js'
import { loadConfig } from '../src/config.js'
import { isKorean, waitForMessage } from '../src/mail.js'
import { PasskeyDevice } from '../src/passkey.js'
import { Provider, type LoginOutcome, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

type SignedIn = Extract<LoginOutcome, { kind: 'code' }>

// A change in how an account signs in is told to the account's owner, in the
// language the change was made in. The notice says what changed and what to
// do if the owner did not do it; it carries no link and no secret, so it
// cannot be the way into the account.
describe('the owner is told when how the account signs in changes', () => {
  let app: TestClient
  let user: TestUser
  let here: SignedIn

  const changePassword = (headers: Record<string, string>, from: string, to: string) =>
    fetch(`${config.api}/api/v1/users/password`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${here.tokens.access_token}`, 'Content-Type': 'application/json', ...headers },
      body: JSON.stringify({ current_password: from, new_password: to }),
    })

  beforeAll(async () => {
    app = await provider.createPublicClient()
    user = await provider.inviteAndAccept()
    const outcome = await provider.login(app, user)
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    here = outcome
  })

  afterAll(async () => {
    if (here) await provider.deleteUser(here.sub)
    if (app) await provider.deleteClient(app)
  })

  it('tells a password change, in the language of the request, with no link in it', async () => {
    const changed = await changePassword({ 'Accept-Language': 'ko-KR,ko;q=0.9' }, user.password, 'Cf-notice-password-1')
    expect(changed.status, await changed.clone().text()).toBe(200)

    const notice = await waitForMessage(config.mailApi, user.email, (text) => isKorean(text) && text.includes('본인이 아니신가요'))
    expect(notice).toContain('비밀번호')
    expect(notice).not.toMatch(/https?:\/\//)
    expect(notice).not.toContain('Cf-notice-password-1')
  })

  it('writes it in English when the request names no language Authway has', async () => {
    // Changing a password may end the session that changed it, so this one is a new sign-in with the password set above.
    const outcome = await provider.login(app, { ...user, password: 'Cf-notice-password-1' })
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    here = outcome

    const changed = await changePassword({ 'Accept-Language': 'fr-FR,fr;q=0.9' }, 'Cf-notice-password-1', 'Cf-notice-password-2')
    expect(changed.status, await changed.clone().text()).toBe(200)

    const notice = await waitForMessage(config.mailApi, user.email, (text) => text.includes('Was this not you?'))
    expect(isKorean(notice)).toBe(false)
    expect(notice).toContain('password')
    expect(notice).not.toMatch(/https?:\/\//)
  })
})

// A passkey and a second factor are ways into the account as a password is:
// adding or removing one, and turning two-step verification on, is told the
// same way.
describe('the owner is told of a passkey or a second factor', () => {
  let app: TestClient
  let user: TestUser
  let sub: string | undefined
  let token: string
  let passkeys = false
  let totp = false

  const as = (path: string, method = 'POST', body?: unknown) =>
    fetch(`${config.api}/api/v1/users${path}`, {
      method,
      headers: { Authorization: `Bearer ${token}`, 'Accept-Language': 'en', ...(body ? { 'Content-Type': 'application/json' } : {}) },
      body: body ? JSON.stringify(body) : undefined,
    })

  beforeAll(async () => {
    const caps = (await (await fetch(`${config.api}/api/v1/capabilities`)).json()) as { passkeys?: boolean; mfa?: string[] }
    passkeys = caps.passkeys === true
    totp = caps.mfa?.includes('totp') === true
    // Both are managed on the account screen; a provider that offers neither has no account screen to sign in to.
    if (!passkeys && !totp) return
    app = await provider.createPublicClient()
    user = await provider.inviteAndAccept()
    const outcome = await provider.login(await provider.accountClient(app), user)
    if (outcome.kind !== 'code') throw new Error(`Signing in to the account screen failed: ${JSON.stringify(outcome)}`)
    sub = outcome.sub
    token = outcome.tokens.access_token
  })

  afterAll(async () => {
    if (sub) await provider.deleteUser(sub)
    if (app) await provider.deleteClient(app)
  })

  it('tells a passkey added and one removed', async (ctx) => {
    if (!passkeys) ctx.skip()
    const origin = new URL(((await (await fetch(`${config.api}/.well-known/authway-config`)).json()) as { auth_ui: string }).auth_ui).origin
    const device = new PasskeyDevice(origin)
    const begun = await as('/passkeys/register/begin')
    expect(begun.status, await begun.clone().text()).toBe(200)
    const { ceremony_id, options } = (await begun.json()) as { ceremony_id: string; options: { challenge: string; rp: { id: string }; user: { id: string } } }
    const finished = await as('/passkeys/register/finish', 'POST', { ceremony_id, name: 'Notice device', credential: device.register(options) })
    expect(finished.status, await finished.clone().text()).toBe(201)
    const { passkey } = (await finished.json()) as { passkey: { id: string } }

    const added = await waitForMessage(config.mailApi, user.email, (text) => text.includes('A passkey was added'))
    expect(added).not.toMatch(/https?:\/\//)

    const removed = await as(`/passkeys/${passkey.id}`, 'DELETE')
    expect(removed.status, await removed.clone().text()).toBe(200)
    await waitForMessage(config.mailApi, user.email, (text) => text.includes('A passkey was removed'))
  })

  it('tells two-step verification turned on', async (ctx) => {
    if (!totp) ctx.skip()
    const setup = await as('/mfa/setup')
    expect(setup.status, await setup.clone().text()).toBe(200)
    const authenticator = new Authenticator(((await setup.json()) as { secret: string }).secret)
    const verified = await as('/mfa/verify', 'POST', { code: await authenticator.next() })
    expect(verified.status, await verified.clone().text()).toBe(200)

    const notice = await waitForMessage(config.mailApi, user.email, (text) => text.includes('Two-step verification was turned on'))
    expect(notice).not.toMatch(/https?:\/\//)
  })
})
