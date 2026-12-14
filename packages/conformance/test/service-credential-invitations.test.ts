import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type TestClient } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

interface Invitation {
  id: string
  email: string
  client?: { client_id: string }
}

// An application that admits its own users sends the invitations from its
// backend with a service credential of its tenant — never with the
// deployment's administration key at runtime. The credential invites into its
// own tenant only, names only its tenant's applications, and needs the scope.
describe.skipIf(!(await provider.offers('multi_tenant')))('a service credential invites people into its tenant', () => {
  let tenant: string
  let app: TestClient
  const issued: string[] = []
  let inviter: string
  let readOnly: string
  let invitation: Invitation

  async function credential(scopes: string[]): Promise<string> {
    const res = await provider.admin(`/api/v1/tenants/${tenant}/service-clients`, {
      method: 'POST',
      body: JSON.stringify({ name: `conformance-inviter-${randomToken(4)}`, scopes }),
    })
    await conform('POST', '/api/v1/tenants/{id}/service-clients', res.clone())
    expect(res.status, await res.clone().text()).toBe(201)
    const { service_client: svc, credentials } = (await res.json()) as {
      service_client: { id: string }
      credentials: { client_id: string; client_secret: string }
    }
    issued.push(svc.id)
    const { token_endpoint } = await provider.discovery()
    const granted = await fetch(token_endpoint, {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams({ grant_type: 'client_credentials', client_id: credentials.client_id, client_secret: credentials.client_secret }),
    })
    expect(granted.status).toBe(200)
    return ((await granted.json()) as { access_token: string }).access_token
  }

  function as(token: string, path: string, init: RequestInit & { tenant?: string } = {}): Promise<Response> {
    const headers = new Headers(init.headers)
    headers.set('Authorization', `Bearer ${token}`)
    if (init.tenant) headers.set('X-Tenant-ID', init.tenant)
    if (init.body) headers.set('Content-Type', 'application/json')
    return fetch(`${config.api}${path}`, { ...init, headers })
  }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    app = await provider.createPublicClient()
    inviter = await credential(['admin.invitations:write'])
    readOnly = await credential(['admin.users:read'])
  })

  afterAll(async () => {
    if (invitation) await provider.admin(`/api/v1/invitations/${invitation.id}`, { method: 'DELETE' })
    for (const id of issued) await provider.admin(`/api/v1/tenants/${tenant}/service-clients/${id}`, { method: 'DELETE' })
    await provider.deleteClient(app)
  })

  it('invites into its tenant for one of its applications, lists, resends and revokes', async () => {
    const email = `conformance-${randomToken(6)}@example.test`
    const created = await as(inviter, '/api/v1/invitations', { method: 'POST', body: JSON.stringify({ email, client_id: app.clientId }) })
    await conform('POST', '/api/v1/invitations', created.clone())
    expect(created.status, await created.clone().text()).toBe(201)
    invitation = ((await created.json()) as { invitation: Invitation }).invitation
    expect(invitation.email).toBe(email)
    expect(invitation.client?.client_id).toBe(app.clientId)

    const listed = await as(inviter, '/api/v1/invitations')
    await conform('GET', '/api/v1/invitations', listed.clone())
    expect(listed.status).toBe(200)
    expect(JSON.stringify(await listed.json())).toContain(invitation.id)

    const resent = await as(inviter, `/api/v1/invitations/${invitation.id}/resend`, { method: 'POST' })
    await conform('POST', '/api/v1/invitations/{id}/resend', resent.clone())
    expect(resent.status, await resent.clone().text()).toBe(200)

    const revoked = await as(inviter, `/api/v1/invitations/${invitation.id}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/invitations/{id}', revoked.clone())
    expect(revoked.status, await revoked.clone().text()).toBeLessThan(300)

    // The invitation names no inviter, so the audit log is what says who sent
    // it. An entry is written just after the change it records.
    let entries: { action: string; actor_type?: string }[] = []
    for (let i = 0; i < 20 && !entries.some((e) => e.action === 'invitation.revoked'); i++) {
      const logs = await provider.admin(`/api/v1/audit/logs?resource_id=${invitation.id}`, { headers: { 'X-Tenant-ID': tenant } })
      await conform('GET', '/api/v1/audit/logs', logs.clone())
      expect(logs.status).toBe(200)
      entries = ((await logs.json()) as { logs: { action: string; actor_type?: string }[] }).logs
      if (!entries.some((e) => e.action === 'invitation.revoked')) await new Promise((r) => setTimeout(r, 250))
    }
    expect(entries.map((e) => e.action)).toEqual(expect.arrayContaining(['invitation.created', 'invitation.resent', 'invitation.revoked']))
    expect(entries.every((e) => e.actor_type === 'service_client')).toBe(true)
  })

  it('names no application outside its tenant, reaches no other tenant, and needs the scope', async () => {
    const foreign = await as(inviter, '/api/v1/invitations', {
      method: 'POST',
      body: JSON.stringify({ email: `conformance-${randomToken(6)}@example.test`, client_id: `elsewhere-${randomToken(6)}` }),
    })
    await conform('POST', '/api/v1/invitations', foreign.clone())
    expect(foreign.status).toBe(400)
    expect(((await foreign.json()) as { code: string }).code).toBe('unknown_client')

    const elsewhere = await as(inviter, '/api/v1/invitations', { tenant: crypto.randomUUID() })
    await conform('GET', '/api/v1/invitations', elsewhere.clone())
    expect(elsewhere.status).toBe(404)

    const unscoped = await as(readOnly, '/api/v1/invitations', {
      method: 'POST',
      body: JSON.stringify({ email: `conformance-${randomToken(6)}@example.test` }),
    })
    await conform('POST', '/api/v1/invitations', unscoped.clone())
    expect(unscoped.status).toBe(403)
  })
})
