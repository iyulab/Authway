import { decodeJwt } from 'jose'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { randomToken } from '../src/pkce.js'
import { Provider, REDIRECT_URI, TOKEN_EXCHANGE_GRANT, type TestClient } from '../src/provider.js'

const provider = new Provider(loadConfig())
const TICKET = 'urn:authway:params:oauth:token-type:sign-in-ticket'

// The access token of an account a program operates in one call and with no
// browser: the ticket an administrator issued for it, exchanged by the client
// it was issued for.
describe.skipIf(!(await provider.offers('ticket_exchange')))('a sign-in ticket exchanged for an access token', () => {
  let tenant: string
  let restore: Record<string, unknown>
  let open: TestClient
  let confidential: TestClient
  let account: string
  const created: string[] = []

  const settings = async (change: Record<string, unknown>) => {
    const res = await provider.admin(`/api/v1/tenants/${tenant}`, { method: 'PUT', body: JSON.stringify({ settings: { ...restore, ...change } }) })
    expect(res.status, await res.clone().text()).toBe(200)
  }

  const create = async (kind: string) => {
    const res = await provider.admin('/api/v1/users', {
      method: 'POST',
      body: JSON.stringify({ email: `conformance-${randomToken(6)}@example.test`, name: 'Conformance program', account_kind: kind }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    const { id } = ((await res.json()) as { user: { id: string } }).user
    created.push(id)
    return id
  }

  const ticket = async (client: TestClient, id = account) => {
    const res = await provider.admin(`/api/v1/users/${id}/sign-in-tickets`, { method: 'POST', body: JSON.stringify({ client_id: client.clientId }) })
    expect(res.status, await res.clone().text()).toBe(201)
    return ((await res.json()) as { ticket: string }).ticket
  }

  const exchange = async (client: TestClient, subject: string, extra: Record<string, string> = {}, auth?: Record<string, string>) => {
    const { token_endpoint } = await provider.discovery()
    const res = await fetch(token_endpoint, {
      method: 'POST',
      body: new URLSearchParams({
        grant_type: TOKEN_EXCHANGE_GRANT,
        subject_token: subject,
        subject_token_type: TICKET,
        ...(auth ?? { client_id: client.clientId, ...(client.secret ? { client_secret: client.secret } : {}) }),
        ...extra,
      }),
    })
    return { status: res.status, headers: res.headers, body: (await res.json()) as Record<string, unknown> }
  }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    const shown = await provider.admin(`/api/v1/tenants/${tenant}`)
    restore = ((await shown.json()) as { settings?: Record<string, unknown> }).settings ?? {}
    await settings({ automation_accounts: true })
    open = await provider.createPublicClient({ skipConsent: true, jwtAccessTokens: true })
    const made = await provider.admin('/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({
        tenant_id: tenant,
        name: `conformance-${randomToken(4)}`,
        public: false,
        redirect_uris: [REDIRECT_URI],
        grant_types: ['authorization_code'],
        scopes: ['openid'],
        skip_consent: true,
      }),
    })
    expect(made.status, await made.clone().text()).toBe(201)
    const { client, credentials } = (await made.json()) as { client: { id: string; client_id: string }; credentials: { client_secret: string } }
    confidential = { id: client.id, clientId: client.client_id, secret: credentials.client_secret }
    account = await create('automation')
  })

  afterAll(async () => {
    for (const id of created) await provider.deleteUser(id)
    await provider.admin(`/api/v1/tenants/${tenant}`, { method: 'PUT', body: JSON.stringify({ settings: restore }) })
    await provider.deleteClient(open)
    await provider.deleteClient(confidential)
  })

  it('gives a public client a short token that says what it is', async () => {
    const got = await exchange(open, await ticket(open))
    expect(got.status, JSON.stringify(got.body)).toBe(200)
    expect(got.headers.get('cache-control')).toContain('no-store')
    expect(String(got.body.token_type).toLowerCase()).toBe('bearer')
    expect(got.body.expires_in as number).toBeLessThanOrEqual(300)
    expect(got.body.issued_token_type).toBe('urn:ietf:params:oauth:token-type:access_token')
    expect(got.body.refresh_token).toBeUndefined()
    expect(got.body.id_token).toBeUndefined()
    const claims = decodeJwt(got.body.access_token as string)
    expect(claims.sub).toBe(account)
    expect(claims.account_kind).toBe('automation')
    expect(claims.act).toBeUndefined()
    expect(claims.client_id).toBe(open.clientId)
  })

  it('gives a confidential client one only with its secret, and a refused try does not use the ticket up', async () => {
    const once = await ticket(confidential)
    const wrong = await exchange(confidential, once, {}, { client_id: confidential.clientId, client_secret: 'not-it' })
    expect(wrong.status).toBe(401)
    expect(wrong.body.error).toBe('invalid_client')
    const right = await exchange(confidential, once)
    expect(right.status, JSON.stringify(right.body)).toBe(200)
  })

  it('takes a ticket once, at its own client', async () => {
    const once = await ticket(open)
    const elsewhere = await exchange(confidential, once)
    expect(elsewhere.status).toBe(400)
    expect(elsewhere.body.error).toBe('invalid_grant')
    expect((await exchange(open, once)).status).toBe(200)
    const again = await exchange(open, once)
    expect(again.status).toBe(400)
    expect(again.body.error).toBe('invalid_grant')
    expect((await exchange(open, `not-${randomToken(16)}`)).body.error).toBe('invalid_grant')
  })

  it('gives one of two that come at once', async () => {
    const once = await ticket(open)
    const both = await Promise.all([exchange(open, once), exchange(open, once)])
    expect(both.map((r) => r.status).sort()).toEqual([200, 400])
  })

  it('grants no scope the client is not registered for, and none that outlives the token', async () => {
    expect((await exchange(open, await ticket(open), { scope: 'openid not-registered' })).body.error).toBe('invalid_scope')
    const got = await exchange(open, await ticket(open), { scope: 'openid profile' })
    expect(got.status, JSON.stringify(got.body)).toBe(200)
    // An answer leaves the scope out when it is the one asked for (RFC 6749 section 5.1).
    expect(String(got.body.scope ?? 'openid profile').split(' ').sort()).toEqual(['openid', 'profile'])
    expect((await exchange(open, await ticket(open), { scope: 'openid offline_access' })).body.refresh_token).toBeUndefined()
  })

  it('gives nothing for a person, for a suspended account, or once the tenant allows no such accounts', async () => {
    const person = await create('person')
    expect((await exchange(open, await ticket(open, person))).body.error).toBe('invalid_grant')

    const other = await create('automation')
    const suspended = await ticket(open, other)
    expect((await provider.admin(`/api/v1/users/${other}`, { method: 'PUT', body: JSON.stringify({ active: false }) })).status).toBe(200)
    expect((await exchange(open, suspended)).body.error).toBe('invalid_grant')

    const late = await ticket(open)
    await settings({ automation_accounts: false })
    try {
      expect((await exchange(open, late)).body.error).toBe('invalid_grant')
    } finally {
      await settings({ automation_accounts: true })
    }
  })
})
