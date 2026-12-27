import React, { useState } from 'react'
import { useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { contract } from '../utils/contract'

/**
 * Where the mail to an account's old address leads. Opening it changes
 * nothing, as mail scanners open links too; the button takes the account back
 * to that address.
 */
const UndoEmailChangePage: React.FC = () => {
  const { t } = useTranslation(['auth', 'common'])
  const [searchParams] = useSearchParams()
  const token = searchParams.get('token')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [gone, setGone] = useState(!token)
  const [undone, setUndone] = useState<{ email: string; reset_mailed: boolean; sessions_ended: 'all' | 'none' } | null>(null)

  const undo = async () => {
    if (!token) return
    setBusy(true)
    setError(null)
    try {
      const { data, error: refused } = await contract().POST('/api/v1/email-changes/undo', { body: { token } })
      if (data) setUndone(data)
      else if (refused?.code === 'invalid_token') setGone(true)
      else setError(t(refused?.code === 'too_many_requests' ? 'auth:undoEmailChange.tooMany' : 'auth:undoEmailChange.failed'))
    } catch {
      setError(t('auth:undoEmailChange.failed'))
    }
    setBusy(false)
  }

  return (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8 relative">
      <div className="max-w-md w-full space-y-6 bg-white p-8 rounded-lg shadow">
        <h2 className="text-2xl font-bold text-gray-900">{t(undone ? 'auth:undoEmailChange.done' : 'auth:undoEmailChange.title')}</h2>
        {undone ? (
          <div role="status" className="space-y-3 text-sm text-gray-700">
            <p>{t('auth:undoEmailChange.doneText', { email: undone.email })}</p>
            <p>{t(undone.sessions_ended === 'all' ? 'auth:undoEmailChange.signedOut' : 'auth:undoEmailChange.notSignedOut')}</p>
            <p>{t(undone.reset_mailed ? 'auth:undoEmailChange.resetMailed' : 'auth:undoEmailChange.resetNotMailed')}</p>
          </div>
        ) : gone ? (
          <div role="alert" className="rounded-md bg-red-50 p-4 text-sm text-red-700">{t('auth:undoEmailChange.gone')}</div>
        ) : (
          <>
            <div className="space-y-3 text-sm text-gray-600">
              <p>{t('auth:undoEmailChange.intro')}</p>
              <p>{t('auth:undoEmailChange.effect')}</p>
            </div>
            {error && <div role="alert" className="rounded-md bg-red-50 p-4 text-sm text-red-700">{error}</div>}
            <button
              type="button"
              onClick={undo}
              disabled={busy}
              className="w-full py-3 px-4 rounded-md text-sm font-medium text-white bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 disabled:cursor-not-allowed"
            >
              {t('auth:undoEmailChange.button')}
            </button>
          </>
        )}
      </div>
    </div>
  )
}

export default UndoEmailChangePage
