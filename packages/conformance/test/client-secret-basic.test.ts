import { afterAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider } from '../src/provider.js'

const provider = new Provider(loadConfig())

type Created = { client: { id: string; client_id: string; token_endpoint_auth_method: string } }
type Refusal = { code: string; field?: string }

/** Each half form-urlencoded, as RFC 6749 section 2.3.1 has it. */
const formEncoded = (value: string) => new URLSearchParams({ v: value }).toString().slice(2)
const basic = (id: string, secret: string) => `Basic ${btoa(`${formEncoded(id)}:${formEncoded(secret)}`)}`

// A confidential client sends the secret it was given in the request body
// (`client_secret_post`) or as HTTP Basic credentials (`client_secret_basic`,
// which RFC 6749 section 2.3.1 requires of a server that issues secrets). It is
// registered with one, and the other is refused, so that what a client was
// registered with is what it does.
// Where discovery does not list `client_secret_basic`, no client can be registered to use it.
describe.skipIf(!(await provider.authenticatesClientsWith('client_secret_basic')))('clients: sending the secret as HTTP Basic', () => {
  const created: string[] = []

  afterAll(async () => {
    for (const id of created) await provider.admin(`/api/v1/clients/${id}`, { method: 'DELETE' })
  })

  /** A client with a secret that form encoding changes, so that a server reading it unencoded is caught. */
  const registered = async (method: string | undefined) => {
    const clientId = `conformance-basic-${randomToken(6)}`
    const secret = `s+e/c:r%e=t ${randomToken(24)}`
    const res = await provider.admin('/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({
        tenant_id: await provider.tenantId(),
        name: clientId,
        client_id: clientId,
        client_secret: secret,
        public: false,
        grant_types: ['client_credentials'],
        scopes: ['openid'],
        ...(method ? { token_endpoint_auth_method: method } : {}),
      }),
    })
    await conform('POST', '/api/v1/clients', res.clone())
    expect(res.status, await res.clone().text()).toBe(201)
    const out = (await res.json()) as Created
    created.push(out.client.id)
    return { id: out.client.id, clientId, secret, method: out.client.token_endpoint_auth_method }
  }

  const tokenBy = async (how: 'basic' | 'post', clientId: string, secret: string) => {
    const { token_endpoint } = await provider.discovery()
    const body = new URLSearchParams({ grant_type: 'client_credentials' })
    const headers: Record<string, string> = { 'Content-Type': 'application/x-www-form-urlencoded' }
    if (how === 'basic') headers.Authorization = basic(clientId, secret)
    else {
      body.set('client_id', clientId)
      body.set('client_secret', secret)
    }
    return fetch(token_endpoint, { method: 'POST', headers, body })
  }

  it('is offered by the provider beside the request body', async () => {
    const d = (await provider.discovery()) as unknown as { token_endpoint_auth_methods_supported: string[] }
    expect(d.token_endpoint_auth_methods_supported).toEqual(expect.arrayContaining(['client_secret_post', 'client_secret_basic']))
  })

  it('a client registered for HTTP Basic gets a token that way, and is refused the body', async () => {
    const c = await registered('client_secret_basic')
    expect(c.method).toBe('client_secret_basic')

    const ok = await tokenBy('basic', c.clientId, c.secret)
    expect(ok.status, await ok.clone().text()).toBe(200)
    expect(((await ok.json()) as { access_token?: string }).access_token).toBeTruthy()

    const body = await tokenBy('post', c.clientId, c.secret)
    expect(body.status).toBe(401)
    expect(((await body.json()) as { error: string }).error).toBe('invalid_client')
  })

  it('a client registered without a method sends its secret in the body, and is refused HTTP Basic', async () => {
    const c = await registered(undefined)
    expect(c.method).toBe('client_secret_post')
    expect((await tokenBy('post', c.clientId, c.secret)).status).toBe(200)
    expect((await tokenBy('basic', c.clientId, c.secret)).status).toBe(401)
  })

  it('a client moves between the two, keeping its secret, and to nothing else', async () => {
    const c = await registered('client_secret_basic')
    const moved = await provider.admin(`/api/v1/clients/${c.id}`, { method: 'PUT', body: JSON.stringify({ token_endpoint_auth_method: 'client_secret_post' }) })
    await conform('PUT', '/api/v1/clients/{id}', moved.clone())
    expect(moved.status, await moved.clone().text()).toBe(200)
    expect(((await moved.json()) as Created).client.token_endpoint_auth_method).toBe('client_secret_post')
    expect((await tokenBy('post', c.clientId, c.secret)).status).toBe(200)
    expect((await tokenBy('basic', c.clientId, c.secret)).status).toBe(401)

    const toKey = await provider.admin(`/api/v1/clients/${c.id}`, { method: 'PUT', body: JSON.stringify({ token_endpoint_auth_method: 'private_key_jwt' }) })
    expect(toKey.status).toBe(400)
    expect(((await toKey.json()) as Refusal).code).toBe('token_endpoint_auth_method_is_fixed')
  })

  it('a public client cannot be registered for HTTP Basic', async () => {
    const res = await provider.admin('/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({
        tenant_id: await provider.tenantId(),
        name: `conformance-basic-public-${randomToken(4)}`,
        public: true,
        grant_types: ['authorization_code'],
        redirect_uris: ['https://app.example/cb'],
        allowed_origins: ['https://app.example'],
        scopes: ['openid'],
        token_endpoint_auth_method: 'client_secret_basic',
      }),
    })
    await conform('POST', '/api/v1/clients', res.clone())
    expect(res.status).toBe(400)
    expect(((await res.json()) as Refusal).code).toBe('invalid_token_endpoint_auth_method')
  })
})
