import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForMessage } from '../src/mail.js'
import { Provider, type LoginOutcome, type TestClient, type TestUser } from '../src/provider.js'

const config = loadConfig()
const provider = new Provider(config)
const offered = await provider.offers('installation_settings')

// Where a company runs its own installation, its administrators decide the
// organization's name, where mail goes out and how new people get in, and let
// someone back in where no mail is sent. Nobody else does.
describe.skipIf(!offered)('the settings of an installation', { timeout: 60_000 }, () => {
  let app: TestClient
  let account: TestClient
  let mina: TestUser
  let bo: TestUser
  let minaSub: string
  let boSub: string
  let token: string
  let tenant: string
  let settingsBefore: Record<string, unknown>

  const signIn = async (client: TestClient, who: TestUser): Promise<Extract<LoginOutcome, { kind: 'code' }>> => {
    const outcome = await provider.login(client, who)
    if (outcome.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(outcome)}`)
    return outcome
  }

  /** Calls the API as the page does, holding the answer to the contract. */
  const call = async (method: string, path: string, body?: unknown, as = token): Promise<{ status: number; body: Record<string, any> }> => {
    const res = await fetch(`${config.api}/api/v1${path}`, {
      method,
      headers: { Authorization: `Bearer ${as}`, 'Accept-Language': 'en', ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      ...(body === undefined ? {} : { body: JSON.stringify(body) }),
    })
    await conform(method, `/api/v1${path.split('?')[0].replace(/[0-9a-f]{8}-[0-9a-f-]{27}/, '{id}')}`, res.clone())
    return { status: res.status, body: res.status === 204 ? {} : ((await res.json()) as Record<string, any>) }
  }
  const read = async () => (await call('GET', '/installation')).body
  const mark = async (sub: string, administrator: boolean) => {
    const res = await provider.admin(`/api/v1/users/${sub}`, { method: 'PUT', body: JSON.stringify({ administrator }) })
    await conform('PUT', '/api/v1/users/{id}', res.clone())
    return res
  }
  const setMail = async (to: object) => call('PUT', '/installation/mail', { version: (await read()).mail.version, ...to })

  beforeAll(async () => {
    tenant = await provider.tenantId()
    settingsBefore = ((await (await provider.admin(`/api/v1/tenants/${tenant}`)).json()) as { settings: Record<string, unknown> }).settings
    app = await provider.createPublicClient({ scopes: ['openid', 'profile', 'email', 'offline_access'] })
    account = await provider.accountClient(app)
    ;[mina, bo] = [await provider.inviteAndAccept(), await provider.inviteAndAccept()]
    boSub = (await signIn(app, bo)).sub
    const first = await signIn(account, mina)
    minaSub = first.sub
    token = first.tokens.access_token
  })

  afterAll(async () => {
    if (token && (await read()).mail?.mode === 'none') await setMail({ mode: 'installed' })
    if (settingsBefore) await provider.admin(`/api/v1/tenants/${tenant}`, { method: 'PUT', body: JSON.stringify({ settings: settingsBefore }) })
    for (const sub of [minaSub, boSub]) if (sub) await provider.deleteUser(sub)
    if (app) await provider.deleteClient(app)
  })

  it('opens for an administrator alone, whom the administration key names first', async () => {
    expect(await call('GET', '/installation')).toMatchObject({ status: 403, body: { code: 'administrator_required' } })
    expect((await mark(minaSub, true)).status).toBe(200)
    const settings = await read()
    expect(settings.me).toEqual({ id: minaSub, email: mina.email })
    expect(settings.administrators).toContainEqual(expect.objectContaining({ id: minaSub, active: true }))
    // An administrator looks after the people as well.
    expect((await call('GET', '/people/organization')).body).toMatchObject({ administrator: true, makes_recovery_links: false })

    const elsewhere = (await signIn(app, mina)).tokens.access_token
    expect(await call('GET', '/installation', undefined, elsewhere)).toMatchObject({ status: 403, body: { code: 'account_application_required' } })
  })

  it('keeps a people manager away from an administrator, and the last administrator in place', async () => {
    await provider.admin(`/api/v1/users/${boSub}`, { method: 'PUT', body: JSON.stringify({ people_manager: true }) })
    const manager = (await signIn(account, bo)).tokens.access_token
    expect(await call('GET', '/installation', undefined, manager)).toMatchObject({ status: 403, body: { code: 'administrator_required' } })
    for (const [method, path, body] of [
      ['PUT', `/people/${minaSub}`, { active: false }],
      ['DELETE', `/people/${minaSub}`, undefined],
      ['DELETE', `/people/${minaSub}/sessions`, undefined],
      ['POST', `/people/${minaSub}/password-reset`, undefined],
    ] as const)
      expect(await call(method, path, body, manager), `${method} ${path}`).toMatchObject({ status: 403, body: { code: 'administrators_account' } })
    for (const sub of [minaSub, boSub]) expect(await call('PUT', `/people/${sub}`, { administrator: true }, manager)).toMatchObject({ status: 403, body: { code: 'administrator_required' } })
    expect((await call('POST', `/people/${boSub}/recovery-link`, undefined, manager)).status).toBe(403)

    for (const change of [{ administrator: false }, { active: false }]) expect(await call('PUT', `/people/${minaSub}`, change)).toMatchObject({ status: 409, body: { code: 'last_administrator' } })
    expect((await call('PUT', `/people/${boSub}`, { administrator: true })).status).toBe(200)
    expect((await call('PUT', `/people/${boSub}`, { administrator: false })).status).toBe(200)
    await provider.admin(`/api/v1/users/${boSub}`, { method: 'PUT', body: JSON.stringify({ people_manager: false }) })
  })

  it('saves over nobody else: a change names the version it was made from', async () => {
    const { name } = await read()
    const renamed = await call('PUT', '/installation/name', { version: name.version, name: 'Conformance Ltd' })
    expect(renamed).toMatchObject({ status: 200, body: { name: { name: 'Conformance Ltd', shown: 'Conformance Ltd' } } })
    expect((await call('GET', '/people/organization')).body.name).toBe('Conformance Ltd')
    expect(await call('PUT', '/installation/name', { version: name.version, name: 'Another' })).toMatchObject({ status: 409, body: { code: 'settings_changed' } })
    if (name.shown.length >= 2) expect((await call('PUT', '/installation/name', { version: renamed.body.name.version, name: name.shown })).status).toBe(200)
  })

  it('lets people in by the domains of the company, and by none that is open to all', async () => {
    const save = async (signup: object) => call('PUT', '/installation/signup', { version: (await read()).signup.version, signup_approval: 'auto', invite_scope: 'any', allowed_domains: [], signup_contact: '', ...signup })
    expect(await save({ signup_mode: 'domains' })).toMatchObject({ status: 400, body: { code: 'domain_required' } })
    expect(await save({ signup_mode: 'domains', allowed_domains: ['example.test', 'gmail.com'] })).toMatchObject({ status: 400, body: { code: 'public_mail_domain', domain: 'gmail.com' } })
    expect(await save({ signup_mode: 'domains', signup_approval: 'admin', allowed_domains: ['example.test'] })).toMatchObject({
      status: 200,
      body: { signup: { available: true, signup_mode: 'domains', signup_approval: 'admin', allowed_domains: ['example.test'] } },
    })
  })

  it('changes nothing when the mail server does not take the test message', async () => {
    const before = (await read()).mail
    // Nothing listens there.
    const refused = await setMail({ mode: 'own', host: 'localhost', port: 1, encryption: 'none', user: '', from: 'no-reply@example.test' })
    expect(refused).toMatchObject({ status: 409, body: { code: 'mail_not_accepted', reason: 'no_answer' } })
    expect((await read()).mail).toEqual(before)
    expect(await setMail({ mode: 'own', host: 'localhost', port: 25, encryption: 'none', user: 'someone', password: 'x', from: 'no-reply@example.test' })).toMatchObject({ status: 400, body: { code: 'encryption_required' } })
  })

  it('lets someone back in where no mail is sent, by a link an administrator hands over', async () => {
    expect(await call('POST', `/people/${boSub}/recovery-link`)).toMatchObject({ status: 409, body: { code: 'mail_available' } })
    expect(await setMail({ mode: 'none' })).toMatchObject({ status: 200, body: { mail: { mode: 'none' }, signup: { available: false, signup_mode: 'closed' } } })
    try {
      expect((await call('GET', '/people/organization')).body).toMatchObject({ sends_mail: false, makes_recovery_links: true })
      expect(await call('POST', `/people/${minaSub}/recovery-link`)).toMatchObject({ status: 409, body: { code: 'own_account' } })
      const replaced = new URL((await call('POST', `/people/${boSub}/recovery-link`)).body.url).searchParams.get('token')!
      const made = await call('POST', `/people/${boSub}/recovery-link`)
      expect(made.status).toBe(201)
      const handed = new URL(made.body.url).searchParams.get('token')!
      // Until it is used nothing about the account changes.
      await signIn(app, bo)

      const check = async (t: string) => {
        const res = await fetch(`${config.api}/api/v1/email/verify-reset-token?token=${encodeURIComponent(t)}`)
        await conform('GET', '/api/v1/email/verify-reset-token', res.clone())
        return { status: res.status, body: (await res.json()) as Record<string, unknown> }
      }
      const reset = async (t: string, new_password: string) =>
        (await fetch(`${config.api}/api/v1/email/reset-password`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ token: t, new_password }) })).status
      expect((await check(replaced)).status).toBe(400)
      expect(await check(handed)).toMatchObject({ status: 200, body: { valid: true, recovery: true } })
      const again = `Recovered-${crypto.randomUUID()}`
      expect(await reset(handed, again)).toBe(200)
      expect(await reset(handed, `${again}-2`)).toBe(400)

      expect((await provider.login(app, bo)).kind).not.toBe('code')
      const back = await signIn(account, { ...bo, password: again })
      // The person is told, on the account screen alone.
      const profile = async (as: string) => (await call('GET', '/profile/me', undefined, as)).body
      expect((await profile(back.tokens.access_token)).recovery_link).toMatchObject({ made_by: 'Conformance User', used_at: expect.any(String) })
      expect(await profile((await signIn(app, { ...bo, password: again })).tokens.access_token)).not.toHaveProperty('recovery_link')
    } finally {
      const back = await setMail({ mode: 'installed' })
      expect(back.status).toBe(200)
      // Connecting mail again opens nothing by itself.
      expect(back.body.signup).toMatchObject({ available: true, signup_mode: 'closed' })
      await waitForMessage(config.mailApi, mina.email, (text) => text.includes('mail connection'))
    }
  })

  it('closes at once when the mark is taken away', async () => {
    expect((await mark(minaSub, false)).status).toBe(200)
    expect((await call('GET', '/installation')).status).toBe(403)
    expect((await mark(minaSub, true)).status).toBe(200)
  })
})
