import { useState, useEffect, useCallback } from 'react'
import { useAuth } from './useAuth'
import { Claims } from '@authway/client'

const NONE: Claims = {}

/**
 * The signed-in user's claims, from the ID token. They are written by the
 * application's backend through the admin API, never from the browser, and
 * a change shows from the user's next sign-in on.
 */
export function useClaims() {
  const { client, isAuthenticated, user } = useAuth()
  const whose = user?.sub
  // Kept with whose they are: never shown as the next user's.
  const [held, setHeld] = useState<{ claims: Claims; whose?: string }>({ claims: NONE })
  const [isLoading, setIsLoading] = useState(false)
  const [error, setError] = useState<Error | null>(null)

  const loadClaims = useCallback(async () => {
    if (!isAuthenticated || !client) {
      setHeld({ claims: NONE })
      return
    }

    setIsLoading(true)
    setError(null)

    try {
      setHeld({ claims: await client.getClaims(), whose })
    } catch (err) {
      setError(err as Error)
    } finally {
      setIsLoading(false)
    }
  }, [client, isAuthenticated, whose])

  useEffect(() => {
    loadClaims()
  }, [loadClaims])

  return {
    claims: isAuthenticated && held.whose === whose ? held.claims : NONE,
    isLoading,
    error,
    refreshClaims: loadClaims
  }
}
