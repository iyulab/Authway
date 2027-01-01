import React, { useCallback, useEffect, useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { BUTTON, FIELD, Mark, PRIMARY } from '../components/organization'
import { useLoad } from '../utils/useLoad'
import { passwordNeeded, type Installation, type MailForm, type NameForm, type SignupForm, type Way } from './settingsForms'

/** What a section says under its fields after a save. */
export interface Note {
  tone: 'bad' | 'wait' | 'ok'
  text: string
  /** What the mail server said, as it said it. */
  said?: string
}

const TONE = { bad: 'bg-red-50 text-red-900', wait: 'bg-amber-50 text-amber-800', ok: 'bg-emerald-50 text-emerald-800' } as const
const LABEL = 'mt-3.5 mb-1 block text-[15px] font-medium'
const HINT = 'mt-1 text-[13px] text-gray-500'
const WIDE = `${FIELD} w-full disabled:bg-gray-100 disabled:text-gray-500 aria-invalid:border-red-700`

export const NoteBox: React.FC<{ note?: Note }> = ({ note }) =>
  note ? (
    <div role={note.tone === 'ok' ? 'status' : 'alert'} className={`mt-3.5 rounded-lg px-3.5 py-3 text-sm ${TONE[note.tone]}`}>
      {note.text}
      {note.said && <code className="mt-1.5 block text-[13px] [overflow-wrap:anywhere]">{note.said}</code>}
    </div>
  ) : null

const Section: React.FC<React.PropsWithChildren<{ id: string; title: string; body: string }>> = ({ id, title, body, children }) => (
  <section aria-labelledby={id} className="mb-4 rounded-xl border border-gray-200 bg-white p-4 sm:p-5">
    <h2 id={id} className="text-[17px] font-bold">
      {title}
    </h2>
    <p className="mb-4 text-sm text-gray-500">{body}</p>
    {children}
  </section>
)

const End: React.FC<React.PropsWithChildren> = ({ children }) => <div className="mt-4.5 flex flex-col gap-2.5 sm:flex-row sm:flex-wrap sm:items-center">{children}</div>

/** One of a few ways, with what it means under it. */
const Choice: React.FC<{ group: string; checked: boolean; disabled?: boolean; title: string; body: string; onChoose: () => void }> = ({ group, checked, disabled, title, body, onChoose }) => (
  <label
    className={`my-2 flex gap-3 rounded-[10px] border px-3.5 py-3 ${disabled ? 'cursor-not-allowed border-gray-200 bg-gray-50 text-gray-500' : checked ? 'cursor-pointer border-indigo-600 bg-indigo-50/60' : 'cursor-pointer border-gray-200'}`}
  >
    <input type="radio" name={group} checked={checked} disabled={disabled} onChange={onChoose} className="mt-1 size-4 shrink-0 accent-indigo-600" />
    <span className="min-w-0">
      <b className="block text-[15px] font-semibold">{title}</b>
      <small className="text-[13px] break-words text-gray-500">{body}</small>
    </span>
  </label>
)

interface Props<F> {
  form: F
  onChange: (form: F) => void
  onSave: () => void
  settings: Installation
  note?: Note
  busy: boolean
}

const submits = (save: () => void) => (e: React.FormEvent) => {
  e.preventDefault()
  save()
}

export const NameSection: React.FC<Props<NameForm>> = ({ form, onChange, onSave, settings, note, busy }) => {
  const { t } = useTranslation('settings')
  return (
    <Section id="settings-name" title={t('settings:name.title')} body={t('settings:name.body')}>
      <form noValidate onSubmit={submits(onSave)}>
        <input
          type="text"
          aria-labelledby="settings-name"
          aria-invalid={note?.tone === 'bad'}
          maxLength={255}
          value={form.name}
          placeholder={settings.name.shown}
          onChange={(e) => onChange({ ...form, name: e.target.value })}
          className={WIDE}
        />
        {settings.name.name === null && <p className={HINT}>{t('settings:name.notChosen', { shown: settings.name.shown })}</p>}
        <NoteBox note={note} />
        <End>
          <button type="submit" disabled={busy} className={PRIMARY}>
            {t('settings:save')}
          </button>
        </End>
      </form>
    </Section>
  )
}

export const MailSection: React.FC<Props<MailForm> & { sending: boolean; missing: (keyof MailForm)[] }> = ({ form, onChange, onSave, settings, note, busy, sending, missing }) => {
  const { t } = useTranslation('settings')
  const set = (change: Partial<MailForm>) => onChange({ ...form, ...change })
  const kept = settings.mail.own?.has_password ?? false
  const again = kept && passwordNeeded(form, settings)
  const field = (name: 'host' | 'port' | 'user' | 'from', label: string, more: React.InputHTMLAttributes<HTMLInputElement> = {}) => (
    <>
      <label htmlFor={`mail-${name}`} className={LABEL}>
        {label}
      </label>
      <input
        id={`mail-${name}`}
        type="text"
        autoComplete="off"
        aria-invalid={missing.includes(name)}
        value={form[name]}
        onChange={(e) => set({ [name]: e.target.value })}
        className={WIDE}
        {...more}
      />
    </>
  )
  return (
    <Section id="settings-mail" title={t('settings:mail.title')} body={t('settings:mail.body')}>
      <form noValidate onSubmit={submits(onSave)}>
        {/* What is being tried stays what is shown. */}
        <fieldset disabled={sending} className="min-w-0">
          <div role="radiogroup" aria-labelledby="settings-mail">
            {settings.mail.installed && (
              <Choice
                group="mail"
                checked={form.mode === 'installed'}
                title={t('settings:mail.installed')}
                body={t('settings:mail.installedBody', { from: settings.mail.installed.from })}
                onChoose={() => set({ mode: 'installed' })}
              />
            )}
            <Choice group="mail" checked={form.mode === 'own'} title={t('settings:mail.own')} body={t('settings:mail.ownBody')} onChoose={() => set({ mode: 'own' })} />
            <Choice group="mail" checked={form.mode === 'none'} title={t('settings:mail.none')} body={t('settings:mail.noneBody')} onChoose={() => set({ mode: 'none' })} />
          </div>
          {form.mode === 'own' && (
            <>
              <div className="grid gap-x-3 sm:grid-cols-[1fr_110px_200px]">
                <div>{field('host', t('settings:mail.host'), { placeholder: 'smtp.company.example', inputMode: 'url' })}</div>
                <div>{field('port', t('settings:mail.port'), { inputMode: 'numeric' })}</div>
                <div>
                  <label htmlFor="mail-encryption" className={LABEL}>
                    {t('settings:mail.encryption')}
                  </label>
                  <select id="mail-encryption" value={form.encryption} onChange={(e) => set({ encryption: e.target.value as MailForm['encryption'] })} className={WIDE}>
                    <option value="starttls">{t('settings:mail.starttls')}</option>
                    <option value="tls">{t('settings:mail.tls')}</option>
                    <option value="none">{t('settings:mail.plain')}</option>
                  </select>
                </div>
              </div>
              <div className="grid gap-x-3 sm:grid-cols-2">
                <div>
                  {field('user', t('settings:mail.user'), { 'aria-describedby': 'mail-user-hint' })}
                  <p id="mail-user-hint" className={HINT}>
                    {t('settings:mail.userHint')}
                  </p>
                </div>
                <div>
                  <label htmlFor="mail-password" className={LABEL}>
                    {t('settings:mail.password')}
                  </label>
                  <input
                    id="mail-password"
                    type="password"
                    autoComplete="new-password"
                    aria-describedby="mail-password-hint"
                    aria-invalid={missing.includes('password')}
                    value={form.password}
                    placeholder={kept && !again ? '••••••••' : undefined}
                    onChange={(e) => set({ password: e.target.value })}
                    className={WIDE}
                  />
                  <p id="mail-password-hint" className={HINT}>
                    {again ? t('settings:mail.passwordAgain') : kept ? t('settings:mail.passwordKept') : t('settings:mail.passwordNote')}
                  </p>
                </div>
              </div>
              {field('from', t('settings:mail.from'), { type: 'email', placeholder: 'no-reply@company.example' })}
            </>
          )}
        </fieldset>
        <NoteBox note={note} />
        <End>
          <button type="submit" disabled={busy} className={`${PRIMARY} shrink-0`}>
            {sending ? t('settings:mail.sending') : form.mode === 'none' ? t('settings:save') : t('settings:mail.send')}
          </button>
          {form.mode !== 'none' && <p className="text-[13px] break-words text-gray-500">{t('settings:mail.sendHint', { email: settings.me.email })}</p>}
        </End>
      </form>
    </Section>
  )
}

export const SignupSection: React.FC<Props<SignupForm> & { onAdd: () => void; domainBad: boolean }> = ({ form, onChange, onSave, onAdd, domainBad, settings, note, busy }) => {
  const { t } = useTranslation('settings')
  const set = (change: Partial<SignupForm>) => onChange({ ...form, ...change })
  const off = !settings.signup.available
  const way: Way = off ? 'invited' : form.way
  const choice = (value: Way, title: string, body: string) => (
    <Choice group="signup" checked={way === value} disabled={off && value !== 'invited'} title={title} body={body} onChoose={() => set({ way: value })} />
  )
  return (
    <Section id="settings-signup" title={t('settings:signup.title')} body={t('settings:signup.body')}>
      <form noValidate onSubmit={submits(onSave)}>
        <div role="radiogroup" aria-labelledby="settings-signup">
          {choice('invited', t('settings:signup.invited'), t('settings:signup.invitedBody'))}
          {choice('atOnce', t('settings:signup.atOnce'), t('settings:signup.atOnceBody'))}
          {choice('approved', t('settings:signup.approved'), t('settings:signup.approvedBody'))}
        </div>
        {off && <p className={`mt-3.5 rounded-lg px-3.5 py-3 text-sm ${TONE.wait}`}>{t('settings:signup.needsMail')}</p>}

        <label htmlFor="signup-domain" className={LABEL}>
          {t('settings:signup.domains')}
        </label>
        <div className="flex flex-wrap gap-1.5 rounded-lg border border-gray-300 bg-white p-1.5">
          {form.domains.map((d) => (
            <span key={d} className="max-w-full rounded-md bg-indigo-100 py-1 pr-1 pl-2.5 text-sm break-all text-indigo-800">
              {d}
              <button
                type="button"
                aria-label={t('settings:signup.dropDomain', { domain: d })}
                onClick={() => {
                  const domains = form.domains.filter((other) => other !== d)
                  set({ domains, inviteThese: form.inviteThese && domains.length > 0 })
                }}
                className="px-1.5"
              >
                ×
              </button>
            </span>
          ))}
          <input
            id="signup-domain"
            type="text"
            autoComplete="off"
            autoCapitalize="none"
            spellCheck={false}
            aria-invalid={domainBad}
            value={form.typed}
            placeholder={form.domains.length ? undefined : t('settings:signup.domainExample')}
            onChange={(e) => set({ typed: e.target.value })}
            onKeyDown={(e) => {
              if (e.key !== 'Enter' && e.key !== ',') return
              // An empty box lets Enter save, as it does in the other fields.
              if (e.key === 'Enter' && !form.typed.trim()) return
              e.preventDefault()
              onAdd()
            }}
            className="min-w-40 flex-1 px-1.5 py-1 text-sm"
          />
        </div>
        <label className={`mt-3 flex gap-2.5 text-sm ${form.domains.length ? '' : 'text-gray-500'}`}>
          <input type="checkbox" checked={form.inviteThese} disabled={!form.domains.length} onChange={(e) => set({ inviteThese: e.target.checked })} className="mt-0.5 size-4 shrink-0 accent-indigo-600" />
          {t('settings:signup.inviteThese')}
        </label>
        {way === 'invited' && (
          <>
            <label htmlFor="signup-contact" className={LABEL}>
              {t('settings:signup.contact')}
            </label>
            <input
              id="signup-contact"
              type="text"
              maxLength={200}
              aria-describedby="signup-contact-hint"
              value={form.contact}
              placeholder={t('settings:signup.contactExample')}
              onChange={(e) => set({ contact: e.target.value })}
              className={WIDE}
            />
            <p id="signup-contact-hint" className={HINT}>
              {t('settings:signup.contactHint')}
            </p>
          </>
        )}
        <NoteBox note={note} />
        <End>
          <button type="submit" disabled={busy} className={PRIMARY}>
            {t('settings:save')}
          </button>
        </End>
      </form>
    </Section>
  )
}

export type Administrator = Installation['administrators'][number]
export const nameOf = (p: { name: string; email: string }) => p.name || p.email

export const AdministratorsSection: React.FC<{ settings: Installation; note?: Note; busy: boolean; onRemove: (a: Administrator) => void; onAdd: () => void }> = ({ settings, note, busy, onRemove, onAdd }) => {
  const { t } = useTranslation('settings')
  return (
    <Section id="settings-administrators" title={t('settings:administrators.title')} body={t('settings:administrators.body')}>
      <ul>
        {settings.administrators.map((a) => (
          <li key={a.id} className="flex items-center justify-between gap-3 border-t border-gray-200 py-2.5 first:border-t-0">
            <div className="min-w-0">
              <div className="font-semibold break-words">
                {nameOf(a)}
                {a.id === settings.me.id && <Mark>{t('settings:administrators.you')}</Mark>}
                {!a.active && <span className="ml-1.5 rounded-full bg-red-50 px-2 py-0.5 text-xs font-normal text-red-700">{t('settings:administrators.suspended')}</span>}
              </div>
              {a.name && <div className="text-[13px] text-gray-500 [overflow-wrap:anywhere]">{a.email}</div>}
            </div>
            <button
              type="button"
              disabled={busy || a.last}
              title={a.last ? t('settings:administrators.last') : undefined}
              aria-label={t('settings:administrators.removeOf', { name: nameOf(a) })}
              onClick={() => onRemove(a)}
              className={`${BUTTON} shrink-0`}
            >
              {t('settings:administrators.remove')}
            </button>
          </li>
        ))}
      </ul>
      {settings.administrators.some((a) => a.last) && <p className={`mt-3.5 rounded-lg px-3.5 py-3 text-sm ${TONE.wait}`}>{t('settings:administrators.one')}</p>}
      <NoteBox note={note} />
      <End>
        <button type="button" disabled={busy} onClick={onAdd} className={BUTTON}>
          {t('settings:administrators.add')}
        </button>
      </End>
    </Section>
  )
}

interface Candidate {
  id: string
  name: string
  email: string
  administrator?: boolean
}

const ASKED = 50
const SHOWN = 20

/** Chooses one of the people who is no administrator yet; the server searches, as on the people page. */
export const AdministratorPicker: React.FC<{ call: (path: string, init?: RequestInit) => Promise<Response>; onPick: (id: string | null) => void }> = ({ call, onPick }) => {
  const { t } = useTranslation('settings')
  const group = useId()
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  const [found, setFound] = useState<{ people: Candidate[]; total: number } | null>(null)
  const [picked, setPicked] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)

  useEffect(() => {
    const timer = setTimeout(() => setQuery(text.trim()), 250)
    return () => clearTimeout(timer)
  }, [text])

  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        const res = await call(`/api/v1/people?${new URLSearchParams({ state: 'active', q: query, limit: String(ASKED) })}`, { signal })
        if (!res.ok) throw new Error('people')
        const page = (await res.json()) as { people: Candidate[]; total: number }
        if (signal.aborted) return
        setFound(page)
        setFailed(false)
      },
      [call, query],
    ),
    () => setFailed(true),
  )

  const choose = (id: string | null) => {
    setPicked(id)
    onPick(id)
  }
  const others = (found?.people ?? []).filter((p) => !p.administrator)
  const people = others.slice(0, SHOWN)
  return (
    <>
      <input
        type="search"
        aria-label={t('settings:administrators.pick.find')}
        placeholder={t('settings:administrators.pick.find')}
        value={text}
        onChange={(e) => {
          setText(e.target.value)
          // Nobody is added who is no longer in sight.
          choose(null)
        }}
        className={`${WIDE} mt-3`}
      />
      {failed && (
        <p role="alert" className="mt-2 text-sm text-red-700">
          {t('settings:administrators.pick.loadFailed')}
        </p>
      )}
      <div role="radiogroup" aria-label={t('settings:administrators.add')} aria-busy={!found} className="mt-2 max-h-60 overflow-y-auto">
        {people.map((p) => (
          <label key={p.id} className="flex cursor-pointer items-start gap-3 rounded-md px-2 py-2 text-sm hover:bg-gray-100">
            <input type="radio" name={group} checked={picked === p.id} onChange={() => choose(p.id)} className="mt-0.5 size-4 shrink-0 accent-indigo-600" />
            <span className="min-w-0 break-words">
              {nameOf(p)}
              {p.name && <small className="block text-[13px] break-all text-gray-500">{p.email}</small>}
            </span>
          </label>
        ))}
      </div>
      {found && !failed && people.length === 0 && <p className="py-4 text-center text-sm text-gray-500">{t('settings:administrators.pick.none')}</p>}
      {found && (others.length > SHOWN || found.total > found.people.length) && <p className={HINT}>{t('settings:administrators.pick.more')}</p>}
    </>
  )
}
