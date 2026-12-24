import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { Provider, type TestClient, type TestUser } from '../src/provider.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'

const provider = new Provider(loadConfig())

describe.skipIf(!(await provider.offers('magic_link')))('sign-in with an emailed link', () => {
  let client: TestClient
  let user: TestUser
  const subjects = new Set<string>()

  beforeAll(async () => {
    client = await provider.createPublicClient({ signInMethods: ['email', 'magic_link'] })
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subjects) await provider.deleteUser(sub)
    if (client) await provider.deleteClient(client)
  })

  it('offers the link on the login screen of a client that enables it', async () => {
    const attempt = await provider.startLogin(client)
    const body = await (await fetch(provider.loginFlowUrl(attempt.flow))).json()
    expect(body.client.sign_in_methods).toContain('magic_link')
  })

  it('completes the authorization request when the link is redeemed in the same browser', async () => {
    const attempt = await provider.startLogin(client)
    const outcome = await provider.continueWithMagicLink(attempt, user.email)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') subjects.add(outcome.sub)
  })

  // An invited person need not open the invitation: their address is what was
  // invited. Once they are in, nobody is told they are still awaited.
  it('lets an invited person in without the invitation, which is then accepted', async () => {
    const email = `conformance-${randomToken(6).toLowerCase()}@example.test`
    const created = await provider.admin('/api/v1/invitations', { method: 'POST', body: JSON.stringify({ email }) })
    expect(created.status, await created.clone().text()).toBe(201)

    const outcome = await provider.continueWithMagicLink(await provider.startLogin(client), email)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') subjects.add(outcome.sub)

    const listed = async (status: string) => {
      const res = await provider.admin(`/api/v1/invitations?status=${status}&limit=100`)
      return ((await res.json()) as { invitations: { email: string }[] }).invitations.some((i) => i.email === email)
    }
    expect(await listed('accepted')).toBe(true)
    expect(await listed('pending')).toBe(false)
  })

  // A request that may send mail must not tell a caller whether the address
  // belongs to anyone: a registered address and an unknown one get the same
  // status and the same body.
  // The same email carries a code: typed into the screen that started the
  // sign-in, it completes the request like the link — for a reader who opened
  // the email on another device, where the link cannot finish the sign-in.
  it('completes the authorization request with the code typed where the sign-in started', async () => {
    const attempt = await provider.startLogin(client)
    const link = await provider.sendMagicLink(attempt, user.email)

    // The landing page learns which sign-in the link is for, to tell whether
    // it is the browser that started it.
    const inspected = await fetch(`${provider.config.api}/api/v1/magic-links/inspect`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token: link.searchParams.get('token') }),
    })
    await conform('POST', '/api/v1/magic-links/inspect', inspected.clone())
    const inspection = await inspected.json()
    expect(inspection.valid).toBe(true)
    expect(inspection.flow).toBe(attempt.flow)
    const code = link.searchParams.get('code')
    expect(code).toMatch(/^[B-DF-HJ-NP-TV-XZ]{4}-[B-DF-HJ-NP-TV-XZ]{4}$/)

    const wrong = await attempt.browser.fetch(provider.loginFlowUrl(attempt.flow, '/magic-link/code'), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code: 'ZZZZ-ZZZZ' }),
    })
    await conform('POST', '/api/v1/login-flows/{flow}/magic-link/code', wrong.clone())
    expect(wrong.status).toBe(400)
    expect((await wrong.json()).code).toBe('invalid_code')

    // Any case, without the hyphen: the same code.
    const outcome = await provider.continueWithMagicLinkCode(attempt, code!.replace('-', '').toLowerCase())
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') subjects.add(outcome.sub)
  })

  it('answers a registered address exactly like an unknown one', async () => {
    const nobody = `nobody-${randomToken(4)}@example.test`
    const post = (url: string, email: string) =>
      fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ email }) })
    const answer = async (res: Response) => ({ status: res.status, body: await res.text() })

    for (const path of ['/api/v1/email/send-verification', '/api/v1/email/forgot-password']) {
      const known = await post(`${provider.config.api}${path}`, user.email)
      await conform('POST', path, known.clone())
      const unknown = await post(`${provider.config.api}${path}`, nobody)
      expect(await answer(known), path).toEqual(await answer(unknown))
    }

    const known = await post(provider.loginFlowUrl((await provider.startLogin(client)).flow, '/magic-link'), user.email)
    await conform('POST', '/api/v1/login-flows/{flow}/magic-link', known.clone())
    const unknown = await post(provider.loginFlowUrl((await provider.startLogin(client)).flow, '/magic-link'), nobody)
    expect(await answer(known), 'magic-link').toEqual(await answer(unknown))
  })

  it('refuses the link step for a client that does not enable it', async () => {
    const other = await provider.createPublicClient({ signInMethods: ['email'] })
    try {
      const attempt = await provider.startLogin(other)
      const res = await fetch(provider.loginFlowUrl(attempt.flow, '/magic-link'), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email: user.email }),
      })
      await conform('POST', '/api/v1/login-flows/{flow}/magic-link', res)
      expect(res.status).toBe(403)
    } finally {
      await provider.deleteClient(other)
    }
  })
})
