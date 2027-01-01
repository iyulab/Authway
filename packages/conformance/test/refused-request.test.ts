import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { Browser } from '../src/browser.js'
import { loadConfig } from '../src/config.js'
import { createPkce } from '../src/pkce.js'
import { Provider, REDIRECT_URI, type TestClient } from '../src/provider.js'

const provider = new Provider(loadConfig())
const segment = (value: object) => Buffer.from(JSON.stringify(value)).toString('base64url')

// A request with a mistake in it is the application's to hear of, in the redirect
// it registered (RFC 6749 §4.1.2.1) — not the user's.
describe('an authorization request that is refused', () => {
  let client: TestClient

  beforeAll(async () => {
    client = await provider.createPublicClient({ skipConsent: true })
  })
  afterAll(async () => {
    if (client) await provider.admin(`/api/v1/clients/${client.id}`, { method: 'DELETE' })
  })

  const ask = async (extra: Record<string, string>): Promise<URL> => {
    const start = new URL((await provider.discovery()).authorization_endpoint as string)
    start.search = new URLSearchParams({
      client_id: client.clientId,
      response_type: 'code',
      scope: 'openid',
      redirect_uri: REDIRECT_URI,
      state: 'kept as it was',
      nonce: 'n-0123456789',
      code_challenge: createPkce().challenge,
      code_challenge_method: 'S256',
      ...extra,
    }).toString()
    return provider.afterLogin(new Browser(), start.toString())
  }

  const object = `${segment({ alg: 'none' })}.${segment({ client_id: 'x', scope: 'openid' })}.`
  it.each([
    // OpenID Connect Core §6: request objects are not taken.
    ['request', object, 'request_not_supported'],
    ['request_uri', 'https://app.example.test/request.jwt', 'request_uri_not_supported'],
    ['scope', 'openid not-registered', 'invalid_scope'],
  ])('the application is told what is wrong with its `%s`', async (name, value, error) => {
    const answer = await ask({ [name]: value })
    expect(`${answer.origin}${answer.pathname}`).toBe(REDIRECT_URI)
    expect(answer.searchParams.get('error')).toBe(error)
    expect(answer.searchParams.get('state')).toBe('kept as it was')
  })

  it('an address the application did not register is not told', async () => {
    const answer = await ask({ request: object, redirect_uri: 'https://elsewhere.example.test/callback' })
    expect(answer.hostname).not.toBe('elsewhere.example.test')
    expect(answer.searchParams.get('error')).toBeTruthy()
  })
})
