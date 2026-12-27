import { problemMessage } from '../utils/problem'
import React, { useState } from 'react'
import { useTranslation } from 'react-i18next'

interface Props {
  /** Calls the account API with the user's token. */
  call: (path: string, init?: RequestInit) => Promise<Response>
  /** Leaves this screen, whose own sign-in ended with the others. */
  onSignedOut: () => void
}

/**
 * The account screen's way out of every device at once — for a lost phone or a
 * shared computer, without having to change how the user signs in.
 */
const AccountSessions: React.FC<Props> = ({ call, onSignedOut }) => {
  const { t } = useTranslation(['auth', 'common'])
  const [confirming, setConfirming] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const signOut = async () => {
    setBusy(true)
    setError(null)
    try {
      const res = await call('/api/v1/logout', { method: 'POST' })
      if (res.ok) {
        onSignedOut()
        return
      }
      setError(problemMessage(await res.json().catch(() => ({})), t('common:errorOccurred')))
    } catch {
      setError(t('common:errorOccurred'))
    }
    setBusy(false)
  }

  return (
    <section className="bg-white shadow rounded-lg p-6 space-y-4">
      <h2 className="text-lg font-semibold text-gray-900">{t('auth:account.sessions.title')}</h2>
      <p className="text-sm text-gray-700">{t('auth:account.sessions.intro')}</p>
      {error && (
        <p role="alert" className="text-sm text-red-600">
          {error}
        </p>
      )}
      {confirming ? (
        <div className="flex gap-2">
          <button
            type="button"
            disabled={busy}
            onClick={() => void signOut()}
            className="flex-1 py-2 px-3 rounded-md border border-red-300 text-red-700 text-sm disabled:opacity-50"
          >
            {t('auth:account.sessions.confirm')}
          </button>
          <button type="button" disabled={busy} onClick={() => setConfirming(false)} className="flex-1 py-2 px-3 text-sm text-gray-600">
            {t('common:cancel')}
          </button>
        </div>
      ) : (
        <button type="button" onClick={() => setConfirming(true)} className="w-full py-2 px-3 rounded-md border border-gray-300 text-sm">
          {t('auth:account.sessions.signOut')}
        </button>
      )}
    </section>
  )
}

export default AccountSessions
