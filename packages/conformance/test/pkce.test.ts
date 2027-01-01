import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { createPkce, randomToken } from '../src/pkce.js'
import { Provider, REDIRECT_URI, type TestClient, type TestUser } from '../src/provider.js'

const provider = new Provider(loadConfig())
const SCOPES = ['openid', 'profile', 'email']

// A client that cannot keep a secret is held to PKCE. One that proves itself
// with a secret may leave it out, as OpenID Connect's own flow does, and is held
// to it when it did send a challenge.
describe('PKCE', () => {
  let user: TestUser
  let confidential: TestClient
  let open: TestClient
  let sub: string | undefined

  beforeAll(async () => {
    user = await provider.inviteAndAccept()
    open = await provider.createPublicClient({ skipConsent: true })
    const res = await provider.admin('/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({
        tenant_id: await provider.tenantId(),
        name: `conformance-pkce-${randomToken(4)}`,
        public: false,
        skip_consent: true,
        redirect_uris: [REDIRECT_URI],
        grant_types: ['authorization_code'],
        scopes: SCOPES,
      }),
    })
    await conform('POST', '/api/v1/clients', res.clone())
    const { client, credentials } = (await res.json()) as { client: { id: string; client_id: string }; credentials: { client_secret: string } }
    confidential = { id: client.id, clientId: client.client_id, secret: credentials.client_secret }
  })

  afterAll(async () => {
    for (const client of [confidential, open]) if (client) await provider.admin(`/api/v1/clients/${client.id}`, { method: 'DELETE' })
    if (sub) await provider.deleteUser(sub)
  })

  it('a client with a secret signs its users in without it', async () => {
    const outcome = await provider.continueLogin(await provider.startLogin(confidential, SCOPES, undefined, {}, null), user)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') sub = outcome.sub
  })

  it('a client with a secret that sent a challenge gets no tokens without the verifier', async () => {
    const attempt = await provider.startLogin(confidential, SCOPES)
    await expect(provider.continueLogin({ ...attempt, pkce: null }, user)).rejects.toThrow(/Token exchange failed: 400/)
  })

  // Somebody who takes the challenge out of a request must not get past a client that uses PKCE.
  it('a verifier for a code no challenge was sent for is refused', async () => {
    const attempt = await provider.startLogin(confidential, SCOPES, undefined, {}, null)
    await expect(provider.continueLogin({ ...attempt, pkce: createPkce() }, user)).rejects.toThrow(/Token exchange failed: 400/)
  })

  it('a public client is refused without it', async () => {
    const ended = await provider.signInWithoutAsking(open, user, {}, SCOPES, null)
    const answer = 'refusedAt' in ended ? ended.refusedAt.toString() : ended.outcome.kind === 'rejected' ? ended.outcome.body : ended.outcome.kind
    expect(answer).toContain('error=invalid_request')
  })
})
