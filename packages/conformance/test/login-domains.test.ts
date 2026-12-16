import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type TestClient } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

interface LoginDomain {
  host: string
  proved: boolean
  record_name: string
  record_type: string
  record_value: string
}

// A tenant registers a host for its login screen and proves it controls it
// with a DNS record; a client that names a proved host has its sign-in and
// consent screens open there. These scenarios hold the parts no DNS record is
// needed for: what a tenant may register, that registering claims nothing,
// that an unproved host is never used, and what a client may name.
describe.skipIf(!(await provider.offers('login_domains')))('login domains', () => {
  let tenant: string
  let otherTenant: string
  const clients: TestClient[] = []
  // A name under .invalid, which never resolves (RFC 6761): it can be
  // registered and is never proved.
  const host = `login-${randomToken(4).toLowerCase()}.conformance.invalid`
  const domains = (t: string) => `/api/v1/tenants/${t}/login-domains`

  const add = async (t: string, h: string) => {
    const res = await provider.admin(domains(t), { method: 'POST', body: JSON.stringify({ host: h }) })
    await conform('POST', '/api/v1/tenants/{id}/login-domains', res.clone())
    return res
  }

  beforeAll(async () => {
    tenant = await provider.tenantId()
    const res = await provider.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance other tenant', slug: `conformance-${randomToken(4).toLowerCase()}` }),
    })
    expect(res.status).toBe(201)
    otherTenant = ((await res.json()) as { id: string }).id
  })

  afterAll(async () => {
    for (const c of clients) await provider.deleteClient(c)
    await provider.admin(`${domains(tenant)}/${host}`, { method: 'DELETE' })
    if (otherTenant) await provider.admin(`/api/v1/tenants/${otherTenant}`, { method: 'DELETE' })
  })

  it('registers a host with the record that proves it, and lets no registration keep another tenant out', async () => {
    const res = await add(tenant, host.toUpperCase())
    expect(res.status).toBe(201)
    const d = (await res.json()) as LoginDomain
    expect(d.host).toBe(host)
    expect(d.proved).toBe(false)
    expect(d.record_name).toBe(`_authway-challenge.${host}`)
    expect(d.record_type).toBe('TXT')
    expect(d.record_value.length).toBeGreaterThan(20)

    // Registering it again changes nothing; another tenant registering it gets
    // a challenge of its own — whoever proves the host has it.
    const again = await add(tenant, host)
    expect(((await again.json()) as LoginDomain).record_value).toBe(d.record_value)
    const other = await add(otherTenant, host)
    expect(other.status).toBe(201)
    expect(((await other.json()) as LoginDomain).record_value).not.toBe(d.record_value)

    const listed = await provider.admin(domains(tenant))
    await conform('GET', '/api/v1/tenants/{id}/login-domains', listed.clone())
    expect(((await listed.json()) as { login_domains: LoginDomain[] }).login_domains.map((x) => x.host)).toContain(host)
  })

  it("refuses a host that is not a public name, or is the deployment's own", async () => {
    const issuer = new URL((await provider.discovery()).issuer).hostname
    for (const bad of ['10.0.0.1', 'localhost', 'intranet', 'https://login.example.com', 'login.example.com:8443', issuer]) {
      const res = await add(tenant, bad)
      expect(res.status, bad).toBe(400)
      expect(((await res.json()) as { code: string }).code, bad).toBe('invalid_host')
    }
  })

  it('proves a host only by its record, and never uses one that is not proved', async () => {
    const res = await provider.admin(`${domains(tenant)}/${host}/verify`, { method: 'POST' })
    await conform('POST', '/api/v1/tenants/{id}/login-domains/{host}/verify', res.clone())
    expect(res.status).toBe(409)
    expect(((await res.json()) as { code: string }).code).toBe('not_proved')

    // A client may name it, but its screens stay on the deployment's own.
    const client = await provider.createPublicClient()
    clients.push(client)
    const named = await provider.admin(`/api/v1/clients/${client.id}`, { method: 'PUT', body: JSON.stringify({ login_domain: host }) })
    expect(named.status, await named.clone().text()).toBe(200)
    const screen = await provider.authorize(client)
    const flow = screen.searchParams.get('flow')
    expect(flow, screen.href).toBeTruthy()
    expect(screen.hostname).not.toBe(host)

    // And a page at the host is not let into the flow routes.
    for (const kind of ['login-flows', 'consent-flows', 'logout-flows']) {
      const preflight = await fetch(`${config.api}/api/v1/${kind}/${encodeURIComponent(flow!)}`, {
        method: 'OPTIONS',
        headers: { Origin: `https://${host}`, 'Access-Control-Request-Method': 'POST' },
      })
      expect(preflight.headers.get('access-control-allow-origin'), kind).toBeNull()
    }
  })

  it('lets a client name only a host its own tenant registered', async () => {
    const client = await provider.createPublicClient()
    clients.push(client)
    const res = await provider.admin(`/api/v1/clients/${client.id}`, {
      method: 'PUT',
      body: JSON.stringify({ login_domain: `elsewhere-${randomToken(4).toLowerCase()}.conformance.invalid` }),
    })
    expect(res.status).toBe(400)
    expect(((await res.json()) as { code: string }).code).toBe('login_domain_not_registered')
  })

  // A mail link sent for an application with a proved login domain opens at
  // that host, and is redeemed from there or from the deployment's own pages.
  // With no DNS record to prove one, this holds the rest: a page on a host
  // that is not proved neither reads nor accepts an invitation, which stays
  // open for the page the mail opened, the deployment's screen.
  it('lets no page on a host that is not proved redeem a mail link', async () => {
    const { token, link } = await provider.invite()
    const origin = `https://${host}`
    const shown = await fetch(`${config.api}/api/v1/invitations/token/${encodeURIComponent(token)}`, { headers: { Origin: origin } })
    await conform('GET', '/api/v1/invitations/token/{token}', shown.clone())
    expect(shown.status).toBe(403)
    expect(((await shown.json()) as { code: string }).code).toBe('origin_not_allowed')

    const body = JSON.stringify({ token, password: `Cf-${randomToken(12)}`, name: 'Conformance User' })
    const refused = await fetch(`${config.api}/api/v1/invitations/accept`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Origin: origin },
      body,
    })
    await conform('POST', '/api/v1/invitations/accept', refused.clone())
    expect(refused.status).toBe(403)
    expect(((await refused.json()) as { code: string }).code).toBe('origin_not_allowed')

    // The page the mail opened — the deployment's screen — accepts it.
    const accepted = await fetch(`${config.api}/api/v1/invitations/accept`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Origin: link.origin },
      body,
    })
    await conform('POST', '/api/v1/invitations/accept', accepted.clone())
    expect(accepted.status).toBe(200)
  })

  // A sign-in accepted at a proved host is offered a passkey for it; the offer
  // is the only thing that lets the host's screen make one. Proving a host
  // needs a DNS record, so this holds the refusals: an offer the server did not
  // make, on any flow, starts and stores nothing.
  it('takes up no passkey offer it did not make', async () => {
    const caps = (await (await fetch(`${config.api}/api/v1/capabilities`)).json()) as { passkeys?: boolean }
    const flow = randomToken(16)
    for (const step of ['begin', 'finish'] as const) {
      const body =
        step === 'begin'
          ? { passkey_offer: randomToken(16) }
          : { passkey_offer: randomToken(16), ceremony_id: randomToken(8), credential: { id: 'AQID', type: 'public-key', response: {} } }
      const res = await fetch(`${config.api}/api/v1/login-flows/${flow}/passkey-offer/${step}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      })
      await conform('POST', `/api/v1/login-flows/{flow}/passkey-offer/${step}`, res.clone())
      if (caps.passkeys) {
        expect(res.status).toBe(400)
        expect(((await res.json()) as { code?: string }).code).toBe('offer_expired')
      } else {
        expect(res.status).toBe(404)
      }
    }
  })

  it("removes a host, and the clients that named it open the deployment's screen again", async () => {
    const client = await provider.createPublicClient()
    clients.push(client)
    const h = `gone-${randomToken(4).toLowerCase()}.conformance.invalid`
    expect((await add(tenant, h)).status).toBe(201)
    expect((await provider.admin(`/api/v1/clients/${client.id}`, { method: 'PUT', body: JSON.stringify({ login_domain: h }) })).status).toBe(200)

    const removed = await provider.admin(`${domains(tenant)}/${h}`, { method: 'DELETE' })
    await conform('DELETE', '/api/v1/tenants/{id}/login-domains/{host}', removed.clone())
    expect(removed.status).toBe(204)
    const read = await provider.admin(`/api/v1/clients/${client.id}`)
    const body = (await read.json()) as { client?: { login_domain?: string }; login_domain?: string }
    expect((body.client ?? body).login_domain).toBe('')
  })
})
