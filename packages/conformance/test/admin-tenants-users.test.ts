import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider } from '../src/provider.js'

const provider = new Provider(loadConfig())

type Tenant = { id: string; name: string; slug: string; active?: boolean; settings?: { signup_mode?: string } }

const code = async (res: Response) => ((await res.json()) as { code: string }).code

describe.skipIf(!(await provider.offers('multi_tenant')))('admin API: managing tenants', () => {
  const slug = `conformance-${randomToken(4).toLowerCase()}`
  let tenant: Tenant | undefined

  afterAll(async () => {
    // Normally removed by the last scenario; this covers a failure before it.
    if (tenant) await provider.admin(`/api/v1/tenants/${tenant.id}`, { method: 'DELETE' })
  })

  it('creates a tenant and refuses a second one with the same slug', async () => {
    const create = () =>
      provider.admin('/api/v1/tenants', { method: 'POST', body: JSON.stringify({ name: 'Conformance tenant', slug }) })

    const res = await create()
    await conform('POST', '/api/v1/tenants', res)
    expect(res.status).toBe(201)
    tenant = (await res.json()) as Tenant
    expect(tenant.slug).toBe(slug)

    const again = await create()
    await conform('POST', '/api/v1/tenants', again)
    expect(again.status).toBe(409)
    expect(await code(again)).toBe('tenant_slug_taken')
  })

  it('returns what an update stored', async () => {
    const res = await provider.admin(`/api/v1/tenants/${tenant!.id}`, {
      method: 'PUT',
      body: JSON.stringify({ name: 'Conformance tenant renamed', settings: { signup_mode: 'open' } }),
    })
    await conform('PUT', '/api/v1/tenants/{id}', res)
    expect(res.status).toBe(200)

    const read = await provider.admin(`/api/v1/tenants/${tenant!.id}`)
    await conform('GET', '/api/v1/tenants/{id}', read)
    const stored = (await read.json()) as Tenant
    expect(stored.name).toBe('Conformance tenant renamed')
    expect(stored.settings?.signup_mode).toBe('open')
  })

  it('keeps no logo or color for a tenant: they are neither returned nor taken', async () => {
    // A tenant used to carry a logo and a primary color that no screen showed.
    // A body that still names them is not refused, and nothing is stored.
    const res = await provider.admin(`/api/v1/tenants/${tenant!.id}`, {
      method: 'PUT',
      body: JSON.stringify({ logo: 'https://cdn.example.test/logo.svg', primary_color: '#0A7F5A' }),
    })
    await conform('PUT', '/api/v1/tenants/{id}', res)
    expect(res.status).toBe(200)
    expect(await res.json()).not.toHaveProperty('logo')

    const read = await provider.admin(`/api/v1/tenants/${tenant!.id}`)
    const stored = (await read.json()) as Record<string, unknown>
    expect(stored).not.toHaveProperty('logo')
    expect(stored).not.toHaveProperty('primary_color')
    expect(stored.name).toBe('Conformance tenant renamed')
  })

  it('names a setting it refuses by its place in the body', async () => {
    const res = await provider.admin(`/api/v1/tenants/${tenant!.id}`, {
      method: 'PUT',
      body: JSON.stringify({ settings: { signup_mode: 'open', allowed_domains: ['example.test', 'not a domain'] } }),
    })
    await conform('PUT', '/api/v1/tenants/{id}', res)
    expect(res.status).toBe(400)
    expect(await res.json()).toMatchObject({ code: 'invalid_request', field: 'settings.allowed_domains' })
    // Settings that contradict each other are refused where they do.
    for (const [settings, field] of [
      [{ signup_mode: 'open', allowed_domains: ['example.test'] }, 'signup_mode'],
      [{ signup_mode: 'domains' }, 'allowed_domains'],
      [{ invite_scope: 'domains', allowed_domains: [] }, 'allowed_domains'],
      [{ signup_mode: 'invite_only' }, 'signup_mode'],
    ] as const) {
      const refused = await provider.admin(`/api/v1/tenants/${tenant!.id}`, { method: 'PUT', body: JSON.stringify({ settings }) })
      expect(refused.status, JSON.stringify(settings)).toBe(400)
      expect(await refused.json()).toMatchObject({ code: 'invalid_request', field: `settings.${field}` })
    }
  })

  it('deletes an empty tenant, after which it is not found', async () => {
    const res = await provider.admin(`/api/v1/tenants/${tenant!.id}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/tenants/{id}', res)
    expect(res.status).toBe(204)

    const gone = await provider.admin(`/api/v1/tenants/${tenant!.id}`)
    await conform('GET', '/api/v1/tenants/{id}', gone)
    expect(gone.status).toBe(404)
    expect(await code(gone)).toBe('not_found')
    tenant = undefined
  })

  it('protects the default tenant from being deactivated or deleted', async () => {
    const list = await provider.admin('/api/v1/tenants')
    const fallback = ((await list.json()) as Tenant[]).find((t) => t.slug === 'default')
    if (!fallback) return // a provider without a designated default tenant has nothing to protect

    const deactivate = await provider.admin(`/api/v1/tenants/${fallback.id}`, {
      method: 'PUT',
      body: JSON.stringify({ active: false }),
    })
    await conform('PUT', '/api/v1/tenants/{id}', deactivate)
    expect(deactivate.status).toBe(403)
    expect(await code(deactivate)).toBe('default_tenant_protected')

    const remove = await provider.admin(`/api/v1/tenants/${fallback.id}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/tenants/{id}', remove)
    expect(remove.status).toBe(403)
    expect(await code(remove)).toBe('default_tenant_protected')
  })
})

describe('admin API: managing users', () => {
  let userId: string

  beforeAll(async () => {
    const user = await provider.inviteAndAccept()
    const res = await provider.admin(`/api/v1/users?tenant_id=${await provider.tenantId()}&limit=100`)
    await conform('GET', '/api/v1/users', res)
    const { users } = (await res.json()) as { users: { id: string; email: string }[] }
    const found = users.find((u) => u.email === user.email)
    if (!found) throw new Error(`The invited user ${user.email} is not in the tenant's user list`)
    userId = found.id
  })

  afterAll(async () => {
    if (userId) await provider.deleteUser(userId)
  })

  it('reads and updates a user', async () => {
    const res = await provider.admin(`/api/v1/users/${userId}`, {
      method: 'PUT',
      body: JSON.stringify({ name: 'Conformance Renamed' }),
    })
    await conform('PUT', '/api/v1/users/{id}', res)
    expect(res.status).toBe(200)

    const read = await provider.admin(`/api/v1/users/${userId}`)
    await conform('GET', '/api/v1/users/{id}', read)
    expect(((await read.json()) as { user: { name: string } }).user.name).toBe('Conformance Renamed')
  })

  it('keeps the picture address a user is given', async () => {
    const res = await provider.admin(`/api/v1/users/${userId}`, {
      method: 'PUT',
      body: JSON.stringify({ avatar_url: 'https://cdn.example.test/avatars/conformance.png' }),
    })
    await conform('PUT', '/api/v1/users/{id}', res)
    expect(res.status).toBe(200)

    const read = await provider.admin(`/api/v1/users/${userId}`)
    const stored = ((await read.json()) as { user: { name: string; avatar_url: string } }).user
    expect(stored.avatar_url).toBe('https://cdn.example.test/avatars/conformance.png')
    expect(stored.name).toBe('Conformance Renamed')
  })

  it('answers 404 with a code for a user that does not exist', async () => {
    const res = await provider.admin(`/api/v1/users/${crypto.randomUUID()}`)
    await conform('GET', '/api/v1/users/{id}', res)
    expect(res.status).toBe(404)
    expect(await code(res)).toBe('not_found')
  })
})

// A tenant's service credential, and what keeps a tenant from being deleted:
// a tenant is deleted only once nothing that signs in to it is left.
describe.skipIf(!(await provider.offers('multi_tenant')))('admin API: service credentials and deleting a tenant that is not empty', () => {
  let tenant: Tenant | undefined

  afterAll(async () => {
    if (tenant) await provider.admin(`/api/v1/tenants/${tenant.id}`, { method: 'DELETE' })
  })

  it('issues, lists and revokes a service credential; the tenant is deleted only after', async () => {
    const created = await provider.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance guarded tenant', slug: `conformance-${randomToken(4).toLowerCase()}` }),
    })
    expect(created.status).toBe(201)
    tenant = (await created.json()) as Tenant
    const base = `/api/v1/tenants/${tenant.id}/service-clients`

    const refused = await provider.admin(base, { method: 'POST', body: JSON.stringify({ name: 'svc', scopes: ['admin.everything'] }) })
    await conform('POST', '/api/v1/tenants/{id}/service-clients', refused.clone())
    expect(refused.status).toBe(400)

    const issued = await provider.admin(base, { method: 'POST', body: JSON.stringify({ name: 'svc', scopes: ['admin.clients:write'] }) })
    await conform('POST', '/api/v1/tenants/{id}/service-clients', issued.clone())
    expect(issued.status, await issued.clone().text()).toBe(201)
    const { service_client: svc, credentials } = (await issued.json()) as { service_client: { id: string; hydra_client_id: string }; credentials: { client_id: string; client_secret: string } }
    expect(credentials.client_id).toBe(svc.hydra_client_id)
    expect(credentials.client_secret.length).toBeGreaterThan(0)

    const listed = await provider.admin(base)
    await conform('GET', '/api/v1/tenants/{id}/service-clients', listed.clone())
    const page = (await listed.json()) as { service_clients: { id: string }[] }
    expect(page.service_clients.map((s) => s.id)).toContain(svc.id)
    expect(JSON.stringify(page)).not.toContain(credentials.client_secret)

    const blocked = await provider.admin(`/api/v1/tenants/${tenant.id}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/tenants/{id}', blocked.clone())
    expect(blocked.status).toBe(409)
    expect(await code(blocked)).toBe('tenant_has_service_clients')

    const revoked = await provider.admin(`${base}/${svc.id}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/tenants/{id}/service-clients/{service_client_id}', revoked.clone())
    expect(revoked.status).toBe(200)
    const again = await provider.admin(`${base}/${svc.id}-not-a-uuid`, { method: 'DELETE' })
    expect(again.status).toBe(400)

    const removed = await provider.admin(`/api/v1/tenants/${tenant.id}`, { method: 'DELETE' })
    expect(removed.status).toBe(204)
    tenant = undefined
  })
})
