import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { conform } from '../src/contract.js'
import { waitForLink } from '../src/mail.js'
import { randomToken } from '../src/pkce.js'
import { Provider, type TestClient } from '../src/provider.js'

const provider = new Provider(loadConfig())
const PASSWORD = 'Sign-up-conformance-1'

// A person of the company's email domain makes an account by themselves: they
// ask for a link, which proves the address, and choose a password. Nobody
// approves it, and nobody outside the domain learns anything.
describe.skipIf(!(await provider.offers('signup_link')))('signing up by a link that asks for a password', () => {
  let client: TestClient
  let tenant: string
  let settings: Record<string, unknown>

  const put = (value: Record<string, unknown>) => provider.admin(`/api/v1/tenants/${tenant}`, { method: 'PUT', body: JSON.stringify({ settings: value }) })

  const ask = async (email: string) => {
    const attempt = await provider.startLogin(client)
    const res = await fetch(`${provider.loginFlowUrl(attempt.flow)}/sign-up`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email }),
    })
    await conform('POST', '/api/v1/login-flows/{flow}/sign-up', res.clone())
    return res
  }

  beforeAll(async () => {
    client = await provider.createPublicClient()
    tenant = await provider.tenantId()
    settings = ((await (await provider.admin(`/api/v1/tenants/${tenant}`)).json()) as { settings: Record<string, unknown> }).settings
    const res = await put({ ...settings, allowed_domains: ['signup.test'], signup_mode: 'domains', invite_scope: 'any' })
    expect(res.status, await res.clone().text()).toBe(200)
  })

  afterAll(async () => {
    if (settings) await put(settings)
    if (client) await provider.deleteClient(client)
  })

  it('makes an account for an address of the domain, that then signs in', async () => {
    const flow = await fetch(provider.loginFlowUrl((await provider.startLogin(client)).flow))
    await conform('GET', '/api/v1/login-flows/{flow}', flow.clone())
    expect(await flow.json()).toMatchObject({ signup_mode: 'domains', signup_domains: ['signup.test'], signup_link: true })

    const email = `conformance-${randomToken(6).toLowerCase()}@signup.test`
    expect((await ask(email)).status).toBe(200)
    const token = (await waitForLink(provider.config.mailApi, email, '/invitation/accept')).searchParams.get('token')!

    const shown = await fetch(`${provider.config.api}/api/v1/invitations/token/${encodeURIComponent(token)}`)
    await conform('GET', '/api/v1/invitations/token/{token}', shown.clone())
    expect(((await shown.json()) as { invitation: object }).invitation).toMatchObject({ email, self_requested: true })

    const accepted = await provider.acceptInvitation(token, PASSWORD)
    expect(accepted.status, await accepted.clone().text()).toBe(200)
    const id = ((await accepted.json()) as { user: { id: string } }).user.id
    try {
      const outcome = await provider.continueLogin(await provider.startLogin(client), { email, password: PASSWORD })
      expect(outcome.kind).toBe('code')
    } finally {
      await provider.deleteUser(id)
    }
  })

  it('answers an address outside the domain the same, and one that is no address not at all', async () => {
    const inside = await ask(`conformance-${randomToken(6).toLowerCase()}@signup.test`)
    const outside = await ask(`conformance-${randomToken(6).toLowerCase()}@elsewhere.test`)
    expect(outside.status).toBe(inside.status)
    expect(await outside.text()).toBe(await inside.text())
    expect((await ask('nobody')).status).toBe(400)
  })

  it('is refused once nobody signs up by themselves', async () => {
    expect((await put({ ...settings, signup_mode: 'closed' })).status).toBe(200)
    const res = await ask(`conformance-${randomToken(6).toLowerCase()}@signup.test`)
    expect(res.status).toBe(403)
    expect(await res.json()).toMatchObject({ code: 'signup_closed' })
  })
})
