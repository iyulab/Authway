import { AuthwayClient } from '@authway/client'
import i18n from '@/i18n'
import { consolePath, getConfig } from '../config'

/** What GET /api/v1/console/entry answers: the client console accounts sign in with. */
export interface ConsoleEntry {
  client_id: string
  redirect_uri: string
  scope: string
  audience: string
}

/** Where the entry is kept between leaving for sign-in and coming back to /callback. */
const ENTRY_KEY = 'authway.console.entry'

/**
 * The console's sign-in client; 'unset' when the deployment has none yet (no
 * console address, or nobody was invited to administer it), 'unreachable'
 * when it could not say.
 */
export async function fetchConsoleEntry(fetcher: typeof fetch = fetch): Promise<ConsoleEntry | 'unset' | 'unreachable'> {
  try {
    const res = await fetcher(`${getConfig().apiUrl}/api/v1/console/entry`)
    if (res.status === 404) return 'unset'
    if (!res.ok) return 'unreachable'
    return (await res.json()) as ConsoleEntry
  } catch {
    return 'unreachable'
  }
}

const clientFor = (entry: ConsoleEntry) =>
  new AuthwayClient({
    domain: getConfig().apiUrl || window.location.origin,
    clientId: entry.client_id,
    redirectUri: entry.redirect_uri,
    scope: entry.scope,
    audience: entry.audience,
    cacheLocation: 'sessionstorage',
  })

const readEntry = (): ConsoleEntry | null => {
  try {
    const raw = sessionStorage.getItem(ENTRY_KEY)
    return raw ? (JSON.parse(raw) as ConsoleEntry) : null
  } catch {
    return null
  }
}

/** Leaves for the sign-in screen; the browser comes back to /callback. */
export async function signInWithAccount(entry: ConsoleEntry): Promise<void> {
  sessionStorage.setItem(ENTRY_KEY, JSON.stringify(entry))
  await clientFor(entry).loginWithRedirect()
}

/**
 * The page a console account keeps its own sign-in at: password, second
 * factor, the providers connected to it. null when the deployment names none.
 */
export async function accountPage(fetcher: typeof fetch = fetch): Promise<string | null> {
  const entry = readEntry() ?? (await fetchConsoleEntry(fetcher))
  if (typeof entry === 'string') return null
  try {
    const res = await fetcher(`${getConfig().apiUrl}/.well-known/authway-config`)
    if (!res.ok) return null
    const { auth_ui } = (await res.json()) as { auth_ui: string }
    return `${auth_ui.replace(/\/+$/, '')}/account?client_id=${encodeURIComponent(entry.client_id)}`
  } catch {
    return null
  }
}

/** The console account's token, from the sign-in the browser came back from. */
export interface SignedIn {
  token: string
  /** ISO time. */
  expiresAt: string
}

/** Completes the sign-in on /callback. Throws when this page started none, or it failed. */
export async function completeSignIn(url = window.location.href): Promise<SignedIn> {
  const entry = readEntry()
  if (!entry) throw new Error(i18n.t('login:callback.noSignIn'))
  const result = await clientFor(entry).handleRedirectCallback(url)
  return {
    token: result.accessToken,
    expiresAt: new Date(Date.now() + result.expiresIn * 1000).toISOString(),
  }
}

/**
 * Ends the console account's session at Authway too, and comes back to the
 * console's sign-in page. Resolves true when the browser is leaving for
 * Authway's sign-out; false without the entry (it was cleared), when only
 * this browser's tokens are dropped.
 */
export async function signOutOfAccount(): Promise<boolean> {
  const entry = readEntry()
  if (!entry) return false
  sessionStorage.removeItem(ENTRY_KEY)
  await clientFor(entry).logout({ returnTo: new URL(consolePath(''), window.location.origin).toString() })
  return true
}
