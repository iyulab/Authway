import { decodeJwt } from 'jose'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { Browser } from '../src/browser.js'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, REDIRECT_URI, TOKEN_EXCHANGE_GRANT, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)
const ACCESS_TOKEN = 'urn:ietf:params:oauth:token-type:access_token'

// A service a person is using calls another API with what the person may do: it
// exchanges the token it was called with for one of that API. Nobody else gets
// anything for a token they found.
describe.skipIf(!(await provider.offers('access_token_exchange')))("a person's access token exchanged for another API", () => {
  const run = randomToken(6)
  const [own, other, third] = ['a', 'b', 'c'].map((n) => `https://${n}-${run}.example.test`)
  const clients: TestClient[] = []
  const subs = new Set<string>()
  let app: TestClient
  let elsewhere: TestClient
  let service: TestClient
  let user: TestUser

  const register = async (body: Record<string, unknown>) => {
    const res = await provider.admin('/api/v1/clients', {
      method: 'POST',
      body: JSON.stringify({ tenant_id: await provider.tenantId(), name: `conformance-exchange-${randomToken(4)}`, public: false, scopes: ['openid', 'profile'], ...body }),
    })
    await conform('POST', '/api/v1/clients', res.clone())
    const answer = (await res.json()) as { code?: string; client: { id: string; client_id: string; exchanges_tokens_for: string[] }; credentials?: { client_secret?: string } }
    if (res.ok) clients.push({ id: answer.client.id, clientId: answer.client.client_id, secret: answer.credentials?.client_secret })
    return { status: res.status, ...answer }
  }
  const registered = async (body: Record<string, unknown>) => {
    const { status, code } = await register(body)
    expect(status, code).toBe(201)
    return clients.at(-1)!
  }

  const signIn = async (client: TestClient, browser = new Browser(), who = user, scopes = ['openid', 'email', 'profile']) => {
    const outcome = await provider.continueLogin(await provider.startLogin(client, scopes, browser), who)
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    subs.add(outcome.sub)
    return { ...outcome.tokens, sub: outcome.sub }
  }

  const exchange = async (token: string, extra: Record<string, string> = {}, by = service, more: [string, string][] = []) => {
    const { token_endpoint } = await provider.discovery()
    const form = new URLSearchParams({
      grant_type: TOKEN_EXCHANGE_GRANT,
      subject_token: token,
      subject_token_type: ACCESS_TOKEN,
      audience: other,
      client_id: by.clientId,
      client_secret: by.secret ?? '',
      ...extra,
    })
    for (const [name, value] of more) form.append(name, value)
    const res = await fetch(token_endpoint, { method: 'POST', body: form })
    return { status: res.status, body: (await res.json()) as Record<string, unknown> & { access_token: string; error?: string } }
  }

  beforeAll(async () => {
    // A site: a sign-out in the browser ends what it was given there.
    app = await provider.createPublicClient({ audience: [own], skipConsent: true, redirectUri: 'https://site.example.test/callback' })
    elsewhere = await provider.createPublicClient({ audience: [third], skipConsent: true })
    clients.push(app, elsewhere)
    service = await registered({ grant_types: [TOKEN_EXCHANGE_GRANT], exchanges_tokens_for: [own], audience: [other, third], access_token_strategy: 'jwt' })
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subs) await provider.deleteUser(sub)
    for (const client of clients) await provider.deleteClient(client)
  })

  it('is for the one API, of the person, by the service, and for minutes', async () => {
    const { access_token: token, sub } = await signIn(app)
    const { status, body } = await exchange(token)
    expect(status, JSON.stringify(body)).toBe(200)
    expect(body).toMatchObject({ issued_token_type: ACCESS_TOKEN, scope: 'openid profile' })
    expect(body).not.toHaveProperty('refresh_token')
    expect(body).not.toHaveProperty('id_token')
    expect(Number(body.expires_in)).toBeLessThanOrEqual(300)

    const claims = decodeJwt(body.access_token)
    expect(claims).toMatchObject({ sub, client_id: service.clientId, act: { sub: service.clientId }, tenant_id: await provider.tenantId() })
    // The assertion grant adds the token endpoint it was made at; no other API.
    const { token_endpoint } = await provider.discovery()
    expect((claims.aud as string[]).filter((a) => a !== token_endpoint)).toEqual([other])
    for (const told of ['auth_time', 'amr', 'sid', 'roles', 'groups']) expect(claims).not.toHaveProperty(told)

    expect((await exchange(token, { scope: 'profile' })).body.scope).toBe('profile')
  })

  it('opens neither the account nor what it was exchanged for, and is not exchanged again', async () => {
    const { access_token: token } = await signIn(app)
    const both = await registered({ grant_types: [TOKEN_EXCHANGE_GRANT], exchanges_tokens_for: [other], audience: [third] })
    const { body } = await exchange(token)
    const me = await fetch(`${config.api}/api/v1/profile/me`, { headers: { Authorization: `Bearer ${body.access_token}` } })
    expect(me.status).toBe(403)
    expect(await exchange(body.access_token, { audience: third }, both)).toMatchObject({ status: 400, body: { error: 'invalid_grant' } })
  })

  it('is refused for a token that did not come to the service, or is no access token', async () => {
    const found = await signIn(elsewhere)
    expect(await exchange(found.access_token)).toMatchObject({ status: 400, body: { error: 'invalid_grant' } })
    const tokens = await signIn(app)
    for (const wrong of [tokens.id_token!, tokens.refresh_token ?? 'none', 'not-a-token', '']) {
      expect(await exchange(wrong), wrong.slice(0, 12)).toMatchObject({ status: 400, body: { error: 'invalid_grant' } })
    }
  })

  it('goes to one API the service is registered for, with what both have', async () => {
    const { access_token: token } = await signIn(app)
    expect((await exchange(token, { audience: own })).body.error).toBe('invalid_target')
    expect((await exchange(token, { audience: '' })).body.error).toBe('invalid_request')
    expect((await exchange(token, {}, service, [['audience', third]])).body.error).toBe('invalid_request')
    // The person's token has it, the service's registration does not.
    expect((await exchange(token, { scope: 'email' })).body.error).toBe('invalid_scope')
    const { access_token: bare } = await signIn(app, new Browser(), user, ['openid'])
    expect((await exchange(bare, { scope: 'profile' })).body.error).toBe('invalid_scope')
  })

  it('is refused to a client that does not prove who it is, before anything is said of the token', async () => {
    const { access_token: token } = await signIn(app)
    for (const subject of [token, 'not-a-token']) {
      expect(await exchange(subject, { client_secret: 'wrong' })).toMatchObject({ status: 401, body: { error: 'invalid_client' } })
    }
  })

  it('is for a client an administrator let do so, and not for the grant alone', async () => {
    const { access_token: token } = await signIn(app)
    const granted = await registered({ grant_types: [TOKEN_EXCHANGE_GRANT], audience: [other] })
    expect(await exchange(token, {}, granted)).toMatchObject({ status: 400, body: { error: 'unauthorized_client' } })

    const change = async (body: Record<string, unknown>) => {
      const res = await provider.admin(`/api/v1/clients/${granted.id}`, { method: 'PUT', body: JSON.stringify(body) })
      await conform('PUT', '/api/v1/clients/{id}', res.clone())
      return { status: res.status, body: (await res.json()) as { code?: string; client?: { exchanges_tokens_for: string[] } } }
    }
    expect((await change({ exchanges_tokens_for: [own] })).body.client!.exchanges_tokens_for).toEqual([own])
    expect((await exchange(token, {}, granted)).status).toBe(200)
    // Something else changed leaves it; the grant it needs cannot go from under it.
    expect((await change({ name: `conformance-exchange-${run}` })).body.client!.exchanges_tokens_for).toEqual([own])
    expect(await change({ grant_types: ['client_credentials'] })).toMatchObject({ status: 400, body: { code: 'exchanges_tokens_for_without_grant' } })
    expect((await change({ exchanges_tokens_for: [] })).body.client!.exchanges_tokens_for).toEqual([])
    expect((await exchange(token, {}, granted)).body.error).toBe('unauthorized_client')

    const refused = { redirect_uris: [REDIRECT_URI], exchanges_tokens_for: [own] }
    expect(await register({ ...refused, grant_types: ['authorization_code'] })).toMatchObject({ status: 400, code: 'exchanges_tokens_for_without_grant' })
    expect((await register({ ...refused, public: true, grant_types: ['authorization_code', TOKEN_EXCHANGE_GRANT] })).status).toBe(400)
  })

  it('ends with the sign-in', async () => {
    const browser = new Browser()
    const { access_token: token } = await signIn(app, browser)
    const { access_token: stays } = await signIn(app)
    await provider.logoutInBrowser(browser)
    expect((await exchange(token)).body.error).toBe('invalid_grant')
    expect((await exchange(stays)).status).toBe(200)
  })

  it('is refused for a person who is suspended, and from an application turned off', async () => {
    const other = await provider.inviteAndAccept()
    const { access_token: token, sub } = await signIn(app, new Browser(), other)
    const suspended = await provider.admin(`/api/v1/users/${sub}`, { method: 'PUT', body: JSON.stringify({ active: false }) })
    expect(suspended.status, await suspended.clone().text()).toBe(200)
    expect((await exchange(token)).body.error).toBe('invalid_grant')

    const { access_token: from } = await signIn(app)
    const turn = async (active: boolean) => expect((await provider.admin(`/api/v1/clients/${app.id}`, { method: 'PUT', body: JSON.stringify({ active }) })).status).toBe(200)
    await turn(false)
    expect((await exchange(from)).body.error).toBe('invalid_grant')
    await turn(true)
  })
})
