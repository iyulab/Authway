import React, { useState } from 'react'
import { useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { beginPasskeyOffer, dropPasskeyOffer, finishPasskeyOffer, followRedirect, keptPasskeyOffer } from '../utils/loginFlow'
import { createPasskey, PasskeyCancelled, PasskeyExists, passkeysSupported, type CreationOptionsJSON } from '../utils/passkey'

/**
 * After a sign-in at an application's own sign-in address, the offer to make a
 * passkey for that address. A passkey belongs to the address it was made at,
 * so one made at the deployment's own screen does not work here. The sign-in
 * is already done: whatever happens here, the screen goes on to the
 * application, and "Not now" goes there at once.
 */
const PasskeyOfferPage: React.FC = () => {
  const { t } = useTranslation(['auth', 'common'])
  const [searchParams] = useSearchParams()
  const flow = searchParams.get('flow')
  const [kept] = useState(() => keptPasskeyOffer(flow))
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const host = window.location.hostname

  const goOn = () => {
    if (!kept) return
    dropPasskeyOffer()
    setDone(true)
    followRedirect(kept.redirectTo)
  }

  const make = async () => {
    if (!kept) return
    setBusy(true)
    setMessage(null)
    try {
      const begun = await beginPasskeyOffer(kept.flow, kept.offer)
      if (!begun.ceremony_id || !begun.options) {
        // The offer ended (or passkeys are not set up): the sign-in still stands.
        setMessage(t('auth:passkeyOffer.failed'))
        setBusy(false)
        return
      }
      const credential = await createPasskey(begun.options as CreationOptionsJSON)
      const answer = await finishPasskeyOffer(kept.flow, kept.offer, begun.ceremony_id, credential)
      if (answer.next === 'redirect') {
        setMessage(t('auth:passkeyOffer.added'))
        goOn()
        return
      }
      setMessage(answer.code === 'passkey_already_registered' ? t('auth:passkeyOffer.alreadyRegistered') : t('auth:passkeyOffer.failed'))
    } catch (error) {
      if (error instanceof PasskeyCancelled) setMessage(t('auth:passkeyOffer.cancelled'))
      else if (error instanceof PasskeyExists) setMessage(t('auth:passkeyOffer.alreadyRegistered'))
      else setMessage(t('auth:passkeyOffer.failed'))
    }
    setBusy(false)
  }

  const canMake = passkeysSupported()

  return (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8 relative">
      <div className="max-w-md w-full space-y-6 bg-white p-8 rounded-lg shadow">
        <div>
          <h2 className="text-2xl font-bold text-gray-900">{t('auth:passkeyOffer.title')}</h2>
          <p className="mt-2 text-sm text-gray-600">{t('auth:passkeyOffer.intro', { host })}</p>
        </div>

        {!kept && <div className="rounded-md bg-red-50 p-4 text-sm text-red-700">{t('auth:passkeyOffer.ended')}</div>}
        {kept && !canMake && <div className="rounded-md bg-yellow-50 p-4 text-sm text-yellow-800">{t('auth:passkeyOffer.unsupported')}</div>}
        {message && <div role="status" className="rounded-md bg-gray-50 p-4 text-sm text-gray-700">{message}</div>}

        {kept && (
          <div className="flex flex-col gap-3">
            {canMake && !message && (
              <button
                type="button"
                onClick={make}
                disabled={busy || done}
                className="w-full py-3 px-4 rounded-md text-sm font-medium text-white bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 disabled:cursor-not-allowed"
              >
                {busy ? t('auth:passkeyOffer.creating') : t('auth:passkeyOffer.create')}
              </button>
            )}
            <button
              type="button"
              onClick={goOn}
              disabled={busy || done}
              className="w-full py-3 px-4 rounded-md text-sm font-medium text-gray-700 bg-white border border-gray-300 hover:bg-gray-50 disabled:opacity-50"
            >
              {message || !canMake ? t('auth:passkeyOffer.continue') : t('auth:passkeyOffer.skip')}
            </button>
          </div>
        )}
      </div>
    </div>
  )
}

export default PasskeyOfferPage
