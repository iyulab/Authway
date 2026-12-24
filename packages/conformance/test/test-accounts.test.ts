import { decodeJwt } from 'jose'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type TestClient } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)
const offered = await provider.offers('test_accounts')
// An installation whose tokens carry no stored claims gives a test account none either.
const hasClaims = await provider.offers('custom_claims')
const role = (value: string) => (hasClaims ? { role: value } : {})

interface TestAccount {
  key: string
  user_id: string
  name: string
  email: string
  email_verified: boolean
  note?: string
  groups: string[]
  claims: Record<string, unknown>
}

const template = '/api/v1/test-accounts/{key}'

async function put(tenant: string, key: string, body: object): Promise<Response> {
  const res = await provider.admin(`/api/v1/test-accounts/${key}`, { method: 'PUT', headers: { 'X-Tenant-ID': tenant }, body: JSON.stringify(body) })
  await conform('PUT', template, res.clone())
  return res
}

// An agent that works on an application has to see it as the people who use it
// do: one who may only read, one who administers. On an installation that is
// not production an administrator says once who they are, and choosing one at
// the login screen of an ordinary authorization request signs in.
describe.skipIf(!offered)('test accounts of a development installation', () => {
  const run = randomToken(4).toLowerCase().replace(/[^a-z0-9]/g, 'x')
  const viewer = `viewer-${run}`
  const admin = `admin-${run}`
  const groupName = `Site admins ${run}`
  let tenant: string
  let app: TestClient

  const describeAs = async (key: string, body: object): Promise<TestAccount> => {
    const res = await put(tenant, key, body)
    expect(res.status, await res.clone().text()).toBe(200)
    return (await res.json()) as TestAccount
  }

  const signInAs = async (key: string) => {
    const attempt = await provider.startLogin(app, ['openid', 'profile', 'email', 'groups'])
    const outcome = await provider.continueWithTestAccount(attempt, key)
    if (outcome.kind !== 'code') throw new Error(`Signing in as ${key} failed: ${JSON.stringify(outcome)}`)
    return { ...outcome, id: decodeJwt(outcome.tokens.id_token!), access: decodeJwt(outcome.tokens.access_token) }
  }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    app = await provider.createPublicClient({ scopes: ['openid', 'profile', 'email', 'groups'], jwtAccessTokens: true })
    await describeAs(viewer, { name: 'Vera Viewer', note: 'Reads only', claims: role('viewer') })
    await describeAs(admin, { name: 'Ada Admin', groups: [groupName], claims: role('admin') })
  })

  afterAll(async () => {
    const listed = (await (await provider.admin('/api/v1/groups?limit=100', { headers: { 'X-Tenant-ID': tenant } })).json()) as { groups: { id: string; name: string }[] }
    for (const g of listed.groups.filter((g) => g.name.includes(run))) {
      await provider.admin(`/api/v1/groups/${g.id}`, { method: 'DELETE', headers: { 'X-Tenant-ID': tenant } })
    }
    for (const key of [viewer, admin]) await provider.admin(`/api/v1/test-accounts/${key}`, { method: 'DELETE', headers: { 'X-Tenant-ID': tenant } })
    if (app) await provider.deleteClient(app)
  })

  it('are listed by the login form, and choosing one gives the application its permissions', async () => {
    const attempt = await provider.startLogin(app)
    const shown = await attempt.browser.fetch(provider.loginFlowUrl(attempt.flow))
    await conform('GET', '/api/v1/login-flows/{flow}', shown.clone())
    const form = (await shown.json()) as { test_accounts?: { key: string; name: string; note?: string }[] }
    expect(form.test_accounts).toContainEqual(expect.objectContaining({ key: viewer, name: 'Vera Viewer', note: 'Reads only' }))

    const asViewer = await signInAs(viewer)
    expect(asViewer.id).toMatchObject({ amr: ['test'], name: 'Vera Viewer', ...role('viewer'), groups: [] })
    const asAdmin = await signInAs(admin)
    expect(asAdmin.id).toMatchObject({ name: 'Ada Admin', ...role('admin') })
    expect(asAdmin.access.groups).toHaveLength(1)
    // To the application it is a person's account.
    expect(asAdmin.id).not.toHaveProperty('account_kind')
  })

  it('keep a session as a person does, but never for the account screen', async () => {
    const { browser } = await signInAs(viewer)
    expect(await provider.isSignedIn(browser, app)).toBe(true)
    if (!(await provider.hasAccountScreen())) return

    const account = await provider.accountClient(app)
    expect(await provider.isSignedIn(browser, account)).toBe(false)
    const attempt = await provider.startLogin(account, ['openid'])
    const outcome = await provider.continueWithTestAccount(attempt, viewer)
    expect(outcome).toMatchObject({ kind: 'rejected', status: 403 })
  })

  it('are what the last description says, however often it is sent', async () => {
    const first = await describeAs(admin, { name: 'Ada Admin', groups: [groupName], claims: role('admin') })
    expect(first).toMatchObject({ groups: [groupName], claims: role('admin'), email_verified: true })
    const less = await describeAs(admin, { name: 'Ada', email_verified: false })
    expect(less).toMatchObject({ user_id: first.user_id, name: 'Ada', groups: [], claims: {}, email_verified: false })
    // Several scripts at once end in one account.
    const many = await Promise.all([1, 2, 3].map(() => describeAs(admin, { name: 'Ada Admin', groups: [groupName], claims: role('admin') })))
    expect(new Set(many.map((a) => a.user_id))).toEqual(new Set([first.user_id]))
  })

  it('refuse what they cannot be', async () => {
    const code = async (res: Response) => ({ status: res.status, code: ((await res.json()) as { code?: string }).code })
    expect(await code(await put(tenant, 'Not-A-Key', { name: 'X' }))).toEqual({ status: 400, code: 'invalid_request' })
    expect(await code(await put(tenant, viewer, {}))).toEqual({ status: 400, code: 'invalid_request' })
    expect(await code(await put(tenant, viewer, { name: 'X', claims: { sub: 'someone' } }))).toEqual({ status: 400, code: hasClaims ? 'reserved_claim' : 'invalid_request' })
    if (!hasClaims) expect(await code(await put(tenant, viewer, { name: 'X', claims: { role: 'viewer' } }))).toEqual({ status: 400, code: 'invalid_request' })
    const person = await provider.inviteAndAccept()
    const known = await provider.login(app, person, { scopes: ['openid', 'email'] })
    if (known.kind !== 'code') throw new Error('A person could not sign in')
    try {
      expect(await code(await put(tenant, viewer, { name: 'X', email: person.email }))).toEqual({ status: 409, code: 'user_exists' })
    } finally {
      await provider.deleteUser(known.sub)
    }
    // A refusal changes nothing.
    expect((await signInAs(viewer)).id).toMatchObject({ name: 'Vera Viewer', ...role('viewer') })
  })

  it('are signed in to by being chosen, and in no other way', async () => {
    const described = await describeAs(viewer, { name: 'Vera Viewer', email_verified: false, claims: role('viewer') })
    const ticket = await provider.admin(`/api/v1/users/${described.user_id}/sign-in-tickets`, { method: 'POST', body: JSON.stringify({ client_id: app.clientId }) })
    expect(ticket.status).toBe(403)

    // Only a test account can be chosen: not a person, not a key nobody has.
    const attempt = await provider.startLogin(app)
    expect(await provider.continueWithTestAccount(attempt, described.user_id)).toMatchObject({ kind: 'rejected', status: 404 })
    expect(await provider.continueWithTestAccount(attempt, 'nobody')).toMatchObject({ kind: 'rejected', status: 404 })
  })

  it('cannot change themselves, being shared by whoever chooses them', async () => {
    const { tokens } = await signInAs(viewer)
    const own = async (method: string, path: string, body?: object) => {
      const res = await fetch(`${config.api}${path}`, {
        method,
        headers: { Authorization: `Bearer ${tokens.access_token}`, 'Content-Type': 'application/json' },
        body: body && JSON.stringify(body),
      })
      await conform(method, path, res.clone())
      return { status: res.status, code: ((await res.json()) as { code?: string }).code }
    }
    const refused = { status: 403, code: 'test_account_not_allowed' }
    if (await provider.offers('mfa')) expect(await own('POST', '/api/v1/users/mfa/setup')).toEqual(refused)
    expect(await own('POST', '/api/v1/users/password', { new_password: 'A-shared-pass-1!' })).toEqual(refused)
    if (await provider.offers('account_deletion')) expect(await own('DELETE', '/api/v1/profile/me', {})).toEqual(refused)
    expect((await signInAs(viewer)).id).toMatchObject({ name: 'Vera Viewer', ...role('viewer') })
  })

  it('are gone when deleted', async () => {
    const key = `gone-${run}`
    await describeAs(key, { name: 'Gone' })
    const { browser } = await signInAs(key)
    const deleted = await provider.admin(`/api/v1/test-accounts/${key}`, { method: 'DELETE', headers: { 'X-Tenant-ID': tenant } })
    await conform('DELETE', template, deleted.clone())
    expect(deleted.status).toBe(204)
    const listed = await provider.admin('/api/v1/test-accounts', { headers: { 'X-Tenant-ID': tenant } })
    await conform('GET', '/api/v1/test-accounts', listed.clone())
    expect(((await listed.json()) as { test_accounts: TestAccount[] }).test_accounts.map((a) => a.key)).not.toContain(key)
    expect(await provider.isSignedIn(browser, app)).toBe(false)
  })
})

describe.skipIf(offered)('an installation without test accounts', () => {
  it('has nothing of them', async () => {
    const tenant = await provider.tenantId()
    expect((await provider.admin('/api/v1/test-accounts', { headers: { 'X-Tenant-ID': tenant } })).status).toBe(404)
    const app = await provider.createPublicClient()
    try {
      const attempt = await provider.startLogin(app)
      const form = await attempt.browser.fetch(provider.loginFlowUrl(attempt.flow))
      expect(await form.json()).not.toHaveProperty('test_accounts')
      // Not served at all, so there is no contract to hold the answer to.
      const chosen = await fetch(provider.loginFlowUrl(attempt.flow, '/test-account'), { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: '{"key":"viewer"}' })
      expect(chosen.status).toBe(404)
    } finally {
      await provider.deleteClient(app)
    }
  })
})
