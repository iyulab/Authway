import { useAuthStore } from '@/stores/auth'
import { getConfig } from '../config'
import type { SupportAccess } from './contract'
import { signOutOfAccount } from './consoleSignIn'

/**
 * Ends the support access the account holds open: whoever signs out has left
 * the tenants they entered. Past the store and the API client on purpose — the
 * token is already dropped there, and a refusal here must not send the browser
 * anywhere. What cannot be ended ends by itself within its hour.
 */
async function endSupportAccess(token: string): Promise<void> {
  const call = (path: string, method: string) =>
    fetch(`${getConfig().apiUrl}/api/v1/console/support-access${path}`, {
      method,
      headers: { Authorization: `Bearer ${token}` },
      signal: AbortSignal.timeout(5000),
    })
  try {
    const res = await call('', 'GET')
    if (!res.ok) return
    const { support_access: open } = (await res.json()) as { support_access: SupportAccess[] }
    await Promise.allSettled(open.map((a) => call(`/${a.id}`, 'DELETE')))
  } catch (error) {
    console.error('Support access was left to expire:', error)
  }
}

/**
 * Signs the console account out: its support access ends, and its session at
 * Authway too — the browser leaves for Authway's sign-out and comes back to
 * the console. Resolves true when it is leaving; until the page goes the
 * console shows only the signing-out screen.
 */
export async function signOut(): Promise<boolean> {
  const { token, logout, beginSignOut } = useAuthStore.getState()
  beginSignOut()
  if (token) await endSupportAccess(token)
  try {
    if (await signOutOfAccount()) return true
  } catch (error) {
    console.error('Sign-out error:', error)
  }
  // Nowhere to leave for: this browser's sign-in is all there was to end.
  logout()
  return false
}
