import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { isKorean, waitForMessage } from '../src/mail.js'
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
