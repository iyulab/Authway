import { afterAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { randomToken } from '../src/pkce.js'
import { Provider } from '../src/provider.js'

const base = new Provider(loadConfig())
const wait = (seconds: number) => new Promise((done) => setTimeout(done, seconds * 1000))

// A session ends when its sign-in said, however much it is used, unless its
// tenant sets sliding_sessions: then each use counts its length again. A
// minute is the shortest session there is, so this waits for one to pass.
describe.skipIf(!(await base.offers('multi_tenant')))('a session that is used', () => {
  const tenants: string[] = []
  afterAll(async () => {
    for (const id of tenants) await base.admin(`/api/v1/tenants/${id}`, { method: 'DELETE' })
  })

  /** Signs in, and answers with what goes on from there: the session used once, then again after its length. */
  const signIn = async (sliding_sessions: boolean, keepsCookies = false) => {
    const slug = `conformance-sliding-${randomToken(6).toLowerCase()}`
    const made = await base.admin('/api/v1/tenants', {
      method: 'POST',
      body: JSON.stringify({ name: 'Conformance sessions', slug, settings: { session_timeout: 1, sliding_sessions } }),
    })
    expect(made.status, await made.clone().text()).toBe(201)
    const tenantId = ((await made.json()) as { id: string }).id
    tenants.push(tenantId)

    const provider = new Provider({ ...base.config, tenantId })
    const app = await provider.createPublicClient({ skipConsent: true })
    const user = await provider.inviteAndAccept()
    const signedIn = await provider.login(app, user)
    if (signedIn.kind !== 'code') throw new Error(`Signing in failed: ${JSON.stringify(signedIn)}`)
    signedIn.browser.keepsCookies = keepsCookies
    return async () => {
      try {
        await wait(35)
        expect((await provider.silentAuthorize(signedIn.browser, app)).kind).toBe('code')
        await wait(35)
        return await provider.silentAuthorize(signedIn.browser, app)
      } finally {
        await provider.deleteUser(signedIn.sub)
        await provider.deleteClient(app)
      }
    }
  }

  it('goes on in a tenant with sliding sessions, and ends on time in another', { timeout: 150_000 }, async () => {
    // The waits overlap; the sign-ins, and so the uses, come one after another:
    // an authorization server on an in-memory store refuses writes that collide.
    const used = []
    for (const [slides, keepsCookies] of [[true, false], [false, false], [false, true]]) {
      used.push((await signIn(slides, keepsCookies))())
    }
    const [sliding, fixed, copied] = await Promise.all(used)
    expect(sliding.kind, JSON.stringify(sliding)).toBe('code')
    expect(fixed).toEqual({ kind: 'error', error: 'login_required' })
    // Nor does it go on for whoever copied its cookie, which knows no end.
    expect(copied).toEqual({ kind: 'error', error: 'login_required' })
  })
})
