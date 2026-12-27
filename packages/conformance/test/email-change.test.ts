import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForLink, waitForMessage } from '../src/mail.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type LoginOutcome, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

type SignedIn = Extract<LoginOutcome, { kind: 'code' }>
type Answer = { status: number; body: Record<string, any> }

const newAddress = () => `conformance-moved-${randomToken(6)}@example.test`

// A person moves their account to another address: the new mailbox proves it,
// the account stays the same one (`sub`), and the old mailbox can take it back
// for a week.
describe.skipIf(!(await provider.offers('email_change')))('a user changes the address of their account', { timeout: 60_000 }, () => {
  let app: TestClient
  let account: TestClient
  let user: TestUser
  let other: TestUser
  let here: SignedIn
  let elsewhere: SignedIn
  let settings: Record<string, unknown>
  const to = newAddress()
  const subs: string[] = []

  /** The contract's path of a call that names an account. */
  const operation = (path: string) => `/api/v1${path}`.replace(/\/users\/[0-9a-f-]{36}/, '/users/{id}').replace(/\/held-addresses\/.+/, '/held-addresses/{held}')
  const signIn = async (client: TestClient, who: TestUser): Promise<SignedIn> => {
    const outcome = await provider.login(client, who)
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    subs.push(outcome.sub)
    return outcome
  }
  const send = async (method: string, path: string, body?: unknown, token?: string): Promise<Answer> => {
    const res = await fetch(`${config.api}/api/v1${path}`, {
      method,
      headers: { 'Accept-Language': 'en', ...(token ? { Authorization: `Bearer ${token}` } : {}), ...(body ? { 'Content-Type': 'application/json' } : {}) },
      ...(body ? { body: JSON.stringify(body) } : {}),
    })
    await conform(method, operation(path), res.clone())
    return { status: res.status, body: res.status === 204 ? {} : ((await res.json()) as Record<string, any>) }
  }
  const change = (method: string, body?: unknown, token = here.tokens.access_token) => send(method, '/users/email-change', body, token)
  const confirm = (code: string, token = here.tokens.access_token) => send('POST', '/users/email-change/confirm', { code }, token)
  const undo = (token: string) => send('POST', '/email-changes/undo', { token })
  const codeSentTo = async (address: string) =>
    (await waitForMessage(config.mailApi, address, (text) => text.includes('Confirm your new address'))).match(/\b[B-Z]{4}-[B-Z]{4}\b/)![0]
  /** An administrator's call about the address of an account. */
  const manage = async (method: string, sub: string, body?: unknown, path = 'email-change'): Promise<Answer> => {
    const res = await provider.admin(`/api/v1/users/${sub}/${path}`, { method, ...(body ? { body: JSON.stringify(body) } : {}) })
    await conform(method, operation(`/users/${sub}/${path}`), res.clone())
    return { status: res.status, body: res.status === 204 ? {} : ((await res.json()) as Record<string, any>) }
  }
  const setting = async (changed: Record<string, unknown>) => {
    const res = await provider.admin(`/api/v1/tenants/${await provider.tenantId()}`, { method: 'PUT', body: JSON.stringify({ settings: { ...settings, ...changed } }) })
    await conform('PUT', '/api/v1/tenants/{id}', res.clone())
    expect(res.status, await res.clone().text()).toBe(200)
  }

  beforeAll(async () => {
    const tenant = await provider.admin(`/api/v1/tenants/${await provider.tenantId()}`)
    settings = ((await tenant.json()) as { settings: Record<string, unknown> }).settings
    app = await provider.createPublicClient()
    account = await provider.accountClient(app)
    user = await provider.inviteAndAccept()
    other = await provider.inviteAndAccept()
    here = await signIn(account, user)
    elsewhere = await signIn(app, user)
  })

  afterAll(async () => {
    if (settings) await setting({})
    for (const sub of new Set(subs)) await provider.deleteUser(sub)
    const left = await provider.admin(`/api/v1/users?email=${encodeURIComponent(other?.email ?? '')}`)
    for (const u of ((await left.json()) as { users?: { id: string; email: string }[] }).users ?? []) if (u.email === other?.email) await provider.deleteUser(u.id)
    if (app) await provider.deleteClient(app)
  })

  it('is offered only where the tenant lets people, and only to the account screen', async () => {
    expect((await change('GET')).body).toEqual({ email: user.email, allowed: false, proposed: null, pending: null })
    expect(await change('POST', { email: to })).toMatchObject({ status: 403, body: { code: 'email_change_off' } })

    await setting({ email_change: 'on' })
    expect((await change('GET')).body).toEqual({ email: user.email, allowed: true, proposed: null, pending: null })
    expect(await change('POST', { email: to }, elsewhere.tokens.access_token)).toMatchObject({ status: 403, body: { code: 'account_application_required' } })
    expect(await confirm('BCDF-GHJK')).toMatchObject({ status: 409, body: { code: 'no_email_change' } })
  })

  it('refuses an address the account cannot have', async () => {
    expect(await change('POST', { email: 'not an address' })).toMatchObject({ status: 400, body: { code: 'invalid_request', field: 'email' } })
    expect(await change('POST', { email: user.email.toUpperCase() })).toMatchObject({ status: 400, body: { code: 'address_unchanged', field: 'email' } })
    await setting({ email_change: 'on', allowed_domains: ['example.test'], signup_mode: 'closed', invite_scope: 'domains' })
    expect(await change('POST', { email: 'someone@elsewhere.test' })).toMatchObject({ status: 400, body: { code: 'address_not_allowed', field: 'email' } })
    await setting({ email_change: 'on' })
  })

  it('answers the same for an address another account has, and tells its owner without a code', async () => {
    const answer = await change('POST', { email: other.email })
    expect(answer).toMatchObject({ status: 200, body: { email: other.email } })
    const told = await waitForMessage(config.mailApi, other.email, (text) => text.includes('This address already has an account'))
    expect(told).not.toMatch(/\b[B-Z]{4}-[B-Z]{4}\b/)
    expect((await change('GET')).body.pending).toMatchObject({ email: other.email })
    expect(await confirm('BCDF-GHJK')).toMatchObject({ status: 400, body: { code: 'invalid_code' } })
    expect((await change('DELETE')).status).toBe(204)
    expect((await change('GET')).body.pending).toBeNull()
  })

  it('moves the account with the code, and ends the other sessions', async () => {
    const asked = await change('POST', { email: to.toUpperCase() })
    expect(asked).toMatchObject({ status: 200, body: { email: to } })
    expect(Date.parse(asked.body.expires_at)).toBeGreaterThan(Date.now())
    const code = await codeSentTo(to)
    expect(await confirm(code === 'BCDF-GHJK' ? 'BCDF-GHJL' : 'BCDF-GHJK')).toMatchObject({ status: 400, body: { code: 'invalid_code' } })

    const moved = await confirm(code.toLowerCase().replace('-', ' '))
    expect(moved.status, JSON.stringify(moved.body)).toBe(200)
    expect(moved.body.email).toBe(to)
    expect(['others', 'all']).toContain(moved.body.sessions_ended)
    expect((await provider.userinfo(elsewhere.tokens.access_token)).status).toBe(401)
    expect(await confirm(code)).not.toMatchObject({ status: 200 })

    expect((await provider.login(app, user)).kind).toBe('rejected')
    const again = await signIn(app, { ...user, email: to })
    expect(again.sub).toBe(here.sub)
    expect((await provider.userinfo(again.tokens.access_token)).body).toMatchObject({ sub: here.sub, email: to, email_verified: true })
  })

  it('keeps the old address for the account', async () => {
    const invited = await provider.admin('/api/v1/invitations', { method: 'POST', body: JSON.stringify({ email: user.email }) })
    await conform('POST', '/api/v1/invitations', invited.clone())
    expect(invited.status).toBe(409)
    expect(await invited.json()).toMatchObject({ code: 'address_held', field: 'email' })
    if (await provider.offers('administrator_created_accounts')) {
      const created = await provider.admin('/api/v1/users', { method: 'POST', body: JSON.stringify({ email: user.email, name: 'Stranger' }) })
      await conform('POST', '/api/v1/users', created.clone())
      expect(created.status).toBe(409)
      expect(await created.json()).toMatchObject({ code: 'address_held' })
    }
  })

  it('leaves that address to the person, whom an administrator cannot overrule', async () => {
    const { body } = await manage('GET', here.sub)
    expect(body).toMatchObject({ email: to, email_verified: true, proposed: null, held: [{ email: user.email, undoable: true }] })
    expect(await manage('DELETE', here.sub, undefined, `held-addresses/${body.held[0].id}`)).toMatchObject({ status: 409, body: { code: 'address_undoable' } })
    expect(await manage('POST', here.sub, { email: user.email })).toMatchObject({ status: 409, body: { code: 'address_held', field: 'email' } })
  })

  it('goes back when the old address asks, and nothing opened since stays', async () => {
    const link = await waitForLink(config.mailApi, user.email, '/undo-email-change')
    const token = link.searchParams.get('token')!
    // Opening the link is asking for a page; only the page's button undoes it.
    expect(await undo('not-a-token')).toMatchObject({ status: 400, body: { code: 'invalid_token' } })

    const session = await signIn(account, { ...user, email: to })
    expect(await change('POST', { email: user.email }, session.tokens.access_token)).toMatchObject({ status: 409, body: { code: 'address_held' } })

    expect(await undo(token)).toMatchObject({ status: 200, body: { email: user.email, reset_mailed: true, sessions_ended: 'all' } })
    expect((await provider.userinfo(session.tokens.access_token)).status).toBe(401)
    expect(await undo(token)).toMatchObject({ status: 400, body: { code: 'invalid_token' } })
    // The password went with the change: the old mailbox sets a new one.
    expect((await provider.login(app, user)).kind).toBe('rejected')
    expect((await provider.login(app, { ...user, email: to })).kind).toBe('rejected')

    const reset = await waitForLink(config.mailApi, user.email, '/reset-password')
    const password = `Cf-${randomToken(12)}`
    expect((await send('POST', '/email/reset-password', { token: reset.searchParams.get('token'), new_password: password })).status).toBe(200)
    expect((await signIn(app, { ...user, password })).sub).toBe(here.sub)
  })

  it('moves to the address an administrator proposes, and only with the person', async () => {
    await setting({ email_change: 'off' })
    const session = await signIn(account, other)
    const token = session.tokens.access_token
    const proposed = newAddress()
    for (const [email, status, code] of [
      ['not an address', 400, 'invalid_request'],
      [other.email, 400, 'address_unchanged'],
      [user.email, 409, 'address_taken'],
    ] as const)
      expect(await manage('POST', session.sub, { email })).toMatchObject({ status, body: { code, field: 'email' } })
    expect((await manage('POST', session.sub, { email: newAddress() })).status).toBe(200)
    expect((await manage('DELETE', session.sub)).status).toBe(204)
    expect((await change('GET', undefined, token)).body.proposed).toBeNull()

    const asked = await manage('POST', session.sub, { email: proposed.toUpperCase() })
    expect(asked).toMatchObject({ status: 200, body: { email: other.email, proposed: { email: proposed }, held: [] } })
    expect(Date.parse(asked.body.proposed.expires_at)).toBeGreaterThan(Date.now() + 24 * 3600_000)
    // The person's own token is not an administrator's.
    expect([401, 403]).toContain((await send('POST', `/users/${session.sub}/email-change`, { email: proposed }, token)).status)

    // The tenant does not let people choose an address: this one is all they may move to.
    expect((await change('GET', undefined, token)).body).toMatchObject({ email: other.email, allowed: false, proposed: { email: proposed }, pending: null })
    expect(await change('POST', { email: newAddress() }, token)).toMatchObject({ status: 403, body: { code: 'email_change_off' } })
    expect(await change('POST', { email: proposed }, token)).toMatchObject({ status: 200, body: { email: proposed } })
    const code = await codeSentTo(proposed)
    // Withdrawn meanwhile, the code moves nothing.
    expect((await manage('DELETE', session.sub)).status).toBe(204)
    expect(await confirm(code, token)).toMatchObject({ status: 409, body: { code: 'no_email_change' } })
    expect((await manage('POST', session.sub, { email: proposed })).status).toBe(200)
    expect(await confirm(code, token)).toMatchObject({ status: 200, body: { email: proposed } })

    // Both agreed: the old address is told and cannot undo it, and is freed on the administrator's word.
    const told = await waitForMessage(config.mailApi, other.email, (text) => text.includes('The address of your account changed'))
    expect(told).not.toContain('/undo-email-change')
    const { body } = await manage('GET', session.sub)
    expect(body).toMatchObject({ email: proposed, proposed: null, held: [{ email: other.email, undoable: false }] })
    const held = `held-addresses/${body.held[0].id}`
    expect((await manage('DELETE', here.sub, undefined, held)).status, 'by way of another account').toBe(404)
    expect((await manage('DELETE', session.sub, undefined, held)).status).toBe(204)
    expect((await manage('DELETE', session.sub, undefined, held)).status).toBe(404)
    expect((await manage('GET', session.sub)).body.held).toEqual([])
  })

  it('is an administrator’s to change where a program operates the account', async ({ skip }) => {
    if (!(await provider.offers('administrator_created_accounts'))) skip()
    await setting({ automation_accounts: true })
    const was = newAddress()
    const created = await provider.admin('/api/v1/users', { method: 'POST', body: JSON.stringify({ email: was, name: 'Agent', account_kind: 'automation' }) })
    expect(created.status, await created.clone().text()).toBe(201)
    const { id } = ((await created.json()) as { user: { id: string } }).user
    subs.push(id)
    const now = newAddress()
    expect(await manage('POST', id, { email: now })).toMatchObject({ status: 200, body: { email: now, email_verified: false, proposed: null, held: [] } })
    expect(await manage('POST', id, { email: user.email })).toMatchObject({ status: 409, body: { code: 'address_taken' } })
  })

  it('is kept in the audit log with both addresses', async () => {
    const res = await provider.admin(`/api/v1/audit/logs?resource_id=${here.sub}&limit=100`)
    const { logs } = (await res.json()) as { logs: { action: string; details: string | Record<string, unknown> }[] }
    for (const [action, from, moved] of [['user.email_changed', user.email, to], ['user.email_change_undone', to, user.email]]) {
      const entry = logs.find((l) => l.action === action)
      expect(entry, action).toBeDefined()
      expect(typeof entry!.details === 'string' ? JSON.parse(entry!.details) : entry!.details).toMatchObject({ from, to: moved })
    }
  })
})
