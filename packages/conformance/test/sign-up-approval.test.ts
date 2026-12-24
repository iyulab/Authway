import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForLink, waitForMessage } from '../src/mail.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type LoginAttempt, type TestClient, type TestUser } from '../src/provider.js'
import { StandInProvider } from '../src/standin.js'

const config = loadConfig()
const provider = new Provider(config)

interface SignupRequest {
  id: string
  email: string
  name: string
  status: string
  client?: { client_id: string }
}

// A tenant may look at each person who signs up. Proving the address then makes
// a request and no account; approving it sends an invitation, by which the
// person comes in; a refusal is not told.
// Where there is no emailed sign-in link, the link that signs up proves the address.
const byLink = await provider.offers('magic_link')
describe.skipIf(!(await provider.offers('signup_approvals')) || !(byLink || (await provider.offers('signup_link'))))('signing up with an approval', { timeout: 60_000 }, () => {
  let client: TestClient
  let tenant: string
  let settings: Record<string, unknown>
  let standIn: StandInProvider | undefined
  const subjects = new Set<string>()
  let manager: TestUser

  const put = (value: Record<string, unknown>) => provider.admin(`/api/v1/tenants/${tenant}`, { method: 'PUT', body: JSON.stringify({ settings: value }) })
  const approving = () => ({ ...settings, allowed_domains: ['approval.test'], signup_mode: 'domains', signup_approval: 'admin' })
  const address = () => `conformance-${randomToken(6).toLowerCase()}@approval.test`

  const post = async (template: string, url: string, body: unknown, attempt: LoginAttempt) => {
    const res = await attempt.browser.fetch(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
    await conform('POST', template, res.clone())
    return res
  }
  const used = new Set<string>()
  /** The token of the newest invitation link the address was sent and nobody followed yet. */
  const newToken = async (email: string) => {
    const link = await waitForLink(config.mailApi, email, '/invitation/accept', undefined, (url) => !used.has(url.searchParams.get('token')!))
    const token = link.searchParams.get('token')!
    used.add(token)
    return token
  }
  /** Proves an address with the mailed link (or its code), and returns the answer. */
  const prove = async (email: string, by: 'link' | 'code' = 'link') => {
    const attempt = await provider.startLogin(client)
    if (!byLink) {
      const asked = await post('/api/v1/login-flows/{flow}/sign-up', provider.loginFlowUrl(attempt.flow, '/sign-up'), { email }, attempt)
      expect(asked.status, await asked.clone().text()).toBe(200)
      const token = await newToken(email)
      const shown = await fetch(`${config.api}/api/v1/invitations/token/${token}`)
      await conform('GET', '/api/v1/invitations/token/{token}', shown.clone())
      expect(((await shown.json()) as { invitation: object }).invitation).toMatchObject({ self_requested: true, needs_approval: true })
      const res = await post('/api/v1/invitations/accept', `${config.api}/api/v1/invitations/accept`, { token, name: 'Mina' }, attempt)
      return { attempt, status: res.status, body: (await res.json()) as Record<string, unknown> }
    }
    const link = await provider.sendMagicLink(attempt, email)
    const res =
      by === 'link'
        ? await post('/api/v1/magic-links/redeem', `${config.api}/api/v1/magic-links/redeem`, { token: link.searchParams.get('token') }, attempt)
        : await post('/api/v1/login-flows/{flow}/magic-link/code', provider.loginFlowUrl(attempt.flow, '/magic-link/code'), { code: link.searchParams.get('code') }, attempt)
    return { attempt, status: res.status, body: (await res.json()) as Record<string, unknown> }
  }
  const waiting = async (): Promise<SignupRequest[]> => {
    const res = await provider.admin(`/api/v1/signup-requests?tenant_id=${tenant}&limit=100`)
    await conform('GET', '/api/v1/signup-requests', res.clone())
    expect(res.status).toBe(200)
    return ((await res.json()) as { signup_requests: SignupRequest[] }).signup_requests
  }
  const requestOf = async (email: string) => (await waiting()).filter((r) => r.email === email)
  const answer = async (id: string, how: 'approve' | 'refuse', body?: unknown) => {
    const res = await provider.admin(`/api/v1/signup-requests/${id}/${how}?tenant_id=${tenant}`, { method: 'POST', ...(body ? { body: JSON.stringify(body) } : {}) })
    await conform('POST', `/api/v1/signup-requests/{id}/${how}`, res.clone())
    return res
  }

  beforeAll(async () => {
    const { providers } = await provider.capabilities()
    const social = Boolean(config.idpStandIn) && providers.includes(config.idpStandInAs)
    client = await provider.createPublicClient({ signInMethods: ['email', ...(byLink ? ['magic_link'] : []), ...(social ? [config.idpStandInAs] : [])] })
    tenant = await provider.tenantId()
    settings = ((await (await provider.admin(`/api/v1/tenants/${tenant}`)).json()) as { settings: Record<string, unknown> }).settings
    manager = await provider.inviteAndAccept()
    const res = await put(approving())
    expect(res.status, await res.clone().text()).toBe(200)
    if (social) {
      standIn = new StandInProvider(new URL(config.idpStandIn!))
      await standIn.start()
    }
  })

  afterAll(async () => {
    if (settings) await put({ ...settings, signup_approval: settings.signup_approval ?? '' })
    for (const sub of subjects) await provider.deleteUser(sub)
    if (client) await provider.deleteClient(client)
    if (standIn) await standIn.stop()
  })

  it('says on the login screen that somebody approves', async () => {
    const res = await fetch(provider.loginFlowUrl((await provider.startLogin(client)).flow))
    await conform('GET', '/api/v1/login-flows/{flow}', res.clone())
    expect(await res.json()).toMatchObject({ signup_mode: 'domains', signup_approval: 'admin' })
  })

  it('makes one request, tells the application, and lets the person in once approved', async () => {
    const email = address()
    const first = await prove(email)
    const awaited = (attempt: LoginAttempt) => ({ next: 'approval_awaited', ...(byLink ? { flow: attempt.flow } : {}) })
    expect(first.status).toBe(byLink ? 200 : 202)
    expect(first.body).toEqual(awaited(first.attempt))

    // Asking again, by the code this time, changes nothing and reads the same.
    const again = await prove(email, 'code')
    expect(again.body).toEqual(awaited(again.attempt))
    const [request, ...others] = await requestOf(email)
    expect(others).toHaveLength(0)
    expect(request).toMatchObject({ status: 'waiting', client: { client_id: client.clientId } })

    // A link that signs up belongs to no sign-in, so there is none to end.
    if (byLink) {
      const back = await post('/api/v1/login-flows/{flow}/approval-awaited', provider.loginFlowUrl(first.attempt.flow, '/approval-awaited'), {}, first.attempt)
      expect(back.status).toBe(200)
      const next = await provider.afterLogin(first.attempt.browser, ((await back.json()) as { redirect_to: string }).redirect_to)
      expect(next.searchParams.get('error')).toBe('access_denied')
      expect(next.searchParams.get('error_description')).toMatch(/approve/)
    }

    const approved = await answer(request.id, 'approve', { message: 'Welcome in' })
    expect(approved.status, await approved.clone().text()).toBe(201)
    expect(((await approved.json()) as { invitation: object }).invitation).toMatchObject({ email, signup_request_id: request.id })
    await waitForMessage(config.mailApi, email, (text) => text.includes('Welcome in'))
    expect(await requestOf(email)).toHaveLength(0)
    const repeated = await answer(request.id, 'approve')
    expect(repeated.status).toBe(409)
    expect(await repeated.json()).toMatchObject({ code: 'signup_request_answered' })

    // The invitation is found by the address: the next link signs them in. With a password, its own link makes the account.
    let outcome: Awaited<ReturnType<typeof provider.login>>
    if (byLink) {
      outcome = await provider.continueWithMagicLink(await provider.startLogin(client), email)
    } else {
      const token = await newToken(email)
      const password = `Cf-${randomToken(12)}`
      const accepted = await post('/api/v1/invitations/accept', `${config.api}/api/v1/invitations/accept`, { token, password }, first.attempt)
      expect(accepted.status, await accepted.clone().text()).toBe(200)
      outcome = await provider.login(client, { email, password })
    }
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') subjects.add(outcome.sub)
  })

  it('does not tell a refused person, who makes no new request', async () => {
    const email = address()
    const before = await prove(email)
    const [request] = await requestOf(email)
    const refused = await answer(request.id, 'refuse')
    expect(refused.status).toBe(200)

    const after = await prove(email)
    expect({ ...after.body, flow: '' }).toEqual({ ...before.body, flow: '' })
    expect(await requestOf(email)).toHaveLength(0)
    const read = await provider.admin(`/api/v1/signup-requests/${request.id}?tenant_id=${tenant}`)
    await conform('GET', '/api/v1/signup-requests/{id}', read.clone())
    expect(((await read.json()) as { signup_request: SignupRequest }).signup_request.status).toBe('refused')
    const late = await answer(request.id, 'approve')
    expect(late.status).toBe(409)
  })

  it('asks for an approval of who comes through another identity provider', async ({ skip }) => {
    if (!standIn) return skip('no stand-in identity provider')
    const email = address()
    const identity = { subject: `standin-${randomToken(8)}`, email, emailVerified: true, name: 'Mina at the provider' }
    const attempt = await provider.startLogin(client)
    const outcome = await provider.continueWithProvider(attempt, standIn, identity)
    // The screen that says so, not the application and no error page.
    expect(outcome).toMatchObject({ kind: 'approval_awaited', flow: attempt.flow })
    const [request] = await requestOf(email)
    expect(request.name).toBe('Mina at the provider')
    expect((await answer(request.id, 'approve')).status).toBe(201)

    const signedIn = await provider.continueWithProvider(await provider.startLogin(client), standIn, identity)
    expect(signedIn.kind, JSON.stringify(signedIn)).toBe('code')
    if (signedIn.kind === 'code') subjects.add(signedIn.sub)
  })

  it('has a people manager answer, on the page where people are', async () => {
    const account = await provider.accountClient(client)
    const signedIn = await provider.login(account, manager)
    if (signedIn.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(signedIn)}`)
    subjects.add(signedIn.sub)
    await provider.admin(`/api/v1/users/${signedIn.sub}`, { method: 'PUT', body: JSON.stringify({ people_manager: true }) })
    const call = async (method: string, path: string) => {
      const res = await fetch(`${config.api}/api/v1/people${path}`, { method, headers: { Authorization: `Bearer ${signedIn.tokens.access_token}` } })
      await conform(method, `/api/v1/people${path.split('?')[0].replace(/[0-9a-f]{8}-[0-9a-f-]{27}/, '{id}')}`, res.clone())
      return { status: res.status, body: (await res.json()) as { people: { id: string; email: string; state: string }[] } }
    }

    const [yes, no] = [address(), address()]
    await prove(yes)
    await prove(no)
    const rows = (await call('GET', '?state=waiting&limit=100')).body.people
    const idOf = (email: string) => rows.find((p) => p.email === email)!.id
    expect(rows.every((p) => p.state === 'waiting')).toBe(true)
    expect((await call('POST', `/signup-requests/${idOf(yes)}/approve`)).status).toBe(201)
    expect((await call('POST', `/signup-requests/${idOf(no)}/refuse`)).status).toBe(200)
    await waitForLink(config.mailApi, yes, '/invitation/accept')
    const statesOf = async (email: string) => (await call('GET', `?q=${encodeURIComponent(email)}`)).body.people.map((p) => p.state)
    expect(await statesOf(yes)).toEqual(['invited'])
    expect(await statesOf(no)).toEqual([])
  })

  it('approves nobody by itself, and nobody at all once sign-up is closed', async () => {
    const [email, late] = [address(), address()]
    await prove(email)
    await prove(late)
    expect((await put({ ...approving(), signup_approval: 'auto' })).status).toBe(200)
    const [request] = await requestOf(email)
    expect(request.status).toBe('waiting')

    expect((await put({ ...approving(), signup_mode: 'closed' })).status).toBe(200)
    const refused = await answer(request.id, 'approve')
    expect(refused.status).toBe(409)
    expect(await refused.json()).toMatchObject({ code: 'signup_not_allowed' })
    for (const r of [...(await requestOf(email)), ...(await requestOf(late))]) await answer(r.id, 'refuse')
  })
})
