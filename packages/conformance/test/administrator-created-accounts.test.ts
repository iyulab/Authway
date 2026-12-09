import { decodeJwt } from 'jose'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForLink } from '../src/mail.js'
import { randomToken } from '../src/pkce.js'
import { Browser } from '../src/browser.js'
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
