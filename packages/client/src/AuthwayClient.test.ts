import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { AuthwayClient } from './AuthwayClient'
import { ApiError, AuthenticationError, LoginRequiredError, TokenError } from './types/errors'
import type { AuthwayConfig } from './types'

const API = 'https://api.example.com'
const ISSUER = 'https://issuer.example.com'
const APP = 'https://app.example.com'

/** A Storage whose keys are its own properties, as `Object.keys(localStorage)` expects. */
function fakeStorage(): Storage {
  const items: Record<string, string> = {}
  Object.defineProperties(items, {
    getItem: { value: (key: string) => (key in items ? items[key] : null) },
    setItem: { value: (key: string, value: string) => void (items[key] = String(value)) },
    removeItem: { value: (key: string) => void delete items[key] },
  })
  return items as unknown as Storage
}

const jwt = (claims: Record<string, unknown>) =>
  `e30.${Buffer.from(JSON.stringify(claims)).toString('base64url')}.signature`

/** The browser the client runs in: storages that outlive a "reload", and where it was last sent. */
function fakeBrowser(path = '/') {
  const location = {
    origin: APP,
    pathname: path,
    search: '',
    hash: '',
    href: `${APP}${path}`,
    sentTo: undefined as URL | undefined,
    assign(url: string) {
      location.sentTo = new URL(url)
      lastNonce = location.sentTo.searchParams.get('nonce') ?? lastNonce
    },
  }
  const events = new EventTarget()
  const window = {
    location,
    localStorage: fakeStorage(),
    sessionStorage: fakeStorage(),
    addEventListener: events.addEventListener.bind(events),
    removeEventListener: events.removeEventListener.bind(events),
    /** The user comes to this page from another one. */
    comeBack: () => void events.dispatchEvent(new Event('focus')),
  }
  vi.stubGlobal('window', window)
  vi.stubGlobal('sessionStorage', window.sessionStorage)
  vi.stubGlobal('localStorage', window.localStorage)
  return window
}

/** What the issuer of these tests puts in an ID token, answering the last authorization request. */
const idClaims = (over: Record<string, unknown> = {}) => ({
  iss: ISSUER,
  aud: ['client-1'],
  sub: 'user-1',
  email: 'user@example.com',
  exp: Math.floor(Date.now() / 1000) + 3600,
  ...over,
})
/** The nonce of the authorization request the browser was last sent with. */
let lastNonce: string | null
/** When set, changes the claims of the next ID tokens. */
let alter: ((claims: Record<string, unknown>) => Record<string, unknown> | null) | null

let tokenRequests: URLSearchParams[]
/** When set, the token endpoint answers with a new (rotated) refresh token and this lifetime. */
let rotating: { expiresIn: number; issued: number; answerAfterMs?: number } | null
/** When set, the token endpoint refuses with this. */
let refusal: { status: number; error: string } | null

beforeEach(() => {
  tokenRequests = []
  rotating = null
  refusal = null
  lastNonce = null
  alter = null
  vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input)
    const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    if (url === `${API}/.well-known/authway-config`) return json({ issuer: ISSUER, api_url: API })
    if (url === `${ISSUER}/.well-known/openid-configuration`) {
      return json({
        issuer: ISSUER,
        authorization_endpoint: `${ISSUER}/oauth2/auth`,
        token_endpoint: `${ISSUER}/oauth2/token`,
        end_session_endpoint: `${ISSUER}/oauth2/sessions/logout`,
      })
    }
    if (url === `${ISSUER}/oauth2/token`) {
      const request = new URLSearchParams(String(init?.body))
      tokenRequests.push(request)
      if (refusal) return new Response(JSON.stringify({ error: refusal.error }), { status: refusal.status })
      const nonce = request.get('grant_type') === 'authorization_code' ? { nonce: lastNonce } : {}
      const claims = idClaims({ aud: [request.get('client_id')], ...nonce })
      const altered = alter ? alter(claims) : claims
      const idToken = altered ? { id_token: jwt(altered) } : {}
      if (rotating) {
        if (rotating.answerAfterMs) await new Promise((resolve) => setTimeout(resolve, rotating!.answerAfterMs))
        rotating.issued++
        return json({
          access_token: `access-token-${rotating.issued}`,
          ...idToken,
          refresh_token: `refresh-token-${rotating.issued}`,
          expires_in: rotating.expiresIn,
        })
      }
      return json({
        access_token: 'access-token',
        ...idToken,
        expires_in: 3600,
      })
    }
    return new Response('not found', { status: 404 })
  })
  vi.spyOn(console, 'warn').mockImplementation(() => {})
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  vi.useRealTimers()
})

const config = (cacheLocation: AuthwayConfig['cacheLocation']): AuthwayConfig => ({
  domain: API,
  clientId: 'client-1',
  redirectUri: `${APP}/callback`,
  cacheLocation,
})

/** A page load: a new client over the browser's storages. */
async function load(cacheLocation: AuthwayConfig['cacheLocation']): Promise<AuthwayClient> {
  const client = new AuthwayClient(config(cacheLocation))
  await client.waitForReady()
  return client
}

/** Signs in and leaves the tokens in place. */
async function signedIn(browser: ReturnType<typeof fakeBrowser>, cacheLocation: AuthwayConfig['cacheLocation']): Promise<AuthwayClient> {
  vi.useFakeTimers()
  const before = await load(cacheLocation)
  await before.loginWithRedirect()
  const state = browser.location.sentTo!.searchParams.get('state')!
  const after = await load(cacheLocation)
  await after.handleRedirectCallback(`${APP}/callback?code=the-code&state=${state}`)
  browser.location.sentTo = undefined
  return after
}

describe('where the tokens are kept', () => {
  it("keeps them across a reload with 'sessionstorage' and 'localstorage', and not with 'memory'", async () => {
    for (const [cacheLocation, kept] of [['memory', false], ['sessionstorage', true], ['localstorage', true]] as const) {
      const browser = fakeBrowser()
      await signedIn(browser, cacheLocation)
      const reloaded = await load(cacheLocation)
      expect(await reloaded.isAuthenticated(), cacheLocation).toBe(kept)
      expect((await reloaded.getUser())?.sub, cacheLocation).toBe(kept ? 'user-1' : undefined)
    }
  })

  it("keeps 'sessionstorage' tokens out of localStorage, and 'memory' tokens out of both", async () => {
    const inTab = fakeBrowser()
    await signedIn(inTab, 'sessionstorage')
    expect(JSON.stringify(inTab.localStorage)).not.toContain('access-token')
    expect(JSON.stringify(inTab.sessionStorage)).toContain('access-token')

    const inPage = fakeBrowser()
    await signedIn(inPage, 'memory')
    expect(JSON.stringify(inPage.localStorage) + JSON.stringify(inPage.sessionStorage)).not.toContain('access-token')
  })

  it('clears the tokens on logout without clearing an authorization request in flight', async () => {
    const browser = fakeBrowser()
    const client = await signedIn(browser, 'sessionstorage')
    await client.loginWithRedirect()
    await client.logout({ localOnly: true })
    expect(JSON.stringify(browser.sessionStorage)).not.toContain('access-token')
    expect(browser.sessionStorage.getItem('authway.pkce')).toBeTruthy()
  })
})

describe('whose tokens they are', () => {
  const configOf = (clientId: string, cacheLocation?: AuthwayConfig['cacheLocation']): AuthwayConfig => ({
    domain: API,
    clientId,
    redirectUri: `${APP}/callback`,
    cacheLocation,
  })
  const open = async (clientId: string, cacheLocation?: AuthwayConfig['cacheLocation']) => {
    const client = new AuthwayClient(configOf(clientId, cacheLocation))
    await client.waitForReady()
    return client
  }

  it('keeps them for the tab when the application does not say where', async () => {
    const browser = fakeBrowser()
    vi.useFakeTimers()
    const before = await open('client-1')
    await before.loginWithRedirect()
    const state = browser.location.sentTo!.searchParams.get('state')!
    await (await open('client-1')).handleRedirectCallback(`${APP}/callback?code=the-code&state=${state}`)

    expect(JSON.stringify(browser.sessionStorage)).toContain('access-token')
    expect(JSON.stringify(browser.localStorage)).not.toContain('access-token')
    expect(await (await open('client-1')).isAuthenticated()).toBe(true)
  })

  it.each(['sessionstorage', 'localstorage'] as const)(
    "does not hand one application's tokens to another on the same origin (%s)",
    async (cacheLocation) => {
      const browser = fakeBrowser()
      await signedIn(browser, cacheLocation)

      const other = await open('client-2', cacheLocation)
      expect(await other.isAuthenticated()).toBe(false)
      // The other application has not been signed in to either.
      expect(await other.checkSession()).toBe(false)
    },
  )

  it.each(['sessionstorage', 'localstorage'] as const)(
    "leaves another application's tokens alone when one signs out (%s)",
    async (cacheLocation) => {
      const browser = fakeBrowser()
      await signedIn(browser, cacheLocation)

      const other = await open('client-2', cacheLocation)
      await other.logout({ localOnly: true })

      const first = await load(cacheLocation)
      expect(await first.isAuthenticated()).toBe(true)
    },
  )
})

describe('checkSession', () => {
  it('stays on the page for a browser nobody has signed in on', async () => {
    const browser = fakeBrowser()
    const client = await load('memory')
    expect(await client.checkSession()).toBe(false)
    expect(browser.location.sentTo).toBeUndefined()
  })

  it('stays on the page while tokens are at hand', async () => {
    const browser = fakeBrowser()
    const client = await signedIn(browser, 'memory')
    expect(await client.checkSession()).toBe(false)
    expect(browser.location.sentTo).toBeUndefined()
  })

  it('asks the provider without a prompt after a reload that lost the tokens, and comes back signed in', async () => {
    const browser = fakeBrowser()
    await signedIn(browser, 'memory')

    // The reload: a page somewhere in the application, with no tokens.
    browser.location.pathname = '/reports/42'
    browser.location.search = '?tab=costs'
    const reloaded = await load('memory')
    expect(await reloaded.isAuthenticated()).toBe(false)
    expect(await reloaded.checkSession()).toBe(true)

    const request = browser.location.sentTo!
    expect(`${request.origin}${request.pathname}`).toBe(`${ISSUER}/oauth2/auth`)
    expect(request.searchParams.get('prompt')).toBe('none')
    expect(request.searchParams.get('redirect_uri')).toBe(`${APP}/callback`)
    expect(request.searchParams.get('code_challenge_method')).toBe('S256')
    // Options of the SDK are not parameters of the request.
    expect([...request.searchParams.keys()]).not.toContain('redirectUri')
    expect([...request.searchParams.keys()]).not.toContain('appState')

    // The provider answers with a code: the page at the redirect URI has the tokens again.
    const back = await load('memory')
    const result = await back.handleRedirectCallback(`${APP}/callback?code=again&state=${request.searchParams.get('state')}`)
    expect(result.appState).toEqual({ returnTo: '/reports/42?tab=costs' })
    expect(await back.isAuthenticated()).toBe(true)
    expect(tokenRequests.at(-1)?.get('code')).toBe('again')
    await back.logout({ localOnly: true })
  })

  it('takes "not signed in" for an answer, once: no error, and no second round trip', async () => {
    for (const answer of ['login_required', 'consent_required', 'interaction_required']) {
      const browser = fakeBrowser('/inbox')
      await signedIn(browser, 'memory')
      const reloaded = await load('memory')
      expect(await reloaded.checkSession(), answer).toBe(true)
      const state = browser.location.sentTo!.searchParams.get('state')

      const back = await load('memory')
      const outcome = await back.handleRedirectCallback(`${APP}/callback?error=${answer}&state=${state}`).catch((e) => e)
      expect(outcome, answer).toBeInstanceOf(LoginRequiredError)
      expect((outcome as LoginRequiredError).appState, answer).toEqual({ returnTo: '/inbox' })
      expect(await back.isAuthenticated(), answer).toBe(false)

      // The next page load does not go looking again.
      browser.location.sentTo = undefined
      const next = await load('memory')
      expect(await next.checkSession(), answer).toBe(false)
      expect(browser.location.sentTo, answer).toBeUndefined()
    }
  })

  it('does not go round again when the answer never reaches the application', async () => {
    const browser = fakeBrowser()
    await signedIn(browser, 'memory')
    expect(await (await load('memory')).checkSession()).toBe(true)

    // The browser came back, but nothing handled the answer.
    browser.location.sentTo = undefined
    expect(await (await load('memory')).checkSession()).toBe(false)
    expect(browser.location.sentTo).toBeUndefined()
  })

  it('looks again after the user has signed in again', async () => {
    const browser = fakeBrowser()
    await signedIn(browser, 'memory')
    const reloaded = await load('memory')
    await reloaded.checkSession()
    const state = browser.location.sentTo!.searchParams.get('state')
    await (await load('memory')).handleRedirectCallback(`${APP}/callback?error=login_required&state=${state}`).catch(() => {})

    await signedIn(browser, 'memory')
    expect(await (await load('memory')).checkSession()).toBe(true)
  })

  it('does not look after a logout', async () => {
    const browser = fakeBrowser()
    const client = await signedIn(browser, 'memory')
    await client.logout({ localOnly: true })
    browser.location.sentTo = undefined
    expect(await (await load('memory')).checkSession()).toBe(false)
    expect(browser.location.sentTo).toBeUndefined()
  })

  it("looks in a new tab with 'sessionstorage', where the tab's tokens are not", async () => {
    const browser = fakeBrowser()
    await signedIn(browser, 'sessionstorage')
    // A new tab shares localStorage and starts with an empty sessionStorage.
    const newTab = { ...browser, sessionStorage: fakeStorage() }
    vi.stubGlobal('window', newTab)
    vi.stubGlobal('sessionStorage', newTab.sessionStorage)
    expect(await (await load('sessionstorage')).checkSession()).toBe(true)
    expect(browser.location.sentTo?.searchParams.get('prompt')).toBe('none')
  })
})

describe('an error at the redirect URI', () => {
  it('is "not signed in" only as the answer to a request this page made', async () => {
    const browser = fakeBrowser()
    await signedIn(browser, 'memory')
    const page = await load('memory')

    // An address anyone can link to: no request of ours is waiting for it.
    const linked = await page.handleRedirectCallback(`${APP}/callback?error=login_required&state=made-up`).catch((e) => e)
    expect(linked).toBeInstanceOf(AuthenticationError)
    expect(linked).not.toBeInstanceOf(LoginRequiredError)
    // And it does not stop the page from looking for the session.
    expect(await page.checkSession()).toBe(true)
  })

  it('stays an error when the provider refuses for another reason', async () => {
    const browser = fakeBrowser()
    const client = await load('memory')
    await client.loginWithRedirect()
    const state = browser.location.sentTo!.searchParams.get('state')
    const refused = await client.handleRedirectCallback(`${APP}/callback?error=access_denied&error_description=no+account&state=${state}`).catch((e) => e)
    expect(refused).toBeInstanceOf(AuthenticationError)
    expect(refused).not.toBeInstanceOf(LoginRequiredError)
    expect((refused as AuthenticationError).code).toBe('access_denied')
  })
})

describe('the ID token', () => {
  const now = () => Math.floor(Date.now() / 1000)
  const stored = (browser: ReturnType<typeof fakeBrowser>) => JSON.stringify(browser.sessionStorage) + JSON.stringify(browser.localStorage)

  it.each<[string, (c: Record<string, unknown>) => Record<string, unknown> | null]>([
    ['another client is the audience', (c) => ({ ...c, aud: ['client-2'] })],
    ['another client is the authorized party', (c) => ({ ...c, aud: ['client-1', 'client-2'], azp: 'client-2' })],
    ['another issuer issued it', (c) => ({ ...c, iss: 'https://other.example.com' })],
    ['the nonce is not the one sent', (c) => ({ ...c, nonce: 'made-up' })],
    ['there is no nonce', (c) => ({ ...c, nonce: undefined })],
    ['it expired longer ago than the leeway', (c) => ({ ...c, exp: now() - 61 })],
    ['it has no expiry', (c) => ({ ...c, exp: undefined })],
    ['it names no user', (c) => ({ ...c, sub: undefined })],
    ['there is none', () => null],
  ])('is refused at sign-in, and no token kept, when %s', async (_, change) => {
    const browser = fakeBrowser()
    const client = await load('sessionstorage')
    await client.loginWithRedirect()
    alter = change

    const refused = await client
      .handleRedirectCallback(`${APP}/callback?code=c&state=${browser.location.sentTo!.searchParams.get('state')}`)
      .catch((e) => e)

    expect(refused).toBeInstanceOf(TokenError)
    expect((refused as TokenError).code).toBe('invalid_id_token')
    expect(await client.isAuthenticated()).toBe(false)
    expect(await client.getUser()).toBeNull()
    expect(stored(browser)).not.toContain('access-token')
  })

  it.each<[string, (c: Record<string, unknown>) => Record<string, unknown>]>([
    ['its audience is a single value', (c) => ({ ...c, aud: 'client-1' })],
    ['it expired within the leeway', (c) => ({ ...c, exp: now() - 30 })],
  ])('is accepted when %s', async (_, change) => {
    alter = change
    const client = await signedIn(fakeBrowser(), 'sessionstorage')
    expect((await client.getUser())?.sub).toBe('user-1')
  })

  it('answers the nonce of the client, whatever the login call names', async () => {
    const browser = fakeBrowser()
    const client = await load('memory')
    await client.loginWithRedirect({ nonce: 'mine', state: 'mine' })
    const sent = browser.location.sentTo!.searchParams
    expect(sent.get('nonce')).not.toBe('mine')
    expect(sent.get('state')).not.toBe('mine')
  })

  it.each<[string, (c: Record<string, unknown>) => Record<string, unknown>]>([
    ["is another user's", (c) => ({ ...c, sub: 'user-2' })],
    ['is from another issuer', (c) => ({ ...c, iss: 'https://other.example.com' })],
    ['is for another client', (c) => ({ ...c, aud: ['client-2'] })],
  ])('ends the sign-in when the one a renewal brings %s', async (_, change) => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')
    alter = change

    await expect(client.getAccessToken()).rejects.toBeInstanceOf(LoginRequiredError)

    expect(await client.getUser()).toBeNull()
    expect(client.getSessionState().isAuthenticated).toBe(false)
    expect(stored(browser)).not.toContain('-token-')
  })

  it('stays as it was when a renewal brings none', async () => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')
    const before = await client.getIdToken()
    alter = () => null

    expect(await client.getAccessToken()).toBe('access-token-2')
    expect(await client.getIdToken()).toBe(before)
  })
})

describe('loginWithPopup', () => {
  /** A login waiting for its popup, and the ways an answer can reach it. */
  async function waiting(options: Record<string, unknown> = {}) {
    const browser = fakeBrowser()
    const popup = { closed: false, close: () => void (popup.closed = true) }
    let listener: ((event: unknown) => void) | undefined
    let sentTo: URL | undefined
    Object.assign(browser, {
      open: (url: string) => {
        sentTo = new URL(url)
        lastNonce = sentTo.searchParams.get('nonce')
        return popup
      },
      addEventListener: (_: string, l: typeof listener) => void (listener = l),
      removeEventListener: () => void (listener = undefined),
      setTimeout: (...args: Parameters<typeof setTimeout>) => setTimeout(...args),
      setInterval: (...args: Parameters<typeof setInterval>) => setInterval(...args),
    })
    vi.useFakeTimers()
    const client = await load('sessionstorage')
    let outcome: unknown
    const login = client.loginWithPopup(options).then((r) => (outcome = r), (e) => (outcome = e))
    await vi.waitFor(() => expect(listener).toBeDefined())
    return {
      browser,
      popup,
      login,
      state: sentTo!.searchParams.get('state')!,
      outcome: () => outcome,
      post: async (origin: string, data: Record<string, unknown>) => {
        listener?.({ origin, data: { type: 'authway-callback', ...data } })
        await vi.advanceTimersByTimeAsync(0)
      },
    }
  }

  it('takes the answer of the page it asked the popup to come back to', async () => {
    const { login, outcome, popup, post, state } = await waiting()
    await post(APP, { code: 'the-code', state })
    await login
    expect((outcome() as { user: { sub: string } }).user.sub).toBe('user-1')
    expect(popup.closed).toBe(true)
  })

  it.each(['https://attacker.example', 'https://localhost.attacker.example', 'https://127.0.0.1.attacker.example', 'http://localhost:3000'])(
    'goes on waiting when %s says it failed',
    async (origin) => {
      const { login, outcome, popup, post, state } = await waiting()
      await post(origin, { error: 'access_denied', error_description: 'forged', state })
      expect(outcome()).toBeUndefined()
      expect(popup.closed).toBe(false)
      await post(APP, { code: 'the-code', state })
      await login
      expect(outcome()).toHaveProperty('accessToken', 'access-token')
    },
  )

  it.each<[string, Record<string, unknown>]>([
    ['an error without a state', { error: 'access_denied' }],
    ['an error with another state', { error: 'access_denied', state: 'made-up' }],
    ['a code with another state', { code: 'theirs', state: 'made-up' }],
  ])('goes on waiting when %s arrives', async (_, data) => {
    const { login, outcome, post, state } = await waiting()
    await post(APP, data)
    expect(outcome()).toBeUndefined()
    await post(APP, { code: 'the-code', state })
    await login
    expect(outcome()).toHaveProperty('accessToken', 'access-token')
  })

  it("fails with the provider's error when it answers this login", async () => {
    const { login, outcome, post, state } = await waiting()
    await post(APP, { error: 'access_denied', error_description: 'no account', state })
    await login
    expect(outcome()).toBeInstanceOf(AuthenticationError)
    expect(outcome()).toMatchObject({ code: 'access_denied', message: 'no account' })
  })

  it('refuses an ID token that does not answer it, and keeps nothing', async () => {
    const { browser, login, outcome, post, state } = await waiting()
    alter = (c) => ({ ...c, nonce: 'made-up' })
    await post(APP, { code: 'the-code', state })
    await login
    expect(outcome()).toMatchObject({ code: 'invalid_id_token' })
    expect(JSON.stringify(browser.sessionStorage)).not.toContain('access-token')
  })
})

describe('the page a popup comes back to', () => {
  const comesBack = (search: string) => {
    const browser = fakeBrowser('/callback')
    const posted: unknown[] = []
    const window = Object.assign(browser, {
      opener: { closed: false, postMessage: (data: unknown) => void posted.push(data) },
      close: vi.fn(),
    })
    window.location.search = search
    vi.spyOn(console, 'log').mockImplementation(() => {})
    return { window, posted }
  }

  it('hands the answer to the window that opened it, and closes', () => {
    const { window, posted } = comesBack('?code=the-code&state=popup-state')
    expect(AuthwayClient.handlePopupCallback()).toBe(true)
    expect(posted).toEqual([expect.objectContaining({ type: 'authway-callback', code: 'the-code', state: 'popup-state' })])
    expect(window.close).toHaveBeenCalled()
  })

  it('is not one that was opened by another page and went to sign in by itself', async () => {
    const { window, posted } = comesBack('')
    await (await load('memory')).loginWithRedirect()
    window.location.search = `?code=the-code&state=${window.location.sentTo!.searchParams.get('state')}`
    expect(AuthwayClient.handlePopupCallback()).toBe(false)
    // Nor when it is loaded again with the answer still in its address.
    await (await load('memory')).handleRedirectCallback(`${APP}/callback${window.location.search}`)
    expect(AuthwayClient.handlePopupCallback()).toBe(false)
    expect(posted).toEqual([])
    expect(window.close).not.toHaveBeenCalled()
  })

  it('is left to the application by importing the package itself', async () => {
    const { window } = comesBack('?code=the-code&state=popup-state')
    vi.resetModules()
    await import('./index')
    expect(window.close).not.toHaveBeenCalled()
  })
})

describe('audience', () => {
  const requested = async (overrides: Partial<AuthwayConfig>, login: Record<string, string> = {}) => {
    const browser = fakeBrowser()
    const client = new AuthwayClient({ ...config('memory'), ...overrides })
    await client.waitForReady()
    await client.loginWithRedirect(login)
    return browser.location.sentTo!.searchParams.getAll('audience')
  }

  it('names the configured APIs in the authorization request, and none when there are none', async () => {
    expect(await requested({})).toEqual([])
    expect(await requested({ audience: 'https://orders.example' })).toEqual(['https://orders.example'])
    expect(await requested({ audience: 'https://orders.example https://billing.example' })).toEqual(['https://orders.example https://billing.example'])
    expect(await requested({ audience: 'https://orders.example' }, { audience: 'https://billing.example' })).toEqual(['https://billing.example'])
  })
})

describe('useRefreshTokens', () => {
  const requestedScope = async (overrides: Partial<AuthwayConfig>) => {
    const browser = fakeBrowser()
    const client = new AuthwayClient({ ...config('memory'), ...overrides })
    await client.waitForReady()
    await client.loginWithRedirect()
    return browser.location.sentTo!.searchParams.get('scope')
  }

  it('asks for offline_access when it is on, and only then', async () => {
    expect(await requestedScope({})).toBe('openid profile email')
    expect(await requestedScope({ useRefreshTokens: false })).toBe('openid profile email')
    expect(await requestedScope({ useRefreshTokens: true })).toBe('openid profile email offline_access')
    expect(await requestedScope({ useRefreshTokens: true, scope: 'openid offline_access reports' })).toBe('openid offline_access reports')
  })

  it('does not set out to renew tokens it has no refresh token for', async () => {
    const browser = fakeBrowser()
    vi.useFakeTimers()
    const errors = vi.spyOn(console, 'error').mockImplementation(() => {})
    await signedIn(browser, 'memory')
    // Past the point where the access token (an hour, here) would have been renewed.
    await vi.advanceTimersByTimeAsync(3600 * 1000)
    expect(errors).not.toHaveBeenCalled()
    expect(tokenRequests.filter((r) => r.get('grant_type') === 'refresh_token')).toEqual([])
  })
})

describe('renewing tokens', () => {
  const refreshes = () => tokenRequests.filter((r) => r.get('grant_type') === 'refresh_token')

  /** Web Locks as a browser gives them: one holder of a name at a time, in order. */
  function fakeLocks() {
    const tails = new Map<string, Promise<unknown>>()
    vi.stubGlobal('navigator', {
      locks: {
        request: (name: string, callback: () => Promise<unknown>) => {
          const run = (tails.get(name) ?? Promise.resolve()).then(callback)
          tails.set(name, run.catch(() => {}))
          return run
        },
      },
    })
  }

  it('sends one refresh for calls that overlap, and every call gets its result', async () => {
    const browser = fakeBrowser()
    // Inside the leeway from the start: every call wants a new access token.
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')

    const tokens = await Promise.all([1, 2, 3, 4, 5].map(() => client.getAccessToken()))

    expect(refreshes()).toHaveLength(1)
    expect(refreshes()[0].get('refresh_token')).toBe('refresh-token-1')
    expect(new Set(tokens)).toEqual(new Set(['access-token-2']))
  })

  it('does not send a second refresh when the scheduled one and a call meet', async () => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 3600, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')
    rotating.answerAfterMs = 2000

    // The scheduled renewal starts a minute before expiry; while its answer is on the way,
    // a call finds the token inside the leeway.
    await vi.advanceTimersByTimeAsync((3600 - 60) * 1000 + 500)
    const call = client.getAccessToken()
    await vi.advanceTimersByTimeAsync(2000)

    expect(await call).toBe('access-token-2')
    expect(refreshes()).toHaveLength(1)
  })

  it('does not bring back the tokens of a user who signed out while it was on its way', async () => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')
    rotating.answerAfterMs = 2000

    const call = client.getAccessToken().catch((e) => e)
    await vi.advanceTimersByTimeAsync(1000)
    await client.logout({ localOnly: true })
    await vi.advanceTimersByTimeAsync(1000)

    expect(await call).toBeInstanceOf(LoginRequiredError)
    expect(await client.getUser()).toBeNull()
    expect(JSON.stringify(browser.sessionStorage)).not.toContain('access-token')
  })

  it('in localstorage, a tab whose refresh token another tab has spent takes that tab\'s tokens', async () => {
    const browser = fakeBrowser()
    fakeLocks()
    rotating = { expiresIn: 30, issued: 0 }
    await signedIn(browser, 'localstorage')
    // Two tabs over the same storage, both holding refresh-token-1.
    const first = await load('localstorage')
    const second = await load('localstorage')

    const [a, b] = await Promise.all([first.getAccessToken(), second.getAccessToken()])

    expect(refreshes().map((r) => r.get('refresh_token'))).toEqual(['refresh-token-1'])
    expect([a, b]).toEqual(['access-token-2', 'access-token-2'])
  })

  it.each([
    ['before it asks', 0],
    ['while the answer is on its way', 1000],
  ])('in localstorage, a tab does not bring back a sign-in another tab ended %s', async (_, afterMs) => {
    const browser = fakeBrowser()
    fakeLocks()
    rotating = { expiresIn: 30, issued: 0 }
    await signedIn(browser, 'localstorage')
    const first = await load('localstorage')
    const second = await load('localstorage')
    rotating.answerAfterMs = 2000

    if (!afterMs) await second.logout({ localOnly: true })
    const call = first.getAccessToken().catch((e) => e)
    await vi.advanceTimersByTimeAsync(afterMs)
    if (afterMs) await second.logout({ localOnly: true })
    await vi.advanceTimersByTimeAsync(2000)

    expect(await call).toBeInstanceOf(LoginRequiredError)
    expect(refreshes()).toHaveLength(afterMs ? 1 : 0)
    expect(await first.getUser()).toBeNull()
    expect(JSON.stringify(browser.localStorage)).not.toContain('-token-')
  })

  it('in localstorage, renews what another tab left when that has run out too', async () => {
    const browser = fakeBrowser()
    fakeLocks()
    rotating = { expiresIn: 30, issued: 0 }
    await signedIn(browser, 'localstorage')
    const asleep = await load('localstorage')
    await (await load('localstorage')).getAccessToken()
    vi.setSystemTime(Date.now() + 3_600_000)

    expect(await asleep.getAccessToken()).toBe('access-token-3')
    expect(refreshes().map((r) => r.get('refresh_token'))).toEqual(['refresh-token-1', 'refresh-token-2'])
  })

  it('in localstorage, does not go on as somebody else who signed in in another tab', async () => {
    const browser = fakeBrowser()
    fakeLocks()
    rotating = { expiresIn: 30, issued: 0 }
    await signedIn(browser, 'localstorage')
    const first = await load('localstorage')
    alter = (c) => ({ ...c, sub: 'user-2' })
    await signedIn(browser, 'localstorage')

    await expect(first.getAccessToken()).rejects.toBeInstanceOf(LoginRequiredError)
    expect(await first.getUser()).toBeNull()
    // Who did sign in stays signed in.
    expect((await (await load('localstorage')).getUser())?.sub).toBe('user-2')
  })

  it.each(['invalid_grant', 'access_denied'])('ends the sign-in when the provider answers %s, and does not ask again', async (error) => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')
    refusal = { status: 400, error }

    await expect(client.getAccessToken()).rejects.toBeInstanceOf(LoginRequiredError)
    await expect(client.getAccessToken()).rejects.toBeInstanceOf(LoginRequiredError)
    expect(refreshes()).toHaveLength(1)
    expect(JSON.stringify(browser.sessionStorage)).not.toContain('-token-')
  })

  it('keeps the tokens when the provider only fails to answer', async () => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')
    refusal = { status: 503, error: 'temporarily_unavailable' }
    await expect(client.getAccessToken()).rejects.toBeInstanceOf(ApiError)
    refusal = null
    expect(await client.getAccessToken()).toBe('access-token-2')
  })

  it('in localstorage, renews in a browser that lets nothing be written there', async () => {
    const browser = fakeBrowser()
    fakeLocks()
    Object.defineProperty(browser, 'localStorage', { value: undefined })
    rotating = { expiresIn: 30, issued: 0 }
    vi.useFakeTimers()
    const client = await load('localstorage')
    await client.loginWithRedirect()
    await client.handleRedirectCallback(`${APP}/callback?code=c&state=${browser.location.sentTo!.searchParams.get('state')}`)

    expect(await client.getAccessToken()).toBe('access-token-2')
  })

  it('does not leave the refresh token of one sign-in to the next', async () => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 3600, issued: 0 }
    await signedIn(browser, 'localstorage')
    rotating = null
    await signedIn(browser, 'localstorage')
    expect(JSON.stringify(browser.localStorage)).not.toContain('refresh-token-1')
  })
})

describe('a sign-in that ends by itself', () => {
  const watched = (client: AuthwayClient) => {
    const ended = vi.fn()
    return { ended, stop: client.onSessionEnded(ended) }
  }

  it('is told once when the provider refuses to renew it, and again after the next sign-in', async () => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'sessionstorage')
    const { ended } = watched(client)
    refusal = { status: 400, error: 'invalid_grant' }
    await client.getAccessToken().catch(() => {})
    await client.getAccessToken().catch(() => {})
    expect(ended).toHaveBeenCalledTimes(1)

    refusal = null
    await client.loginWithRedirect()
    await client.handleRedirectCallback(`${APP}/callback?code=c&state=${browser.location.sentTo!.searchParams.get('state')}`)
    refusal = { status: 400, error: 'invalid_grant' }
    await client.getAccessToken().catch(() => {})
    expect(ended).toHaveBeenCalledTimes(2)
  })

  it('is told when a token that ran out is asked for with nothing to renew it, not while it holds', async () => {
    const client = await signedIn(fakeBrowser(), 'sessionstorage')
    const { ended } = watched(client)
    await expect(client.getAccessToken({ ignoreCache: true })).rejects.toBeInstanceOf(LoginRequiredError)
    expect(ended).not.toHaveBeenCalled()
    vi.setSystemTime(Date.now() + 3_600_000)
    await expect(client.getAccessToken()).rejects.toBeInstanceOf(LoginRequiredError)
    expect(ended).toHaveBeenCalledTimes(1)
  })

  it('is not told for a sign-out the application asked for, nor for a provider that fails to answer', async () => {
    const browser = fakeBrowser()
    rotating = { expiresIn: 30, issued: 0 }
    const client = await signedIn(browser, 'localstorage')
    const { ended } = watched(client)
    refusal = { status: 503, error: 'temporarily_unavailable' }
    await client.getAccessToken().catch(() => {})
    await client.logout({ localOnly: true })
    await client.getAccessToken().catch(() => {})
    browser.comeBack()
    expect(ended).not.toHaveBeenCalled()
  })

  it.each([
    ['signed out', null],
    ['signed somebody else in', 'user-2'],
  ])('in localstorage, is told when the user comes back after another tab %s', async (_, next) => {
    const browser = fakeBrowser()
    await signedIn(browser, 'localstorage')
    const here = await load('localstorage')
    const { ended, stop } = watched(here)
    browser.comeBack()
    if (next) {
      alter = (c) => ({ ...c, sub: next })
      await signedIn(browser, 'localstorage')
    } else {
      await (await load('localstorage')).logout({ localOnly: true })
    }
    expect(ended).not.toHaveBeenCalled()
    browser.comeBack()
    browser.comeBack()
    expect(ended).toHaveBeenCalledTimes(1)
    expect(await here.getUser()).toBeNull()
    expect((await (await load('localstorage')).getUser())?.sub).toBe(next ?? undefined)
    stop()
  })

  it.each([
    ['signed out', null],
    ['signed somebody else in', 'user-2'],
  ])('in localstorage, ends with nobody listening when the user comes back after another tab %s', async (_, next) => {
    const browser = fakeBrowser()
    await signedIn(browser, 'localstorage')
    const here = await load('localstorage')
    browser.comeBack()
    expect(await here.isAuthenticated()).toBe(true)
    if (next) {
      alter = (c) => ({ ...c, sub: next })
      await signedIn(browser, 'localstorage')
    } else {
      await (await load('localstorage')).logout({ localOnly: true })
    }
    browser.comeBack()
    expect(await here.isAuthenticated()).toBe(false)
    await expect(here.getAccessToken()).rejects.toBeInstanceOf(LoginRequiredError)
    expect((await (await load('localstorage')).getUser())?.sub).toBe(next ?? undefined)
  })

  it('listens to the page only while it holds tokens that every tab reads', async () => {
    const browser = fakeBrowser()
    const added = vi.spyOn(browser, 'addEventListener')
    const removed = vi.spyOn(browser, 'removeEventListener')
    await signedIn(browser, 'sessionstorage')
    await load('localstorage')
    expect(added).not.toHaveBeenCalled()

    const client = await signedIn(browser, 'localstorage')
    expect(added).toHaveBeenCalledWith('focus', expect.any(Function))
    removed.mockClear()
    await client.logout({ localOnly: true })
    expect(removed).toHaveBeenCalledWith('focus', added.mock.lastCall![1])
  })

  it('is not told to one that stopped listening', async () => {
    const browser = fakeBrowser()
    await signedIn(browser, 'localstorage')
    const here = await load('localstorage')
    const { ended, stop } = watched(here)
    stop()
    await (await load('localstorage')).logout({ localOnly: true })
    browser.comeBack()
    expect(ended).not.toHaveBeenCalled()
    expect(await here.isAuthenticated()).toBe(false)
  })

  it('says whether a sign-out sends the browser away', async () => {
    const browser = fakeBrowser()
    expect(await (await signedIn(browser, 'sessionstorage')).logout({ localOnly: true })).toBe(false)
    expect(await (await signedIn(browser, 'sessionstorage')).logout()).toBe(true)
    expect(browser.location.sentTo?.pathname).toBe('/oauth2/sessions/logout')
  })
})
