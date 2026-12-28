import React, { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import LanguageSwitcher from '../components/LanguageSwitcher'
import { fetchConsoleEntry, signInWithAccount, type ConsoleEntry } from '../lib/consoleSignIn'

/** The console's way in: a console account, at Authway's own sign-in screen. */
const LoginPage: React.FC = () => {
  const { t } = useTranslation('login')
  const [entry, setEntry] = useState<ConsoleEntry | 'unset' | 'unreachable' | null>(null)
  const [leaving, setLeaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const ask = useCallback(() => {
    let current = true
    fetchConsoleEntry().then((found) => {
      if (current) setEntry(found)
    })
    return () => {
      current = false
    }
  }, [])
  useEffect(ask, [ask])

  const signIn = async (at: ConsoleEntry) => {
    setLeaving(true)
    setError(null)
    try {
      await signInWithAccount(at)
    } catch (err: unknown) {
      setLeaving(false)
      setError((err instanceof Error && err.message) || t('account.openFailed'))
    }
  }

  const button =
    'w-full flex justify-center py-2 px-4 border border-transparent text-sm font-medium rounded-md text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 disabled:opacity-50 disabled:cursor-not-allowed'

  return (
    <div className="relative min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8">
      <LanguageSwitcher className="absolute right-4 top-4" />
      <div className="max-w-md w-full space-y-8">
        <div>
          <div className="mx-auto h-12 w-12 flex items-center justify-center rounded-full bg-indigo-100">
            <svg
              className="h-6 w-6 text-indigo-600"
              fill="none"
              viewBox="0 0 24 24"
              stroke="currentColor"
            >
              <path
                strokeLinecap="round"
                strokeLinejoin="round"
                strokeWidth={2}
                d="M12 15v2m-6 4h12a2 2 0 002-2v-6a2 2 0 00-2-2H6a2 2 0 00-2 2v6a2 2 0 002 2zm10-10V7a4 4 0 00-8 0v4h8z"
              />
            </svg>
          </div>
          <h2 className="mt-6 text-center text-3xl font-extrabold text-gray-900">
            {t('title')}
          </h2>
          <p className="mt-2 text-center text-sm text-gray-600">
            {t('subtitle')}
          </p>
        </div>

        {error && (
          <div className="rounded-md bg-red-50 p-4 text-sm text-red-700" role="alert">
            {error}
          </div>
        )}

        {entry === 'unset' ? (
          <div className="rounded-md bg-amber-50 p-4 text-sm text-amber-900" role="status">
            {t('account.unset')}
          </div>
        ) : entry === 'unreachable' ? (
          <div className="space-y-4">
            <div className="rounded-md bg-red-50 p-4 text-sm text-red-700" role="alert">
              {t('account.unreachable')}
            </div>
            <button
              type="button"
              onClick={() => {
                setEntry(null)
                ask()
              }}
              className={button}
            >
              {t('account.retry')}
            </button>
          </div>
        ) : (
          <button type="button" onClick={() => entry && signIn(entry)} disabled={!entry || leaving} className={button}>
            {!entry ? t('account.checking') : leaving ? t('account.leaving') : t('account.button')}
          </button>
        )}
      </div>
    </div>
  )
}

export default LoginPage
