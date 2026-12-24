import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { Authenticator } from '../src/authenticator.js'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForLink } from '../src/mail.js'
import { Browser } from '../src/browser.js'
import { Provider, type LoginOutcome, type TestClient, type TestUser } from '../src/provider.js'
import { randomToken } from '../src/pkce.js'
import { StandInProvider, type StandInIdentity } from '../src/standin.js'

const config = loadConfig()
const provider = new Provider(config)

const claimsOf = (jwt: string): Record<string, unknown> => JSON.parse(Buffer.from(jwt.split('.')[1], 'base64url').toString())

// Signing in through another identity provider hands part of the decision to
// someone else. What the provider under test does with that provider's word —
// which account it reaches, what it refuses, what it still asks for — is
// driven here against a stand-in the suite plays itself.
describe('sign-in through another identity provider', () => {
  let offered: string[] = []
  let standIn: StandInProvider
  let app: TestClient
  let member: TestUser
  let memberSub: string
  let memberAccessToken: string
  const memberAtProvider = `standin-${randomToken(8)}`
  const subjects = new Set<string>()

  const as = (identity: Partial<StandInIdentity> & { email: string }): StandInIdentity => ({
    subject: `standin-${randomToken(8)}`,
    emailVerified: true,
    ...identity,
  })
  const signIn = async (identity: StandInIdentity): Promise<LoginOutcome> =>
    provider.continueWithProvider(await provider.startLogin(app), standIn, identity)

  beforeAll(async () => {
    offered = ((await (await fetch(`${config.api}/api/v1/capabilities`)).json()) as { providers: string[] }).providers
    if (offered.length === 0) return // nothing to verify: this deployment signs no one in through a provider
    if (!config.idpStandIn || !offered.includes(config.idpStandInAs)) {
      // Fail loudly instead of skipping: the deployment signs users in on a
      // provider's word, and nothing else in the suite checks what it does with it.
      throw new Error(
        `The provider offers sign-in through ${offered.join(', ')}, but the suite has no stand-in for it. ` +
          `Set CONFORMANCE_IDP_STANDIN (and configure the provider to reach "${config.idpStandInAs}" there). See packages/conformance/README.md.`,
      )
    }
    standIn = new StandInProvider(new URL(config.idpStandIn))
    await standIn.start()

    app = await provider.createPublicClient({ signInMethods: ['email', config.idpStandInAs] })
    member = await provider.inviteAndAccept()
    const first = await provider.login(app, member)
    if (first.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(first)}`)
    memberSub = first.sub
    memberAccessToken = first.tokens.access_token
    subjects.add(memberSub)
  })

  afterAll(async () => {
    for (const sub of subjects) await provider.deleteUser(sub)
    if (app) await provider.deleteClient(app)
    if (standIn) await standIn.stop()
  })

  it('reaches an existing account by an address the provider has verified', async ({ skip }) => {
    if (offered.length === 0) skip()
    const outcome = await signIn({ subject: memberAtProvider, email: member.email, emailVerified: true })
    if (outcome.kind !== 'code') throw new Error(`The sign-in was not completed: ${JSON.stringify(outcome)}`)
    expect(outcome.sub).toBe(memberSub)
    const claims = claimsOf(outcome.tokens.id_token ?? '')
    expect(claims.amr).toEqual(['fed'])
    expect(claims.email_verified).toBe(true)
  })

  // Once linked, the provider's account — not the address it reports today —
  // is what names the user: a changed or unverified address signs in to the
  // same account and reaches no other.
  it('then knows that provider account whatever address it reports', async ({ skip }) => {
    if (offered.length === 0) skip()
    const outcome = await signIn({ subject: memberAtProvider, email: `moved-${randomToken(4)}@example.test`, emailVerified: false })
    if (outcome.kind !== 'code') throw new Error(`The sign-in was not completed: ${JSON.stringify(outcome)}`)
    expect(outcome.sub).toBe(memberSub)
  })

  // An address the provider does not vouch for proves nothing about who is
  // signing in: it must not open the account that address belongs to.
  it('does not reach an account by an address the provider has not verified', async ({ skip }) => {
    if (offered.length === 0) skip()
    const other = await provider.inviteAndAccept()
    const otherLogin = await provider.login(app, other)
    if (otherLogin.kind === 'code') subjects.add(otherLogin.sub)

    const outcome = await signIn(as({ email: other.email, emailVerified: false }))
    expect(outcome.kind, JSON.stringify(outcome).slice(0, 300)).toBe('rejected')
    if (outcome.kind === 'rejected') expect(new URL(outcome.body).searchParams.get('error')).toBe('access_denied')
  })

  // An account nobody has proved the address of is not handed to whoever holds
  // a provider account with that address — the mailbox decides, and the person
  // finishes the sign-in they started.
  it('has the address of an unproved account proved by its mailbox, then finishes the same sign-in', async ({ skip }) => {
    if (offered.length === 0) skip()
    const email = `conformance-${randomToken(6)}@example.test`
    const created = await provider.admin('/api/v1/users', { method: 'POST', body: JSON.stringify({ email, name: 'Unproved' }) })
    expect(created.status, await created.clone().text()).toBe(201)
    const { id } = ((await created.json()) as { user: { id: string } }).user
    subjects.add(id)

    const proof = async (flow: string): Promise<Response> => {
      const res = await fetch(`${config.api}/api/v1/login-flows/${encodeURIComponent(flow)}/address-proof`, { method: 'POST' })
      await conform('POST', '/api/v1/login-flows/{flow}/address-proof', res.clone())
      return res
    }
    const attempt = await provider.startLogin(app)
    // Nothing waits for a proof yet: the call mails no one.
    expect((await proof(attempt.flow)).status).toBe(400)

    const identity = as({ email })
    const stopped = await provider.continueWithProvider(attempt, standIn, identity)
    if (stopped.kind !== 'address_unproved') throw new Error(`The sign-in did not stop for the address: ${JSON.stringify(stopped).slice(0, 300)}`)
    expect(stopped.flow).toBe(attempt.flow)
    expect(stopped.provider).toBe(config.idpStandInAs)

    // Trying again proves nothing.
    expect((await provider.continueWithProvider(attempt, standIn, identity)).kind).toBe('address_unproved')

    const sent = await proof(stopped.flow)
    expect(sent.status).toBe(200)
    expect(await sent.json()).toEqual({ next: 'email_sent', mail: 'verification' })
    const link = await waitForLink(config.mailApi, email, '/verify-email')
    const verified = await fetch(`${config.api}/api/v1/email/verify?token=${encodeURIComponent(link.searchParams.get('token')!)}`)
    expect(verified.status).toBe(200)

    const outcome = await provider.continueWithProvider(attempt, standIn, identity)
    if (outcome.kind !== 'code') throw new Error(`The sign-in was not completed: ${JSON.stringify(outcome).slice(0, 300)}`)
    expect(outcome.sub).toBe(id)
  })

  // The provider's word is one factor. A user who has a second factor of
  // their own still owes it, whatever the provider asked of them.
  it('still asks a user for their own second factor', async ({ skip }) => {
    if (offered.length === 0) skip()
    const mfa = async (path: string, body?: unknown): Promise<Response> => {
      const res = await fetch(`${config.api}/api/v1/users/mfa${path}`, {
        method: 'POST',
        headers: { Authorization: `Bearer ${memberAccessToken}`, ...(body ? { 'Content-Type': 'application/json' } : {}) },
        body: body ? JSON.stringify(body) : undefined,
      })
      await conform('POST', `/api/v1/users/mfa${path}`, res.clone())
      return res
    }
    const setup = await mfa('/setup')
    expect(setup.status, await setup.clone().text()).toBe(200)
    const authenticator = new Authenticator(((await setup.json()) as { secret: string }).secret)
    const enabled = await mfa('/verify', { code: await authenticator.next() })
    expect(enabled.status, await enabled.clone().text()).toBe(200)

    const attempt = await provider.startLogin(app)
    const pending = await provider.continueWithProvider(attempt, standIn, { subject: memberAtProvider, email: member.email, emailVerified: true })
    if (pending.kind !== 'second_factor') throw new Error(`The sign-in did not stop for the second factor: ${JSON.stringify(pending).slice(0, 300)}`)
    expect(pending.flow).toBe(attempt.flow)

    const outcome = await provider.continueWithSecondFactor(pending, await authenticator.next())
    if (outcome.kind !== 'code') throw new Error(`The code was not accepted: ${JSON.stringify(outcome)}`)
    expect(outcome.sub).toBe(memberSub)
    expect(claimsOf(outcome.tokens.id_token ?? '').amr).toEqual(['fed', 'otp', 'mfa'])
  })

  // The user sees which provider accounts sign in to theirs and removes one:
  // that provider account then reaches it only as any new one would — by an
  // address the provider has verified.
  it('lets the user see and remove the link to a provider account', async ({ skip }) => {
    if (offered.length === 0) skip()
    const call = async (method: string, path: string): Promise<Response> => {
      const res = await fetch(`${config.api}/api/v1/users/connections${path}`, { method, headers: { Authorization: `Bearer ${memberAccessToken}` } })
      await conform(method, `/api/v1/users/connections${path ? '/{connection}' : ''}`, res.clone())
      return res
    }
    const providers = async () => ((await (await call('GET', '')).json()) as { connections: { id: string; provider: string; email: string }[] }).connections.map((c) => c.provider)
    expect(await providers()).toContain(config.idpStandInAs)

    expect((await call('DELETE', '/not-a-provider')).status).toBe(404)
    const removed = await call('DELETE', `/${config.idpStandInAs}`)
    expect(removed.status, await removed.clone().text()).toBe(200)
    expect(await providers()).not.toContain(config.idpStandInAs)

    // Without the link, the provider account with an unverified address no longer reaches the account.
    const outcome = await signIn({ subject: memberAtProvider, email: member.email, emailVerified: false })
    expect(outcome.kind).not.toBe('code')
    expect(outcome.kind).not.toBe('second_factor')
  })

  // The signed-in user adds another provider account — at an address that is not
  // their own — and it then signs in to the same account. The addition is made
  // in two steps, the provider's answer and the user's token, and the second
  // is refused for anyone but the user it was started for.
  it('lets the user add another provider account from their account', async ({ skip }) => {
    if (offered.length === 0) skip()
    const call = async (method: string, path: string, body?: unknown): Promise<Response> => {
      const res = await fetch(`${config.api}${path}`, {
        method,
        headers: { Authorization: `Bearer ${memberAccessToken}`, ...(body ? { 'Content-Type': 'application/json' } : {}) },
        body: body ? JSON.stringify(body) : undefined,
      })
      const template = path
        .replace(/\/connections\/[0-9a-f-]{36}$/, '/connections/{connection}')
        .replace(`/connections/${config.idpStandInAs}/link`, '/connections/{provider}/link')
      await conform(method, template, res.clone())
      return res
    }
    const available = ((await (await call('GET', '/api/v1/users/connections/available')).json()) as { providers: string[] }).providers
    expect(available).toContain(config.idpStandInAs)

    // Start, then the browser goes to the provider and back.
    const started = await call('POST', `/api/v1/users/connections/${config.idpStandInAs}/link`)
    expect(started.status, await started.clone().text()).toBe(201)
    const { url } = (await started.json()) as { url: string }

    const browser = new Browser()
    const toProvider = await browser.redirectFrom(`${config.api}${url.replace(/^\/api\/v1/, '/api/v1')}`)
    expect(toProvider.origin).toBe(standIn.origin)
    const state = toProvider.searchParams.get('state')
    const redirectUri = toProvider.searchParams.get('redirect_uri')
    if (!state || !redirectUri) throw new Error(`The provider step carries no state or redirect_uri: ${toProvider}`)

    const added = as({ email: `other-address-${randomToken(4)}@example.test`, emailVerified: true })
    const back = new URL(redirectUri)
    back.searchParams.set('code', standIn.codeFor(added))
    back.searchParams.set('state', state)
    const answered = await browser.fetch(back.toString())
    const toAccount = new URL(answered.headers.get('location') ?? '', back)
    const result = toAccount.searchParams.get('link')
    expect(result, `the callback returned to ${toAccount}`).toBeTruthy()

    // Nothing is linked until the user's token completes it.
    expect(await (await call('GET', '/api/v1/users/connections')).json()).toMatchObject({ connections: [] })
    expect((await signIn(added)).kind).not.toBe('code')

    const completed = await call('POST', '/api/v1/users/connections/link/complete', { result })
    expect(completed.status, await completed.clone().text()).toBe(200)
    const { connection } = (await completed.json()) as { connection: { id: string; provider: string; email: string } }
    expect(connection).toMatchObject({ provider: config.idpStandInAs, email: added.email })

    // The account the address belongs to is not the provider account's address:
    // the provider account is what names the user now.
    const outcome = await signIn({ ...added, email: `moved-${randomToken(4)}@example.test`, emailVerified: false })
    // It reached the member's account: that account has a second factor of its
    // own by now, so what is owed is the code — and an account with none would
    // have signed in as the member.
    if (outcome.kind === 'code') expect(outcome.sub).toBe(memberSub)
    else expect(outcome.kind, JSON.stringify(outcome).slice(0, 300)).toBe('second_factor')

    // A result works once.
    const again = await call('POST', '/api/v1/users/connections/link/complete', { result })
    expect(again.status).toBe(400)

    // Taking it away is by its id.
    const removed = await call('DELETE', `/api/v1/users/connections/${connection.id}`)
    expect(removed.status, await removed.clone().text()).toBe(200)
  })
})
