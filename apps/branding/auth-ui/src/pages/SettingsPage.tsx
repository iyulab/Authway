import React, { useCallback, useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { BUTTON, DANGER, Dialog, OrganizationPage, PRIMARY } from '../components/organization'
import { useLoad } from '../utils/useLoad'
import { problemMessage, type Problem } from '../utils/problem'
import { refusal, useAccountSession, type Comeback } from './accountSession'
import { AdministratorPicker, AdministratorsSection, MailSection, NameSection, nameOf, SignupSection, type Administrator, type Note } from './SettingsSections'
import { dropDraft, formsAfter, formsOf, keepDraft, passwordNeeded, takeDraft, type Forms, type Installation, type MailForm, type Part, type Resume, type SignupForm } from './settingsForms'

/** Refusals of this page say more than the two members every screen reads. */
type Refusal = Problem & { field?: string; domain?: string; reason?: string; server_said?: string }

type Question = { ask: 'mailOff' } | { ask: 'remove'; administrator: Administrator } | { ask: 'add' } | { ask: 'signIn'; resume: Resume }

/** What the page shows instead of the settings. */
type Instead = 'failed' | 'unavailable' | { denied: string | null }

const DOMAIN = /^[a-z0-9-]+(\.[a-z0-9-]+)+$/
const TOAST_MS = 4000

/**
 * The settings page of an installation: an administrator names the
 * organization, decides where its mail goes out and how new people get in, and
 * names the other administrators. The server decides who an administrator is;
 * each part is saved by itself.
 */
const SettingsPage: React.FC = () => {
  const { t } = useTranslation(['settings', 'people', 'auth', 'common'])
  const [searchParams] = useSearchParams()
  const appClientId = searchParams.get('client_id')
  const { entry, client, call, fatal } = useAccountSession(appClientId, `/settings?client_id=${encodeURIComponent(appClientId ?? '')}`)

  const location = useLocation()
  const navigate = useNavigate()
  const [back] = useState((location.state as Comeback | null)?.signedIn === true)

  const [settings, setSettings] = useState<Installation | null>(null)
  const [forms, setForms] = useState<Forms | null>(null)
  const [instead, setInstead] = useState<Instead | null>(null)
  const [version, setVersion] = useState(0)
  const [note, setNote] = useState<(Note & { part: Part | 'administrators' }) | null>(null)
  const [missing, setMissing] = useState<(keyof MailForm)[]>([])
  const [question, setQuestion] = useState<Question | null>(null)
  const [picked, setPicked] = useState<string | null>(null)
  const [busy, setBusy] = useState<Part | 'administrators' | null>(null)
  const [status, setStatus] = useState('')
  // What a sign-in came in between of, until it is gone on with.
  const resume = useRef<Resume | null>(null)

  useEffect(() => {
    if (!status) return
    const timer = setTimeout(() => setStatus(''), TOAST_MS)
    return () => clearTimeout(timer)
  }, [status])

  /** The settings as they are now, or null when the page shows something instead. */
  const read = useCallback(
    async (signal?: AbortSignal): Promise<Installation | null> => {
      const res = await call('/api/v1/installation', { signal })
      if (res.ok) return (await res.json()) as Installation
      if (res.status === 404) {
        if (!signal?.aborted) setInstead('unavailable')
        return null
      }
      if (res.status !== 403) throw new Error('installation')
      // Someone who looks after people is shown the way to that page.
      const people = await call('/api/v1/people/organization', { signal })
      const name = people.ok ? ((await people.json()) as { name: string }).name : null
      if (!signal?.aborted) setInstead({ denied: name })
      return null
    },
    [call],
  )

  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        // Only the way back from signing in goes on with what was kept; opening the page some other way does not.
        if (!back) dropDraft()
        if (!client) return
        const now = await read(signal)
        if (signal.aborted) return
        if (!now) return dropDraft()
        const draft = back ? takeDraft(now.me.id) : null
        resume.current = draft?.resume ?? null
        setForms(draft?.forms ?? formsOf(now))
        setSettings(now)
      },
      // eslint-disable-next-line react-hooks/exhaustive-deps -- version asks again after a failure
      [client, read, version, back],
    ),
    () => setInstead('failed'),
  )

  const say = (part: Part | 'administrators', tone: Note['tone'], text: string, said?: string) => setNote({ part, tone, text, said })

  /** Takes in the settings as they are after `part` was saved here, or read again because someone else saved it. */
  const takeIn = (now: Installation, part: Part | null, saved = true) => {
    setForms((f) => formsAfter(f!, settings!, now, part, saved))
    setSettings(now)
  }

  /** Sends one change. Answers what came back when it was made; what every part refuses alike is dealt with here. */
  const send = async (part: Part | 'administrators', path: string, body: object, signsIn: Resume | null, refused: (problem: Refusal) => void): Promise<Response | null> => {
    setBusy(part)
    setNote(null)
    setMissing([])
    setStatus('')
    try {
      const res = await call(path, { method: 'PUT', body: JSON.stringify(body) })
      if (res.ok) return res
      const problem = (await refusal(res)) as Refusal
      if (problem.code === 'insufficient_user_authentication' && signsIn) setQuestion({ ask: 'signIn', resume: signsIn })
      else if (problem.code === 'settings_changed') {
        const now = await read()
        if (now) {
          takeIn(now, part as Part, false)
          say(part, 'wait', t('settings:otherSaved'))
        }
      } else if (problem.code === 'administrator_required') await read()
      else refused(problem)
    } catch {
      say(part, 'bad', t('common:errorOccurred'))
    } finally {
      setBusy(null)
    }
    return null
  }

  const other = (part: Part | 'administrators') => (problem: Refusal) => say(part, 'bad', problemMessage(problem, t('common:errorOccurred')))

  const saveName = async () => {
    const { name, version: from } = forms!.name
    if ([...name.trim()].length < 2) return say('name', 'bad', t('settings:name.short'))
    const res = await send('name', '/api/v1/installation/name', { version: from, name: name.trim() }, null, other('name'))
    if (!res) return
    takeIn((await res.json()) as Installation, 'name')
    setStatus(t('settings:saved'))
  }

  const mailLabels: Partial<Record<string, string>> = {
    host: t('settings:mail.host'),
    port: t('settings:mail.port'),
    encryption: t('settings:mail.encryption'),
    user: t('settings:mail.user'),
    password: t('settings:mail.password'),
    from: t('settings:mail.from'),
  }

  const sendMail = async (form: MailForm, now: Installation) => {
    const own = form.mode === 'own'
    const body = {
      version: form.version,
      mode: form.mode,
      ...(own && { host: form.host.trim(), port: Number(form.port), encryption: form.encryption, user: form.user.trim(), from: form.from.trim() }),
      ...(own && form.user.trim() && form.password && { password: form.password }),
    }
    const email = now.me.email
    const res = await send('mail', '/api/v1/installation/mail', body, { save: 'mail' }, (problem) => {
      const at = (field: keyof MailForm, text: string) => {
        setMissing([field])
        say('mail', 'bad', text)
      }
      if (problem.code === 'mail_not_accepted') say('mail', 'bad', t(`settings:mail.refused.${problem.reason}`, { email }), problem.server_said)
      else if (problem.code === 'password_required') at('password', t('settings:mail.passwordAgain'))
      else if (problem.code === 'encryption_required') say('mail', 'bad', t('settings:mail.needsEncryption'))
      else if (problem.code === 'too_many_requests') say('mail', 'bad', t('settings:tooMany'))
      else if (problem.field && mailLabels[problem.field]) at(problem.field as keyof MailForm, t('settings:mail.check', { field: mailLabels[problem.field] }))
      else other('mail')(problem)
    })
    if (!res) return
    takeIn((await res.json()) as Installation, 'mail')
    if (form.mode === 'none') setStatus(t('settings:saved'))
    else say('mail', 'ok', t('settings:mail.accepted', { email }))
  }

  const saveMail = async () => {
    const form = forms!.mail
    setNote(null)
    setMissing([])
    if (form.mode === 'none') {
      if (settings!.mail.mode === 'none') setStatus(t('settings:saved'))
      else setQuestion({ ask: 'mailOff' })
      return
    }
    if (form.mode === 'own') {
      const user = form.user.trim()
      const empty = (['host', 'port', 'from'] as (keyof MailForm)[]).filter((k) => !form[k].trim())
      if (user && form.encryption === 'none') return say('mail', 'bad', t('settings:mail.needsEncryption'))
      if (user && !form.password && passwordNeeded(form, settings!)) empty.push('password')
      if (empty.length) {
        setMissing(empty)
        say('mail', 'bad', empty.length === 1 && empty[0] === 'password' && settings!.mail.own?.has_password ? t('settings:mail.passwordAgain') : t('settings:mail.needed'))
        document.getElementById(`mail-${empty[0]}`)?.focus()
        return
      }
    }
    await sendMail(form, settings!)
  }

  /** The form with what stands in the box taken among the domains, or null when it is none. */
  const withTyped = (form: SignupForm): SignupForm | null => {
    const named = form.typed.toLowerCase().split(/[\s,]+/).map((d) => d.replace(/^@/, '')).filter(Boolean)
    if (!named.every((d) => DOMAIN.test(d))) {
      say('signup', 'bad', t('settings:signup.domainBad'))
      return null
    }
    return { ...form, typed: '', domains: [...new Set([...form.domains, ...named])] }
  }

  const change = <P extends Part>(part: P) => (form: Forms[P]) => setForms((f) => ({ ...f!, [part]: form }))

  const addDomain = () => {
    setNote(null)
    const form = withTyped(forms!.signup)
    if (form) change('signup')(form)
  }

  const saveSignup = async () => {
    setNote(null)
    const form = withTyped(forms!.signup)
    if (!form) return
    change('signup')(form)
    const way = settings!.signup.available ? form.way : 'invited'
    if (way !== 'invited' && !form.domains.length) return say('signup', 'bad', t('settings:signup.domainNeeded'))
    const res = await send(
      'signup',
      '/api/v1/installation/signup',
      {
        version: form.version,
        signup_mode: way === 'invited' ? 'closed' : 'domains',
        signup_approval: way === 'approved' ? 'admin' : way === 'atOnce' ? 'auto' : settings!.signup.signup_approval,
        invite_scope: form.inviteThese ? 'domains' : 'any',
        allowed_domains: form.domains,
        signup_contact: form.contact.trim(),
      },
      null,
      (problem) => {
        if (problem.code === 'public_mail_domain' && problem.domain) {
          // Back in the box, to be put right there.
          change('signup')({ ...form, domains: form.domains.filter((d) => d !== problem.domain), typed: problem.domain })
          say('signup', 'bad', t('settings:signup.domainOpen', { domain: problem.domain }))
        } else if (problem.field === 'allowed_domains') say('signup', 'bad', t('settings:signup.domainBad'))
        else other('signup')(problem)
      },
    )
    if (!res) return
    takeIn((await res.json()) as Installation, 'signup')
    setStatus(t('settings:saved'))
  }

  const setAdministrator = async (id: string, on: boolean) => {
    const res = await send('administrators', `/api/v1/people/${id}`, { administrator: on }, { administrator: id, on }, other('administrators'))
    if (!res) return
    try {
      const now = await read()
      if (!now) return
      takeIn(now, null)
      setStatus(t('settings:saved'))
    } catch {
      setInstead('failed')
    }
  }

  // The browser keeps the mark of the comeback with its history: it counts once.
  useEffect(() => {
    if (back) navigate(`${window.location.pathname}${window.location.search}`, { replace: true, state: null })
  }, [back, navigate])

  // Back from signing in again: goes on with what was asked for.
  const goOn = (what: Resume) => void ('save' in what ? sendMail(forms!.mail, settings!) : setAdministrator(what.administrator, what.on))
  const goesOn = useRef(goOn)
  useEffect(() => {
    goesOn.current = goOn
  })
  useEffect(() => {
    const what = resume.current
    resume.current = null
    if (settings && what) goesOn.current(what)
  }, [settings])

  const denied = instead !== null && typeof instead === 'object' ? instead : null
  const page = (body: React.ReactNode) => (
    <OrganizationPage
      title={t('settings:title')}
      name={settings?.name.shown ?? denied?.denied ?? undefined}
      app={entry?.app}
      tabs={
        denied?.denied != null
          ? { clientId: appClientId!, open: null, pages: ['people'] }
          : settings && !instead
            ? { clientId: appClientId!, open: 'settings', pages: ['people', 'settings'] }
            : undefined
      }
      status={status}
    >
      {body}
    </OrganizationPage>
  )
  const box = (text: string) => <p className="mt-4 rounded-lg bg-indigo-50 px-4 py-3 text-sm">{text}</p>

  if (!appClientId) return page(<p className="mt-4 text-sm text-gray-700">{t('auth:account.noApp')}</p>)
  if (fatal || instead === 'failed')
    return page(
      <div role="alert" className="mt-4 flex flex-wrap items-center gap-3 rounded-lg bg-red-50 px-4 py-3 text-sm text-red-900">
        {fatal ?? t('settings:loadFailed')}
        {!fatal && (
          <button
            type="button"
            className={BUTTON}
            onClick={() => {
              setInstead(null)
              setVersion((v) => v + 1)
            }}
          >
            {t('settings:retry')}
          </button>
        )}
      </div>,
    )
  if (instead === 'unavailable') return page(box(t('settings:unavailable')))
  if (denied) return page(box(denied.denied === null ? t('people:denied') : t('settings:denied')))
  if (!settings || !forms)
    return page(
      <div aria-busy="true" className="mt-5">
        {Array.from({ length: 4 }, (_, i) => (
          <div key={i} className="mb-4 space-y-3 rounded-xl border border-gray-200 bg-white p-5">
            <div className="h-3.5 w-3/10 animate-pulse rounded bg-gray-100" />
            <div className="h-3.5 animate-pulse rounded bg-gray-100" />
            <div className="h-3.5 w-7/10 animate-pulse rounded bg-gray-100" />
          </div>
        ))}
      </div>,
    )

  const noteOf = (part: Part | 'administrators') => (note?.part === part ? note : undefined)
  const common = { settings, busy: busy !== null }
  const close = () => setQuestion(null)
  const dialog = (title: string, body: string, yes: string, act: () => void, more: { danger?: boolean; off?: boolean; extra?: React.ReactNode } = {}) => (
    <Dialog key={question!.ask} title={title} onClose={close}>
      <p className="text-sm text-gray-700">{body}</p>
      {more.extra}
      <div className="mt-5 flex justify-end gap-2">
        <button type="button" className={BUTTON} onClick={close}>
          {t('settings:no')}
        </button>
        <button
          type="button"
          disabled={more.off}
          className={more.danger ? DANGER : PRIMARY}
          onClick={() => {
            close()
            act()
          }}
        >
          {yes}
        </button>
      </div>
    </Dialog>
  )

  return page(
    <>
      <NameSection {...common} form={forms.name} onChange={change('name')} onSave={() => void saveName()} note={noteOf('name')} />
      <MailSection {...common} form={forms.mail} onChange={change('mail')} onSave={() => void saveMail()} note={noteOf('mail')} sending={busy === 'mail' && forms.mail.mode !== 'none'} missing={missing} />
      <SignupSection {...common} form={forms.signup} onChange={change('signup')} onSave={() => void saveSignup()} onAdd={addDomain} note={noteOf('signup')} domainBad={noteOf('signup')?.tone === 'bad'} />
      <AdministratorsSection
        {...common}
        note={noteOf('administrators')}
        onRemove={(administrator) => setQuestion({ ask: 'remove', administrator })}
        onAdd={() => {
          setPicked(null)
          setQuestion({ ask: 'add' })
        }}
      />

      {question?.ask === 'mailOff' &&
        dialog(t('settings:mail.off.title'), t('settings:mail.off.body'), t('settings:mail.off.yes'), () => void sendMail(forms.mail, settings), { danger: true })}
      {question?.ask === 'remove' &&
        dialog(
          t('settings:administrators.ask.title', { name: nameOf(question.administrator) }),
          t('settings:administrators.ask.body'),
          t('settings:administrators.remove'),
          () => void setAdministrator(question.administrator.id, false),
          { danger: true },
        )}
      {question?.ask === 'add' &&
        dialog(t('settings:administrators.pick.title'), t('settings:administrators.pick.body'), t('settings:administrators.pick.yes'), () => void setAdministrator(picked!, true), {
          off: !picked,
          extra: <AdministratorPicker call={call} onPick={setPicked} />,
        })}
      {question?.ask === 'signIn' &&
        dialog(t('settings:again.title'), t('settings:again.body'), t('settings:again.yes'), () => {
          keepDraft(settings.me.id, forms, question.resume)
          void client!.loginWithRedirect({ prompt: 'login' })
        })}
    </>,
  )
}

export default SettingsPage
