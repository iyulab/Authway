import React from 'react'
import { useTranslation } from 'react-i18next'

/**
 * Where a sign-out ends when no application said where to: one that nobody but
 * the person asked for, or an application's that names no address.
 */
const SignedOutPage: React.FC = () => {
  const { t } = useTranslation(['auth'])
  return (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4">
      <div className="max-w-md w-full text-center">
        <h1 className="text-2xl font-bold text-gray-900 mb-2">{t('auth:logout.doneTitle')}</h1>
        <p className="text-gray-600">{t('auth:logout.closeWindow')}</p>
      </div>
    </div>
  )
}

export default SignedOutPage
