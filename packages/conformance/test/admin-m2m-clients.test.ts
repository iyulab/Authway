import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

type M2MClient = {
  id: string
  client_id: string
  name: string
  token_endpoint_auth_method: string
  audience: string[]
  scopes: string[]
  metadata: Record<string, unknown>
  issued_by: string | null
  expires_at: string | null
  revoked_at: string | null
}
type Credentials = { client_id: string; client_secret: string }
type Issued = { client: M2MClient; credentials: Credentials }

const API_A = 'https://a.conformance.example.test'
const API_B = 'https://b.conformance.example.test'
const code = async (res: Response) => ((await res.json()) as { code: string }).code

// The admin API as an administrator acting in one named tenant.
const adminIn = (tenantId: string, path: string, init: RequestInit = {}) =>
  fetch(`${config.api}${path}`, {
    ...init,
    headers: { Authorization: `Bearer ${config.adminKey}`, 'X-Tenant-ID': tenantId, 'Content-Type': 'application/json' },
  })

// A product's backend issues, lists and revokes the machine-to-machine clients
// of its own tenant with a service credential — within what an administrator
// registered for the tenant, and never beyond it.
describe.skipIf(!(await provider.offers('m2m_clients')))('a service credential issues machine-to-machine clients for its tenant’s own APIs', () => {
  let tenant: string
  let stranger: string
  let credential: string
  let withoutScope: string
  let strangerCredential: string
  // The resource server that asks whether a token is good: a confidential client of the tenant.
  let resourceServer: { id: string; credentials: Credentials }
  // The client the first scenario issued, for API_A.
  let first: Credentials
  const created: string[] = []
  const tenants: string[] = []

  async function newTenant(): Promise<string> {
    const res = await provider.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance m2m clients', slug: `conformance-${randomToken(4).toLowerCase()}` }),
    })
    expect(res.status).toBe(201)
    const id = ((await res.json()) as { id: string }).id
    tenants.push(id)
    return id
  }

  const serviceCredentials: { tenant: string; id: string }[] = []
  async function bearer(tenantId: string, scopes: string[]): Promise<string> {
    const res = await provider.admin(`/api/v1/tenants/${tenantId}/service-clients`, {
      method: 'POST',
      body: JSON.stringify({ name: `conformance-m2m-${randomToken(4)}`, scopes }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    const { service_client: svc, credentials } = (await res.json()) as { service_client: { id: string }; credentials: Credentials }
    serviceCredentials.push({ tenant: tenantId, id: svc.id })
    const granted = await clientToken(credentials)
    expect(granted.status).toBe(200)
    return ((await granted.json()) as { access_token: string }).access_token
  }

  const as = (token: string, path: string, init: RequestInit = {}) => {
    const headers = new Headers(init.headers)
    headers.set('Authorization', `Bearer ${token}`)
    if (init.body) headers.set('Content-Type', 'application/json')
    return fetch(`${config.api}${path}`, { ...init, headers })
  }
  const issue = (token: string, body: unknown) => as(token, '/api/v1/m2m-clients', { method: 'POST', body: JSON.stringify(body) })
  const listAll = async (token: string) => (await (await as(token, '/api/v1/m2m-clients?limit=100')).json()) as { clients: M2MClient[]; total: number }

  async function clientToken(c: Credentials, how: 'body' | 'basic' = 'body', extra: [string, string][] = []): Promise<Response> {
    const { token_endpoint } = await provider.discovery()
    const encoded = (v: string) => new URLSearchParams({ v }).toString().slice(2)
    return fetch(token_endpoint, {
      method: 'POST',
      headers: {
        'Content-Type': 'application/x-www-form-urlencoded',
        ...(how === 'basic' ? { Authorization: `Basic ${btoa(`${encoded(c.client_id)}:${encoded(c.client_secret)}`)}` } : {}),
      },
      body: new URLSearchParams([
        ...Object.entries(
          how === 'basic' ? { grant_type: 'client_credentials' } : { grant_type: 'client_credentials', client_id: c.client_id, client_secret: c.client_secret },
        ),
        ...extra,
      ]),
    })
  }

  // What a resource server asks to know whether a token is still good.
  async function introspect(token: string, by: Credentials = resourceServer.credentials): Promise<Record<string, unknown>> {
    const res = await fetch(`${config.api}/api/v1/oauth2/introspect`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams({ token, client_id: by.client_id, client_secret: by.client_secret }),
    })
    expect(res.status, await res.clone().text()).toBe(200)
    return (await res.json()) as Record<string, unknown>
  }

  const policy = (tenantId: string, resources: { audience: string; scopes: string[] }[], maxClients: number | null = 3) =>
    provider.admin(`/api/v1/tenants/${tenantId}/m2m-policy`, {
      method: 'PUT',
      body: JSON.stringify({ resources, max_clients: maxClients, max_lifetime_seconds: null }),
    })

  beforeAll(async () => {
    tenant = await newTenant()
    stranger = await newTenant()
    const set = await policy(tenant, [
      { audience: API_A, scopes: ['a.read', 'shared'] },
      { audience: API_B, scopes: ['b.read', 'shared'] },
    ])
    expect(set.status, await set.clone().text()).toBe(200)
    credential = await bearer(tenant, ['admin.m2m-clients:write'])
    withoutScope = await bearer(tenant, ['admin.clients:write'])
    strangerCredential = await bearer(stranger, ['admin.m2m-clients:write'])

    const rs = await adminIn(tenant, '/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({ tenant_id: tenant, name: `conformance-m2m-rs-${randomToken(4)}`, public: false, grant_types: ['client_credentials'], scopes: ['openid'] }),
    })
    expect(rs.status, await rs.clone().text()).toBe(201)
    const made = (await rs.json()) as { client: { id: string; client_id: string }; credentials: { client_secret: string } }
    resourceServer = { id: made.client.id, credentials: { client_id: made.client.client_id, client_secret: made.credentials.client_secret } }
  })

  afterAll(async () => {
    for (const id of created) await as(credential, `/api/v1/m2m-clients/${id}`, { method: 'DELETE' })
    if (resourceServer) await adminIn(tenant, `/api/v1/clients/${resourceServer.id}`, { method: 'DELETE' })
    for (const s of serviceCredentials) await provider.admin(`/api/v1/tenants/${s.tenant}/service-clients/${s.id}`, { method: 'DELETE' })
    for (const id of tenants) await provider.admin(`/api/v1/tenants/${id}`, { method: 'DELETE' })
  })

  it('issues a client that gets a token for the API it was issued for, carrying its metadata', async () => {
    const res = await issue(credential, { name: 'workspace key', audience: [API_A], scopes: ['a.read'], metadata: { workspace_id: 'w-1', layer: 2 } })
    await conform('POST', '/api/v1/m2m-clients', res.clone())
    expect(res.status, await res.clone().text()).toBe(201)
    const issued = (await res.json()) as Issued
    created.push(issued.client.id)
    first = issued.credentials
    expect(issued.client.client_id).toBe(issued.credentials.client_id)
    expect(issued.client.issued_by).not.toBeNull()
    expect(issued.client.audience).toEqual([API_A])
    expect(issued.credentials.client_secret.length).toBeGreaterThan(0)

    const token = await clientToken(issued.credentials)
    expect(token.status, await token.clone().text()).toBe(200)
    const answer = await introspect(((await token.json()) as { access_token: string }).access_token)
    expect(answer.active).toBe(true)
    expect(answer.sub).toBe(issued.credentials.client_id)
    expect(answer.aud).toEqual([API_A])
    expect(answer.scope).toBe('a.read')
    expect(answer.tenant_id).toBe(tenant)
    expect(answer.ext).toEqual({ workspace_id: 'w-1', layer: 2 })
  })

  it('refuses what the tenant did not allow, and leaves nothing behind', async () => {
    const before = (await listAll(credential)).total
    for (const body of [
      { name: 'k', audience: ['https://unregistered.example.test'] },
      { name: 'k', audience: [API_A], scopes: ['b.read'] },
      { name: 'k', audience: [API_A, API_B], scopes: ['a.read'] },
    ]) {
      const res = await issue(credential, body)
      await conform('POST', '/api/v1/m2m-clients', res.clone())
      expect(res.status, JSON.stringify(body)).toBe(403)
      expect(await code(res)).toBe('not_allowed')
    }
    const malformed = await issue(credential, { name: 'k', audience: [API_A], metadata: { tenant_id: 'someone-else' } })
    expect(malformed.status).toBe(400)
    expect((await listAll(credential)).total).toBe(before)
  })

  // A client that puts /oauth2/token behind the issuer instead of reading
  // discovery: the same endpoint, or none — never a token for nobody.
  it('answers at the issuer’s own token path as at the endpoint discovery names, or refuses', async () => {
    const named = (await provider.discovery()).token_endpoint
    const guessed = `${config.issuer.replace(/\/$/, '')}/oauth2/token`
    for (const audience of [[], [['audience', '']]] as [string, string][][]) {
      for (const endpoint of [named, guessed]) {
        const body = new URLSearchParams([['grant_type', 'client_credentials'], ...Object.entries(first), ...audience])
        const res = await fetch(endpoint, { method: 'POST', body })
        if (endpoint === guessed && res.status >= 400 && res.status < 500) continue
        expect(res.status, await res.clone().text()).toBe(200)
        expect((await introspect(((await res.json()) as { access_token: string }).access_token)).aud).toEqual([API_A])
      }
    }
  })

  it('gives a scope only when every audience named allows it', async () => {
    const res = await issue(credential, { name: 'both', audience: [API_A, API_B], scopes: ['shared'] })
    expect(res.status, await res.clone().text()).toBe(201)
    created.push(((await res.json()) as Issued).client.id)
  })

  it('holds the tenant to the number of clients it may have', async () => {
    // Two exist; the limit is three.
    const third = await issue(credential, { name: 'third', audience: [API_A] })
    expect(third.status, await third.clone().text()).toBe(201)
    created.push(((await third.json()) as Issued).client.id)
    const fourth = await issue(credential, { name: 'fourth', audience: [API_A] })
    await conform('POST', '/api/v1/m2m-clients', fourth.clone())
    expect(fourth.status).toBe(409)
    expect(await code(fourth)).toBe('m2m_client_limit')
  })

  it('lists them without a secret, keeps another tenant’s apart, and does not let a credential without the scope in', async () => {
    const listed = await as(credential, '/api/v1/m2m-clients')
    await conform('GET', '/api/v1/m2m-clients', listed.clone())
    const page = (await listed.json()) as { clients: M2MClient[]; total: number }
    expect(page.total).toBe(3)
    expect(JSON.stringify(page)).not.toContain('"client_secret"')

    const theirs = await listAll(strangerCredential)
    expect(theirs.total).toBe(0)
    const one = await as(strangerCredential, `/api/v1/m2m-clients/${page.clients[0].id}`)
    await conform('GET', '/api/v1/m2m-clients/{id}', one.clone())
    expect(one.status).toBe(404)
    expect((await as(strangerCredential, `/api/v1/m2m-clients/${page.clients[0].id}`, { method: 'DELETE' })).status).toBe(404)

    const refused = await as(withoutScope, '/api/v1/m2m-clients')
    expect(refused.status).toBe(403)
    expect(await code(refused)).toBe('insufficient_scope')
  })

  it('ends a revoked client at once — it gets no new token and the ones it holds stop being good', async () => {
    const issued = (await (await as(credential, '/api/v1/m2m-clients')).json()) as { clients: M2MClient[] }
    const victim = issued.clients.find((c) => c.name === 'workspace key')!
    // Its secret is not listed, so issue one more to hold a token of: revoke one to make room.
    const spare = issued.clients.find((c) => c.name === 'third')!
    expect((await as(credential, `/api/v1/m2m-clients/${spare.id}`, { method: 'DELETE' })).status).toBe(204)
    created.splice(created.indexOf(spare.id), 1)

    const fresh = (await (await issue(credential, { name: 'short lived', audience: [API_A], scopes: ['a.read'] })).json()) as Issued
    created.push(fresh.client.id)
    const held = ((await (await clientToken(fresh.credentials)).json()) as { access_token: string }).access_token
    expect((await introspect(held)).active).toBe(true)

    const revoked = await as(credential, `/api/v1/m2m-clients/${fresh.client.id}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/m2m-clients/{id}', revoked.clone())
    expect(revoked.status).toBe(204)
    expect((await as(credential, `/api/v1/m2m-clients/${fresh.client.id}`, { method: 'DELETE' })).status).toBe(204)
    created.splice(created.indexOf(fresh.client.id), 1)

    expect((await clientToken(fresh.credentials)).status).toBeGreaterThanOrEqual(400)
    expect((await introspect(held)).active).toBe(false)
    const read = (await (await as(credential, `/api/v1/m2m-clients/${fresh.client.id}`)).json()) as M2MClient
    expect(read.revoked_at).not.toBeNull()
    expect(victim.revoked_at).toBeNull()
  })

  it('ends the clients a narrowed registration no longer covers, at their next token and introspection', async () => {
    const own = await newTenant()
    const ownCredential = await bearer(own, ['admin.m2m-clients:write'])
    expect((await policy(own, [{ audience: API_A, scopes: ['a.read'] }, { audience: API_B, scopes: ['b.read'] }])).status).toBe(200)
    const issued = (await (await issue(ownCredential, { name: 'narrowed', audience: [API_B], scopes: ['b.read'] })).json()) as Issued
    const held = ((await (await clientToken(issued.credentials)).json()) as { access_token: string }).access_token
    // The introspecting resource server belongs to the other tenant here, so ask as that tenant's:
    // narrowing is checked on the tenant that owns the client.
    const rs = await adminIn(own, '/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({ tenant_id: own, name: `conformance-m2m-rs2-${randomToken(4)}`, public: false, grant_types: ['client_credentials'], scopes: ['openid'] }),
    })
    const made = (await rs.json()) as { client: { id: string; client_id: string }; credentials: { client_secret: string } }
    const ask = async (token: string) =>
      ((await (await fetch(`${config.api}/api/v1/oauth2/introspect`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
        body: new URLSearchParams({ token, client_id: made.client.client_id, client_secret: made.credentials.client_secret }),
      })).json()) as { active: boolean }).active
    try {
      expect(await ask(held)).toBe(true)
      expect((await policy(own, [{ audience: API_A, scopes: ['a.read'] }])).status).toBe(200)
      expect(await ask(held)).toBe(false)
      expect((await clientToken(issued.credentials)).status).toBeGreaterThanOrEqual(400)
    } finally {
      await as(ownCredential, `/api/v1/m2m-clients/${issued.client.id}`, { method: 'DELETE' })
      await adminIn(own, `/api/v1/clients/${made.client.id}`, { method: 'DELETE' })
    }
  })

  it('lets an administrator issue for a tenant they name, and a tenant is not deleted while a client of it stands', async () => {
    const guarded = await newTenant()
    expect((await policy(guarded, [{ audience: API_A, scopes: [] }], null)).status).toBe(200)
    const res = await adminIn(guarded, '/api/v1/m2m-clients', {
      method: 'POST',
      body: JSON.stringify({ name: 'by an administrator', audience: [API_A] }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    const issued = (await res.json()) as Issued
    expect(issued.client.issued_by).toBeNull()

    const blocked = await provider.admin(`/api/v1/tenants/${guarded}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/tenants/{id}', blocked.clone())
    expect(blocked.status).toBe(409)
    expect(await code(blocked)).toBe('tenant_has_m2m_clients')

    const revoked = await adminIn(guarded, `/api/v1/m2m-clients/${issued.client.id}`, { method: 'DELETE' })
    expect(revoked.status).toBe(204)
    expect((await provider.admin(`/api/v1/tenants/${guarded}`, { method: 'DELETE' })).status).toBe(204)
    tenants.splice(tenants.indexOf(guarded), 1)
  })

  it('issues a client that sends its secret as HTTP Basic, and refuses it the body', async () => {
    const res = await issue(credential, { name: 'basic key', audience: [API_A], scopes: ['a.read'], token_endpoint_auth_method: 'client_secret_basic' })
    await conform('POST', '/api/v1/m2m-clients', res.clone())
    expect(res.status, await res.clone().text()).toBe(201)
    const issued = (await res.json()) as Issued
    created.push(issued.client.id)
    expect(issued.client.token_endpoint_auth_method).toBe('client_secret_basic')

    const basic = await clientToken(issued.credentials, 'basic')
    expect(basic.status, await basic.clone().text()).toBe(200)
    expect((await introspect(((await basic.json()) as { access_token: string }).access_token)).active).toBe(true)
    expect((await clientToken(issued.credentials)).status).toBe(401)

    const refused = await issue(credential, { name: 'jwt key', audience: [API_A], token_endpoint_auth_method: 'private_key_jwt' })
    expect(refused.status).toBe(400)
  })

  // RFC 8707: the client names which of its APIs the token is for; the scopes
  // it was issued with still come with it when it names none.
  it('issues a token for the one API a resource indicator names, with the scopes the client was issued', async () => {
    // A tenant of its own: the scenarios above hold theirs at its limit.
    const own = await newTenant()
    const set = await policy(own, [
      { audience: API_A, scopes: ['shared'] },
      { audience: API_B, scopes: ['shared'] },
    ])
    expect(set.status, await set.clone().text()).toBe(200)
    const ownCredential = await bearer(own, ['admin.m2m-clients:write'])
    // A resource server asks about the tokens of its own tenant only.
    const rs = await adminIn(own, '/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({ tenant_id: own, name: `conformance-m2m-rs-${randomToken(4)}`, public: false, grant_types: ['client_credentials'], scopes: ['openid'] }),
    })
    expect(rs.status, await rs.clone().text()).toBe(201)
    const ownServer = (await rs.json()) as { client: { id: string; client_id: string }; credentials: { client_secret: string } }
    const ownServerCredentials = { client_id: ownServer.client.client_id, client_secret: ownServer.credentials.client_secret }
    const res = await issue(ownCredential, { name: 'two apis', audience: [API_A, API_B], scopes: ['shared'] })
    expect(res.status, await res.clone().text()).toBe(201)
    const issued = (await res.json()) as Issued

    const token = await clientToken(issued.credentials, 'body', [['resource', API_B]])
    expect(token.status, await token.clone().text()).toBe(200)
    const answer = await introspect(((await token.json()) as { access_token: string }).access_token, ownServerCredentials)
    expect(answer.active).toBe(true)
    expect(answer.aud).toEqual([API_B])
    expect(answer.scope).toBe('shared')

    const refused = await clientToken(issued.credentials, 'body', [['resource', 'https://unregistered.example.test']])
    expect(refused.status).toBe(400)
    expect(((await refused.json()) as { error: string }).error).toBe('invalid_target')
    const revoked = await as(ownCredential, `/api/v1/m2m-clients/${issued.client.id}`, { method: 'DELETE' })
    expect(revoked.status, await revoked.clone().text()).toBe(204)
    expect((await adminIn(own, `/api/v1/clients/${ownServer.client.id}`, { method: 'DELETE' })).status).toBeLessThan(300)
  })
})
