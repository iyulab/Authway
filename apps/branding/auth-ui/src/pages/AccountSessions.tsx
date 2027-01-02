import { problemMessage } from '../utils/problem'
import React, { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useLoad } from '../utils/useLoad'

interface Props {
  /** Calls the account API with the user's token. */
  call: (path: string, init?: RequestInit) => Promise<Response>
  /** Whether the server tells where the user is signed in. */
  listed?: boolean
  /** Leaves this screen, whose own sign-in ended with the others. */
  onSignedOut: () => void
}

interface Device {
  browser: string
  system: string
  signed_in_at?: string
  current: boolean
}

/**
 * Where the user is signed in, and the account screen's way out of every device at once — for a lost phone or a
 * shared computer, without having to change how the user signs in.
 */
const AccountSessions: React.FC<Props> = ({ call, listed = false, onSignedOut }) => {
  const { t, i18n } = useTranslation(['auth', 'common'])
  const [devices, setDevices] = useState<Device[]>([])
  const [confirming, setConfirming] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  // The way out stands without the list: one that cannot be read is left out.
  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        if (!listed) return
        const res = await call('/api/v1/users/signed-in-devices', { signal })
        if (!res.ok) return
        const answer = ((await res.json()) as { devices: Device[] }).devices
        if (!signal.aborted) setDevices(answer)
      },
      [call, listed],
    ),
    () => setDevices([]),
  )

  const since = (iso: string) => new Date(iso).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' })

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
      {devices.length > 0 && (
        <ul className="divide-y divide-gray-200">
          {devices.map((device, i) => (
            <li key={i} className="py-3 text-sm">
              <p className="font-medium text-gray-900">
                {[device.browser, device.system].filter(Boolean).join(' · ') || t('auth:account.sessions.unknownDevice')}
                {device.current && <span className="ml-2 text-xs font-normal text-green-700">{t('auth:account.sessions.thisOne')}</span>}
              </p>
              {device.signed_in_at && (
                <p className="text-gray-600">{t('auth:account.sessions.since', { when: since(device.signed_in_at) })}</p>
              )}
            </li>
          ))}
        </ul>
      )}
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
