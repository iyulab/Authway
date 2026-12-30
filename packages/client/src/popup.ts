import { createSessionStorage } from './utils'
import type { PKCEChallenge } from './types'

/** Whether an answer to a request this very window left for is at hand, or was: a redirect, not a popup. */
function answersThisWindow(state: string | null): boolean {
  if (!state) return false
  const storage = createSessionStorage()
  const stored = storage.get('pkce')
  return storage.get('answered') === state || (!!stored && (JSON.parse(stored) as PKCEChallenge).state === state)
}

/**
 * Check if current page is a popup callback
 * Useful for conditional rendering in callback pages
 *
 * A window that another page opened, and that then went to sign in by itself,
 * is not one: the answer is to its own request.
 */
export function isPopupCallback(): boolean {
  if (typeof window === 'undefined') return false

  const params = new URLSearchParams(window.location.search)
  const hasOAuthParams = (params.has('code') && params.has('state')) || params.has('error')
  if (!hasOAuthParams || answersThisWindow(params.get('state'))) return false

  return !!window.opener && !window.opener.closed
}

/**
 * Manually handle popup callback: hands the answer to the window that opened
 * this one and closes this one.
 * Returns true if this page is a popup callback and was handled
 */
export function handlePopupCallback(): boolean {
  if (!isPopupCallback()) return false

  const params = new URLSearchParams(window.location.search)
  const code = params.get('code')
  const state = params.get('state')
  const error = params.get('error')
  const errorDescription = params.get('error_description')

  // We're in a popup with OAuth params - send message to parent and close
  try {
    const message = {
      type: 'authway-callback',
      code,
      state,
      error,
      error_description: errorDescription
    }

    // Send to parent window
    window.opener.postMessage(message, window.location.origin)

    console.log('✅ Authway: Popup callback handled automatically')

    // Close the popup
    window.close()

    return true
  } catch (e) {
    console.warn('⚠️ Authway: Failed to send postMessage to parent window:', e)

    return false
  }
}
