import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type TestClient, type TestUser } from '../src/provider.js'

const provider = new Provider(loadConfig())
const manyTenants = await provider.offers('multi_tenant')

// A person who cannot sign in to a service that is for invited people only has
// no way to learn it from "the email or the password is wrong". The sign-in
// screen is told how the tenant takes people in, and says so: a fact about the
// tenant, so the same whoever asks and whatever address they typed.
describe('telling who can sign in', () => {
  let client: TestClient
  let user: TestUser

  beforeAll(async () => {
    client = await provider.createPublicClient()
    user = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    if (client) await provider.deleteClient(client)
  })

  it('has the sign-in flow carry how the tenant takes people in — invite-only for a tenant that never chose', async () => {
    const attempt = await provider.startLogin(client)
    const res = await fetch(provider.loginFlowUrl(attempt.flow))
    await conform('GET', '/api/v1/login-flows/{flow}', res.clone())
    const form = (await res.json()) as { next: string; signup_mode?: string }
    expect(form.next).toBe('form')
    expect(form.signup_mode).toBe('closed')
    expect(form).not.toHaveProperty('signup_domains')
    expect(form).not.toHaveProperty('signup_link')
  })

  /** Saves the tenant's settings with some of them changed, as an administrator does. */
  const settingsWith = async () => {
    const path = `/api/v1/tenants/${await provider.tenantId()}`
    const { settings } = (await (await provider.admin(path)).json()) as { settings: Record<string, unknown> }
    return async (over: Record<string, unknown>) =>
      (await provider.admin(path, { method: 'PUT', body: JSON.stringify({ settings: { ...settings, ...over } }) })).status
  }

  it('names whom to ask for an invitation, where the tenant says, and nobody where people sign up by themselves', async () => {
    const save = await settingsWith()
    const contact = async () => {
      const res = await fetch(provider.loginFlowUrl((await provider.startLogin(client)).flow))
      await conform('GET', '/api/v1/login-flows/{flow}', res.clone())
      return ((await res.json()) as { signup_contact?: string }).signup_contact
    }
    try {
      expect(await save({ signup_contact: ' help@example.test ' })).toBe(200)
      expect(await contact()).toBe('help@example.test')
      expect(await save({ signup_contact: 'two\nlines' })).toBe(400)
      expect(await save({ signup_mode: 'domains', allowed_domains: ['example.test'], signup_contact: 'help@example.test' })).toBe(200)
      expect(await contact()).toBeUndefined()
    } finally {
      expect(await save({})).toBe(200)
    }
    expect(await contact()).toBeUndefined()
  })

  it.skipIf(!manyTenants)('names the email domains a person may sign up from, where the tenant is open to only some', async () => {
    const created = await provider.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance open', slug: `conf-open-${randomToken(4).toLowerCase().replace(/[^a-z0-9]/g, 'x')}`, settings: { signup_mode: 'domains', allowed_domains: ['example.test'] } }),
    })
    expect(created.status, await created.clone().text()).toBe(201)
    const tenant = (await created.json()) as { id: string }
    const open = new Provider({ ...provider.config, tenantId: tenant.id })
    const app = await open.createPublicClient()
    try {
      const attempt = await open.startLogin(app)
      const res = await fetch(open.loginFlowUrl(attempt.flow))
      await conform('GET', '/api/v1/login-flows/{flow}', res.clone())
      const form = (await res.json()) as { signup_mode?: string; signup_domains?: string[] }
      expect(form.signup_mode).toBe('domains')
      expect(form.signup_domains).toEqual(['example.test'])
    } finally {
      await open.deleteClient(app)
      await provider.admin(`/api/v1/tenants/${tenant.id}`, { method: 'DELETE' })
    }
  })

  it('answers a password reset that names the application the same for an address with an account and one without, with the same fact', async () => {
    const ask = async (email: string, clientId?: string) => {
      const res = await fetch(`${provider.config.api}/api/v1/email/forgot-password`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(clientId ? { email, client_id: clientId } : { email }),
      })
      await conform('POST', '/api/v1/email/forgot-password', res.clone())
      expect(res.status).toBe(200)
      return (await res.json()) as { message: string; signup_mode?: string; signup_contact?: string }
    }

    const save = await settingsWith()
    try {
      expect(await save({ signup_contact: 'help@example.test' })).toBe(200)
      const known = await ask(user.email, client.clientId)
      const unknown = await ask(`conformance-${randomToken(6)}@example.test`, client.clientId)
      expect(unknown).toEqual(known)
      expect(known.signup_mode).toBe('closed')
      expect(known.signup_contact).toBe('help@example.test')
    } finally {
      expect(await save({})).toBe(200)
    }

    // With no application named there is no tenant to speak of.
    const anonymous = await ask(`conformance-${randomToken(6)}@example.test`)
    expect(anonymous).not.toHaveProperty('signup_mode')
    expect(anonymous).not.toHaveProperty('signup_contact')
  })

  it('says the same when a new verification link is asked for', async () => {
    const ask = async (email: string, clientId?: string) => {
      const res = await fetch(`${provider.config.api}/api/v1/email/send-verification`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(clientId ? { email, client_id: clientId } : { email }),
      })
      await conform('POST', '/api/v1/email/send-verification', res.clone())
      expect(res.status).toBe(200)
      return (await res.json()) as { message: string; signup_mode?: string }
    }

    const known = await ask(user.email, client.clientId)
    const unknown = await ask(`conformance-${randomToken(6)}@example.test`, client.clientId)
    expect(unknown).toEqual(known)
    expect(known.signup_mode).toBe('closed')
    expect(await ask(user.email)).not.toHaveProperty('signup_mode')
  })
})

describe.skipIf(!(await provider.offers('magic_link')))('telling who can sign in — an emailed sign-in link', () => {
  let client: TestClient

  beforeAll(async () => {
    client = await provider.createPublicClient({ signInMethods: ['email', 'magic_link'] })
  })

  afterAll(async () => {
    if (client) await provider.deleteClient(client)
  })

  it('answers a request for a link with how the tenant takes people in, whichever address asked', async () => {
    const ask = async (email: string) => {
      const attempt = await provider.startLogin(client)
      const res = await fetch(`${provider.loginFlowUrl(attempt.flow)}/magic-link`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email }),
      })
      await conform('POST', '/api/v1/login-flows/{flow}/magic-link', res.clone())
      expect(res.status).toBe(200)
      return (await res.json()) as { next: string; signup_mode?: string }
    }

    const first = await ask(`conformance-${randomToken(6)}@example.test`)
    const second = await ask(`conformance-${randomToken(6)}@example.test`)
    expect(first).toEqual({ next: 'email_sent', signup_mode: 'closed' })
    expect(second).toEqual(first)
  })
})
