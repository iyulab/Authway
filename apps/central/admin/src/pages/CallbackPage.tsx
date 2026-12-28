import React, { useEffect, useRef, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useTranslation } from 'react-i18next'
import { AuthenticationError } from '@authway/client'
import { useAuthStore } from '../stores/auth'
import { useTenantStore } from '../stores/tenant'
import { completeSignIn } from '../lib/consoleSignIn'
import LanguageSwitcher from '../components/LanguageSwitcher'

/**
 * Where Authway's sign-in comes back to: takes the console account's token
 * and goes on to the tenant picker.
 */
const CallbackPage: React.FC = () => {
  const { t } = useTranslation('login')
  const navigate = useNavigate()
  const login = useAuthStore((state) => state.login)
  const [error, setError] = useState<{ text: string; denied: boolean } | null>(null)
  // React runs effects twice in development; a code is redeemed once.
  const started = useRef(false)

  useEffect(() => {
    if (started.current) return
    started.current = true
    completeSignIn()
      .then(({ token, expiresAt }) => {
        // A tenant picked in an earlier session may not be one this account administers.
        useTenantStore.getState().clearSelectedTenant()
        login(token, expiresAt)
        navigate('/', { replace: true })
      })
      .catch((err: unknown) =>
        setError({
          text: err instanceof Error ? err.message : String(err),
          // Authway let nobody in: often an account nobody invited, but also a sign-in that was cancelled.
          denied: err instanceof AuthenticationError && err.code === 'access_denied',
        }),
      )
  }, [login, navigate])

  return (
    <div className="relative min-h-screen flex items-center justify-center bg-gray-50 px-4">
      <LanguageSwitcher className="absolute right-4 top-4" />
      {error ? (
        <div className="max-w-md w-full space-y-4 text-center">
          {error.denied ? (
            <div className="rounded-md bg-amber-50 p-5 text-left text-sm text-amber-900 space-y-3" role="alert">
              <h1 className="text-base font-semibold">{t('callback.deniedTitle')}</h1>
              <p>{t('callback.reason', { error: error.text })}</p>
              <ul className="list-disc space-y-2 pl-5">
                {(['denied', 'deniedOther', 'deniedInvite', 'deniedCancelled'] as const).map((key) => (
                  <li key={key}>{t(`callback.${key}`)}</li>
                ))}
              </ul>
            </div>
          ) : (
            <div className="rounded-md bg-red-50 p-4 text-sm text-red-700" role="alert">
              {t('callback.failed', { error: error.text })}
            </div>
          )}
          <Link to="/login" className="text-sm text-indigo-600 hover:text-indigo-500">
            {t('callback.back')}
          </Link>
        </div>
      ) : (
        <div className="flex items-center text-sm text-gray-600">
          <div className="animate-spin rounded-full h-4 w-4 border-b-2 border-indigo-600 mr-2"></div>
          {t('callback.signingIn')}
        </div>
      )}
    </div>
  )
}

export default CallbackPage
