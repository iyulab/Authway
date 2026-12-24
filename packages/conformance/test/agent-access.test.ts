import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, REDIRECT_URI, type TestClient } from '../src/provider.js'

const provider = new Provider(loadConfig())
const { api } = provider.config
const PATH = '/api/v1/agent-access-requests'

interface Asked { request_secret: string; user_code: string; approve_url: string }
interface Credential { id: string; tenant_id: string; client_id: string; client_secret: string; permissions: string[]; expires_at: string }

// A person approves an agent once, and from then on it works by itself —
// inside what was approved, and nowhere else.
describe.skipIf(!(await provider.offers('agent_access')))('access an owner approves for an agent', () => {
  let tenant: string
  let restore: Record<string, unknown>
  let app: TestClient
  let person: string
  const credentials: string[] = []
  const users: string[] = []

  const post = (path: string, body: unknown) =>
    fetch(`${api}${path}`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })

  const ask = async (permissions: string[], days?: number): Promise<Asked> => {
    const res = await post(PATH, { name: 'Conformance agent', permissions, days })
    await conform('POST', PATH, res.clone())
    expect(res.status, await res.clone().text()).toBe(201)
    return (await res.json()) as Asked
  }
  const idOf = (asked: Asked) => new URL(asked.approve_url).pathname.split('/').pop()!
  const approve = async (asked: Asked, body: Record<string, unknown>) => {
    const res = await provider.admin(`${PATH}/${idOf(asked)}/approve`, { method: 'POST', body: JSON.stringify({ tenant_id: tenant, ...body }) })
    await conform('POST', `${PATH}/{id}/approve`, res.clone())
    return res
  }
  const collect = async (asked: Asked) => {
    const res = await post(`${PATH}/collect`, { request_secret: asked.request_secret })
    await conform('POST', `${PATH}/collect`, res.clone())
    expect(res.status, await res.clone().text()).toBe(200)
    return (await res.json()) as { status: string; credential?: Credential }
  }
  const agent = async (...permissions: string[]) => {
    const asked = await ask(permissions)
    expect((await approve(asked, { permissions, days: 1 })).status).toBe(200)
    const { credential } = await collect(asked)
    credentials.push(credential!.id)
    const { token_endpoint } = await provider.discovery()
    const res = await fetch(token_endpoint, {
      method: 'POST',
      body: new URLSearchParams({
        grant_type: 'client_credentials',
        client_id: credential!.client_id,
        client_secret: credential!.client_secret,
        scope: credential!.permissions.join(' '),
      }),
    })
    expect(res.status, await res.clone().text()).toBe(200)
    const { access_token } = (await res.json()) as { access_token: string }
    const call = (method: string, path: string, body?: unknown) =>
      fetch(`${api}${path}`, {
        method,
        headers: { Authorization: `Bearer ${access_token}`, 'Content-Type': 'application/json' },
        body: body === undefined ? undefined : JSON.stringify(body),
      })
    return { credential: credential!, call }
  }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    const shown = await provider.admin(`/api/v1/tenants/${tenant}`)
    restore = ((await shown.json()) as { settings?: Record<string, unknown> }).settings ?? {}
    app = await provider.createPublicClient({ skipConsent: true })
    const res = await provider.admin('/api/v1/users', { method: 'POST', body: JSON.stringify({ email: `conformance-${randomToken(6)}@example.test`, name: 'A person' }) })
    expect(res.status, await res.clone().text()).toBe(201)
    person = ((await res.json()) as { user: { id: string } }).user.id
    users.push(person)
  })

  afterAll(async () => {
    for (const id of credentials) await provider.admin(`/api/v1/tenants/${tenant}/service-clients/${id}`, { method: 'DELETE' })
    for (const id of users) await provider.deleteUser(id)
    await provider.admin(`/api/v1/tenants/${tenant}`, { method: 'PUT', body: JSON.stringify({ settings: restore }) })
    await provider.deleteClient(app)
  })

  it('waits for the person, gives at most what was asked, and is collected once', async () => {
    const asked = await ask(['agent.accounts', 'agent.clients'], 30)
    expect(await collect(asked)).toEqual({ status: 'waiting' })

    const shown = await provider.admin(`${PATH}/${idOf(asked)}`)
    await conform('GET', `${PATH}/{id}`, shown.clone())
    expect(await shown.json()).toMatchObject({ user_code: asked.user_code, name: 'Conformance agent', days: 30, status: 'waiting' })

    expect((await approve(asked, { permissions: ['agent.clients:all'], days: 30 })).status).toBe(400)
    expect((await approve(asked, { permissions: ['agent.clients'], days: 31 })).status).toBe(400)
    expect((await approve(asked, { permissions: ['agent.clients'], days: 7 })).status).toBe(200)
    const twice = await approve(asked, { permissions: ['agent.clients'], days: 7 })
    expect(twice.status).toBe(409)

    const both = await Promise.all([collect(asked), collect(asked)])
    expect(both.map((r) => r.status).sort()).toEqual(['approved', 'collected'])
    const { credential } = both.find((r) => r.credential)!
    credentials.push(credential!.id)
    expect(credential).toMatchObject({ tenant_id: tenant, permissions: ['agent.clients'] })
    const days = (Date.parse(credential!.expires_at) - Date.now()) / 86_400_000
    expect(days).toBeGreaterThan(6.9)
    expect(days).toBeLessThan(7.1)
  })

  it('gives nothing when it is refused, or to one who does not own the tenant', async () => {
    const asked = await ask(['agent.accounts'])
    expect((await post(`${PATH}/${idOf(asked)}/approve`, { tenant_id: tenant, permissions: ['agent.accounts'], days: 1 })).status).toBe(401)
    const res = await provider.admin(`${PATH}/${idOf(asked)}/refuse`, { method: 'POST' })
    await conform('POST', `${PATH}/{id}/refuse`, res.clone())
    expect(res.status).toBe(200)
    expect(await collect(asked)).toEqual({ status: 'refused' })
    expect((await approve(asked, { permissions: ['agent.accounts'], days: 1 })).status).toBe(409)
  })

  it('runs accounts a program operates from sign-up to sign-in, and does not reach a person', async () => {
    const { call } = await agent('agent.accounts')
    const made = await call('POST', '/api/v1/users', { email: `conformance-${randomToken(6)}@example.test`, name: 'Made by an agent', account_kind: 'automation' })
    expect(made.status, await made.clone().text()).toBe(201)
    const { id } = ((await made.json()) as { user: { id: string } }).user
    users.push(id)
    expect((await call('PATCH', `/api/v1/users/${id}/claims`, { claims: { plan: 'trial' } })).status).toBe(200)
    expect((await call('POST', `/api/v1/users/${id}/sign-in-tickets`, { client_id: app.clientId })).status).toBe(201)

    const listed = (await (await call('GET', '/api/v1/users?limit=100')).json()) as { users: { id: string; account_kind: string }[] }
    expect(listed.users.map((u) => u.id)).toContain(id)
    expect(listed.users.every((u) => u.account_kind === 'automation')).toBe(true)

    expect((await call('POST', '/api/v1/users', { email: `conformance-${randomToken(6)}@example.test`, name: 'A person', account_kind: 'person' })).status).toBe(403)
    for (const [method, path, body] of [
      ['GET', `/api/v1/users/${person}`],
      ['PUT', `/api/v1/users/${person}`, { active: false }],
      ['DELETE', `/api/v1/users/${person}`],
      ['GET', `/api/v1/users/${person}/claims`],
      ['PATCH', `/api/v1/users/${person}/claims`, { claims: { plan: 'x' } }],
      ['GET', `/api/v1/users/${person}/groups`],
      ['PUT', `/api/v1/groups/${tenant}/members/${person}`],
      ['POST', `/api/v1/users/${person}/sign-in-tickets`, { client_id: app.clientId }],
    ] as [string, string, unknown?][]) {
      expect((await call(method, path, body)).status, `${method} ${path}`).toBe(404)
    }
    // And nothing it was not given.
    for (const [method, path, body] of [
      ['POST', '/api/v1/clients', { name: 'x', redirect_uris: [REDIRECT_URI] }],
      ['GET', '/api/v1/clients'],
      ['POST', '/api/v1/users/search', { email: 'a@example.test' }],
      ['POST', '/api/v1/groups', { name: 'x' }],
      ['GET', '/api/v1/tenants'],
      ['PUT', `/api/v1/tenants/${tenant}`, { settings: {} }],
      ['POST', `/api/v1/tenants/${tenant}/service-clients`, { name: 'x', scopes: ['admin.users:write'] }],
      ['GET', '/api/v1/audit/logs'],
    ] as [string, string, unknown?][]) {
      expect((await call(method, path, body)).status, `${method} ${path}`).toSatisfy((s: number) => s === 401 || s === 403 || s === 404)
    }
    expect((await call('DELETE', `/api/v1/users/${id}`)).status).toBeLessThan(300)
  })

  it('registers applications and changes only those, unless it may change all', async () => {
    const own = await agent('agent.clients')
    const made = await own.call('POST', '/api/v1/clients', { name: 'Made by an agent', redirect_uris: [REDIRECT_URI], allowed_origins: [new URL(REDIRECT_URI).origin], public: true, grant_types: ['authorization_code'], scopes: ['openid'], access_token_strategy: 'jwt' })
    expect(made.status, await made.clone().text()).toBe(201)
    const { client } = (await made.json()) as { client: { id: string; access_token_strategy?: string } }
    expect(client.access_token_strategy).toBe('jwt')
    const listed = (await (await own.call('GET', '/api/v1/clients')).json()) as { clients: { id: string }[] }
    expect(listed.clients.map((c) => c.id)).toEqual([client.id])
    const renamed = await own.call('PUT', `/api/v1/clients/${client.id}`, { name: 'Renamed', skip_consent: true })
    expect(renamed.status, await renamed.clone().text()).toBe(200)
    expect(((await renamed.json()) as { client: { name: string; skip_consent: boolean } }).client).toMatchObject({ name: 'Renamed', skip_consent: false })
    expect((await own.call('PUT', `/api/v1/clients/${client.id}`, { audience: ['https://not-known.example'] })).status).toBe(400)
    for (const method of ['GET', 'PUT', 'DELETE']) {
      expect((await own.call(method, `/api/v1/clients/${app.id}`, method === 'PUT' ? { name: 'x' } : undefined)).status, method).toBe(404)
    }

    const all = await agent('agent.clients:all')
    expect((await all.call('PUT', `/api/v1/clients/${app.id}`, { description: 'By an agent' })).status).toBe(200)
    // Where its people's sign-ins go is not an agent's to change, but for the machine they are made on.
    const elsewhere = 'https://elsewhere.example/callback'
    expect((await all.call('PUT', `/api/v1/clients/${app.id}`, { redirect_uris: [REDIRECT_URI, elsewhere] })).status).toBe(403)
    expect((await all.call('PUT', `/api/v1/clients/${app.id}`, { grant_types: ['authorization_code'] })).status).toBe(403)
    expect((await all.call('PUT', `/api/v1/clients/${app.id}`, { access_token_strategy: 'opaque' })).status).toBe(403)
    const shown = ((await (await all.call('GET', `/api/v1/clients/${app.id}`)).json()) as { client: { redirect_uris: string[] } }).client
    const local = await all.call('PUT', `/api/v1/clients/${app.id}`, { redirect_uris: [...shown.redirect_uris, 'http://localhost:5999/callback'] })
    expect(local.status, await local.clone().text()).toBe(200)
    expect((await all.call('DELETE', `/api/v1/clients/${app.id}`)).status).toBe(403)
    expect((await all.call('POST', `/api/v1/clients/${app.id}/regenerate-secret`)).status).toBe(403)
    expect((await own.call('DELETE', `/api/v1/clients/${client.id}`)).status).toBeLessThan(300)
  })

  it('ends the moment it is revoked', async () => {
    const { credential, call } = await agent('agent.accounts')
    expect((await call('GET', '/api/v1/users')).status).toBe(200)
    expect((await provider.admin(`/api/v1/tenants/${tenant}/service-clients/${credential.id}`, { method: 'DELETE' })).status).toBe(200)
    expect((await call('GET', '/api/v1/users')).status).toBe(401)
  })

  it('takes with it what its accounts were signed in to', async () => {
    const scopes = ['openid', 'offline_access']
    const lasting = await provider.createPublicClient({ skipConsent: true, scopes })
    const { credential, call } = await agent('agent.accounts')
    const made = await call('POST', '/api/v1/users', { email: `conformance-${randomToken(6)}@example.test`, name: 'Made by an agent', account_kind: 'automation' })
    const { id } = ((await made.json()) as { user: { id: string } }).user
    users.push(id)
    try {
      const issued = await call('POST', `/api/v1/users/${id}/sign-in-tickets`, { client_id: lasting.clientId })
      const { ticket } = (await issued.json()) as { ticket: string }
      const outcome = await provider.continueWithTicket(await provider.startLogin(lasting, scopes), ticket)
      if (outcome.kind !== 'code') throw new Error(`signed in with ${outcome.kind}`)
      const again = await provider.refresh(lasting, outcome.tokens.refresh_token!)
      expect(again.status, JSON.stringify(again)).toBe(200)
      await provider.admin(`/api/v1/tenants/${tenant}/service-clients/${credential.id}`, { method: 'DELETE' })
      expect((await provider.refresh(lasting, again.tokens!.refresh_token!)).status).toBeGreaterThanOrEqual(400)
    } finally {
      await provider.deleteClient(lasting)
    }
  })
})
