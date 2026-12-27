import { problemMessage } from '../utils/problem'
import React, { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import CodeInput from '../components/CodeInput'
import type { Schemas } from '../utils/contract'
import { useLoad } from '../utils/useLoad'

interface Props {
  /** Calls the account API with the user's token. */
  call: (path: string, init?: RequestInit) => Promise<Response>
  /** Told the address the account has, when it is read and when it changes. */
  onAddress: (email: string) => void
  /** Sends the user through sign-in again: when every session ended, or a change needs a recent sign-in. */
  signInAgain: (fresh: boolean) => void
}

type Pending = Schemas['PendingEmailChange']
type Proposed = Schemas['ProposedAddress']

/** Refusals this screen words itself; the others say what the server says. */
const REFUSALS: Record<string, string> = {
  invalid_code: 'wrongCode',
  address_unchanged: 'unchanged',
  address_not_allowed: 'notAllowed',
  address_held: 'held',
  address_taken: 'taken',
  address_unproved: 'unproved',
  no_email_change: 'startAgain',
  email_change_off: 'off',
  too_many_requests: 'tooMany',
}

/**
 * The account screen's address: move the account to another one with the code
 * mailed there. Where the organization, or the server, does not let people
 * change it themselves, only an address an administrator proposes is shown.
 */
const AccountEmail: React.FC<Props> = ({ call, onAddress, signInAgain }) => {
  const { t } = useTranslation(['auth', 'common'])
  const [allowed, setAllowed] = useState(false)
  const [proposed, setProposed] = useState<Proposed | null>(null)
  const [current, setCurrent] = useState('')
  const [pending, setPending] = useState<Pending | null>(null)
  const [open, setOpen] = useState(false)
  const [email, setEmail] = useState('')
  const [code, setCode] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [needsSignIn, setNeedsSignIn] = useState(false)
  const [done, setDone] = useState<'others' | 'all' | 'none' | null>(null)
  const [busy, setBusy] = useState(false)

  const read = useCallback(
    async (signal?: AbortSignal) => {
      const res = await call('/api/v1/users/email-change', { signal })
      if (!res.ok) return
      const answer = (await res.json()) as { email: string; allowed: boolean; proposed?: Proposed | null; pending: Pending | null }
      if (signal?.aborted) return
      onAddress(answer.email)
      setCurrent(answer.email)
      setAllowed(answer.allowed)
      setProposed(answer.proposed ?? null)
      setPending(answer.pending)
    },
    [call, onAddress],
  )
  useLoad(read, () => {
    setAllowed(false)
    setProposed(null)
  })

  /** Calls the API and does what comes after, or says why it was refused. */
  const run = async (path: string, init: RequestInit, then: (body: any) => void) => {
    setBusy(true)
    setError(null)
    try {
      const res = await call(path, init)
      const body = await res.json().catch(() => ({}))
      if (res.ok) {
        then(body)
        return
      }
      if (body.code === 'insufficient_user_authentication') setNeedsSignIn(true)
      else if (body.code === 'invalid_request' && body.field === 'email') setError(t('auth:account.email.notAnAddress'))
      else if (REFUSALS[body.code]) setError(t(`auth:account.email.${REFUSALS[body.code]}`))
      else setError(problemMessage(body, t('common:errorOccurred')))
      if (body.code === 'no_email_change' || body.code === 'address_taken') setPending(null)
      // The address an administrator proposed was withdrawn, or its week is over.
      if (body.code === 'no_email_change' || body.code === 'email_change_off') await read().catch(() => setProposed(null))
    } catch {
      setError(t('common:errorOccurred'))
    } finally {
      setBusy(false)
    }
  }

  const sendCode = (address: string) =>
    void run('/api/v1/users/email-change', { method: 'POST', body: JSON.stringify({ email: address }) }, (body: Pending) => {
      setPending(body)
      setDone(null)
      setCode('')
    })
  const start = (e: React.FormEvent) => {
    e.preventDefault()
    sendCode(email.trim())
  }
  const confirm = (e: React.FormEvent) => {
    e.preventDefault()
    void run('/api/v1/users/email-change/confirm', { method: 'POST', body: JSON.stringify({ code: code.trim() }) }, (body) => {
      onAddress(body.email)
      setCurrent(body.email)
      setDone(body.sessions_ended)
      setPending(null)
      setProposed(null)
      setOpen(false)
      setEmail('')
    })
  }
  const withdraw = () =>
    void run('/api/v1/users/email-change', { method: 'DELETE' }, () => {
      setPending(null)
      setOpen(false)
    })

  if (!allowed && !proposed && !pending && !done && !error) return null
  const errorLine = error && (
    <p role="alert" className="text-sm text-red-600">
      {error}
    </p>
  )
  const primary = 'w-full py-2 px-4 rounded-md text-white bg-indigo-600 hover:bg-indigo-700 disabled:opacity-50 text-sm font-medium'

  return (
    <section className="bg-white shadow rounded-lg p-6 space-y-4">
      <h2 className="text-lg font-semibold text-gray-900">{t('auth:account.email.title')}</h2>
      {done && (
        <p role="status" className="text-sm text-green-700">
          {t(done === 'all' ? 'auth:account.email.changedSignInAgain' : 'auth:account.email.changed', { email: current })}
        </p>
      )}
      {done === 'all' || needsSignIn ? (
        <div className="space-y-3">
          {needsSignIn && <p className="text-sm text-amber-700">{t('auth:account.email.signInFirst')}</p>}
          <button type="button" onClick={() => signInAgain(needsSignIn)} className={primary}>
            {t('auth:account.signInAgainButton')}
          </button>
        </div>
      ) : pending ? (
        <form onSubmit={confirm} className="space-y-3">
          <p className="text-sm text-gray-700">{t('auth:account.email.codeSent', { email: pending.email })}</p>
          <CodeInput id="email-change-code" label={t('auth:account.email.code')} value={code} onChange={setCode} />
          {errorLine}
          <button type="submit" disabled={busy || !code.trim()} className={primary}>
            {t('auth:account.email.change')}
          </button>
          <button type="button" disabled={busy} onClick={withdraw} className="w-full text-sm text-gray-600 hover:text-gray-800">
            {t('auth:account.email.withdraw')}
          </button>
        </form>
      ) : open ? (
        <form onSubmit={start} className="space-y-3">
          <div>
            <label htmlFor="new-email" className="block text-sm font-medium text-gray-700">
              {t('auth:account.email.new')}
            </label>
            <input
              id="new-email"
              type="text"
              inputMode="email"
              autoComplete="email"
              autoCapitalize="none"
              spellCheck={false}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
              className="mt-1 appearance-none block w-full px-3 py-2 border border-gray-300 rounded-md focus:outline-none focus:ring-indigo-500 focus:border-indigo-500 sm:text-sm"
            />
          </div>
          <p className="text-sm text-gray-600">{t('auth:account.email.whatHappens')}</p>
          {errorLine}
          <button type="submit" disabled={busy || !email.trim()} className={primary}>
            {t('auth:account.email.sendCode')}
          </button>
          <button
            type="button"
            onClick={() => {
              setOpen(false)
              setError(null)
            }}
            className="w-full text-sm text-gray-600 hover:text-gray-800"
          >
            {t('common:cancel')}
          </button>
        </form>
      ) : (
        <div className="space-y-3">
          <p className="text-sm text-gray-700">{t('auth:account.email.has', { email: current })}</p>
          {proposed && (
            <div className="space-y-3 rounded-md bg-amber-50 p-3">
              <p className="text-sm text-amber-900">{t('auth:account.email.proposed', { email: proposed.email })}</p>
              <button type="button" disabled={busy} onClick={() => sendCode(proposed.email)} className={primary}>
                {t('auth:account.email.sendProposedCode')}
              </button>
            </div>
          )}
          {errorLine}
          {allowed && (
            <button type="button" onClick={() => setOpen(true)} className="w-full py-2 px-3 rounded-md border border-gray-300 text-sm">
              {t(proposed ? 'auth:account.email.chooseAnother' : 'auth:account.email.change')}
            </button>
          )}
        </div>
      )}
    </section>
  )
}

export default AccountEmail
