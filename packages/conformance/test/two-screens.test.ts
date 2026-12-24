import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { Provider, type TestClient, type TestUser } from '../src/provider.js'

const provider = new Provider(loadConfig())

// Someone with an application in two tabs has two of its sign-in screens. The
// right password must sign them in on either, whichever was opened last.
describe('two sign-in screens of one application in one browser', () => {
  let app: TestClient
  let first: TestUser
  let second: TestUser
  const subs = new Set<string>()

  beforeAll(async () => {
    app = await provider.createPublicClient()
    first = await provider.inviteAndAccept()
    second = await provider.inviteAndAccept()
  })

  afterAll(async () => {
    for (const sub of subs) await provider.deleteUser(sub)
    if (app) await provider.deleteClient(app)
  })

  it('signs in on the one opened first', async () => {
    const earlier = await provider.startLogin(app)
    await provider.startLogin(app, undefined, earlier.browser)

    const back = await provider.returnToLogin(earlier)
    const outcome = 'outcome' in back ? back.outcome : await provider.continueLogin(back.attempt, first)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') subs.add(outcome.sub)
  })

  it('goes on, on the one opened first, after a sign-in on the other', async () => {
    const earlier = await provider.startLogin(app)
    const later = await provider.startLogin(app, undefined, earlier.browser)
    const there = await provider.continueLogin(later, first)
    expect(there.kind, JSON.stringify(there)).toBe('code')
    if (there.kind !== 'code') return
    subs.add(there.sub)

    const back = await provider.returnToLogin(earlier)
    const outcome = 'outcome' in back ? back.outcome : await provider.continueLogin(back.attempt, first)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind === 'code') expect(outcome.sub).toBe(there.sub)
  })

  // The sign-in in the other tab was made after this request, which is all
  // prompt=login asks: a provider may take it, or ask again.
  it('takes a sign-in made since or asks again, where the application asks for a sign-in', async () => {
    const earlier = await provider.startLogin(app, undefined, undefined, { prompt: 'login' })
    const later = await provider.startLogin(app, undefined, earlier.browser)
    const there = await provider.continueLogin(later, first)
    expect(there.kind, JSON.stringify(there)).toBe('code')
    if (there.kind !== 'code') return
    subs.add(there.sub)

    const back = await provider.returnToLogin(earlier)
    if ('outcome' in back) {
      expect(back.outcome.kind, JSON.stringify(back.outcome)).toBe('code')
      if (back.outcome.kind === 'code') expect(back.outcome.sub).toBe(there.sub)
      return
    }
    const outcome = await provider.continueLogin(back.attempt, second)
    expect(outcome.kind, JSON.stringify(outcome)).toBe('code')
    if (outcome.kind !== 'code') return
    subs.add(outcome.sub)
    expect(outcome.sub).not.toBe(there.sub)
  })
})
