import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForLink } from '../src/mail.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type LoginOutcome, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

type SignedIn = Extract<LoginOutcome, { kind: 'code' }>
interface Person {
  id: string
  email: string
  state: string
  people_manager: boolean
  last_people_manager: boolean
}

// A person of the organization marked as a people manager looks after its other
// people on the people page: signed in to the tenant's account application,
// within their own tenant, and with nothing else opened to them.
describe('the people page', { timeout: 60_000 }, () => {
  let app: TestClient
  let account: TestClient
  let mina: TestUser
  let bo: TestUser
  let minaSub: string
  let boSub: string
  let token: string
  const subs: string[] = []

  const signIn = async (client: TestClient, who: TestUser): Promise<SignedIn> => {
    const outcome = await provider.login(client, who)
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    return outcome
  }

  /** Calls the page's API, holding the answer to the contract. */
  const call = async (method: string, path: string, body?: unknown, as = token): Promise<{ status: number; body: Record<string, any> }> => {
    const res = await fetch(`${config.api}/api/v1/people${path}`, {
      method,
      headers: { Authorization: `Bearer ${as}`, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    })
    const template = path.split('?')[0].replace(/[0-9a-f]{8}-[0-9a-f-]{27}/, '{id}').replace(/(\/groups\/).+/, '$1{group}')
    await conform(method, `/api/v1/people${template}`, res.clone())
    return { status: res.status, body: (res.status === 204 ? {} : await res.json()) as Record<string, any> }
  }
  const find = async (email: string): Promise<Person | undefined> =>
    ((await call('GET', `?q=${encodeURIComponent(email)}`)).body.people as Person[]).find((p) => p.email === email)
  const mark = async (sub: string, people_manager: boolean) => {
    const res = await provider.admin(`/api/v1/users/${sub}`, { method: 'PUT', body: JSON.stringify({ people_manager }) })
    await conform('PUT', '/api/v1/users/{id}', res.clone())
    return res
  }

  beforeAll(async () => {
    app = await provider.createPublicClient({ scopes: ['openid', 'profile', 'email', 'offline_access'] })
    account = await provider.accountClient(app)
    ;[mina, bo] = [await provider.inviteAndAccept(), await provider.inviteAndAccept()]
    boSub = (await signIn(app, bo)).sub
    const first = await signIn(account, mina)
    minaSub = first.sub
    subs.push(minaSub, boSub)
    token = first.tokens.access_token
  })

  afterAll(async () => {
    for (const sub of subs) await provider.deleteUser(sub)
    if (app) await provider.deleteClient(app)
  })

  it('is closed to anyone who is not a manager, and opens when an administrator names them', async () => {
    const closed = await call('GET', '')
    expect(closed.status).toBe(403)
    expect(closed.body.code).toBe('people_manager_required')

    const named = await mark(minaSub, true)
    expect(named.status).toBe(200)
    expect(((await named.json()) as { user: { people_manager: boolean } }).user.people_manager).toBe(true)

    const me = await find(mina.email)
    expect(me).toMatchObject({ id: minaSub, state: 'active', people_manager: true })
    const around = await call('GET', '/organization')
    expect(around.body.me).toBe(minaSub)
    expect(around.body.applications.map((a: { client_id: string }) => a.client_id)).toContain(app.clientId)
    expect(around.body.applications.map((a: { client_id: string }) => a.client_id)).not.toContain(account.clientId)
  })

  it('an application learns who is a manager, and cannot act with their token', async () => {
    const manager = await signIn(app, mina)
    expect((await provider.userinfo(manager.tokens.access_token)).body).toMatchObject({ people_manager: true })
    const other = await signIn(app, bo)
    expect((await provider.userinfo(other.tokens.access_token)).body).not.toHaveProperty('people_manager')

    const refused = await call('GET', '', undefined, manager.tokens.access_token)
    expect(refused.status).toBe(403)
    expect(refused.body.code).toBe('account_application_required')
  })

  it('invites, shows the invitation, resends and cancels it', async () => {
    const email = `conformance-${randomToken(6)}@example.test`
    const made = await call('POST', '/invitations', { email, client_id: app.clientId })
    expect(made.status).toBe(201)
    await waitForLink(config.mailApi, email, '/invitation/accept')
    const listed = await find(email)
    expect(listed?.state).toBe('invited')

    expect((await call('POST', '/invitations', { email: bo.email })).body.code).toBe('user_already_member')
    expect((await call('POST', `/invitations/${listed!.id}/resend`, {})).status).toBe(200)
    expect((await call('DELETE', `/invitations/${listed!.id}`)).status).toBe(200)
    expect(await find(email)).toBeUndefined()
  })

  it('suspends and lifts: the session ends, and signing in is refused meanwhile', async () => {
    const before = await provider.login(app, bo, { scopes: ['openid', 'offline_access'] })
    if (before.kind !== 'code') throw new Error('signing in failed')
    expect((await call('PUT', `/${boSub}`, { active: false })).status).toBe(200)
    expect((await provider.refresh(app, before.tokens.refresh_token!)).status).toBe(400)
    expect((await find(bo.email))?.state).toBe('suspended')
    expect((await call('PUT', `/${boSub}`, { active: true })).status).toBe(200)
    await signIn(app, bo)
  })

  it('ends the sessions of a person, who signs in again at once', async () => {
    const before = await provider.login(app, bo, { scopes: ['openid', 'offline_access'] })
    if (before.kind !== 'code') throw new Error('signing in failed')
    expect((await call('DELETE', `/${boSub}/sessions`)).status).toBe(204)
    expect((await provider.refresh(app, before.tokens.refresh_token!)).status).toBe(400)
    expect((await provider.login(app, bo)).kind).toBe('code')
    expect((await call('DELETE', `/${crypto.randomUUID()}/sessions`)).status).toBe(404)
  })

  it('mails a password reset the manager never sees', async () => {
    const sent = await call('POST', `/${boSub}/password-reset`)
    expect(sent.status).toBe(202)
    expect(JSON.stringify(sent.body)).not.toContain('token')
    const link = await waitForLink(config.mailApi, bo.email, '/reset-password')
    // Where an address can have an account in several tenants, the link names an
    // application of this one, for the page to ask for another mail with.
    if (await provider.offers('multi_tenant')) {
      const again = await fetch(`${config.api}/api/v1/email/forgot-password`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: bo.email, client_id: link.searchParams.get('client_id') }),
      })
      expect(again.status, await again.clone().text()).toBe(200)
    }
  })

  it('shows the groups people are in, and changes them only where the tenant lets managers', async (ctx) => {
    if (!(await provider.offers('groups'))) return ctx.skip()
    const tenant = await provider.tenantId()
    const admin = async (method: string, path: string, body?: unknown) => {
      const res = await provider.admin(`/api/v1${path}`, { method, headers: { 'X-Tenant-ID': tenant }, ...(body ? { body: JSON.stringify(body) } : {}) })
      expect(res.ok, `${method} ${path} ${res.status}`).toBe(true)
      return res.status === 204 ? undefined : ((await res.json()) as any)
    }
    const { settings } = await admin('GET', `/tenants/${tenant}`)
    const lets = (people_managers_edit_groups: boolean) => admin('PUT', `/tenants/${tenant}`, { settings: { ...settings, people_managers_edit_groups } })
    const name = `Crew ${randomToken(4)}`
    const group = await admin('POST', '/groups', { name })
    let application: string | undefined
    const groupsOf = async () => ((await find(bo.email)) as Person & { groups: { id: string; name: string }[] }).groups
    try {
      await admin('PUT', `/groups/${group.id}/members/${boSub}`)
      expect(await groupsOf()).toEqual([{ id: group.id, name }])
      expect((await call('GET', '/organization')).body.edits_groups).toBe(false)
      for (const [method, path] of [['GET', '/groups'], ['PUT', `/${boSub}/groups/${group.id}`], ['DELETE', `/${boSub}/groups/${group.id}`]]) {
        expect(await call(method, path)).toMatchObject({ status: 403, body: { code: 'groups_not_editable' } })
      }

      await lets(true)
      expect((await call('GET', '/organization')).body.edits_groups).toBe(true)
      expect((await call('GET', `/groups?q=${encodeURIComponent(name)}`)).body).toMatchObject({ total: 1, groups: [{ id: group.id }] })
      expect((await call('DELETE', `/${boSub}/groups/${group.id}`)).status).toBe(204)
      expect(await groupsOf()).toEqual([])
      expect((await call('PUT', `/${boSub}/groups/${group.id}`)).status).toBe(204)
      expect(await groupsOf()).toHaveLength(1)
      const nobody = '7f9c2a40-0000-4000-8000-000000000001'
      expect((await call('PUT', `/${nobody}/groups/${group.id}`)).status).toBe(404)
      expect((await call('PUT', `/${boSub}/groups/${nobody}`)).status).toBe(404)

      if (await provider.offers('application_roles')) {
        const add = async () => (await call('PUT', `/${boSub}/groups/${group.id}`)) as { status: number; body: any }
        const closed = { status: 403, body: { code: 'group_carries_roles' } }
        const { id } = await admin('POST', '/applications', { name: `Shop ${randomToken(4)}` })
        application = id
        await admin('PUT', `/applications/${id}/roles`, { roles: [{ key: 'viewer' }, { key: 'owner' }] })
        const give = (role: string, body?: object) => admin('PUT', `/applications/${id}/roles/${role}/groups/${group.id}`, body)
        expect((await call('DELETE', `/${boSub}/groups/${group.id}`)).status).toBe(204)
        await give('viewer')
        expect(await add()).toMatchObject(closed)
        await give('viewer', { managers_may_add: true })
        // Without a word of it, it stays.
        await give('viewer')
        expect((await add()).status).toBe(204)
        expect((await call('PUT', `/${minaSub}/groups/${group.id}`)).status).toBe(204)
        const { assignments } = await admin('GET', `/applications/${id}/assignments`)
        expect(assignments).toMatchObject([{ role: 'viewer', group: { id: group.id }, managers_may_add: true }])

        // A role given later is closed, and closes the group; out stays open.
        await give('owner')
        expect((await call('DELETE', `/${boSub}/groups/${group.id}`)).status).toBe(204)
        expect(await add()).toMatchObject(closed)
        await give('owner', { managers_may_add: true })
        expect((await add()).status).toBe(204)
        await give('viewer', { managers_may_add: false })
        expect((await call('DELETE', `/${boSub}/groups/${group.id}`)).status).toBe(204)
        expect(await add()).toMatchObject(closed)
        for (const body of ['{"managers_may_add":null}', '{"managers_may_add":"yes"}', '[]', 'null']) {
          const res = await provider.admin(`/api/v1/applications/${id}/roles/viewer/groups/${group.id}`, { method: 'PUT', headers: { 'X-Tenant-ID': tenant }, body })
          expect(res.status, body).toBe(400)
          expect(((await res.json()) as any).code).toBe('invalid_request')
        }

        // The tenant's own word comes first.
        await give('viewer', { managers_may_add: true })
        await lets(false)
        expect(await add()).toMatchObject({ status: 403, body: { code: 'groups_not_editable' } })
      }
    } finally {
      await lets(false)
      if (application) await admin('DELETE', `/applications/${application}`)
      await admin('DELETE', `/groups/${group.id}`)
    }
  })

  it('keeps the last manager, and lets one of two go', async () => {
    // The tenant may have managers this test did not name.
    const others = ((await call('GET', '?limit=100')).body.people as Person[]).filter((p) => p.people_manager && p.id !== minaSub)
    expect(others).toEqual([])
    expect((await find(mina.email))?.last_people_manager).toBe(true)
    for (const refused of [
      await call('PUT', `/${minaSub}`, { active: false }),
      await call('PUT', `/${minaSub}`, { people_manager: false }),
      await call('DELETE', `/${minaSub}`),
    ]) {
      expect(refused.status).toBe(409)
      expect(refused.body.code).toBe('last_people_manager')
    }
    if (await provider.offers('account_deletion')) {
      const own = await fetch(`${config.api}/api/v1/profile/me`, { method: 'DELETE', headers: { Authorization: `Bearer ${token}` } })
      await conform('DELETE', '/api/v1/profile/me', own.clone())
      expect(own.status).toBe(409)
      expect(((await own.json()) as { code: string }).code).toBe('last_people_manager')
    }

    expect((await call('PUT', `/${boSub}`, { people_manager: true })).status).toBe(200)
    expect((await call('PUT', `/${boSub}`, { people_manager: false })).status).toBe(200)
  })

  it('does not find accounts that are not there, and deletes one that is', async () => {
    const nobody = '7f9c2a40-0000-4000-8000-000000000001'
    expect((await call('PUT', `/${nobody}`, { active: false })).status).toBe(404)
    expect((await call('DELETE', `/${nobody}`)).status).toBe(404)
    expect((await call('PUT', `/${boSub}`, {})).status).toBe(400)

    const leaver = await provider.inviteAndAccept()
    const { id } = (await find(leaver.email))!
    expect((await call('DELETE', `/${id}`)).status).toBe(200)
    expect(await find(leaver.email)).toBeUndefined()

    let recorded = 0
    for (let i = 0; i < 40 && recorded === 0; i++) {
      const res = await provider.admin(`/api/v1/audit/logs?action=user.deleted&resource_id=${id}&limit=5`)
      const logs = ((await res.json()) as { logs: { user_id?: string }[] }).logs
      recorded = logs.length
      if (recorded === 0) await new Promise((r) => setTimeout(r, 250))
    }
    expect(recorded).toBe(1)
  })

  it('closes at once when the mark is taken away', async () => {
    expect((await mark(minaSub, false)).status).toBe(200)
    expect((await call('GET', '')).status).toBe(403)
  })
})
