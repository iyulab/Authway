import React, { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'
import { useTranslation } from 'react-i18next'
import { useLoad } from '../utils/useLoad'
import { problemMessage } from '../utils/problem'
import { PersonGroups, type PersonGroup } from '../components/PersonGroups'
import { httpsUrl, refusal, useAccountSession } from './accountSession'

type State = 'active' | 'invited' | 'suspended' | 'waiting'

/** One row of GET /api/v1/people: an account, an invitation nobody accepted yet, or a request to sign up. */
interface Person {
  id: string
  email: string
  name: string
  state: State
  people_manager: boolean
  last_people_manager: boolean
  last_login_at: string | null
  expires_at: string | null
  /** Absent where the installation has no groups. */
  groups?: PersonGroup[]
}

/** What GET /api/v1/people/organization answers. */
interface Organization {
  name: string
  me: string
  applications: { client_id: string; name: string }[]
  sends_mail: boolean
  edits_groups?: boolean
}

/** An act that asks first, by what the dialog says. */
type Question = { act: 'suspend' | 'endSessions' | 'name' | 'unname' | 'delete' | 'refuse'; person: Person }

const PAGE = 50
const TABS = ['all', 'active', 'waiting', 'invited', 'suspended'] as const
const BUTTON = 'rounded-lg border border-gray-300 bg-white px-4 py-2.5 text-sm font-medium disabled:opacity-50 disabled:cursor-not-allowed'
const PRIMARY = 'rounded-lg bg-indigo-600 px-4 py-2.5 text-sm font-medium text-white hover:bg-indigo-700 disabled:opacity-50 disabled:cursor-not-allowed'
const DANGER = 'rounded-lg bg-red-700 px-4 py-2.5 text-sm font-medium text-white hover:bg-red-800 disabled:opacity-50 disabled:cursor-not-allowed'
const FIELD = 'rounded-lg border border-gray-300 bg-white px-3 py-2.5 text-sm'
const BADGE: Record<State, string> = {
  active: 'bg-emerald-50 text-emerald-700',
  invited: 'bg-amber-50 text-amber-800',
  suspended: 'bg-red-50 text-red-700',
  waiting: 'bg-indigo-100 text-indigo-800',
}

/**
 * The people page: a person of the company marked as a people manager invites,
 * suspends and removes its other people. It signs in with the tenant's account
 * application, as the account screen does, and the server decides who is a
 * manager — a refusal is all this page knows of it.
 */
const PeoplePage: React.FC = () => {
  const { t, i18n } = useTranslation(['people', 'auth', 'common'])
  const [searchParams] = useSearchParams()
  const appClientId = searchParams.get('client_id')
  const { entry, client, call, fatal } = useAccountSession(appClientId, `/people?client_id=${encodeURIComponent(appClientId ?? '')}`)

  const [organization, setOrganization] = useState<Organization | null>(null)
  const [people, setPeople] = useState<Person[] | null>(null)
  const [total, setTotal] = useState(0)
  const [denied, setDenied] = useState(false)
  const [failed, setFailed] = useState(false)
  const [version, setVersion] = useState(0)
  const [tab, setTab] = useState<(typeof TABS)[number]>('all')
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  const [shown, setShown] = useState(PAGE)

  const [address, setAddress] = useState('')
  const [application, setApplication] = useState('')
  const [inviteError, setInviteError] = useState<string | null>(null)
  const [link, setLink] = useState<{ email: string; url: string } | null>(null)
  const [menu, setMenu] = useState<string | null>(null)
  const [question, setQuestion] = useState<Question | null>(null)
  const [grouping, setGrouping] = useState<Person | null>(null)
  const [needsSignIn, setNeedsSignIn] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [status, setStatus] = useState('')
  const [busy, setBusy] = useState(false)

  // The server searches: it is asked once the typing pauses.
  useEffect(() => {
    const timer = setTimeout(() => {
      setQuery(text.trim())
      setShown(PAGE)
    }, 250)
    return () => clearTimeout(timer)
  }, [text])

  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        if (!client) return
        const read = async <T,>(path: string): Promise<T | null> => {
          const res = await call(path, { signal })
          if (res.status === 403) {
            if (!signal.aborted) setDenied(true)
            return null
          }
          if (!res.ok) throw new Error(path)
          return (await res.json()) as T
        }
        // A page holds 100 at most; "show more" asks for the pages up to there.
        const pageOf = (offset: number) =>
          `/api/v1/people?${new URLSearchParams({ q: query, state: tab === 'all' ? '' : tab, limit: String(Math.min(100, shown - offset)), offset: String(offset) })}`
        const offsets = Array.from({ length: Math.ceil(shown / 100) }, (_, i) => i * 100)
        const [org, ...pages] = await Promise.all([
          read<Organization>('/api/v1/people/organization'),
          ...offsets.map((o) => read<{ people: Person[]; total: number }>(pageOf(o))),
        ])
        if (signal.aborted || !org || !pages[0]) return
        setOrganization(org)
        setTotal(pages[0].total)
        setPeople(pages.flatMap((p) => p?.people ?? []))
        setFailed(false)
      },
      // eslint-disable-next-line react-hooks/exhaustive-deps -- version asks again after a change
      [client, call, query, tab, shown, version],
    ),
    () => setFailed(true),
  )

  const reload = () => setVersion((v) => v + 1)
  const named = (p: Person) => p.name || p.email
  const day = (iso: string) => new Date(iso).toLocaleDateString(i18n.language)
  const moment = (iso: string) => new Date(iso).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' })

  /** Sends one change. Answers the body when it was made; a refusal is shown by onRefused. */
  const send = async (method: string, path: string, body: unknown, onRefused: (message: string, code?: string) => void) => {
    setBusy(true)
    setStatus('')
    try {
      const res = await call(`/api/v1/people${path}`, { method, ...(body === undefined ? {} : { body: JSON.stringify(body) }) })
      if (res.ok) return (await res.json().catch(() => ({}))) as { accept_url?: string }
      const problem = await refusal(res)
      if (problem.code === 'insufficient_user_authentication') setNeedsSignIn(true)
      else if (problem.code === 'people_manager_required') setDenied(true)
      else onRefused(problemMessage(problem, t('common:errorOccurred')), problem.code)
    } catch {
      onRefused(t('common:errorOccurred'))
    } finally {
      setBusy(false)
    }
    return null
  }

  const invited = (email: string, answer: { accept_url?: string }) => {
    setLink(answer.accept_url ? { email, url: answer.accept_url } : null)
    if (!answer.accept_url) setStatus(t('people:sent', { email }))
    reload()
  }

  const applications = organization?.applications ?? []
  const invite = async (e: React.FormEvent) => {
    e.preventDefault()
    const email = address.trim()
    setInviteError(null)
    if (!/^\S+@\S+\.\S+$/.test(email)) {
      setInviteError(t('people:badAddress'))
      return
    }
    const clientId = applications.length > 1 ? application || applications[0].client_id : applications[0]?.client_id
    const answer = await send('POST', '/invitations', { email, ...(clientId ? { client_id: clientId } : {}) }, (message, code) =>
      setInviteError(code === 'user_already_member' || code === 'invitation_already_pending' ? t('people:exists') : message),
    )
    if (!answer) return
    setAddress('')
    invited(email, answer)
  }

  /** An act that asks nothing first. */
  const act = async (method: string, path: string, body?: unknown) => {
    setMenu(null)
    setError(null)
    const answer = await send(method, path, body, setError)
    if (answer) {
      setStatus(t('people:done'))
      reload()
    }
    return answer
  }

  const resend = async (p: Person) => {
    setMenu(null)
    setError(null)
    const answer = await send('POST', `/invitations/${p.id}/resend`, {}, setError)
    if (answer) invited(p.email, answer)
  }

  const approve = async (p: Person) => {
    setError(null)
    const answer = await send('POST', `/signup-requests/${p.id}/approve`, {}, setError)
    if (answer) invited(p.email, answer)
  }

  const confirm = async () => {
    const { act: what, person } = question!
    if (what === 'refuse') {
      if (await act('POST', `/signup-requests/${person.id}/refuse`)) setQuestion(null)
      return
    }
    if (what === 'endSessions') {
      if (await act('DELETE', `/${person.id}/sessions`)) setQuestion(null)
      return
    }
    const change = { suspend: { active: false }, name: { people_manager: true }, unname: { people_manager: false }, delete: undefined }[what]
    if (await act(what === 'delete' ? 'DELETE' : 'PUT', `/${person.id}`, change)) setQuestion(null)
  }

  const ask = (what: Question['act'], person: Person) => {
    setMenu(null)
    setError(null)
    setNeedsSignIn(false)
    setQuestion({ act: what, person })
  }

  const backHref = httpsUrl(entry?.app.client_uri)
  const page = (body: React.ReactNode) => (
    <div className="min-h-screen bg-gray-50">
      <main className="mx-auto max-w-[860px] px-4 pt-16 pb-20 text-gray-900 sm:pt-12">
        <div className="flex items-start justify-between gap-3">
          <div>
            <p className="min-h-6 text-gray-500">{organization?.name}</p>
            <h1 className="text-2xl font-bold">{t('people:title')}</h1>
          </div>
          {backHref && (
            <a href={backHref} className="text-sm font-medium text-indigo-600 underline hover:text-indigo-500 sm:mr-24">
              {t('auth:account.backTo', { app: entry!.app.name })}
            </a>
          )}
        </div>
        {body}
      </main>
      <div role="status" className={status ? 'fixed bottom-6 left-1/2 max-w-[calc(100%-2rem)] -translate-x-1/2 rounded-lg bg-gray-900 px-4 py-3 text-sm text-white' : 'sr-only'}>
        {status}
      </div>
    </div>
  )
  const alert = (message: string, action?: React.ReactNode) => (
    <div role="alert" className="mt-4 flex flex-wrap items-center gap-3 rounded-lg bg-red-50 px-4 py-3 text-sm text-red-900">
      {message} {action}
    </div>
  )

  if (!appClientId) return page(<p className="mt-4 text-sm text-gray-700">{t('auth:account.noApp')}</p>)
  if (fatal) return page(alert(fatal))
  if (denied) return page(<p className="mt-4 rounded-lg bg-indigo-50 px-4 py-3 text-sm">{t('people:denied')}</p>)
  if (failed)
    return page(
      alert(
        t('people:loadFailed'),
        <button
          type="button"
          className={BUTTON}
          onClick={() => {
            setFailed(false)
            reload()
          }}
        >
          {t('people:retry')}
        </button>,
      ),
    )

  const mails = organization?.sends_mail ?? true
  const loading = !organization || !people

  return page(
    <>
      <form onSubmit={(e) => void invite(e)} noValidate className="mt-6 flex flex-col gap-2 sm:flex-row">
        <input
          type="email"
          autoComplete="off"
          aria-label={t('people:address')}
          aria-describedby="invite-hint"
          aria-invalid={!!inviteError}
          placeholder={t('people:address')}
          value={address}
          onChange={(e) => setAddress(e.target.value)}
          className={`${FIELD} min-w-0 flex-1`}
        />
        {applications.length > 1 && (
          <select aria-label={t('people:application')} value={application || applications[0].client_id} onChange={(e) => setApplication(e.target.value)} className={FIELD}>
            {applications.map((a) => (
              <option key={a.client_id} value={a.client_id}>
                {a.name}
              </option>
            ))}
          </select>
        )}
        <button type="submit" disabled={busy || loading} className={PRIMARY}>
          {mails ? t('people:invite') : t('people:makeLink')}
        </button>
      </form>
      <p id="invite-hint" role={inviteError ? 'alert' : undefined} className={`mt-1.5 text-[13px] ${inviteError ? 'text-red-700' : 'text-gray-500'}`}>
        {inviteError ?? (mails ? t('people:hint') : t('people:hintLink'))}
      </p>

      {link && (
        <div className="mt-4 rounded-lg bg-indigo-50 px-4 py-3 text-sm">
          {t('people:handOver', { email: link.email })}
          <div className="mt-2 flex gap-2">
            <input readOnly aria-label={t('people:link')} value={link.url} onFocus={(e) => e.target.select()} className={`${FIELD} min-w-0 flex-1`} />
            <button type="button" className={BUTTON} onClick={() => void navigator.clipboard.writeText(link.url).then(() => setStatus(t('people:copied')), () => setError(t('common:errorOccurred')))}>
              {t('people:copy')}
            </button>
          </div>
        </div>
      )}
      {error && !question && alert(error)}

      <div className="mt-5 mb-2.5 flex flex-wrap items-center gap-2">
        <input type="search" aria-label={t('people:find')} placeholder={t('people:find')} value={text} onChange={(e) => setText(e.target.value)} className={`${FIELD} min-w-44 flex-1`} />
        <div className="flex gap-1">
          {TABS.map((k) => (
            <button
              key={k}
              type="button"
              aria-pressed={tab === k}
              onClick={() => {
                setTab(k)
                setShown(PAGE)
              }}
              className={`rounded-full px-3 py-1.5 text-sm ${tab === k ? 'bg-indigo-100 font-semibold text-indigo-800' : 'text-gray-500'}`}
            >
              {t(`people:state.${k}`)}
            </button>
          ))}
        </div>
        {!loading && <span className="text-[13px] text-gray-500">{t('people:count', { count: total })}</span>}
      </div>

      <ul aria-busy={loading} aria-label={t('people:title')} className="rounded-xl border border-gray-200 bg-white">
        {loading &&
          Array.from({ length: 5 }, (_, i) => (
            <li key={i} className="border-t border-gray-200 px-4 py-5 first:border-t-0">
              <div className="h-3.5 w-3/5 animate-pulse rounded bg-gray-100" />
            </li>
          ))}
        {!loading &&
          people.map((p) => (
            <li
              key={p.id}
              className="relative grid grid-cols-[1fr_40px] items-center gap-x-3 gap-y-1 border-t border-gray-200 px-4 py-3 first:border-t-0 sm:grid-cols-[1fr_130px_150px_40px]"
            >
              <div className="min-w-0">
                <div className="font-semibold break-words">
                  {named(p)}
                  {p.people_manager && <Mark>{t('people:manager')}</Mark>}
                  {p.id === organization.me && <Mark>{t('people:you')}</Mark>}
                </div>
                {p.name && <div className="text-[13px] break-all text-gray-500">{p.email}</div>}
                {!!p.groups?.length && <Groups of={p.groups} label={t('people:groups.title')} />}
                {p.state === 'waiting' && (
                  <div className="mt-2 flex gap-2">
                    <button type="button" disabled={busy} aria-label={`${t('people:approve')} ${named(p)}`} className={PRIMARY} onClick={() => void approve(p)}>
                      {t('people:approve')}
                    </button>
                    <button type="button" disabled={busy} aria-label={`${t('people:refuse')} ${named(p)}`} className={BUTTON} onClick={() => ask('refuse', p)}>
                      {t('people:refuse')}
                    </button>
                  </div>
                )}
              </div>
              <div className="col-start-1 sm:col-start-auto">
                <span className={`inline-block rounded-full px-2.5 py-0.5 text-[13px] ${BADGE[p.state]}`}>{t(`people:state.${p.state}`)}</span>
              </div>
              <div className="col-start-1 text-[13px] text-gray-500 sm:col-start-auto">
                {p.state === 'invited' || p.state === 'waiting'
                  ? t(p.state === 'invited' ? 'people:until' : 'people:waitsUntil', { date: day(p.expires_at!) })
                  : p.last_login_at
                    ? t('people:lastSignIn', { date: moment(p.last_login_at).replace(/\s/g, '\u00a0') })
                    : t('people:never')}
              </div>
              <div className="col-start-2 row-start-1 sm:col-start-auto sm:row-start-auto">
                {p.state !== 'waiting' && <Menu label={t('people:actsFor', { name: named(p) })} open={menu === p.id} onToggle={(open) => setMenu(open ? p.id : null)}>
                  {p.state === 'invited' ? (
                    <>
                      <Item onClick={() => void resend(p)}>{mails ? t('people:resend') : t('people:newLink')}</Item>
                      <Item danger onClick={() => void act('DELETE', `/invitations/${p.id}`)}>
                        {t('people:cancelInvitation')}
                      </Item>
                    </>
                  ) : (
                    <>
                      {organization.edits_groups && (
                        <Item
                          onClick={() => {
                            setMenu(null)
                            setGrouping(p)
                          }}
                        >
                          {t('people:groups.title')}
                        </Item>
                      )}
                      {mails && p.state === 'active' && <Item onClick={() => void act('POST', `/${p.id}/password-reset`)}>{t('people:reset')}</Item>}
                      {/* Their own are on the account screen. */}
                      {p.state === 'active' && p.id !== organization.me && (
                        <Item note={t('people:endSessionsNote')} onClick={() => ask('endSessions', p)}>
                          {t('people:endSessions')}
                        </Item>
                      )}
                      {p.state === 'active' && !p.people_manager && <Item onClick={() => ask('name', p)}>{t('people:name')}</Item>}
                      {p.state === 'active' && p.people_manager && (
                        <Item disabled={p.last_people_manager} note={p.last_people_manager ? t('people:last') : undefined} onClick={() => ask('unname', p)}>
                          {t('people:unname')}
                        </Item>
                      )}
                      {p.state === 'active' ? (
                        <Item disabled={p.last_people_manager} note={p.last_people_manager ? t('people:last') : t('people:suspendNote')} onClick={() => ask('suspend', p)}>
                          {t('people:suspend')}
                        </Item>
                      ) : (
                        <Item onClick={() => void act('PUT', `/${p.id}`, { active: true })}>{t('people:restore')}</Item>
                      )}
                      <Item danger disabled={p.last_people_manager} note={p.last_people_manager ? t('people:last') : undefined} onClick={() => ask('delete', p)}>
                        {t('people:delete')}
                      </Item>
                    </>
                  )}
                </Menu>}
              </div>
            </li>
          ))}
        {!loading && (people.length === 0 || (total === 1 && tab === 'all' && !query)) && (
          <li className="border-t border-gray-200 px-5 py-11 text-center text-gray-500 first:border-t-0">{people.length === 0 ? t('people:none') : t('people:empty')}</li>
        )}
      </ul>
      {!loading && total > people.length && (
        <button type="button" className={`${BUTTON} mx-auto mt-3.5 block`} onClick={() => setShown((n) => n + PAGE)}>
          {t('people:more')}
        </button>
      )}

      {grouping && (
        <Dialog
          title={t('people:groups.of', { name: named(grouping) })}
          onClose={() => {
            setGrouping(null)
            reload()
          }}
        >
          <PersonGroups person={grouping} call={call} signIn={() => void client!.loginWithRedirect({ prompt: 'login' })} />
          <div className="mt-5 flex justify-end">
            <button
              type="button"
              className={PRIMARY}
              onClick={() => {
                setGrouping(null)
                reload()
              }}
            >
              {t('people:groups.close')}
            </button>
          </div>
        </Dialog>
      )}

      {question && (
        <Dialog title={t(`people:ask.${question.act}.title`, { name: named(question.person) })} onClose={() => setQuestion(null)}>
          <p className="text-sm text-gray-700">{needsSignIn ? t('people:signInAgain') : t(`people:ask.${question.act}.body`)}</p>
          {error && (
            <p role="alert" className="mt-2 text-sm text-red-700">
              {error}
            </p>
          )}
          <div className="mt-5 flex justify-end gap-2">
            <button type="button" className={BUTTON} onClick={() => setQuestion(null)}>
              {t('people:no')}
            </button>
            {needsSignIn ? (
              <button type="button" className={PRIMARY} onClick={() => void client!.loginWithRedirect({ prompt: 'login' })}>
                {t('auth:account.signInAgainButton')}
              </button>
            ) : (
              <button type="button" disabled={busy} className={question.act === 'delete' || question.act === 'refuse' ? DANGER : PRIMARY} onClick={() => void confirm()}>
                {t(`people:${question.act}`)}
              </button>
            )}
          </div>
        </Dialog>
      )}
    </>,
  )
}

const Mark: React.FC<React.PropsWithChildren> = ({ children }) => (
  <span className="ml-1.5 rounded-md bg-indigo-100 px-1.5 py-px text-xs font-semibold text-indigo-800">{children}</span>
)

/** The groups a person is in, the first few by name. */
const Groups: React.FC<{ of: PersonGroup[]; label: string }> = ({ of, label }) => (
  <div title={of.map((g) => g.name).join(', ')} className="mt-0.5 text-[13px] break-words text-gray-500">
    <span className="sr-only">{label}: </span>
    {of
      .slice(0, 3)
      .map((g) => g.name)
      .join(' · ')}
    {of.length > 3 && ` +${of.length - 3}`}
  </div>
)

const Item: React.FC<React.PropsWithChildren<{ onClick: () => void; danger?: boolean; disabled?: boolean; note?: string }>> = ({ onClick, danger, disabled, note, children }) => (
  <button
    type="button"
    role="menuitem"
    // Not `disabled`: the keyboard still reaches it, and it says why it is off.
    aria-disabled={disabled}
    onClick={() => !disabled && onClick()}
    className={`block w-full rounded-md px-3 py-2.5 text-left text-sm ${disabled ? 'cursor-not-allowed text-gray-400' : `hover:bg-gray-100 ${danger ? 'text-red-700' : ''}`}`}
  >
    {children}
    {note && <small className="block text-gray-500">{note}</small>}
  </button>
)

/** A row's menu: arrows move in it, Escape and a click elsewhere close it. */
const Menu: React.FC<React.PropsWithChildren<{ label: string; open: boolean; onToggle: (open: boolean) => void }>> = ({ label, open, onToggle, children }) => {
  const box = useRef<HTMLDivElement>(null)
  const button = useRef<HTMLButtonElement>(null)
  const items = () => Array.from(box.current?.querySelectorAll<HTMLElement>('[role=menuitem]') ?? [])
  const toggle = useRef(onToggle)
  useEffect(() => {
    toggle.current = onToggle
  })
  useEffect(() => {
    if (!open) return
    items()[0]?.focus()
    const outside = (e: MouseEvent) => !box.current?.contains(e.target as Node) && toggle.current(false)
    document.addEventListener('mousedown', outside)
    return () => document.removeEventListener('mousedown', outside)
  }, [open])

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (!open) return
    if (e.key === 'Escape') {
      onToggle(false)
      button.current?.focus()
    } else if (e.key === 'Tab') {
      onToggle(false)
    } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      const all = items()
      const at = all.indexOf(document.activeElement as HTMLElement)
      all[(at + (e.key === 'ArrowDown' ? 1 : all.length - 1)) % all.length]?.focus()
    }
  }
  return (
    <div ref={box} onKeyDown={onKeyDown}>
      <button ref={button} type="button" aria-haspopup="menu" aria-expanded={open} aria-label={label} onClick={() => onToggle(!open)} className="size-10 rounded-lg text-xl hover:bg-gray-100">
        ⋯
      </button>
      {open && (
        <div role="menu" aria-label={label} className="absolute top-12 right-3 left-3 z-10 rounded-xl border border-gray-200 bg-white p-1.5 shadow-xl sm:left-auto sm:min-w-60">
          {children}
        </div>
      )}
    </div>
  )
}

/** A question over the page: the browser keeps the focus in it, and Escape closes it. */
const Dialog: React.FC<React.PropsWithChildren<{ title: string; onClose: () => void }>> = ({ title, onClose, children }) => {
  const box = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = box.current!
    if (!dialog.open) dialog.showModal()
    return () => dialog.close()
  }, [])
  return (
    <dialog
      ref={box}
      aria-labelledby="question"
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      className="m-auto w-[calc(100%-2rem)] max-w-[420px] rounded-2xl p-6 backdrop:bg-black/40"
    >
      <h2 id="question" className="mb-2 text-lg font-bold">
        {title}
      </h2>
      {children}
    </dialog>
  )
}

export default PeoplePage
