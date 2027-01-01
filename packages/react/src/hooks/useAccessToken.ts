import { useCallback, useEffect, useState } from 'react'
import { useAuth } from './useAuth'

export interface UseAccessTokenResult {
  token: string | null
  isLoading: boolean
  error: Error | null
  getToken: () => Promise<string>
}

/**
 * Access token hook with auto-refresh
 *
 * @example
 * ```tsx
 * function ApiRequest() {
 *   const { token, getToken } = useAccessToken()
 *
 *   const fetchData = async () => {
 *     const accessToken = await getToken()
 *     const response = await fetch('/api/data', {
 *       headers: {
 *         'Authorization': `Bearer ${accessToken}`
 *       }
 *     })
 *     return response.json()
 *   }
 *
 *   return <button onClick={fetchData}>Fetch Data</button>
 * }
 * ```
 */
export function useAccessToken(): UseAccessTokenResult {
  const { client, isAuthenticated, user } = useAuth()
  const whose = user?.sub
  // Kept with whose it is: never shown as the next user's.
  const [held, setHeld] = useState<{ token: string; whose?: string } | null>(null)
  const [isLoading, setIsLoading] = useState(false)
  const [error, setError] = useState<Error | null>(null)

  const getToken = useCallback(async (): Promise<string> => {
    try {
      setIsLoading(true)
      setError(null)
      const accessToken = await client.getAccessToken()
      setHeld({ token: accessToken, whose })
      return accessToken
    } catch (err) {
      setError(err as Error)
      throw err
    } finally {
      setIsLoading(false)
    }
  }, [client, whose])

  useEffect(() => {
    if (isAuthenticated) {
      // The failure is already reported through `error`.
      getToken().catch(() => {})
    } else {
      setHeld(null)
    }
  }, [isAuthenticated, getToken])

  return {
    token: isAuthenticated && held?.whose === whose ? held?.token ?? null : null,
    isLoading,
    error,
    getToken
  }
}
