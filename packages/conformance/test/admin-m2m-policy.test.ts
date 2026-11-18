import { afterAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

type Policy = {
  resources: { audience: string; scopes: string[] }[]
  max_clients: number | null
  max_lifetime_seconds: number | null
}

const code = async (res: Response) => ((await res.json()) as { code: string }).code

// What a tenant allows its service credential to issue as machine-to-machine
// clients is set by an administrator, as one document: the APIs it may name
// with the scopes on each, and the limits.
describe.skipIf(!(await provider.offers('multi_tenant')))('admin API: what a tenant allows to be issued as machine-to-machine clients', () => {
  let tenant: string | undefined
  let other: string | undefined

  afterAll(async () => {
    for (const id of [tenant, other]) if (id) await provider.admin(`/api/v1/tenants/${id}`, { method: 'DELETE' })
  })

  async function create(): Promise<string> {
    const res = await provider.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance m2m tenant', slug: `conformance-${randomToken(4).toLowerCase()}` }),
    })
    expect(res.status).toBe(201)
    return ((await res.json()) as { id: string }).id
  }

  const put = (id: string, body: unknown) => provider.admin(`/api/v1/tenants/${id}/m2m-policy`, { method: 'PUT', body: JSON.stringify(body) })

  it('allows nothing until the tenant registers something', async () => {
    tenant = await create()
    const res = await provider.admin(`/api/v1/tenants/${tenant}/m2m-policy`)
    await conform('GET', '/api/v1/tenants/{id}/m2m-policy', res.clone())
    expect(res.status).toBe(200)
    expect((await res.json()) as Policy).toEqual({ resources: [], max_clients: null, max_lifetime_seconds: null })
  })

  it('keeps what was set, and replaces the whole document', async () => {
    const first: Policy = {
      resources: [
        { audience: 'https://api.example.test/law', scopes: ['law.read', 'law.write'] },
        { audience: 'https://api.example.test/models', scopes: [] },
      ],
      max_clients: 500,
      max_lifetime_seconds: 86400,
    }
    const set = await put(tenant!, first)
    await conform('PUT', '/api/v1/tenants/{id}/m2m-policy', set.clone())
    expect(set.status, await set.clone().text()).toBe(200)
    expect((await set.json()) as Policy).toEqual(first)

    const read = await provider.admin(`/api/v1/tenants/${tenant}/m2m-policy`)
    expect((await read.json()) as Policy).toEqual(first)

    // An API left out stops being allowed; a limit left null goes back to the default.
    const second: Policy = { resources: [{ audience: 'https://api.example.test/models', scopes: ['m.use'] }], max_clients: null, max_lifetime_seconds: null }
    const replaced = await put(tenant!, second)
    expect(replaced.status).toBe(200)
    expect((await replaced.json()) as Policy).toEqual(second)
  })

  it('refuses a document it cannot allow, and keeps what was there', async () => {
    const before = await (await provider.admin(`/api/v1/tenants/${tenant}/m2m-policy`)).text()
    for (const body of [
      { resources: [{ audience: 'has space', scopes: [] }], max_clients: null, max_lifetime_seconds: null },
      { resources: [{ audience: 'a', scopes: [] }, { audience: 'a', scopes: [] }], max_clients: null, max_lifetime_seconds: null },
      { resources: [{ audience: 'a', scopes: ['two words'] }], max_clients: null, max_lifetime_seconds: null },
      { resources: [], max_clients: 0, max_lifetime_seconds: null },
      { resources: [], max_clients: null, max_lifetime_seconds: 10 },
    ]) {
      const res = await put(tenant!, body)
      await conform('PUT', '/api/v1/tenants/{id}/m2m-policy', res.clone())
      expect(res.status, JSON.stringify(body)).toBe(400)
      expect(await code(res)).toBe('invalid_request')
    }
    expect(await (await provider.admin(`/api/v1/tenants/${tenant}/m2m-policy`)).text()).toBe(before)
  })

  it('keeps one tenant’s registration apart from another’s, even for the same audience', async () => {
    other = await create()
    const mine = await put(tenant!, { resources: [{ audience: 'https://shared.example.test', scopes: ['a'] }], max_clients: null, max_lifetime_seconds: null })
    expect(mine.status).toBe(200)
    const theirs = await put(other, { resources: [{ audience: 'https://shared.example.test', scopes: ['b'] }], max_clients: null, max_lifetime_seconds: null })
    expect(theirs.status).toBe(200)
    const read = (await (await provider.admin(`/api/v1/tenants/${tenant}/m2m-policy`)).json()) as Policy
    expect(read.resources).toEqual([{ audience: 'https://shared.example.test', scopes: ['a'] }])
  })

  it('answers a tenant that does not exist as not found', async () => {
    const missing = '00000000-0000-4000-8000-000000000000'
    const get = await provider.admin(`/api/v1/tenants/${missing}/m2m-policy`)
    await conform('GET', '/api/v1/tenants/{id}/m2m-policy', get.clone())
    expect(get.status).toBe(404)
    const set = await put(missing, { resources: [], max_clients: null, max_lifetime_seconds: null })
    expect(set.status).toBe(404)
  })

  it('is not something the service credential it limits can change or read', async () => {
    const issued = await provider.admin(`/api/v1/tenants/${tenant}/service-clients`, {
      method: 'POST',
      body: JSON.stringify({ name: 'conformance-m2m-policy', scopes: ['admin.clients:write'] }),
    })
    expect(issued.status, await issued.clone().text()).toBe(201)
    const { credentials } = (await issued.json()) as { credentials: { client_id: string; client_secret: string } }
    const { token_endpoint } = await provider.discovery()
    const granted = await fetch(token_endpoint, {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams({ grant_type: 'client_credentials', client_id: credentials.client_id, client_secret: credentials.client_secret }),
    })
    expect(granted.status).toBe(200)
    const token = ((await granted.json()) as { access_token: string }).access_token

    const as = (method: string, body?: unknown) =>
      fetch(`${config.api}/api/v1/tenants/${tenant}/m2m-policy`, {
        method,
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
        body: body === undefined ? undefined : JSON.stringify(body),
      })
    const write = await as('PUT', { resources: [{ audience: 'https://escalate.example.test', scopes: ['everything'] }], max_clients: null, max_lifetime_seconds: null })
    expect([401, 403]).toContain(write.status)
    const read = await as('GET')
    expect([401, 403]).toContain(read.status)
    // …and the refused write changed nothing.
    const kept = (await (await provider.admin(`/api/v1/tenants/${tenant}/m2m-policy`)).json()) as Policy
    expect(kept.resources.map((r) => r.audience)).not.toContain('https://escalate.example.test')
  })
})
