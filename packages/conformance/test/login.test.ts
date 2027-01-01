import { decodeJwt } from 'jose'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { POST_LOGOUT_REDIRECT_URI, Provider, type TestClient, type TestUser } from '../src/provider.js'
import { conform } from '../src/contract.js'

const provider = new Provider(loadConfig())

describe('password login through the authorization-code flow', () => {
  let client: TestClient
  let user: TestUser
  const subjects = new Set<string>()

  beforeAll(async () => {
    client = await provider.createPublicClient()
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subjects) await provider.deleteUser(sub)
    if (client) await provider.deleteClient(client)
  })

  it('signs in a user who asks to stay signed in', async () => {
    // How long the session then lasts is the provider's policy; that the
    // choice is accepted, and the session is there, is the contract.
    const outcome = await provider.login(client, user, { remember: true })
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    subjects.add(outcome.sub)
    const again = await provider.reauthorize(outcome.browser, client)
    expect(again.access_token).toBeTruthy()
  })

  it('issues tokens for an invited user and identifies them at userinfo', async () => {
    const outcome = await provider.login(client, user)
    expect(outcome.kind).toBe('code')
    if (outcome.kind !== 'code') return
    subjects.add(outcome.sub)
    expect(outcome.tokens.access_token).toBeTruthy()
    expect(outcome.tokens.id_token).toBeTruthy()
    expect(outcome.sub).toBeTruthy()
  })

  it.each([
    { scopes: ['openid'], says: [] },
    { scopes: ['openid', 'email'], says: ['email', 'email_verified'] },
    { scopes: ['openid', 'profile'], says: ['name'] },
  ])('the ID token and userinfo say of the person what $scopes names', async ({ scopes, says }) => {
    const outcome = await provider.continueLogin(await provider.startLogin(client, scopes), user)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    subjects.add(outcome.sub)
    const told = (claims: object) => ['email', 'email_verified', 'name'].filter((claim) => claim in claims)
    expect(told(decodeJwt(outcome.tokens.id_token!))).toEqual(says)
    expect(told((await provider.userinfo(outcome.tokens.access_token)).body as object)).toEqual(says)
  })

  it('signs a user in who is asked to sign in again (prompt=login) — in a fresh browser and in one that already holds their session', async () => {
    // An application that always asks to sign in anew (some hosted-auth
    // layers do) must still end at its redirect with a code, not be sent
    // round the sign-in again after the password was accepted.
    const fresh = await provider.startLogin(client, undefined, undefined, { prompt: 'login' })
    const first = await provider.continueLogin(fresh, user)
    expect(first.kind, JSON.stringify(first)).toBe('code')
    if (first.kind !== 'code') return
    subjects.add(first.sub)

    const again = await provider.startLogin(client, undefined, first.browser, { prompt: 'login' })
    const second = await provider.continueLogin(again, user)
    expect(second.kind, JSON.stringify(second)).toBe('code')
    if (second.kind === 'code') expect(second.sub).toBe(first.sub)
  })

  it('tells the login screen what the application asked of it: where to start, whom to expect, which language', async () => {
    const ask = async (extra: Record<string, string>) => {
      const attempt = await provider.startLogin(client, undefined, undefined, extra)
      const res = await fetch(provider.loginFlowUrl(attempt.flow))
      await conform('GET', '/api/v1/login-flows/{flow}', res.clone())
      return (await res.json()) as { client: { sign_in_methods: string[] }; hints?: Record<string, unknown> }
    }

    const plain = await ask({})
    expect(plain.hints ?? {}).toEqual({})

    // A way of signing in is passed on only if the screen offers it anyway.
    const offered = plain.client.sign_in_methods[0]
    const hinted = await ask({ connection: offered, login_hint: user.email, ui_locales: 'ko en' })
    expect(hinted.hints).toEqual({ sign_in_method: offered, login_hint: user.email, ui_locales: ['ko', 'en'] })

    const notOffered = await ask({ connection: 'a-provider-nobody-offers' })
    expect(notOffered.hints ?? {}).not.toHaveProperty('sign_in_method')
  })

  it("refuses a public client's authorization request that carries no PKCE", async () => {
    // RFC 9700 §2.1.1: a public client must send code_challenge. The request
    // may be refused at once or once the user has signed in — never with a code.
    const attempt = await provider.startLogin(client, ['openid'], undefined, { code_challenge: '', code_challenge_method: '' }).catch((e: Error) => e)
    if (attempt instanceof Error) {
      expect(attempt.message).toMatch(/invalid_request|code_challenge|PKCE/i)
      return
    }
    const outcome = await provider.continueLogin(attempt, user)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('rejected')
    if (outcome.kind === 'rejected') expect(outcome.body).toContain('error=invalid_request')
  })

  it('rejects a wrong password without advancing the flow', async () => {
    const outcome = await provider.login(client, { ...user, password: `${user.password}-wrong` })
    expect(outcome.kind).toBe('rejected')
    if (outcome.kind !== 'rejected') return
    expect(outcome.status).toBeGreaterThanOrEqual(400)
    expect(outcome.status).toBeLessThan(500)
  })

  it('keeps the login screen usable after a wrong password', async () => {
    const attempt = await provider.startLogin(client)
    const wrong = await provider.continueLogin(attempt, { ...user, password: `${user.password}-wrong` })
    expect(wrong.kind).toBe('rejected')

    const retry = await provider.continueLogin(attempt, user)
    expect(retry.kind, JSON.stringify(retry)).toBe('code')
    if (retry.kind === 'code') subjects.add(retry.sub)
  })

  it('answers a flow that was already signed in the same way, and records one sign-in', async () => {
    // A sign-in screen stays up while the browser follows the redirect, so a
    // second click or a retry on a slow network submits the same flow again.
    const logins = async (sub: string): Promise<number> => {
      const res = await provider.admin(`/api/v1/audit/logs?action=user.login&resource_id=${sub}&limit=50`)
      expect(res.status).toBe(200)
      return ((await res.json()) as { logs: unknown[] }).logs.length
    }
    const settled = async (sub: string, want: number): Promise<number> => {
      // The entry is written asynchronously.
      let seen = 0
      for (let i = 0; i < 40; i++) {
        seen = await logins(sub)
        if (seen >= want) break
        await new Promise((r) => setTimeout(r, 250))
      }
      return seen
    }

    // One earlier sign-in learns the user's id and the count to compare with.
    const earlier = await provider.login(client, user)
    if (earlier.kind !== 'code') throw new Error(`login failed: ${JSON.stringify(earlier)}`)
    subjects.add(earlier.sub)
    const baseline = await settled(earlier.sub, 1)

    const attempt = await provider.startLogin(client)
    const first = await provider.submitPassword(attempt.browser, attempt.flow, user)
    expect(first.status).toBe(200)
    const firstStep = (await first.json()) as { next?: string; redirect_to?: string }
    expect(firstStep.next).toBe('redirect')

    const again = await provider.submitPassword(attempt.browser, attempt.flow, user)
    expect(again.status).toBe(200)
    const againStep = (await again.json()) as { next?: string; redirect_to?: string }
    expect(againStep).toEqual(firstStep)

    // It is the same sign-in, so it still ends in a code.
    const outcome = await provider.continueLogin(attempt, user)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    subjects.add(outcome.sub)

    // Three submits, one more sign-in on record.
    expect(await settled(outcome.sub, baseline + 1)).toBe(baseline + 1)
    await new Promise((r) => setTimeout(r, 1000))
    expect(await logins(outcome.sub)).toBe(baseline + 1)
  })

  it('says of a flow that was signed in that it is over, instead of asking for another sign-in', async () => {
    const attempt = await provider.startLogin(client)
    const asked = () => fetch(provider.loginFlowUrl(attempt.flow))
    expect((await asked()).status).toBe(200)

    const outcome = await provider.continueLogin(attempt, user)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') subjects.add(outcome.sub)

    const over = await asked()
    await conform('GET', '/api/v1/login-flows/{flow}', over.clone())
    expect(over.status).toBe(410)
    expect(((await over.json()) as { code?: string }).code).toBe('flow_expired')
  })

  it('refuses the password of another account on a flow that was signed in, as it refuses a wrong one', async () => {
    const other = await provider.inviteAndAccept()
    const attempt = await provider.startLogin(client)
    expect((await provider.submitPassword(attempt.browser, attempt.flow, user)).status).toBe(200)
    const right = await provider.submitPassword(attempt.browser, attempt.flow, other)
    const wrong = await provider.submitPassword(attempt.browser, attempt.flow, { ...other, password: `${other.password}-wrong` })
    expect(right.status).toBe(401)
    expect(wrong.status).toBe(401)
    expect(await right.json()).toEqual(await wrong.json())
  })

  it('does not let a flow that was signed in be signed in again with a wrong password', async () => {
    const attempt = await provider.startLogin(client)
    expect((await provider.submitPassword(attempt.browser, attempt.flow, user)).status).toBe(200)
    const wrong = await provider.submitPassword(attempt.browser, attempt.flow, { ...user, password: `${user.password}-wrong` })
    expect(wrong.status).toBeGreaterThanOrEqual(400)
    expect(wrong.status).toBeLessThan(500)
  })

  it('rejects an unknown flow id as a client error, not a server error', async () => {
    const res = await fetch(provider.loginFlowUrl('not-a-real-flow', '/password'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email: user.email, password: user.password }),
    })
    await conform('POST', '/api/v1/login-flows/{flow}/password', res)
    expect(res.status).toBeGreaterThanOrEqual(400)
    expect(res.status).toBeLessThan(500)
  })

  it('stops honoring an access token once the user logs out', async () => {
    const outcome = await provider.login(client, user)
    if (outcome.kind !== 'code') throw new Error(`login failed: ${JSON.stringify(outcome)}`)
    subjects.add(outcome.sub)

    const logout = await provider.logout(outcome.tokens.access_token)
    expect(logout.status).toBeLessThan(300)

    const after = await provider.userinfo(outcome.tokens.access_token)
    expect(after.status).toBe(401)
  })

  it('answers signing out everywhere with no address to go to, whatever the body names', async () => {
    const outcome = await provider.login(client, user)
    if (outcome.kind !== 'code') throw new Error(`login failed: ${JSON.stringify(outcome)}`)
    subjects.add(outcome.sub)

    const res = await fetch(`${provider.config.api}/api/v1/logout`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${outcome.tokens.access_token}`, 'Content-Type': 'application/json' },
      body: JSON.stringify({ post_logout_redirect_uri: 'https://elsewhere.invalid/', state: 'x' }),
    })
    await conform('POST', '/api/v1/logout', res)
    expect(res.status).toBe(200)
    expect(await res.json()).not.toHaveProperty('redirect_url')
  })

  it('does not send a signed-out browser to an address the client did not register', async () => {
    const outcome = await provider.login(client, user)
    if (outcome.kind !== 'code') throw new Error(`login failed: ${JSON.stringify(outcome)}`)
    subjects.add(outcome.sub)
    if (!outcome.tokens.id_token) throw new Error('no id_token to hint the logout with')
    // Refused before the logout screen — at an error page whose address each
    // deployment sets — or ended anywhere but there.
    const landed = await provider.rpInitiatedLogout(outcome.browser, outcome.tokens.id_token, 'https://elsewhere.invalid/back').catch((e: Error) => e)
    if (landed instanceof Error) {
      expect(landed.message).toContain('error=invalid_request')
      return
    }
    expect(landed.origin).not.toBe('https://elsewhere.invalid')
  })

  it('ends a sign-out whose ID token is not the provider\'s at an error, not at the application', async () => {
    const outcome = await provider.login(client, user)
    if (outcome.kind !== 'code') throw new Error(`login failed: ${JSON.stringify(outcome)}`)
    subjects.add(outcome.sub)
    const [header, payload, signature] = outcome.tokens.id_token!.split('.')
    const forged = `${header}.${payload}.${signature!.startsWith('A') ? 'B' : 'A'}${signature!.slice(1)}`
    await expect(provider.rpInitiatedLogout(outcome.browser, forged)).rejects.toThrow('error=invalid_request')
  })

  it('signs a user out through RP-initiated logout and invalidates their tokens', async () => {
    const outcome = await provider.login(client, user)
    if (outcome.kind !== 'code') throw new Error(`login failed: ${JSON.stringify(outcome)}`)
    subjects.add(outcome.sub)
    if (!outcome.tokens.id_token) throw new Error('no id_token to hint the logout with')

    // The same user signed out through the API in the scenario before.
    const signOuts = async (): Promise<number> => {
      const res = await provider.admin(`/api/v1/audit/logs?action=user.logout&resource_id=${outcome.sub}&limit=20`)
      expect(res.status).toBe(200)
      return ((await res.json()) as { logs: unknown[] }).logs.length
    }
    const before = await signOuts()

    const landed = await provider.rpInitiatedLogout(outcome.browser, outcome.tokens.id_token)
    expect(`${landed.origin}${landed.pathname}`).toBe(POST_LOGOUT_REDIRECT_URI)

    const after = await provider.userinfo(outcome.tokens.access_token)
    expect(after.status).toBe(401)

    // Signing out through the screen is the same event as through the API
    // (user.logout — the audit entry the webhook event follows); it was
    // recorded only for the API. The entry is written asynchronously.
    let recorded = 0
    for (let i = 0; i < 40 && recorded === 0; i++) {
      recorded = (await signOuts()) - before
      if (recorded === 0) await new Promise((r) => setTimeout(r, 250))
    }
    expect(recorded).toBe(1)
  })
})
