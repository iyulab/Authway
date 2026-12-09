import { createRemoteJWKSet, jwtVerify } from 'jose'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { randomToken } from '../src/pkce.js'
import { Provider, REDIRECT_URI, type TestClient, type TestUser, type Tokens } from '../src/provider.js'

const provider = new Provider(loadConfig())

/** Two resource servers the client is registered for, named as absolute URIs. */
const ORDERS = 'https://orders-api.conformance.example'
const BILLING = 'https://billing-api.conformance.example/v1'
/** A resource server the client is not registered for. */
const STRANGER = 'https://stranger-api.conformance.example'

// An application names the resource server a token is for with `resource`
// (RFC 8707), as MCP clients do. The client's registration is the closed list
// of what it may name: a value outside it is refused, never passed over.
describe('resource indicators', () => {
  let client: TestClient
  let user: TestUser
  let sub: string | undefined
  let issuer: string
  let keys: ReturnType<typeof createRemoteJWKSet>

  async function audienceOf(accessToken: string): Promise<string[]> {
    const { payload } = await jwtVerify(accessToken, keys, { issuer })
    return payload.aud as string[]
  }

  async function signIn(authorizeParams: Record<string, string>, tokenParams: Record<string, string> = {}): Promise<Tokens> {
    const outcome = await provider.login(client, user, { scopes: ['openid', 'offline_access'], authorizeParams, tokenParams })
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    sub = outcome.sub
    return outcome.tokens
  }

  beforeAll(async () => {
    const d = await provider.discovery()
    issuer = d.issuer
    keys = createRemoteJWKSet(new URL(d.jwks_uri))

    const res = await provider.admin('/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({
        tenant_id: await provider.tenantId(),
        name: `conformance-ri-${randomToken(4)}`,
        public: true,
        redirect_uris: [REDIRECT_URI],
        allowed_origins: ['http://localhost:9999'],
        grant_types: ['authorization_code', 'refresh_token'],
        scopes: ['openid', 'offline_access'],
        access_token_strategy: 'jwt',
        audience: [ORDERS, BILLING],
      }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    const { client: created } = (await res.json()) as { client: { id: string; client_id: string } }
    client = { id: created.id, clientId: created.client_id }
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    if (sub) await provider.deleteUser(sub)
    if (client) await provider.deleteClient(client)
  })

  describe('at the authorization request', () => {
    // Each of these reaches the application before anyone signs in.
    for (const [why, value] of [
      ['not registered', STRANGER],
      ['registered only without the trailing slash', `${ORDERS}/`],
      ['with a fragment', `${ORDERS}#part`],
      ['not an absolute URI', 'orders-api'],
    ] as const) {
      it(`refuses a resource ${why} with invalid_target`, async () => {
        const stop = await provider.refusedAuthorization(client, { resource: value }, ['openid'])
        expect(`${stop.origin}${stop.pathname}`).toBe(REDIRECT_URI)
        expect(stop.searchParams.get('error')).toBe('invalid_target')
        expect(stop.searchParams.has('code')).toBe(false)
      })
    }

    it('grants exactly the resource server named', async () => {
      const tokens = await signIn({ resource: ORDERS }, { resource: ORDERS })
      expect(await audienceOf(tokens.access_token)).toEqual([ORDERS])
    })

    it('grants every registered resource server when none is named', async () => {
      const tokens = await signIn({})
      expect((await audienceOf(tokens.access_token)).sort()).toEqual([BILLING, ORDERS].sort())
    })

    // A caller that signs in on the flow without the screen first asking what
    // to show is refused all the same: the request does not end in a grant
    // with the value dropped.
    it('refuses a resource not registered when the sign-in skips the screen\'s question', async () => {
      const ended = await provider.signInWithoutAsking(client, user, { resource: STRANGER }, ['openid'])
      if ('refusedAt' in ended) {
        expect(ended.refusedAt.searchParams.get('error')).toBe('invalid_target')
      } else {
        expect(ended.outcome.kind).toBe('rejected')
        expect(ended.outcome.kind === 'rejected' ? ended.outcome.body : '').toContain('error=invalid_target')
      }
    })

    // A session, and an application the user is not asked about, carry no
    // resource server from one authorization request to the next.
    it('grants what each request names when the session and the consent are reused', async () => {
      const res = await provider.admin('/api/v1/clients', {
        method: 'POST',
        body: JSON.stringify({
          tenant_id: await provider.tenantId(),
          name: `conformance-ri-skip-${randomToken(4)}`,
          public: true,
          skip_consent: true,
          redirect_uris: [REDIRECT_URI],
          allowed_origins: ['http://localhost:9999'],
          grant_types: ['authorization_code', 'refresh_token'],
          scopes: ['openid'],
          access_token_strategy: 'jwt',
          audience: [ORDERS, BILLING],
        }),
      })
      expect(res.status, await res.clone().text()).toBe(201)
      const { client: created } = (await res.json()) as { client: { id: string; client_id: string } }
      const trusted: TestClient = { id: created.id, clientId: created.client_id }
      try {
        const first = await provider.login(trusted, user, { scopes: ['openid'], authorizeParams: { resource: ORDERS }, tokenParams: { resource: ORDERS } })
        if (first.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(first)}`)
        expect(await audienceOf(first.tokens.access_token)).toEqual([ORDERS])

        const second = await provider.reauthorize(first.browser, trusted, ['openid'], { authorize: { resource: BILLING }, token: { resource: BILLING } })
        expect(await audienceOf(second.access_token)).toEqual([BILLING])

        const third = await provider.reauthorize(first.browser, trusted, ['openid'])
        expect((await audienceOf(third.access_token)).sort()).toEqual([BILLING, ORDERS].sort())
      } finally {
        await provider.deleteClient(trusted)
      }
    })
  })

  describe('at the token endpoint', () => {
    it('refuses a code exchange naming another resource server than the grant', async () => {
      await expect(signIn({ resource: ORDERS }, { resource: BILLING })).rejects.toThrow(/invalid_target/)
    })

    it('refuses a code exchange naming a resource server the client is not registered for', async () => {
      await expect(signIn({ resource: ORDERS }, { resource: STRANGER })).rejects.toThrow(/invalid_target/)
    })

    it('keeps the grant\'s resource server on every refresh', async () => {
      const first = await signIn({ resource: ORDERS }, { resource: ORDERS })
      expect(first.refresh_token).toBeTruthy()

      // Without `resource`, and with the same one: the token is for what the grant holds.
      const plain = await provider.refresh(client, first.refresh_token!)
      expect(plain.status, plain.error).toBe(200)
      expect(await audienceOf(plain.tokens!.access_token)).toEqual([ORDERS])

      const named = await provider.refresh(client, plain.tokens!.refresh_token!, { resource: ORDERS })
      expect(named.status, named.error).toBe(200)
      expect(await audienceOf(named.tokens!.access_token)).toEqual([ORDERS])
    })

    it('refuses a refresh naming another resource server, and the refresh token stays usable', async () => {
      const first = await signIn({ resource: ORDERS }, { resource: ORDERS })

      for (const value of [BILLING, STRANGER]) {
        const refused = await provider.refresh(client, first.refresh_token!, { resource: value })
        expect(refused.status).toBe(400)
        expect(refused.error).toBe('invalid_target')
      }

      const after = await provider.refresh(client, first.refresh_token!, { resource: ORDERS })
      expect(after.status, after.error).toBe(200)
      expect(await audienceOf(after.tokens!.access_token)).toEqual([ORDERS])
    })

    // An access token a resource server checks with the provider (not a JWT)
    // is held to the same rule: the token request names the grant's
    // resource servers, or gets no token.
    it('holds a client with opaque access tokens to the same rule', async () => {
      const res = await provider.admin('/api/v1/clients', {
        method: 'POST',
        body: JSON.stringify({
          tenant_id: await provider.tenantId(),
          name: `conformance-ri-opaque-${randomToken(4)}`,
          public: true,
          redirect_uris: [REDIRECT_URI],
          allowed_origins: ['http://localhost:9999'],
          grant_types: ['authorization_code', 'refresh_token'],
          scopes: ['openid', 'offline_access'],
          audience: [ORDERS, BILLING],
        }),
      })
      expect(res.status, await res.clone().text()).toBe(201)
      const { client: created } = (await res.json()) as { client: { id: string; client_id: string } }
      const opaque: TestClient = { id: created.id, clientId: created.client_id }
      try {
        const scopes = ['openid', 'offline_access']
        const named = await provider.login(opaque, user, { scopes, authorizeParams: { resource: ORDERS }, tokenParams: { resource: ORDERS } })
        expect(named.kind).toBe('code')
        if (named.kind !== 'code') return
        const refreshed = await provider.refresh(opaque, named.tokens.refresh_token!, { resource: ORDERS })
        expect(refreshed.status, refreshed.error).toBe(200)

        await expect(provider.login(opaque, user, { scopes, authorizeParams: { resource: ORDERS }, tokenParams: { resource: BILLING } })).rejects.toThrow(/invalid_target/)
      } finally {
        await provider.deleteClient(opaque)
      }
    })

    it('does not narrow a grant for several resource servers to one', async () => {
      const first = await signIn({})
      const refused = await provider.refresh(client, first.refresh_token!, { resource: ORDERS })
      expect(refused.status).toBe(400)
      expect(refused.error).toBe('invalid_target')

      const both = await provider.refresh(client, first.refresh_token!, { resource: [BILLING, ORDERS, ORDERS] })
      expect(both.status, both.error).toBe(200)
      expect((await audienceOf(both.tokens!.access_token)).sort()).toEqual([BILLING, ORDERS].sort())
    })
  })
})

describe("resource indicators — a client's own token", () => {
  let client: TestClient & { secret: string }
  let tokenEndpoint: string
  let issuer: string
  let keys: ReturnType<typeof createRemoteJWKSet>

  beforeAll(async () => {
    const d = await provider.discovery()
    issuer = d.issuer
    tokenEndpoint = d.token_endpoint
    keys = createRemoteJWKSet(new URL(d.jwks_uri))

    const res = await provider.admin('/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({
        tenant_id: await provider.tenantId(),
        name: `conformance-ri-m2m-${randomToken(4)}`,
        public: false,
        grant_types: ['client_credentials'],
        scopes: ['openid'],
        access_token_strategy: 'jwt',
        audience: [ORDERS, BILLING],
      }),
    })
    expect(res.status, await res.clone().text()).toBe(201)
    const { client: created, credentials } = (await res.json()) as {
      client: { id: string; client_id: string }
      credentials: { client_secret: string }
    }
    client = { id: created.id, clientId: created.client_id, secret: credentials.client_secret }
  })

  afterAll(async () => {
    if (client) await provider.deleteClient(client)
  })

  async function clientToken(resource: string): Promise<Response> {
    return fetch(tokenEndpoint, {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: new URLSearchParams({ grant_type: 'client_credentials', client_id: client.clientId, client_secret: client.secret, resource }),
    })
  }

  it('is for the resource server named', async () => {
    const res = await clientToken(BILLING)
    expect(res.status, await res.clone().text()).toBe(200)
    const { access_token } = (await res.json()) as { access_token: string }
    const { payload } = await jwtVerify(access_token, keys, { issuer })
    expect(payload.aud).toEqual([BILLING])
  })

  for (const [why, value] of [
    ['not registered', STRANGER],
    ['not an absolute URI', 'orders-api'],
  ] as const) {
    it(`refuses a resource ${why} with invalid_target`, async () => {
      const res = await clientToken(value)
      expect(res.status).toBe(400)
      expect(((await res.json()) as { error: string }).error).toBe('invalid_target')
    })
  }
})
