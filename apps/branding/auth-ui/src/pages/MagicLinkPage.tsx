import { languageHeader } from '../utils/language'
import { problemMessage } from '../utils/problem'
import React, { useCallback, useState } from 'react'
import { useSearchParams, useNavigate } from 'react-router'
import { useTranslation } from 'react-i18next'
import CodeInput from '../components/CodeInput'
import { getConfig } from '../config'
import { followRedirect, nextScreen, requestMagicLink, requestSignUp, submitMagicLinkCode, type FlowStep } from '../utils/loginFlow'
import { useLoad } from '../utils/useLoad'
import { InviteOnlyNote } from '../components/InviteOnlyNote'

interface LinkInfo {
  valid: boolean
  email?: string
  /** The sign-in the link is for. */
  flow?: string
  detail?: string
}

// The sign-ins this browser asked for a link for. Only the browser that
// started a sign-in can finish it with the link; a link opened anywhere else
// shows its code, to type into that browser instead. Shared by the browser's
// tabs, so a link opened in a new tab is recognised.
const SENT_FLOWS_KEY = 'authway.magicLinkFlows'

function sentFlows(): string[] {
  try {
    const stored = JSON.parse(localStorage.getItem(SENT_FLOWS_KEY) ?? '[]')
    return Array.isArray(stored) ? stored : []
  } catch {
    return []
  }
}

function rememberSentFlow(flow: string) {
  try {
    localStorage.setItem(SENT_FLOWS_KEY, JSON.stringify([flow, ...sentFlows().filter((f) => f !== flow)].slice(0, 10)))
  } catch {
    // Without storage every link shows its code — which still signs in.
  }
}

// Full class names, so the stylesheet build sees them.
const TONES = {
  indigo: { circle: 'bg-indigo-100', icon: 'text-indigo-600' },
  green: { circle: 'bg-green-100', icon: 'text-green-600' },
  red: { circle: 'bg-red-100', icon: 'text-red-600' },
}

const cardIcon = (tone: keyof typeof TONES, path: string) => (
  <div className={`mx-auto h-12 w-12 flex items-center justify-center rounded-full ${TONES[tone].circle}`}>
    <svg className={`h-6 w-6 ${TONES[tone].icon}`} fill="none" viewBox="0 0 24 24" stroke="currentColor">
      <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d={path} />
    </svg>
  </div>
)
const MAIL_ICON = 'M3 8l7.89 5.26a2 2 0 002.22 0L21 8M5 19h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z'
const LINK_ICON = 'M13.828 10.172a4 4 0 00-5.656 0l-4 4a4 4 0 105.656 5.656l1.102-1.101m-.758-4.899a4 4 0 005.656 0l4-4a4 4 0 00-5.656-5.656l-1.1 1.1'
const ERROR_ICON = 'M6 18L18 6M6 6l12 12'

/**
 * Sign-in by emailed link, in two halves:
 *  - `?flow=` — part of a login: ask for the address and send the link, then
 *    take the code the email also carries, for an email read on another device.
 *  - `?token=` — the link's landing page: confirm, then complete the login.
 *    Only the browser that started the sign-in can; anywhere else the page
 *    shows the link's code to type there.
 *  - `signUp` — the first half, for someone without an account: the tenant
 *    takes them in once the link proves their address. It says which email
 *    domains may, and asks for no link for another.
 * The landing page never redeems on load: mail scanners open links too.
 */
const MagicLinkPage: React.FC<{ signUp?: boolean }> = ({ signUp = false }) => {
  const { t } = useTranslation(['auth', 'common'])
  const [searchParams] = useSearchParams()
  const navigate = useNavigate()
  const flow = searchParams.get('flow')
  const token = searchParams.get('token')
  const linkCode = searchParams.get('code')

  const [email, setEmail] = useState('')
  const [isSent, setIsSent] = useState(false)
  const [inviteOnly, setInviteOnly] = useState<{ contact?: string } | null>(null)
  const [isBusy, setIsBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [linkInfo, setLinkInfo] = useState<LinkInfo | null>(null)
  const [code, setCode] = useState('')
  const [domains, setDomains] = useState<string[]>([])
  // Signing up by a link that asks for a password, rather than one that signs in.
  const [byPassword, setByPassword] = useState(false)
  // Somebody looks at each person who signs up.
  const [approved, setApproved] = useState(false)

  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        if (!signUp || !flow) return
        const res = await fetch(`${getConfig().apiUrl}/api/v1/login-flows/${encodeURIComponent(flow)}`, { signal })
        const form = (await res.json()) as { signup_domains?: string[]; signup_link?: boolean; signup_approval?: string }
        if (signal.aborted) return
        setDomains(form.signup_domains ?? [])
        setByPassword(form.signup_link === true)
        setApproved(form.signup_approval === 'admin')
      },
      [signUp, flow],
    ),
    // Unknown domains only leave the hint out; the server decides.
    () => setDomains([]),
  )
  const allowedDomains = domains.map((d) => `@${d}`).join(', ')

  const post = async (path: string, body: unknown, signal?: AbortSignal) => {
    const res = await fetch(`${getConfig().apiUrl}/api/v1${path}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...languageHeader() },
      body: JSON.stringify(body),
      signal,
    })
    return res.json()
  }

  // Landing: say whose link this is before anything is used up.
  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        if (!token) return
        const data = (await post('/magic-links/inspect', { token }, signal)) as LinkInfo
        if (!signal.aborted) setLinkInfo(data)
      },
      [token],
    ),
    () => setLinkInfo({ valid: false }),
  )

  const handleSend = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!flow || !email) return
    const domain = email.trim().split('@').pop()?.toLowerCase() ?? ''
    if (domains.length > 0 && !domains.some((d) => d.toLowerCase() === domain)) {
      setError(t('auth:signUp.domainNotAllowed', { domains: allowedDomains }))
      return
    }
    const sendFailed = t(byPassword ? 'auth:signUp.failed' : 'auth:magicLink.sendFailed')
    setIsBusy(true)
    setError(null)
    try {
      const data = await (byPassword ? requestSignUp : requestMagicLink)(flow, email)
      if (data.next === 'email_sent') {
        if (!byPassword) rememberSentFlow(flow)
        setInviteOnly(data.signup_mode === 'closed' ? { contact: data.signup_contact } : null)
        setIsSent(true)
      } else {
        setError(problemMessage(data, sendFailed))
      }
    } catch {
      setError(sendFailed)
    } finally {
      setIsBusy(false)
    }
  }

  // The link — or its code — is one factor: a user who has a second one gives
  // it next, and a user who owes the tenant's documents accepts them.
  const signIn = async (step: Promise<FlowStep>, failed: string) => {
    setIsBusy(true)
    setError(null)
    try {
      const data = await step
      if (data.next === 'redirect' && data.redirect_to) {
        followRedirect(data.redirect_to)
        return
      }
      const next = nextScreen(data, flow)
      if (next) {
        // The link or its code is used: there is nothing to come back to.
        navigate(next, { replace: true })
        return
      }
      setError(problemMessage(data, failed))
    } catch {
      setError(failed)
    }
    setIsBusy(false)
  }

  const handleRedeem = () =>
    signIn(post('/magic-links/redeem', { token }), t('auth:magicLink.invalidLink'))

  const handleCode = (e: React.FormEvent) => {
    e.preventDefault()
    if (!flow || !code.trim()) return
    signIn(submitMagicLinkCode(flow, code), t('auth:magicLink.invalidCode'))
  }

  const page = (children: React.ReactNode) => (
    <div className="min-h-screen flex items-center justify-center bg-gray-50 py-12 px-4 sm:px-6 lg:px-8 relative">
      <div className="max-w-md w-full space-y-8">{children}</div>
    </div>
  )

  // ---- landing page of an emailed link ----
  if (token) {
    if (!linkInfo) {
      return page(
        <div className="text-center">
          <div className="animate-spin rounded-full h-12 w-12 border-b-2 border-indigo-600 mx-auto"></div>
        </div>
      )
    }
    if (!linkInfo.valid || error) {
      return page(
        <div className="text-center">
          {cardIcon('red', ERROR_ICON)}
          <h2 className="mt-6 text-2xl font-bold text-gray-900">{t('auth:magicLink.invalidLink')}</h2>
          <p className="mt-2 text-sm text-red-600">{error || problemMessage(linkInfo, t('auth:magicLink.sendFailed'))}</p>
          <p className="mt-4 text-sm text-gray-600">{t('auth:magicLink.startAgain')}</p>
        </div>
      )
    }
    // Another browser than the one that asked for the link: the link cannot
    // finish that sign-in here, the code can — there.
    if (linkCode && linkInfo.flow && !sentFlows().includes(linkInfo.flow)) {
      return page(
        <div className="text-center">
          {cardIcon('indigo', MAIL_ICON)}
          <h2 className="mt-6 text-2xl font-bold text-gray-900">{t('auth:magicLink.otherDeviceTitle')}</h2>
          <p className="mt-2 text-sm text-gray-600">
            {t('auth:magicLink.otherDeviceMessage')}
          </p>
          <p className="mt-6 font-mono text-3xl font-bold tracking-widest text-gray-900" data-testid="link-code">
            {linkCode}
          </p>
          <p className="mt-6 text-sm text-gray-500">{linkInfo.email}</p>
        </div>
      )
    }
    return page(
      <div className="text-center">
        {cardIcon('indigo', LINK_ICON)}
        <h2 className="mt-6 text-2xl font-bold text-gray-900">{t('auth:magicLink.confirmTitle')}</h2>
        <p className="mt-2 text-sm text-gray-600">{t('auth:magicLink.confirmAs')}</p>
        <p className="font-medium text-gray-900">{linkInfo.email}</p>
        <button
          type="button"
          onClick={handleRedeem}
          disabled={isBusy}
          className="mt-6 w-full flex justify-center py-3 px-4 border border-transparent text-sm font-medium rounded-md text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 disabled:opacity-50"
        >
          {t('auth:magicLink.continue')}
        </button>
      </div>
    )
  }

  // ---- part of a login: send the link ----
  if (!flow) {
    return page(
      <div className="text-center">
        {cardIcon('red', ERROR_ICON)}
        <h2 className="mt-6 text-2xl font-bold text-gray-900">{t('auth:magicLink.invalidLink')}</h2>
        <p className="mt-4 text-sm text-gray-600">{t('auth:magicLink.startAgain')}</p>
      </div>
    )
  }

  if (isSent) {
    return page(
      <div className="text-center">
        {cardIcon('green', MAIL_ICON)}
        <h2 className="mt-6 text-3xl font-extrabold text-gray-900">{t('auth:magicLink.checkEmail')}</h2>
        <p className="mt-2 text-sm text-gray-600">{t(signUp ? 'auth:signUp.sentTo' : 'auth:magicLink.sentTo')}</p>
        <p className="font-medium text-gray-900">{email}</p>
        {inviteOnly && (
          <InviteOnlyNote contact={inviteOnly.contact} className="mt-4 text-sm text-gray-600" />
        )}
        {byPassword ? (
          <p className="mt-4 text-sm text-gray-500">{t(approved ? 'auth:signUp.approvalDescription' : 'auth:signUp.linkDescription')}</p>
        ) : (
          <>
            <p className="mt-4 text-sm text-gray-500">
              {t('auth:magicLink.sameBrowser')}
            </p>
            <form onSubmit={handleCode} className="mt-8 space-y-4 text-left">
              <p className="text-sm text-gray-600 text-center">
                {t('auth:magicLink.codePrompt')}
              </p>
              {error && (
                <div className="rounded-md bg-red-50 p-4" role="alert">
                  <div className="text-sm text-red-700">{error}</div>
                </div>
              )}
              <CodeInput id="magic_link_code" label={t('auth:magicLink.codeLabel')} value={code} onChange={setCode} />
              <button
                type="submit"
                disabled={isBusy || !code.trim()}
                className="w-full flex justify-center py-3 px-4 border border-transparent text-sm font-medium rounded-md text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 disabled:opacity-50 disabled:cursor-not-allowed"
              >
                {t('auth:magicLink.continue')}
              </button>
            </form>
          </>
        )}
      </div>
    )
  }

  return page(
    <>
      <div className="text-center">
        {cardIcon('indigo', LINK_ICON)}
        <h2 className="mt-6 text-3xl font-extrabold text-gray-900">{t(signUp ? 'auth:signUp.title' : 'auth:magicLink.title')}</h2>
        <p className="mt-2 text-sm text-gray-600">{t(signUp && approved ? 'auth:signUp.approvalDescription' : byPassword ? 'auth:signUp.linkDescription' : signUp ? 'auth:signUp.description' : 'auth:magicLink.description')}</p>
        {allowedDomains && (
          <p className="mt-2 text-sm font-medium text-gray-900" data-testid="signup-domains">
            {t('auth:signUp.domains', { domains: allowedDomains })}
          </p>
        )}
      </div>
      <form onSubmit={handleSend} className="mt-8 space-y-6">
        {error && (
          <div className="rounded-md bg-red-50 p-4" role="alert">
            <div className="text-sm text-red-700">{error}</div>
          </div>
        )}
        <div>
          <label htmlFor="email" className="block text-sm font-medium text-gray-700">
            {t('auth:login.emailLabel')}
          </label>
          <input
            id="email"
            type="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            className="mt-1 appearance-none relative block w-full px-3 py-2 border border-gray-300 placeholder-gray-500 text-gray-900 rounded-md focus:outline-hidden focus:ring-indigo-500 focus:border-indigo-500 sm:text-sm"
            placeholder={t('auth:login.emailPlaceholder')}
            autoComplete="email"
            autoFocus
          />
        </div>
        <button
          type="submit"
          disabled={isBusy || !email}
          className="w-full flex justify-center py-3 px-4 border border-transparent text-sm font-medium rounded-md text-white bg-indigo-600 hover:bg-indigo-700 focus:outline-hidden focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 disabled:opacity-50 disabled:cursor-not-allowed"
        >
          {t(signUp ? 'auth:signUp.submit' : 'auth:magicLink.sendLink')}
        </button>
        <div className="text-center">
          <button
            type="button"
            onClick={() => navigate(`/login?flow=${encodeURIComponent(flow)}`)}
            className="text-sm text-indigo-600 hover:text-indigo-500"
          >
            {t('auth:magicLink.backToLogin')}
          </button>
        </div>
      </form>
    </>
  )
}

export default MagicLinkPage
