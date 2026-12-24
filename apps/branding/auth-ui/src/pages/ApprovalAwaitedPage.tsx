import React, { useState } from 'react'
import { useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { followRedirect, leaveApprovalAwaited } from '../utils/loginFlow'
import { problemMessage } from '../utils/problem'

/**
 * Someone proved their address in an organization that looks at each person who
 * signs up: the request is passed on, and the mail that lets them in comes
 * later. Going back tells the application so.
 */
const ApprovalAwaitedPage: React.FC = () => <ApprovalAwaited flow={useSearchParams()[0].get('flow')} />

/** The same, where the address was proved by a link that belongs to no sign-in: there is nothing to go back to. */
export const ApprovalAwaited: React.FC<{ flow?: string | null }> = ({ flow = null }) => {
  const { t } = useTranslation(['auth', 'common'])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const leave = async () => {
    setBusy(true)
    setError(null)
    try {
      const answer = await leaveApprovalAwaited(flow!)
      if (answer.next === 'redirect' && answer.redirect_to) {
        followRedirect(answer.redirect_to)
        return
      }
      setError(problemMessage(answer, t('common:errorOccurred')))
    } catch {
      setError(t('common:errorOccurred'))
    }
    setBusy(false)
  }

  return (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8 relative">
      <div className="max-w-md w-full space-y-6 bg-white p-8 rounded-lg shadow">
        <div>
          <h2 className="text-2xl font-bold text-gray-900">{t('auth:approvalAwaited.title')}</h2>
          <p className="mt-2 text-sm text-gray-600">{t('auth:approvalAwaited.body')}</p>
        </div>
        {error && <div role="alert" className="rounded-md bg-red-50 p-4 text-sm text-red-700">{error}</div>}
        {flow && (
          <button
            type="button"
            onClick={() => void leave()}
            disabled={busy}
            className="w-full py-3 px-4 rounded-md text-sm font-medium text-gray-700 bg-white border border-gray-300 hover:bg-gray-50 disabled:opacity-50"
          >
            {t('auth:approvalAwaited.back')}
          </button>
        )}
      </div>
    </div>
  )
}

export default ApprovalAwaitedPage
