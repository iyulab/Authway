import { createServer, type Server } from 'node:http'
import type { AddressInfo } from 'node:net'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, REDIRECT_URI, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)

const WITH_REFRESH = ['openid', 'profile', 'email', 'offline_access']
const AUDIENCE = 'https://cimd-api.conformance.example.test'

// A client that was never registered uses the address of a document that
// describes it as its client_id (OAuth Client ID Metadata Document). A tenant
// lets such clients in by the address prefixes it trusts; anything else is
// refused before the authorization server sees the request.
//
// The suite serves the documents itself, over plain http on this machine: the
// provider under test allows that only in development, as it allows the
// suite's other receivers.
describe.skipIf(!(await provider.offers('client_metadata_documents')))('clients that bring their own registration', () => {
  let server: Server
  let base: string
  const documents = new Map<string, Record<string, unknown>>()
  const reads = new Map<string, number>()
  let tenant: string
  let other: string | undefined
  let user: TestUser
  let sub: string | undefined

  const policy = (tenantId: string, body: unknown) =>
    provider.admin(`/api/v1/tenants/${tenantId}/client-metadata-policy`, { method: 'PUT', body: JSON.stringify(body) })

  // A document in the shape MCP clients publish: loopback redirect URIs
  // without a port, a public client.
  const publish = (path: string, overrides: Record<string, unknown> = {}): TestClient => {
    const clientId = `${base}${path}`
    documents.set(new URL(clientId).pathname, {
      client_id: clientId,
      client_name: 'Conformance tool',
      redirect_uris: [REDIRECT_URI.replace(/:\d+\//, '/')],
      grant_types: ['authorization_code', 'refresh_token'],
      response_types: ['code'],
      token_endpoint_auth_method: 'none',
      ...overrides,
    })
    return { id: '', clientId, redirectUri: REDIRECT_URI }
  }

  const registration = async (clientId: string) => {
    const res = await provider.admin(`/api/v1/clients?tenant_id=${tenant}&limit=100`)
    expect(res.status).toBe(200)
    const page = (await res.json()) as { clients: { id: string; client_id: string; name: string; active: boolean; metadata_document_read_at: string | null; audience?: string[]; access_token_strategy?: string | null }[] }
    return page.clients.find((c) => c.client_id === clientId)
  }

  beforeAll(async () => {
    server = createServer((req, res) => {
      const path = new URL(req.url ?? '/', 'http://x').pathname
      reads.set(path, (reads.get(path) ?? 0) + 1)
      const doc = documents.get(path)
      if (!doc) {
        res.writeHead(404).end()
        return
      }
      res.writeHead(200, { 'Content-Type': 'application/json', 'Cache-Control': 'max-age=300' }).end(JSON.stringify(doc))
    })
    await new Promise<void>((resolve) => server.listen(0, resolve))
    base = `http://${config.callbackHost}:${(server.address() as AddressInfo).port}/conformance-${randomToken(4).toLowerCase()}/`
    tenant = await provider.tenantId()
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    await policy(tenant, { prefixes: [], audience: [], scopes: [] })
    if (other) await provider.admin(`/api/v1/tenants/${other}`, { method: 'DELETE' })
    const left = await provider.admin(`/api/v1/clients?tenant_id=${tenant}&limit=100`)
    for (const c of ((await left.json()) as { clients: { id: string; client_id: string }[] }).clients) {
      if (c.client_id.startsWith(base)) await provider.admin(`/api/v1/clients/${c.id}`, { method: 'DELETE' })
    }
    if (sub) await provider.deleteUser(sub)
    await new Promise<void>((resolve) => server.close(() => resolve()))
  })

  // The document the provider's backend serves (a deployment routes the
  // issuer's discovery address to it; the authorization server's own is what
  // an issuer that is not routed shows).
  it('says so in discovery', async () => {
    const res = await fetch(`${config.api}/.well-known/openid-configuration`)
    expect(res.status).toBe(200)
    const d = (await res.json()) as Record<string, unknown>
    expect(d.client_id_metadata_document_supported).toBe(true)
    expect((await provider.discovery()).authorization_endpoint).toBe(d.authorization_endpoint)
  })

  it('refuses a client no tenant trusts, at the error screen, before reading its document', async () => {
    const tool = publish('untrusted.json')
    const at = await provider.authorize(tool)
    expect(at.searchParams.get('error')).toBe('invalid_client')
    expect(at.toString().startsWith(REDIRECT_URI)).toBe(false)
    expect(reads.get(new URL(tool.clientId).pathname)).toBeUndefined()
    expect(await registration(tool.clientId)).toBeUndefined()
  })

  it('lets a trusted client sign a person in, registered with what the tenant set', async () => {
    const set = await policy(tenant, { prefixes: [base], audience: [AUDIENCE], scopes: WITH_REFRESH, access_token_strategy: 'jwt' })
    await conform('PUT', '/api/v1/tenants/{id}/client-metadata-policy', set.clone())
    expect(set.status, await set.clone().text()).toBe(200)
    const read = await provider.admin(`/api/v1/tenants/${tenant}/client-metadata-policy`)
    await conform('GET', '/api/v1/tenants/{id}/client-metadata-policy', read.clone())
    expect(((await read.json()) as { prefixes: string[] }).prefixes).toEqual([base])

    // The document lists the loopback address without a port; the client
    // listens on one it chose.
    const tool = publish('tool.json', { audience: ['https://chosen-by-the-client.example.test'], scope: 'admin' })
    const outcome = await provider.login(tool, user, { scopes: WITH_REFRESH })
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    sub = outcome.sub
    expect(outcome.tokens.refresh_token).toBeTruthy()

    const registered = await registration(tool.clientId)
    expect(registered).toBeDefined()
    expect(registered!.metadata_document_read_at).not.toBeNull()
    expect(registered!.name).toBe(`Conformance tool (${new URL(base).host})`)
    expect(registered!.audience).toEqual([AUDIENCE])
    // The tenant's resource servers validate tokens themselves: the format is the tenant's.
    expect(registered!.access_token_strategy).toBe('jwt')
    expect(outcome.tokens.access_token.split('.')).toHaveLength(3)

    const refreshed = await provider.refresh(tool, outcome.tokens.refresh_token!)
    expect(refreshed.status, refreshed.error).toBe(200)
  })

  it('refuses a document that names another client, or asks for a secret', async () => {
    for (const [path, overrides] of [
      ['impostor.json', { client_id: `${base}someone-else.json` }],
      ['secret.json', { token_endpoint_auth_method: 'client_secret_basic' }],
    ] as const) {
      const tool = publish(path, overrides)
      const at = await provider.authorize(tool)
      expect(at.searchParams.get('error'), `${path}: ${at}`).toBe('invalid_client')
      expect(await registration(tool.clientId)).toBeUndefined()
    }
  })

  it('gives an address to one tenant only', async () => {
    const res = await provider.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance metadata documents', slug: `conformance-${randomToken(4).toLowerCase()}` }),
    })
    expect(res.status).toBe(201)
    other = ((await res.json()) as { id: string }).id
    const overlapping = await policy(other, { prefixes: [`${base}tool`], audience: [], scopes: [] })
    expect(overlapping.status).toBe(400)
    expect(((await overlapping.json()) as { code: string }).code).toBe('invalid_request')
  })

  it('turns off the clients a prefix taken off the list covered, which ends their tokens', async () => {
    const tool = publish('leaving.json')
    const outcome = await provider.login(tool, user, { scopes: WITH_REFRESH })
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return

    const narrowed = await policy(tenant, { prefixes: [`${base}tool.json`], audience: [`${AUDIENCE}/v2`], scopes: WITH_REFRESH, access_token_strategy: 'opaque' })
    expect(narrowed.status).toBe(200)
    expect((await registration(tool.clientId))!.active).toBe(false)
    // A client the policy still trusts takes what it sets now.
    const stays = (await registration(`${base}tool.json`))!
    expect(stays.audience).toEqual([`${AUDIENCE}/v2`])
    expect(stays.access_token_strategy).toBe('opaque')
    expect((await provider.refresh(tool, outcome.tokens.refresh_token!)).status).toBeGreaterThanOrEqual(400)
    const again = await provider.authorize(tool)
    expect(again.searchParams.get('error')).toBe('invalid_client')
  })
})
