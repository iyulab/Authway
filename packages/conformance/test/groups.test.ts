import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)
// Where there are service credentials a backend keeps the groups; elsewhere the administrator key does.
const hasCredentials = await provider.offers('multi_tenant')
const hasClaims = await provider.offers('custom_claims')
const hasWebhooks = await provider.offers('webhooks')

interface Group { id: string; name: string; description: string; member_count: number }
interface Member { id: string; email?: string; added_at: string }

const claimsOf = (jwt: string): Record<string, unknown> =>
  JSON.parse(Buffer.from(jwt.split('.')[1]!, 'base64url').toString('utf8')) as Record<string, unknown>

// Two applications of one tenant that each keep "the development team" have to
// be told twice when somebody leaves. A group kept with the accounts is told
// once: a backend writes it, a token carries it, and an event says it changed.
describe.skipIf(!(await provider.offers('groups')))('groups of a tenant’s people', () => {
  const credentials: string[] = []
  const groups = new Set<string>()
  let tenant: string
  let asking: TestClient
  let silent: TestClient
  let mina: TestUser
  let minaSub: string
  let reader: string
  let writer: string
  let team: Group

  async function credential(scopes: string[]): Promise<string> {
    if (!hasCredentials) return config.adminKey
    const res = await provider.admin(`/api/v1/tenants/${tenant}/service-clients`, {
      method: 'POST',
      body: JSON.stringify({ name: `conformance-groups-${randomToken(4)}`, scopes }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    const issued = (await res.json()) as { service_client: { id: string }; credentials: { client_id: string; client_secret: string } }
    credentials.push(issued.service_client.id)
    const { token_endpoint } = await provider.discovery()
    const granted = await fetch(token_endpoint, {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams({ grant_type: 'client_credentials', ...issued.credentials }),
    })
    expect(granted.status).toBe(200)
    return ((await granted.json()) as { access_token: string }).access_token
  }

  /** Calls the API as whoever keeps the groups and holds the answer to the contract. */
  async function call(token: string, method: string, path: string, template: string, body?: unknown): Promise<Response> {
    const res = await fetch(`${config.api}${path}`, {
      method,
      headers: { Authorization: `Bearer ${token}`, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    await conform(method, template, res.clone())
    return res
  }

  async function create(name: string): Promise<Group> {
    const res = await call(writer, 'POST', '/api/v1/groups', '/api/v1/groups', { name, description: 'Made by a test' })
    expect(res.status, await res.clone().text()).toBe(201)
    const g = (await res.json()) as Group
    groups.add(g.id)
    return g
  }

  const membership = (method: string, group: string, sub: string) =>
    call(writer, method, `/api/v1/groups/${group}/members/${sub}`, '/api/v1/groups/{id}/members/{user_id}')

  async function signIn(client: TestClient, scopes: string[]) {
    const outcome = await provider.login(client, mina, { scopes })
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    return outcome
  }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    asking = await provider.createPublicClient({ scopes: ['openid', 'email', 'groups', 'offline_access'], jwtAccessTokens: true })
    silent = await provider.createPublicClient({ scopes: ['openid', 'email'] })
    mina = await provider.inviteAndAccept()
    minaSub = (await signIn(silent, ['openid'])).sub
    reader = await credential(['admin.groups:read'])
    writer = await credential(['admin.groups:write'])
    team = await create(`Development ${randomToken(4)}`)
  })

  afterAll(async () => {
    for (const id of groups) await provider.admin(`/api/v1/groups/${id}`, { method: 'DELETE', headers: { 'X-Tenant-ID': tenant } })
    for (const id of credentials) await provider.admin(`/api/v1/tenants/${tenant}/service-clients/${id}`, { method: 'DELETE' })
    if (minaSub) await provider.deleteUser(minaSub)
    for (const c of [asking, silent]) if (c) await provider.deleteClient(c)
  })

  it('keeps an id through a new name, and one name to one group in any case', async () => {
    const at = `/api/v1/groups/${team.id}`
    const taken = await call(writer, 'POST', '/api/v1/groups', '/api/v1/groups', { name: team.name.toUpperCase() })
    expect(taken.status).toBe(409)
    expect(((await taken.json()) as { code: string }).code).toBe('group_name_taken')
    expect((await call(writer, 'POST', '/api/v1/groups', '/api/v1/groups', { name: ' ' })).status).toBe(400)

    const name = `Product ${randomToken(4)}`
    const renamed = await call(writer, 'PUT', at, '/api/v1/groups/{id}', { name })
    expect(await renamed.json()).toMatchObject({ id: team.id, name, description: 'Made by a test' })
    expect(await (await call(reader, 'GET', at, '/api/v1/groups/{id}')).json()).toMatchObject({ id: team.id, name })
    const listed = (await (await call(reader, 'GET', '/api/v1/groups?limit=100', '/api/v1/groups')).json()) as { groups: Group[]; total: number }
    expect(listed.total).toBeGreaterThan(0)
    const found = async (q: string) => (await (await call(reader, 'GET', `/api/v1/groups?q=${encodeURIComponent(q)}`, '/api/v1/groups')).json()) as { groups: Group[]; total: number }
    expect(await found(name.toUpperCase().slice(2))).toMatchObject({ total: 1, groups: [{ id: team.id }] })
    expect(await found(`${name}%`)).toMatchObject({ total: 0, groups: [] })
  })

  it.skipIf(!hasCredentials)('lets a credential do what its scope says and no more', async () => {
    expect((await call(reader, 'POST', '/api/v1/groups', '/api/v1/groups', { name: 'no' })).status).toBe(403)
    expect((await call(writer, 'GET', '/api/v1/groups', '/api/v1/groups')).status).toBe(403)
    const people = await credential(['admin.users:write'])
    const refused = await call(people, 'PUT', `/api/v1/groups/${team.id}/members/${minaSub}`, '/api/v1/groups/{id}/members/{user_id}')
    expect(refused.status).toBe(403)
  })

  it('adds and removes a member as often as it is told', async () => {
    for (let i = 0; i < 2; i++) expect((await membership('PUT', team.id, minaSub)).status).toBe(204)
    const members = `/api/v1/groups/${team.id}/members`
    const seen = (await (await call(reader, 'GET', members, '/api/v1/groups/{id}/members')).json()) as { members: Member[]; total: number }
    expect(seen.total).toBe(1)
    expect(seen.members[0]!.id).toBe(minaSub)
    // Who the id belongs to is for the scope that reads users.
    if (hasCredentials) expect(seen.members[0]).not.toHaveProperty('email')
    const asAdmin = await provider.admin(members, { headers: { 'X-Tenant-ID': tenant } })
    expect(((await asAdmin.json()) as { members: Member[] }).members[0]!.email).toBe(mina.email)

    const of = await call(reader, 'GET', `/api/v1/users/${minaSub}/groups`, '/api/v1/users/{id}/groups')
    expect(((await of.json()) as { groups: Group[] }).groups.map((g) => g.id)).toEqual([team.id])

    for (let i = 0; i < 2; i++) expect((await membership('DELETE', team.id, minaSub)).status).toBe(204)
    const nobody = '00000000-0000-4000-8000-000000000000'
    expect((await membership('PUT', team.id, nobody)).status).toBe(404)
    expect((await membership('PUT', nobody, minaSub)).status).toBe(404)
  })

  it('tells a client that asks for the scope, and no other', async () => {
    const none = await signIn(asking, ['openid', 'groups'])
    expect(claimsOf(none.tokens.id_token!).groups).toEqual([])

    await membership('PUT', team.id, minaSub)
    const told = await signIn(asking, ['openid', 'groups'])
    expect(claimsOf(told.tokens.id_token!).groups).toEqual([team.id])
    expect(claimsOf(told.tokens.access_token).groups).toEqual([team.id])
    expect((await provider.userinfo(told.tokens.access_token)).body).toMatchObject({ groups: [team.id] })

    const unasked = await signIn(asking, ['openid'])
    expect(claimsOf(unasked.tokens.id_token!)).not.toHaveProperty('groups')
    // A client whose registration does not allow the scope cannot ask for it.
    const refused = await provider.refusedAuthorization(silent, {}, ['openid', 'groups'])
    expect(refused.searchParams.get('error')).toBe('invalid_scope')
  })

  it('says what is so now in a refreshed token', async () => {
    const { tokens } = await signIn(asking, ['openid', 'offline_access', 'groups'])
    const first = claimsOf(tokens.id_token!)
    const was = first.groups as string[]
    const other = await create(`Later ${randomToken(4)}`)
    expect((await membership('PUT', other.id, minaSub)).status).toBe(204)
    const renewed = await provider.refresh(asking, tokens.refresh_token!)
    expect(renewed.status, JSON.stringify(renewed)).toBe(200)
    const id = claimsOf(renewed.tokens!.id_token!)
    expect([...(id.groups as string[])].sort()).toEqual([...was, other.id].sort())
    expect(claimsOf(renewed.tokens!.access_token).groups).toEqual(id.groups)
    for (const name of ['sub', 'sid', 'auth_time', 'tenant_id']) expect(id[name], name).toEqual(first[name])

    expect((await membership('DELETE', other.id, minaSub)).status).toBe(204)
    const after = await provider.refresh(asking, renewed.tokens!.refresh_token!)
    expect(claimsOf(after.tokens!.id_token!).groups).toEqual(was)
    expect(claimsOf(after.tokens!.access_token).groups).toEqual(was)
  })

  it('says there are too many rather than cut the list', async () => {
    const more: Group[] = []
    for (let i = 0; i < 50; i++) more.push(await create(`Many ${i} ${randomToken(4)}`))
    for (const g of [team, ...more]) expect((await membership('PUT', g.id, minaSub)).status).toBe(204)
    const claims = claimsOf((await signIn(asking, ['openid', 'groups'])).tokens.id_token!)
    expect(claims.groups_overage).toBe(true)
    expect(claims).not.toHaveProperty('groups')
    for (const g of more) {
      await call(writer, 'DELETE', `/api/v1/groups/${g.id}`, '/api/v1/groups/{id}')
      groups.delete(g.id)
    }
  })

  it.skipIf(!hasClaims)('does not issue a stored claim of the name', async () => {
    const res = await provider.admin(`/api/v1/users/${minaSub}/claims`, { method: 'PATCH', body: JSON.stringify({ claims: { groups: ['forged'] } }) })
    expect(res.status).toBe(400)
    expect(((await res.json()) as { code: string }).code).toBe('reserved_claim')
  })

  it.skipIf(!hasWebhooks)('sends an event for every change, and one for a group that goes', async () => {
    const hook = await provider.admin('/api/v1/webhooks', {
      method: 'POST',
      body: JSON.stringify({
        name: `conformance-groups-${randomToken(4)}`,
        url: 'https://conformance.invalid/events',
        events: ['group.created', 'group.updated', 'group.deleted', 'group.member_added', 'group.member_removed'],
        retry_count: 0,
        timeout_secs: 1,
      }),
    })
    await conform('POST', '/api/v1/webhooks', hook.clone())
    expect(hook.status, await hook.clone().text()).toBe(201)
    const webhook = ((await hook.json()) as { webhook: { id: string } }).webhook.id
    try {
      const site = await create(`Site ${randomToken(4)}`)
      await call(writer, 'PUT', `/api/v1/groups/${site.id}`, '/api/v1/groups/{id}', { description: 'Changed' })
      for (let i = 0; i < 2; i++) await membership('PUT', site.id, minaSub)
      await membership('DELETE', site.id, minaSub)
      await membership('PUT', site.id, minaSub)
      await call(writer, 'DELETE', `/api/v1/groups/${site.id}`, '/api/v1/groups/{id}')
      groups.delete(site.id)

      type Payload = { type: string; data: { resource: { type: string; id: string }; group?: object; member?: object } }
      let sent: Payload[] = []
      for (let i = 0; i < 50 && sent.length < 6; i++) {
        const res = await provider.admin(`/api/v1/webhooks/${webhook}/deliveries?limit=100`)
        sent = ((await res.json()) as { deliveries: { payload: string }[] }).deliveries
          .map((d) => JSON.parse(d.payload) as Payload)
          .filter((p) => p.data.resource.id === site.id)
        if (sent.length < 6) await new Promise((r) => setTimeout(r, 200))
      }
      expect(sent.map((p) => p.type).sort()).toEqual([
        'group.created', 'group.deleted', 'group.member_added', 'group.member_added', 'group.member_removed', 'group.updated',
      ])
      expect(sent.find((p) => p.type === 'group.updated')!.data).toMatchObject({
        resource: { type: 'group', id: site.id },
        group: { name: site.name, description: 'Changed' },
      })
      expect(sent.find((p) => p.type === 'group.member_removed')!.data.member).toEqual({ type: 'user', id: minaSub })
    } finally {
      await provider.admin(`/api/v1/webhooks/${webhook}`, { method: 'DELETE' })
    }
  })
})
