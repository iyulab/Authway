import { problemMessage } from '../utils/problem'
import React, { useState } from 'react'
import { useSearchParams, useNavigate } from 'react-router'
import { useTranslation } from 'react-i18next'
import { followRedirect, nextScreen, submitSecondFactor } from '../utils/loginFlow'

const MFAVerifyPage: React.FC = () => {
  const { t } = useTranslation(['auth', 'common'])
  const [searchParams] = useSearchParams()
  const navigate = useNavigate()

  const [code, setCode] = useState('')
  const [useRecovery, setUseRecovery] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [isSubmitting, setIsSubmitting] = useState(false)

  const flow = searchParams.get('flow')
  const mfaChallenge = searchParams.get('mfa_challenge')

  const handleVerify = async (e: React.FormEvent) => {
    e.preventDefault()

    if (!code) {
      setError(t('auth:mfa.codeRequired'))
      return
    }

    setIsSubmitting(true)
    setError(null)
    // Once the sign-in is over the form stays locked until the browser has left:
    // the same flow submitted again is not another sign-in.
    let leaving = false

    try {
      const data = await submitSecondFactor(flow ?? '', mfaChallenge ?? '', code.replace(/\s/g, ''), useRecovery)

      const next = nextScreen(data, flow)
      if (data.next === 'redirect' && data.redirect_to) {
        leaving = true
        followRedirect(data.redirect_to)
      } else if (next) {
        // The code is used: there is nothing to come back to.
        navigate(next, { replace: true })
      } else if (data.detail) {
        throw new Error(problemMessage(data, t('auth:mfa.failed')))
      } else {
        navigate('/')
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : t('auth:mfa.failed'))
    } finally {
      if (!leaving) setIsSubmitting(false)
    }
  }

  if (!flow || !mfaChallenge) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-gray-50">
        <div className="text-center">
          <h2 className="text-2xl font-bold text-gray-900">
            {t('auth:mfa.invalidChallenge')}
          </h2>
          <p className="mt-2 text-gray-600">
            {t('auth:mfa.challengeExpired')}
          </p>
        </div>
      </div>
    )
  }

  return (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8 relative">
      <div className="max-w-md w-full space-y-8">
        <div className="text-center">
          <div className="mx-auto h-12 w-12 flex items-center justify-center rounded-full bg-indigo-100">
            <svg className="h-6 w-6 text-indigo-600" fill="none" viewBox="0 0 24 24" stroke="currentColor">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12l2 2 4-4m5.618-4.016A11.955 11.955 0 0112 2.944a11.955 11.955 0 01-8.618 3.04A12.02 12.02 0 003 9c0 5.591 3.824 10.29 9 11.622 5.176-1.332 9-6.03 9-11.622 0-1.042-.133-2.052-.382-3.016z" />
            </svg>
          </div>
          <h2 className="mt-6 text-3xl font-extrabold text-gray-900">
            {t('auth:mfa.verifyTitle')}
          </h2>
          <p className="mt-2 text-sm text-gray-600">
            {useRecovery
              ? t('auth:mfa.enterRecoveryCode')
              : t('auth:mfa.enterCode')}
          </p>
        </div>

        <form onSubmit={handleVerify} className="mt-8 space-y-6">
          {error && (
            <div className="rounded-md bg-red-50 p-4">
              <div className="text-sm text-red-700">{error}</div>
            </div>
          )}

          <div>
            <label htmlFor="code" className="sr-only">
              {useRecovery
                ? t('auth:mfa.recoveryCodeLabel')
                : t('auth:mfa.codeLabel')}
            </label>
            <input
              id="code"
              type="text"
              inputMode={useRecovery ? 'text' : 'numeric'}
              pattern={useRecovery ? undefined : '[0-9]*'}
              maxLength={useRecovery ? 16 : 6}
              value={code}
              onChange={(e) => setCode(useRecovery ? e.target.value : e.target.value.replace(/\D/g, ''))}
              className={`appearance-none relative block w-full px-3 py-4 border border-gray-300 placeholder-gray-500 text-gray-900 rounded-md focus:outline-hidden focus:ring-indigo-500 focus:border-indigo-500 text-center ${
                useRecovery ? 'text-lg' : 'text-2xl tracking-widest'
              } font-mono`}
              placeholder={useRecovery ? 'XXXX-XXXX-XXXX' : '000000'}
              autoComplete="one-time-code"
              autoFocus
            />
          </div>

          <div>
            <button
              type="submit"
              disabled={isSubmitting || !code}
              className="w-full flex justify-center py-3 px-4 border border-transparent text-sm font-medium rounded-md text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 disabled:opacity-50 disabled:cursor-not-allowed"
            >
              {isSubmitting ? (
                <span className="flex items-center">
                  <div className="animate-spin rounded-full h-4 w-4 border-b-2 border-white mr-2"></div>
                  {t('common:verifying')}
                </span>
              ) : (
                t('common:verify')
              )}
            </button>
          </div>

          <div className="text-center">
            <button
              type="button"
              onClick={() => {
                setUseRecovery(!useRecovery)
                setCode('')
                setError(null)
              }}
              className="text-sm text-indigo-600 hover:text-indigo-500"
            >
              {useRecovery
                ? t('auth:mfa.useAuthenticator')
                : t('auth:mfa.useRecoveryCode')}
            </button>
          </div>
        </form>
      </div>
    </div>
  )
}

export default MFAVerifyPage
