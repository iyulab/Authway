import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, TOKEN_EXCHANGE_GRANT, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)
const hasCredentials = await provider.offers('multi_tenant')
const hasGroups = await provider.offers('groups')
const hasClaims = await provider.offers('custom_claims')
const hasWebhooks = await provider.offers('webhooks')
const introspects = await provider.offers('token_introspection')
const delegates = await provider.offers('token_exchange')
const evaluates = await provider.offers('access_evaluation')
/** A backend with a secret; one that may act for users where the provider has that. */
const confidential = (options: { jwtAccessTokens?: boolean } = {}) =>
  delegates ? provider.createDelegatingClient(options) : provider.createConfidentialClient()

const SCOPES = ['openid', 'email', 'roles', 'offline_access']
const NOBODY = '00000000-0000-4000-8000-000000000000'

const claimsOf = (jwt: string): Record<string, unknown> =>
  JSON.parse(Buffer.from(jwt.split('.')[1]!, 'base64url').toString('utf8')) as Record<string, unknown>
const basic = (c: { clientId: string; secret?: string }) =>
  `Basic ${Buffer.from(`${encodeURIComponent(c.clientId)}:${encodeURIComponent(c.secret ?? '')}`).toString('base64')}`

interface Application { id: string; name: string; audience: string[]; client_count: number; role_count: number }

// An application that keeps its own table of who has which role is one more
// place to change when somebody moves or leaves. It may leave that to the
// provider: it declares its roles, an administrator gives them, and it reads
// them in the token or asks.
describe.skipIf(!(await provider.offers('application_roles')))('roles of an application', () => {
  const run = randomToken(4)
  const SHOP_API = `https://shop-${run}.example.test`
  const PAYROLL_API = `https://payroll-${run}.example.test`
  const applications = new Set<string>()
  const credentials: string[] = []
  let tenant: string
  let shop: Application
  let payroll: Application
  let web: TestClient
  let wide: TestClient
  let backend: TestClient
  let payrollBackend: TestClient
  let loose: TestClient
  let mina: TestUser
  let sub: string

  async function call(method: string, path: string, template: string, body?: unknown, authorization = `Bearer ${config.adminKey}`): Promise<Response> {
    const res = await fetch(`${config.api}${path}`, {
      method,
      headers: {
        Authorization: authorization,
        ...(authorization.endsWith(config.adminKey) ? { 'X-Tenant-ID': tenant } : {}),
        ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
      },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    await conform(method, template, res.clone())
    return res
  }
  const expected = async (res: Response, status: number, code?: string): Promise<any> => {
    const text = await res.text()
    expect(res.status, text).toBe(status)
    const body = text ? JSON.parse(text) : undefined
    if (code) expect(body.code).toBe(code)
    return body
  }

  const A = '/api/v1/applications'
  const create = async (name: string, audience: string[] = []): Promise<Application> => {
    const made = await expected(await call('POST', A, A, { name, description: 'Made by a test', audience }), 201)
    applications.add(made.id)
    return made
  }
  const declare = (app: string, roles: unknown, authorization?: string) => call('PUT', `${A}/${app}/roles`, `${A}/{id}/roles`, { roles }, authorization)
  const join = (app: string, client: TestClient, method = 'PUT') => call(method, `${A}/${app}/clients/${client.id}`, `${A}/{id}/clients/{client}`)
  const give = (method: string, app: string, role: string, id: string, authorization?: string) =>
    call(method, `${A}/${app}/roles/${encodeURIComponent(role)}/users/${id}`, `${A}/{id}/roles/{role}/users/{user_id}`, undefined, authorization)
  const giveGroup = (method: string, app: string, role: string, id: string) =>
    call(method, `${A}/${app}/roles/${role}/groups/${id}`, `${A}/{id}/roles/{role}/groups/{group_id}`)

  async function credential(scopes: string[], application?: string): Promise<string> {
    const res = await provider.admin(`/api/v1/tenants/${tenant}/service-clients`, {
      method: 'POST',
      body: JSON.stringify({ name: `conformance-roles-${randomToken(4)}`, scopes, application_id: application }),
    })
    const issued = (await expected(res, 201)) as { service_client: { id: string }; credentials: Record<string, string> }
    credentials.push(issued.service_client.id)
    const { token_endpoint } = await provider.discovery()
    const granted = await fetch(token_endpoint, { method: 'POST', body: new URLSearchParams({ grant_type: 'client_credentials', ...issued.credentials }) })
    return `Bearer ${(await expected(granted, 200)).access_token}`
  }

  async function signIn(client: TestClient, scopes = SCOPES) {
    const outcome = await provider.login(client, mina, { scopes })
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    return outcome
  }

  const editor = {
    key: 'editor',
    name: 'Editor',
    permissions: [
      { resource: 'order', action: 'write' },
      { resource: 'order', action: 'approve', when: { mfa: true, max_age: 600 } },
      { resource: 'order', action: 'refund', when: { max_age: 600 } },
    ],
  }
  const viewer = { key: 'viewer', permissions: [{ resource: 'order', action: 'read' }] }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    web = await provider.createPublicClient({ scopes: SCOPES, jwtAccessTokens: true, audience: [SHOP_API] })
    wide = await provider.createPublicClient({ scopes: SCOPES, jwtAccessTokens: true, audience: [SHOP_API, PAYROLL_API] })
    backend = await confidential({ jwtAccessTokens: true })
    payrollBackend = await confidential()
    loose = await provider.createPublicClient({ scopes: SCOPES, jwtAccessTokens: true })
    mina = await provider.inviteAndAccept()
    shop = await create(`Shop ${run}`, [SHOP_API])
    payroll = await create(`Payroll ${run}`, [PAYROLL_API])
    for (const c of [web, wide, backend]) await expected(await join(shop.id, c), 204)
    await expected(await join(payroll.id, payrollBackend), 204)
    await expected(await declare(shop.id, [editor, viewer]), 200)
    await expected(await declare(payroll.id, [{ key: 'editor' }, { key: 'clerk' }]), 200)
    sub = (await signIn(loose, ['openid'])).sub
  })

  afterAll(async () => {
    for (const id of applications) await provider.admin(`${A}/${id}`, { method: 'DELETE', headers: { 'X-Tenant-ID': tenant } })
    for (const id of credentials) await provider.admin(`/api/v1/tenants/${tenant}/service-clients/${id}`, { method: 'DELETE' })
    if (sub) await provider.deleteUser(sub)
    for (const c of [web, wide, backend, payrollBackend, loose]) if (c) await provider.deleteClient(c)
  })

  it('has one name, its own clients and its own resource servers', async () => {
    await expected(await call('POST', A, A, { name: shop.name.toUpperCase() }), 409, 'application_name_taken')
    const taken = await expected(await call('POST', A, A, { name: `Other ${run}`, audience: [SHOP_API] }), 409, 'audience_taken')
    expect(taken.audience).toBe(SHOP_API)
    await expected(await join(payroll.id, web), 409, 'client_taken')
    await expected(await join(shop.id, web), 204)
    const clients = await expected(await call('GET', `${A}/${shop.id}/clients`, `${A}/{id}/clients`), 200)
    expect(clients.clients.map((c: { id: string }) => c.id).sort()).toEqual([web.id, wide.id, backend.id].sort())

    const renamed = await expected(await call('PUT', `${A}/${shop.id}`, `${A}/{id}`, { name: `Store ${run}` }), 200)
    expect(renamed).toMatchObject({ id: shop.id, name: `Store ${run}`, audience: [SHOP_API], client_count: 3, role_count: 2 })
    const found = await expected(await call('GET', `${A}?q=${encodeURIComponent(`store ${run}`)}`, A), 200)
    expect(found).toMatchObject({ total: 1, applications: [{ id: shop.id }] })
    await expected(await call('GET', `${A}/${NOBODY}`, `${A}/{id}`), 404, 'not_found')
  })

  it('declares its roles as one document, and refuses one that would mean more than it says', async () => {
    const app = await create(`Declaring ${run}`)
    const said = await expected(await declare(app.id, [viewer, editor]), 200)
    expect(said.roles.map((r: { key: string; name: string }) => [r.key, r.name])).toEqual([['viewer', 'viewer'], ['editor', 'Editor']])
    expect(await expected(await call('GET', `${A}/${app.id}/roles`, `${A}/{id}/roles`), 200)).toEqual(said)
    expect(await expected(await declare(app.id, said.roles), 200)).toEqual(said)

    for (const [why, roles] of [
      ['a condition nobody knows', [{ key: 'a', permissions: [{ resource: 'o', action: 'r', when: { department: 'sales' } }] }]],
      ['keys that differ only in case', [{ key: 'Editor' }, { key: 'editor' }]],
      ['a key with a space', [{ key: 'chief editor' }]],
    ] as const) {
      const refused = await declare(app.id, roles)
      expect(refused.status, why).toBe(400)
    }

    await expected(await give('PUT', app.id, 'editor', sub), 204)
    const kept = await expected(await declare(app.id, [viewer]), 409, 'role_assigned')
    expect(kept.roles).toEqual(['editor'])
    await expected(await give('DELETE', app.id, 'editor', sub), 204)
    expect((await expected(await declare(app.id, [viewer]), 200)).roles).toHaveLength(1)
  })

  it('tells the roles of now, in this application, at sign-in and at each refresh', async () => {
    const none = await signIn(web)
    expect(claimsOf(none.tokens.id_token!).roles).toEqual([])
    expect(claimsOf(none.tokens.access_token).roles).toEqual([])

    for (let i = 0; i < 2; i++) await expected(await give('PUT', shop.id, 'editor', sub), 204)
    await expected(await give('PUT', payroll.id, 'clerk', sub), 204)
    const first = claimsOf(none.tokens.id_token!)
    const renewed = await provider.refresh(web, none.tokens.refresh_token!)
    expect(renewed.status, JSON.stringify(renewed)).toBe(200)
    const id = claimsOf(renewed.tokens!.id_token!)
    const access = claimsOf(renewed.tokens!.access_token)
    expect(id.roles).toEqual(['editor'])
    expect(access.roles).toEqual(['editor'])
    // Only the roles are read anew: everything else said of the sign-in stays.
    for (const name of ['sub', 'sid', 'auth_time', 'amr', 'tenant_id', 'email', 'name']) expect(id[name], name).toEqual(first[name])
    for (const name of ['sub', 'aud', 'auth_time', 'amr', 'tenant_id', 'email']) {
      expect(access[name], name).toEqual(claimsOf(none.tokens.access_token)[name])
    }
    expect((await provider.userinfo(renewed.tokens!.access_token)).body).toMatchObject({ sub, roles: ['editor'] })

    await expected(await give('DELETE', shop.id, 'editor', sub), 204)
    const after = await provider.refresh(web, renewed.tokens!.refresh_token!)
    expect(claimsOf(after.tokens!.id_token!).roles).toEqual([])
    expect(claimsOf(after.tokens!.access_token).roles).toEqual([])
    // The session is still the same one after two refreshes.
    expect(claimsOf(after.tokens!.id_token!).sid).toEqual(first.sid)
  })

  it('says nothing without the scope, and nothing for a client of no application', async () => {
    const unasked = claimsOf((await signIn(web, ['openid'])).tokens.id_token!)
    expect(unasked).not.toHaveProperty('roles')
    const { tokens } = await signIn(loose)
    expect(claimsOf(tokens.id_token!)).not.toHaveProperty('roles')
    expect(claimsOf(tokens.access_token)).not.toHaveProperty('roles')
  })

  // An editor of the shop is nobody in the payroll. Both have a role "editor",
  // and the payroll's API would read the shop's as its own.
  it('keeps them out of an access token another application would read', async () => {
    await expected(await give('PUT', shop.id, 'editor', sub), 204)
    const { tokens } = await signIn(wide)
    expect(claimsOf(tokens.id_token!).roles).toEqual(['editor'])
    const access = claimsOf(tokens.access_token)
    expect([...(access.aud as string[])].sort()).toEqual([PAYROLL_API, SHOP_API].sort())
    expect(access).not.toHaveProperty('roles')
    await expected(await give('DELETE', shop.id, 'editor', sub), 204)
  })

  it.skipIf(!introspects)('answers an introspection with the roles in the application that asks', async () => {
    await expected(await give('PUT', shop.id, 'editor', sub), 204)
    await expected(await give('PUT', payroll.id, 'clerk', sub), 204)
    const token = (await signIn(wide)).tokens.access_token
    const ask = async (as: TestClient) => {
      const path = '/api/v1/oauth2/introspect'
      const res = await fetch(`${config.api}${path}`, { method: 'POST', headers: { Authorization: basic(as) }, body: new URLSearchParams({ token }) })
      await conform('POST', path, res.clone())
      return (await res.json()) as Record<string, any>
    }
    const shops = await ask(backend)
    expect(shops).toMatchObject({ active: true, roles: ['editor'] })
    expect(shops.amr).toContain('pwd')
    expect((await ask(payrollBackend)).roles).toEqual(['clerk'])
    await expected(await give('DELETE', shop.id, 'editor', sub), 204)
    expect((await ask(backend)).roles).toEqual([])
  })

  it.skipIf(!hasGroups)('gives a group’s roles to those in it, and lets only who may give roles add to it', async () => {
    const G = '/api/v1/groups'
    const group = (await expected(await call('POST', G, G, { name: `Editors ${run}` }), 201)) as { id: string; name: string }
    const member = (method: string, authorization?: string) => call(method, `${G}/${group.id}/members/${sub}`, `${G}/{id}/members/{user_id}`, undefined, authorization)
    try {
      await expected(await giveGroup('PUT', shop.id, 'viewer', group.id), 204)
      expect(claimsOf((await signIn(web)).tokens.id_token!).roles).toEqual([])
      if (hasCredentials) {
        const keepsGroups = await credential(['admin.groups:write'])
        await expected(await member('PUT', keepsGroups), 403, 'group_carries_roles')
        // Opened to people managers, it is not open to a credential.
        const open = `${A}/${shop.id}/roles/viewer/groups/${group.id}`
        await expected(await call('PUT', open, `${A}/{id}/roles/{role}/groups/{group_id}`, { managers_may_add: true }), 204)
        await expected(await member('PUT', keepsGroups), 403, 'group_carries_roles')
        await expected(await member('PUT', await credential(['admin.groups:write', 'admin.role-assignments:write'])), 204)
        await expected(await member('DELETE', keepsGroups), 204)
      }
      await expected(await member('PUT'), 204)
      expect(claimsOf((await signIn(web)).tokens.id_token!).roles).toEqual(['viewer'])

      const mine = await expected(await call('GET', `/api/v1/users/${sub}/roles`, '/api/v1/users/{id}/roles'), 200)
      expect(mine.applications.find((a: Application) => a.id === shop.id).roles).toEqual([
        { key: 'viewer', name: 'viewer', direct: false, groups: [{ id: group.id, name: group.name }] },
      ])
      const its = await expected(await call('GET', `${G}/${group.id}/roles`, `${G}/{id}/roles`), 200)
      expect(its.applications).toMatchObject([{ id: shop.id, roles: [{ key: 'viewer', direct: true }] }])
      const listed = await expected(await call('GET', `${A}/${shop.id}/assignments?role=viewer`, `${A}/{id}/assignments`), 200)
      expect(listed).toMatchObject({ total: 1, assignments: [{ role: 'viewer', group: { id: group.id, name: group.name } }] })
    } finally {
      await call('DELETE', `${G}/${group.id}`, `${G}/{id}`)
    }
    expect(claimsOf((await signIn(web)).tokens.id_token!).roles).toEqual([])
  })

  it.skipIf(!hasCredentials)('keeps declaring and assigning apart', async () => {
    const reads = await credential(['admin.applications:read'])
    const manages = await credential(['admin.applications:write'])
    const assigns = await credential(['admin.role-assignments:write'])
    await expected(await call('GET', A, A, undefined, reads), 200)
    await expected(await declare(shop.id, [editor, viewer], reads), 403, 'insufficient_scope')
    await expected(await declare(shop.id, [editor, viewer], assigns), 403, 'insufficient_scope')
    await expected(await give('PUT', shop.id, 'viewer', sub, manages), 403, 'insufficient_scope')
    await expected(await give('PUT', shop.id, 'viewer', sub, assigns), 204)
    // Who the id belongs to is for the scope that reads users.
    const seen = await expected(await call('GET', `${A}/${shop.id}/assignments?role=viewer`, `${A}/{id}/assignments`, undefined, reads), 200)
    expect(seen.assignments.map((a: { user?: object }) => a.user)).toContainEqual({ id: sub })
    await expected(await give('DELETE', shop.id, 'viewer', sub, assigns), 204)
    await expected(await give('PUT', shop.id, 'owner', sub, assigns), 404, 'not_found')
    await expected(await give('PUT', shop.id, 'viewer', NOBODY, assigns), 404, 'not_found')
  })

  it.skipIf(!hasCredentials || !hasGroups)('holds a credential to the application it is for', async () => {
    const G = '/api/v1/groups'
    const scopes = ['admin.applications:read', 'admin.role-assignments:write', 'admin.groups:write']
    const mine = await credential(scopes, shop.id)
    const seen = await expected(await call('GET', A, A, undefined, mine), 200)
    expect(seen).toMatchObject({ total: 1, applications: [{ id: shop.id }] })
    await expected(await call('GET', `${A}/${payroll.id}`, `${A}/{id}`, undefined, mine), 404, 'not_found')
    await expected(await give('PUT', payroll.id, 'clerk', sub, mine), 404, 'not_found')
    await expected(await give('PUT', shop.id, 'viewer', sub, mine), 204)

    const group = (await expected(await call('POST', G, G, { name: `Held ${run}` }), 201)) as { id: string }
    const add = () => call('PUT', `${G}/${group.id}/members/${sub}`, `${G}/{id}/members/{user_id}`, undefined, mine)
    try {
      await expected(await giveGroup('PUT', shop.id, 'viewer', group.id), 204)
      await expected(await add(), 204)
      // What another application gives through the group is not this credential's to give.
      await expected(await giveGroup('PUT', payroll.id, 'clerk', group.id), 204)
      await expected(await add(), 403, 'group_carries_roles')
      const held = await expected(await call('GET', `/api/v1/users/${sub}/roles`, '/api/v1/users/{id}/roles', undefined, mine), 200)
      expect(held.applications.map((a: Application) => a.id)).toEqual([shop.id])
    } finally {
      await call('DELETE', `${G}/${group.id}`, `${G}/{id}`)
      await give('DELETE', shop.id, 'viewer', sub)
    }

    for (const body of [
      { scopes: ['admin.applications:write', 'admin.role-assignments:write'], application_id: shop.id },
      { scopes: ['admin.groups:write'], application_id: shop.id },
      { scopes, application_id: NOBODY },
      { scopes, application_id: '' },
      { scopes, application_id: null },
    ]) {
      const template = '/api/v1/tenants/{id}/service-clients'
      const refused = await expected(await call('POST', template.replace('{id}', tenant), template, { name: 'Held to nothing', ...body }), 400, 'invalid_request')
      expect(refused.field).toBe('application_id')
    }
  })

  it.skipIf(!hasClaims)('does not take a stored claim of the name', async () => {
    const res = await provider.admin(`/api/v1/users/${sub}/claims`, { method: 'PATCH', body: JSON.stringify({ claims: { roles: ['admin'] } }) })
    await expected(res, 400, 'reserved_claim')
  })

  it('lets the application declare its own roles with its own secret, and no other’s', async () => {
    const own = '/api/v1/application/roles'
    const said = await expected(await call('GET', own, own, undefined, basic(backend)), 200)
    expect(said.roles.map((r: { key: string }) => r.key)).toEqual(['editor', 'viewer'])
    expect(await expected(await call('PUT', own, own, said, basic(backend)), 200)).toEqual(said)
    const others = await expected(await call('GET', own, own, undefined, basic(payrollBackend)), 200)
    expect(others.roles.map((r: { key: string }) => r.key)).toEqual(['editor', 'clerk'])
    expect((await call('PUT', own, own, said, basic({ clientId: backend.clientId, secret: 'wrong' }))).status).toBe(401)
    // A public client has no secret to prove who it is.
    expect((await call('PUT', own, own, said, basic({ clientId: web.clientId, secret: 'x' }))).status).toBe(401)
  })

  describe.skipIf(!evaluates)('asking whether somebody may', () => {
    const E = '/access/v1/evaluation'
    const ask = (body: unknown, as: TestClient | { clientId: string; secret: string } = backend, headers: Record<string, string> = {}) =>
      fetch(`${config.api}${E}`, { method: 'POST', headers: { Authorization: basic(as), 'Content-Type': 'application/json', ...headers }, body: JSON.stringify(body) })
    const may = async (action: string, properties: object = {}, change: { id?: string; type?: string; resource?: string; as?: TestClient } = {}) => {
      const res = await ask(
        { subject: { type: change.type ?? 'user', id: change.id ?? sub, properties }, action: { name: action }, resource: { type: change.resource ?? 'order', id: '42' } },
        change.as,
      )
      await conform('POST', E, res.clone())
      expect(res.headers.get('cache-control')).toBe('no-store')
      const body = await expected(res, 200)
      return body.decision ? true : (body.context.reason as string)
    }
    const now = () => Math.floor(Date.now() / 1000)

    it('answers by the roles of now', async () => {
      expect(await may('write')).toBe('not_permitted')
      await expected(await give('PUT', shop.id, 'editor', sub), 204)
      expect(await may('write')).toBe(true)
      expect(await may('read')).toBe('not_permitted')
      expect(await may('write', {}, { resource: 'invoice' })).toBe('not_permitted')
      expect(await may('write', {}, { type: 'group' })).toBe('not_permitted')
      // Somebody unknown and somebody without the role are answered alike.
      expect(await may('write', {}, { id: NOBODY })).toBe('not_permitted')
      expect(await may('write', {}, { id: 'not-an-id' })).toBe('not_permitted')
      // The payroll has an editor too, and Mina is not it.
      expect(await may('write', {}, { as: payrollBackend })).toBe('not_permitted')
      await expected(await give('DELETE', shop.id, 'editor', sub), 204)
      expect(await may('write')).toBe('not_permitted')
    })

    it('holds a permission to its conditions, by what the token says of the sign-in', async () => {
      await expected(await give('PUT', shop.id, 'editor', sub), 204)
      const token = claimsOf((await signIn(web)).tokens.access_token)
      expect(await may('refund', { auth_time: token.auth_time, amr: token.amr })).toBe(true)
      expect(await may('approve', { auth_time: token.auth_time, amr: token.amr })).toBe('second_factor_needed')
      expect(await may('approve', { auth_time: now(), amr: ['pwd', 'otp', 'mfa'] })).toBe(true)
      expect(await may('refund', { auth_time: now() - 3600 })).toBe('sign_in_too_old')
      for (const [why, auth_time] of [['missing', undefined], ['a text', String(now())], ['milliseconds', Date.now()], ['to come', now() + 3600]] as const) {
        expect(await may('refund', { auth_time }), why).toBe('sign_in_too_old')
      }
      expect(await may('approve', { auth_time: now(), amr: 'mfa' })).toBe('second_factor_needed')
      // A program that acts for Mina has not got Mina's roles.
      expect(await may('write', { act: { sub: 'agent' } })).toBe('acting_for_user')
    })

    it('allows nothing to somebody who is suspended', async () => {
      await expected(await give('PUT', shop.id, 'editor', sub), 204)
      const active = async (to: boolean) => expect((await provider.admin(`/api/v1/users/${sub}`, { method: 'PUT', body: JSON.stringify({ active: to }) })).ok).toBe(true)
      expect(await may('write')).toBe(true)
      await active(false)
      try {
        expect(await may('write')).toBe('not_permitted')
      } finally {
        await active(true)
      }
      expect(await may('write')).toBe(true)
    })

    it('speaks the standard: what is missing, what is more, and who asks', async () => {
      const question = { subject: { type: 'user', id: sub }, action: { name: 'write' }, resource: { type: 'order', id: '42' } }
      const cases: [string, unknown][] = [
        ['subject.type', { ...question, subject: { id: sub } }],
        ['subject.id', { ...question, subject: { type: 'user' } }],
        ['action.name', { ...question, action: {} }],
        ['resource.type', { ...question, resource: { id: '42' } }],
        ['resource.id', { ...question, resource: { type: 'order' } }],
      ]
      for (const [field, body] of cases) {
        const res = await ask(body)
        await conform('POST', E, res.clone())
        expect((await expected(res, 400, 'invalid_request')).field).toBe(field)
      }
      const more = await ask({ ...question, context: { time: 'now' }, extra: true }, backend, { 'X-Request-ID': 'asked-1' })
      expect(more.status).toBe(200)
      expect(more.headers.get('x-request-id')).toBe('asked-1')

      expect((await ask(question, { clientId: backend.clientId, secret: 'wrong' })).status).toBe(401)
      const outside = await confidential()
      try {
        const res = await ask(question, outside)
        await conform('POST', E, res.clone())
        await expected(res, 403, 'no_application')
      } finally {
        await provider.deleteClient(outside)
      }
      const metadata = await fetch(`${config.api}/.well-known/authzen-configuration`)
      await conform('GET', '/.well-known/authzen-configuration', metadata.clone())
      const { access_evaluation_endpoint, policy_decision_point } = await expected(metadata, 200)
      expect(access_evaluation_endpoint).toBe(`${policy_decision_point}${E}`)
    })
  })

  it.skipIf(!delegates)('says no roles in a token a program holds for somebody', async () => {
    await expected(await give('PUT', shop.id, 'editor', sub), 204)
    const outcome = await provider.login(backend, mina, { scopes: ['openid', 'delegation'], rememberConsent: true })
    if (outcome.kind !== 'code') throw new Error(JSON.stringify(outcome))
    const { token_endpoint } = await provider.discovery()
    const res = await fetch(token_endpoint, {
      method: 'POST',
      body: new URLSearchParams({
        grant_type: TOKEN_EXCHANGE_GRANT,
        subject_token: claimsOf(outcome.tokens.id_token!).delegation_grant as string,
        subject_token_type: 'urn:authway:params:oauth:token-type:delegation-grant',
        ...(await provider.clientAuth(backend)),
      }),
    })
    const claims = claimsOf((await expected(res, 200)).access_token)
    expect(claims.act).toEqual({ sub: backend.clientId })
    expect(claims).not.toHaveProperty('roles')
  })

  it.skipIf(!hasWebhooks)('sends an event for each role given and taken, and one for an application that goes', async () => {
    const hook = await provider.admin('/api/v1/webhooks', {
      method: 'POST',
      body: JSON.stringify({
        name: `conformance-roles-${run}`,
        url: 'https://conformance.invalid/events',
        events: ['application.created', 'application.updated', 'application.deleted', 'role.assigned', 'role.unassigned'],
        retry_count: 0,
        timeout_secs: 1,
      }),
    })
    const webhook = (await expected(hook, 201)).webhook.id
    try {
      const app = await create(`Events ${run}`)
      await expected(await declare(app.id, [viewer]), 200)
      for (let i = 0; i < 2; i++) await expected(await give('PUT', app.id, 'viewer', sub), 204)
      await expected(await give('DELETE', app.id, 'viewer', sub), 204)
      await expected(await call('DELETE', `${A}/${app.id}`, `${A}/{id}`), 204)
      applications.delete(app.id)

      type Payload = { type: string; data: { resource: { type: string; id: string }; role?: object } }
      let sent: Payload[] = []
      for (let i = 0; i < 50 && sent.length < 5; i++) {
        const res = await provider.admin(`/api/v1/webhooks/${webhook}/deliveries?limit=100`)
        sent = ((await res.json()) as { deliveries: { payload: string }[] }).deliveries
          .map((d) => JSON.parse(d.payload) as Payload)
          .filter((p) => p.data.resource.id === app.id)
        if (sent.length < 5) await new Promise((r) => setTimeout(r, 200))
      }
      expect(sent.map((p) => p.type).sort()).toEqual(['application.created', 'application.deleted', 'application.updated', 'role.assigned', 'role.unassigned'])
      expect(sent.find((p) => p.type === 'role.assigned')!.data).toMatchObject({
        resource: { type: 'application', id: app.id },
        role: { key: 'viewer', holder: { type: 'user', id: sub } },
      })
    } finally {
      await provider.admin(`/api/v1/webhooks/${webhook}`, { method: 'DELETE' })
    }
  })
})
