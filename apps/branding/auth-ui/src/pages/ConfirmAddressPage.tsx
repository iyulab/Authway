import React, { useState } from 'react'
import { useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { SocialLoginButton, SOCIAL_PROVIDERS } from '../components/SocialLoginButtons'
import { sendAddressProof } from '../utils/loginFlow'

/**
 * A sign-in with a provider led to an account whose address nobody has proved
 * yet. The account's mailbox gets a link that proves it, and the person then
 * goes on with the same sign-in. The screen does not know the account: only
 * the server does, by the flow.
 */
const ConfirmAddressPage: React.FC = () => {
  const { t } = useTranslation(['auth', 'common'])
  const [searchParams] = useSearchParams()
  const flow = searchParams.get('flow')
  const provider = SOCIAL_PROVIDERS.find((p) => p === searchParams.get('provider'))
  const [busy, setBusy] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [ended, setEnded] = useState(false)
  const usable = flow && provider && !ended

  const send = async () => {
    if (!flow) return
    setBusy(true)
    setError(null)
    try {
      const answer = await sendAddressProof(flow)
      if (answer.next === 'email_sent') {
        setNotice(answer.mail === 'password_reset' ? t('auth:confirmAddress.resetSent') : t('auth:confirmAddress.verificationSent'))
      } else if (answer.next === 'form') {
        setNotice(t('auth:confirmAddress.proved'))
      } else if (answer.code === 'invalid_flow' || answer.code === 'flow_expired') {
        setEnded(true)
      } else if (answer.code === 'account_in_use') {
        setError(t('auth:confirmAddress.inUse'))
      } else if (answer.code === 'too_many_requests') {
        setError(t('auth:confirmAddress.tooMany'))
      } else {
        setError(t('auth:confirmAddress.failed'))
      }
    } catch {
      setError(t('auth:confirmAddress.failed'))
    }
    setBusy(false)
  }

  return (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8 relative">
      <div className="max-w-md w-full space-y-6 bg-white p-8 rounded-lg shadow">
        <div>
          <h2 className="text-2xl font-bold text-gray-900">{t('auth:confirmAddress.title')}</h2>
          {usable && <p className="mt-2 text-sm text-gray-600">{t('auth:confirmAddress.intro')}</p>}
        </div>

        {!usable && <div role="alert" className="rounded-md bg-red-50 p-4 text-sm text-red-700">{t('auth:confirmAddress.ended')}</div>}
        {error && <div role="alert" className="rounded-md bg-red-50 p-4 text-sm text-red-700">{error}</div>}
        {usable && notice && <div role="status" className="rounded-md bg-gray-50 p-4 text-sm text-gray-700">{notice}</div>}

        {usable && (
          <div className="flex flex-col gap-3">
            {notice && <SocialLoginButton provider={provider} flow={flow} />}
            <button
              type="button"
              onClick={send}
              disabled={busy}
              className={
                notice
                  ? 'w-full py-3 px-4 rounded-md text-sm font-medium text-gray-700 bg-white border border-gray-300 hover:bg-gray-50 disabled:opacity-50'
                  : 'w-full py-3 px-4 rounded-md text-sm font-medium text-white bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 disabled:cursor-not-allowed'
              }
            >
              {busy ? t('auth:confirmAddress.sending') : notice ? t('auth:confirmAddress.resend') : t('auth:confirmAddress.send')}
            </button>
          </div>
        )}
      </div>
    </div>
  )
}

export default ConfirmAddressPage
