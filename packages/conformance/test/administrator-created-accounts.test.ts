import { decodeJwt } from 'jose'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForLink } from '../src/mail.js'
import { randomToken } from '../src/pkce.js'
import { Browser } from '../src/browser.js'
import { PasskeyDevice } from '../src/passkey.js'
import { Provider, type TestClient } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

interface Account {
  id: string
  email: string
  email_verified: boolean
  account_kind: string
}

// An administrator creates an account without an invitation mail — one a
// program operates, or a person's where there is no mail — and asks for
// single-use sign-in tickets. The program presents a ticket to the login
// screen of an ordinary authorization request; the browser that started the
// request follows the answer and the application gets its code as usual.
describe.skipIf(!(await provider.offers('administrator_created_accounts')))('accounts an administrator creates, and sign-in tickets', () => {
  let tenant: string
  let restore: Record<string, unknown>
  let client: TestClient
  let other: TestClient
  const created: string[] = []

  const setAutomation = async (on: boolean) => {
    const res = await provider.admin(`/api/v1/tenants/${tenant}`, {
      method: 'PUT',
      body: JSON.stringify({ settings: { ...restore, automation_accounts: on } }),
    })
    expect(res.status, await res.clone().text()).toBe(200)
  }

  const create = async (kind: string | undefined, email = `conformance-${randomToken(6)}@example.test`) => {
    const res = await provider.admin('/api/v1/users', {
      method: 'POST',
      body: JSON.stringify({ email, name: 'Conformance program', ...(kind ? { account_kind: kind } : {}) }),
    })
    await conform('POST', '/api/v1/users', res.clone())
    if (res.status === 201) created.push(((await res.clone().json()) as { user: Account }).user.id)
    return res
  }

  const ticketFor = async (id: string, clientId: string) => {
    const res = await provider.admin(`/api/v1/users/${id}/sign-in-tickets`, { method: 'POST', body: JSON.stringify({ client_id: clientId }) })
    await conform('POST', '/api/v1/users/{id}/sign-in-tickets', res.clone())
    return res
  }

  const ticket = async (id: string, clientId = client.clientId) => {
    const res = await ticketFor(id, clientId)
    expect(res.status, await res.clone().text()).toBe(201)
    expect(res.headers.get('cache-control')).toBe('no-store')
    return ((await res.json()) as { ticket: string }).ticket
  }

  const automation = async () => {
    const res = await create('automation')
    expect(res.status, await res.clone().text()).toBe(201)
    return ((await res.json()) as { user: Account }).user
  }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    const shown = await provider.admin(`/api/v1/tenants/${tenant}`)
    expect(shown.status).toBe(200)
    restore = (((await shown.json()) as { settings?: Record<string, unknown> }).settings ?? {})
    client = await provider.createPublicClient({ skipConsent: true, jwtAccessTokens: true })
    other = await provider.createPublicClient({ skipConsent: true })
  })

  afterAll(async () => {
    for (const id of created) await provider.deleteUser(id)
    await provider.admin(`/api/v1/tenants/${tenant}`, { method: 'PUT', body: JSON.stringify({ settings: restore }) })
    await provider.deleteClient(client)
    await provider.deleteClient(other)
  })

  it('creates no account a program operates while the tenant does not allow them', async () => {
    await setAutomation(false)
    const res = await create('automation')
    expect(res.status).toBe(403)
    expect(((await res.json()) as { code: string }).code).toBe('automation_accounts_off')
  })

  it('signs an account a program operates in by ticket, presented from outside the browser, and marks its tokens', async () => {
    await setAutomation(true)
    const account = await automation()
    expect(account.account_kind).toBe('automation')
    expect(account.email_verified).toBe(false)

    const attempt = await provider.startLogin(client)
    const outcome = await provider.continueWithTicket(attempt, await ticket(account.id))
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    expect(outcome.sub).toBe(account.id)
    const id = decodeJwt(outcome.tokens.id_token!)
    expect(id.amr).toEqual(['ticket'])
    expect(id.account_kind).toBe('automation')
    // A resource server reads it from the access token, at the top level.
    expect(decodeJwt(outcome.tokens.access_token).account_kind).toBe('automation')

    // It leaves no session: the next request, of the same client or another,
    // asks for a sign-in again.
    expect(await provider.isSignedIn(outcome.browser, client)).toBe(false)
    expect(await provider.isSignedIn(outcome.browser, other)).toBe(false)
  })

  it('takes a ticket once, only at its own client, and refuses it as a wrong password', async () => {
    const account = await automation()
    const once = await ticket(account.id)

    // At another client's login screen it is refused — and not used up.
    const elsewhere = await provider.continueWithTicket(await provider.startLogin(other), once)
    expect(elsewhere.kind).toBe('rejected')
    if (elsewhere.kind === 'rejected') {
      expect(elsewhere.status).toBe(401)
      expect((JSON.parse(elsewhere.body) as { code: string }).code).toBe('invalid_credentials')
    }

    expect((await provider.continueWithTicket(await provider.startLogin(client), once)).kind).toBe('code')
    const again = await provider.continueWithTicket(await provider.startLogin(client), once)
    expect(again.kind).toBe('rejected')
    if (again.kind === 'rejected') expect(again.status).toBe(401)

    const made = await provider.continueWithTicket(await provider.startLogin(client), `not-${randomToken(16)}`)
    expect(made.kind).toBe('rejected')
  })

  it('signs in only the browser that opened the sign-in, whoever follows the answer', async () => {
    const account = await automation()
    const attempt = await provider.startLogin(client)
    // The answer is a link; another browser that follows it — one it was sent to — is signed in as no one.
    const elsewhere = await provider
      .continueWithTicket({ ...attempt, browser: new Browser() }, await ticket(account.id))
      .catch(() => undefined)
    expect(elsewhere?.kind).not.toBe('code')
  })

  it('refuses every other way into an account a program operates, a password set through its mailbox included', async () => {
    const account = await automation()

    // Whoever reads the mailbox of the address can set a password...
    const asked = await fetch(`${config.api}/api/v1/email/forgot-password`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: account.email }),
    })
    expect(asked.status).toBe(200)
    const token = (await waitForLink(config.mailApi, account.email, '/reset-password')).searchParams.get('token')!
    const password = `Cf-${randomToken(12)}`
    const reset = await fetch(`${config.api}/api/v1/email/reset-password`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token, new_password: password }),
    })
    expect(reset.status, await reset.clone().text()).toBe(200)

    // ...and it signs no one in.
    const outcome = await provider.login(client, { email: account.email, password })
    expect(outcome.kind).toBe('rejected')
    if (outcome.kind === 'rejected') {
      expect(outcome.status).toBe(401)
      expect((JSON.parse(outcome.body) as { code: string }).code).toBe('invalid_credentials')
    }
  })

  it('issues no ticket for the account screen, for a suspended account, or once the tenant stops allowing such accounts', async () => {
    const account = await automation()

    if (await provider.hasAccountScreen()) {
      const screen = await ticketFor(account.id, (await provider.accountClient(client)).clientId)
      expect(screen.status).toBe(400)
    }

    // A ticket issued before the tenant stopped allowing them is refused too.
    const issued = await ticket(account.id)
    await setAutomation(false)
    const refused = await ticketFor(account.id, client.clientId)
    expect(refused.status).toBe(403)
    expect(((await refused.json()) as { code: string }).code).toBe('ticket_not_allowed')
    expect((await provider.continueWithTicket(await provider.startLogin(client), issued)).kind).toBe('rejected')
    await setAutomation(true)

    const suspend = await provider.admin(`/api/v1/users/${account.id}`, { method: 'PUT', body: JSON.stringify({ active: false }) })
    expect(suspend.status).toBe(200)
    const suspended = await ticketFor(account.id, client.clientId)
    expect(suspended.status).toBe(403)
    expect(((await suspended.json()) as { code: string }).code).toBe('account_suspended')
  })

  it("gives a person's account a ticket until it has a way in of its own, and keeps the session", async () => {
    const res = await create(undefined)
    expect(res.status, await res.clone().text()).toBe(201)
    const person = ((await res.json()) as { user: Account }).user
    expect(person.account_kind).toBe('person')

    const outcome = await provider.continueWithTicket(await provider.startLogin(client), await ticket(person.id))
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    expect(decodeJwt(outcome.tokens.id_token!).account_kind).toBeUndefined()
    expect(await provider.isSignedIn(outcome.browser, other)).toBe(true)

    // With no way in of its own yet, a ticket is still its only way back.
    expect((await ticketFor(person.id, client.clientId)).status).toBe(201)

    // A person who has a way in gets no ticket.
    const invited = await provider.inviteAndAccept()
    const found = await provider.admin('/api/v1/users/search', { method: 'POST', body: JSON.stringify({ email: invited.email }) })
    const withPassword = ((await found.json()) as { users: Account[] }).users[0]
    created.push(withPassword.id)
    const refused = await ticketFor(withPassword.id, client.clientId)
    expect(refused.status).toBe(403)
    expect(((await refused.json()) as { code: string }).code).toBe('ticket_not_allowed')
  })

  // The person enrolls a passkey from the ticket's session; from then on the
  // account has a way in and gets no ticket. A lost passkey is recovered by an
  // administrator removing it, which reopens the ticket.
  it('lets a person enrol a passkey from the ticket session, and an administrator recover a lost one', async (ctx) => {
    if (!(await provider.offers('passkeys'))) ctx.skip()
    const res = await create(undefined)
    expect(res.status, await res.clone().text()).toBe(201)
    const person = ((await res.json()) as { user: Account }).user
    const outcome = await provider.continueWithTicket(await provider.startLogin(client), await ticket(person.id))
    if (outcome.kind !== 'code') throw new Error(`Signing in by ticket failed: ${JSON.stringify(outcome)}`)

    // The account screen, from the session the ticket left.
    const screen = { tokens: await provider.reauthorize(outcome.browser, await provider.accountClient(client)) }
    const origin = new URL(((await (await fetch(`${config.api}/.well-known/authway-config`)).json()) as { auth_ui: string }).auth_ui).origin
    const device = new PasskeyDevice(origin)
    const passkeys = (method: string, path: string, body?: unknown) =>
      fetch(`${config.api}/api/v1/users/passkeys${path}`, {
        method,
        headers: { Authorization: `Bearer ${screen.tokens.access_token}`, ...(body ? { 'Content-Type': 'application/json' } : {}) },
        body: body ? JSON.stringify(body) : undefined,
      })
    const begun = await passkeys('POST', '/register/begin')
    expect(begun.status, await begun.clone().text()).toBe(200)
    const { ceremony_id, options } = (await begun.json()) as { ceremony_id: string; options: Parameters<PasskeyDevice['register']>[0] }
    const finished = await passkeys('POST', '/register/finish', { ceremony_id, name: 'Phone', credential: device.register(options) })
    expect(finished.status, await finished.clone().text()).toBe(201)

    // A way in of its own: no more tickets, and the passkey signs in.
    const refused = await ticketFor(person.id, client.clientId)
    expect(refused.status).toBe(403)
    expect(((await refused.json()) as { code: string }).code).toBe('ticket_not_allowed')
    expect((await provider.continueWithPasskey(await provider.startLogin(client), device)).kind).toBe('code')

    // The administrator sees the passkey and removes it as lost.
    const listed = await provider.admin(`/api/v1/users/${person.id}/passkeys`)
    await conform('GET', '/api/v1/users/{id}/passkeys', listed.clone())
    expect(listed.status, await listed.clone().text()).toBe(200)
    const [lost] = ((await listed.json()) as { passkeys: { id: string; name: string }[] }).passkeys
    expect(lost.name).toBe('Phone')
    const removed = await provider.admin(`/api/v1/users/${person.id}/passkeys/${lost.id}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/users/{id}/passkeys/{passkey}', removed.clone())
    expect(removed.status, await removed.clone().text()).toBe(204)
    const again = await provider.admin(`/api/v1/users/${person.id}/passkeys/${lost.id}`, { method: 'DELETE' })
    expect(again.status).toBe(404)

    // The lost device no longer signs in, and the account may have a ticket again.
    expect((await provider.continueWithPasskey(await provider.startLogin(client), device)).kind).toBe('rejected')
    expect((await ticketFor(person.id, client.clientId)).status).toBe(201)

    // The audit log says an administrator took it (it is written just after the answer).
    let actions: string[] = []
    for (let i = 0; i < 20 && !actions.includes('user.passkey_revoked'); i++) {
      const logs = await provider.admin(`/api/v1/audit/logs?resource_id=${person.id}`)
      await conform('GET', '/api/v1/audit/logs', logs.clone())
      actions = ((await logs.json()) as { logs: { action: string }[] }).logs.map((e) => e.action)
      if (!actions.includes('user.passkey_revoked')) await new Promise((r) => setTimeout(r, 250))
    }
    expect(actions).toContain('user.passkey_revoked')
  })

  // Someone used the account — a ticket's session, and a passkey enrolled from
  // it — before anybody proved its address. They may not be the owner of the
  // mailbox, who must not end up sharing the account with them.
  const usedBeforeProof = async (app: TestClient) => {
    const { user } = (await (await create(undefined)).json()) as { user: Account }
    const outcome = await provider.continueWithTicket(await provider.startLogin(app), await ticket(user.id, app.clientId))
    if (outcome.kind !== 'code') throw new Error(`Signing in by ticket failed: ${JSON.stringify(outcome)}`)
    const tokens = await provider.reauthorize(outcome.browser, await provider.accountClient(app))
    const origin = new URL(((await (await fetch(`${config.api}/.well-known/authway-config`)).json()) as { auth_ui: string }).auth_ui).origin
    const device = new PasskeyDevice(origin)
    const call = (path: string, body?: unknown) =>
      fetch(`${config.api}/api/v1/users/passkeys/register/${path}`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${tokens.access_token}`, 'Content-Type': 'application/json' },
        body: body ? JSON.stringify(body) : undefined,
      })
    const { ceremony_id, options } = (await (await call('begin')).json()) as { ceremony_id: string; options: Parameters<PasskeyDevice['register']>[0] }
    expect((await call('finish', { ceremony_id, name: 'Earlier', credential: device.register(options) })).status).toBe(201)
    const passkeySignsIn = async () => (await provider.continueWithPasskey(await provider.startLogin(app), device)).kind === 'code'
    expect(await passkeySignsIn()).toBe(true)
    return { user, browser: outcome.browser, passkeySignsIn }
  }
  const post = (path: string, body: unknown) =>
    fetch(`${config.api}${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })

  it('has the owner of the mailbox choose a password before an address in use counts as proved', async (ctx) => {
    if (!(await provider.offers('passkeys'))) ctx.skip()
    const { user, browser, passkeySignsIn } = await usedBeforeProof(client)
    expect((await post('/api/v1/email/send-verification', { email: user.email, client_id: client.clientId })).status).toBe(200)
    const link = await waitForLink(config.mailApi, user.email, '/verify-email')
    const asked = await fetch(`${config.api}/api/v1/email/verify?token=${encodeURIComponent(link.searchParams.get('token')!)}`)
    await conform('GET', '/api/v1/email/verify', asked.clone())
    expect(asked.status, await asked.clone().text()).toBe(409)
    const { code, reset_token } = (await asked.json()) as { code: string; reset_token: string }
    expect(code).toBe('password_reset_required')
    // Opening the link alone changes nothing.
    expect(await passkeySignsIn()).toBe(true)

    const password = `Chosen-${randomToken(8)}`
    const reset = await post('/api/v1/email/reset-password', { token: reset_token, new_password: password })
    expect(reset.status, await reset.clone().text()).toBe(200)
    expect(await passkeySignsIn()).toBe(false)
    expect(await provider.isSignedIn(browser, other)).toBe(false)
    const own = await provider.login(client, { email: user.email, password })
    if (own.kind !== 'code') throw new Error(`The new password does not sign in: ${JSON.stringify(own)}`)
    expect(own.sub).toBe(user.id)
    expect(decodeJwt(own.tokens.id_token!).email_verified).toBe(true)
  })

  it('leaves no earlier way in once an emailed sign-in link proves the address', async (ctx) => {
    if (!(await provider.offers('passkeys')) || !(await provider.offers('magic_link'))) ctx.skip()
    const app = await provider.createPublicClient({ signInMethods: ['email', 'magic_link'] })
    try {
      const { user, browser, passkeySignsIn } = await usedBeforeProof(app)
      const outcome = await provider.continueWithMagicLink(await provider.startLogin(app), user.email)
      if (outcome.kind !== 'code') throw new Error(`The link did not sign in: ${JSON.stringify(outcome)}`)
      expect(outcome.sub).toBe(user.id)
      expect(await passkeySignsIn()).toBe(false)
      expect(await provider.isSignedIn(browser, other)).toBe(false)
      expect(await provider.isSignedIn(outcome.browser, other)).toBe(true)
    } finally {
      await provider.deleteClient(app)
    }
  })

  it('refuses an account for an address that has one, and one of an unknown kind', async () => {
    const email = `conformance-${randomToken(6)}@example.test`
    expect((await create('person', email)).status).toBe(201)
    const again = await create('person', email)
    expect(again.status).toBe(409)
    expect(((await again.json()) as { code: string }).code).toBe('user_exists')
    const odd = await create('robot')
    expect(odd.status).toBe(400)
  })
})
