import type { Schemas } from '../utils/contract'

/** What the settings page holds while it is being filled in, and how that is kept over a sign-in. */

export type Installation = Schemas['Installation']
export type Part = 'name' | 'mail' | 'signup'
export type Way = 'invited' | 'atOnce' | 'approved'

/** Each part carries the version it was filled in from, which a save names. */
export interface NameForm {
  version: string
  name: string
}
export interface MailForm {
  version: string
  mode: Schemas['InstallationMailMode']
  host: string
  port: string
  encryption: Schemas['MailEncryption']
  user: string
  password: string
  from: string
}
export interface SignupForm {
  version: string
  way: Way
  domains: string[]
  /** What stands in the box for another domain. */
  typed: string
  inviteThese: boolean
  contact: string
}
export interface Forms {
  name: NameForm
  mail: MailForm
  signup: SignupForm
}

export const formsOf = ({ name, mail, signup }: Installation): Forms => ({
  name: { version: name.version, name: name.name ?? '' },
  mail: {
    version: mail.version,
    mode: mail.mode,
    host: mail.own?.host ?? '',
    port: String(mail.own?.port ?? 587),
    encryption: mail.own?.encryption ?? 'starttls',
    user: mail.own?.user ?? '',
    password: '',
    from: mail.own?.from ?? '',
  },
  signup: {
    version: signup.version,
    way: signup.signup_mode === 'closed' ? 'invited' : signup.signup_approval === 'admin' ? 'approved' : 'atOnce',
    domains: signup.allowed_domains,
    typed: '',
    inviteThese: signup.invite_scope === 'domains',
    contact: signup.signup_contact,
  },
})

/** What saving mail does not touch about sign-up. */
const besidesClosing = ({ signup }: Installation) => JSON.stringify({ ...signup, version: '', available: true, signup_mode: '' })

/**
 * The forms once `part` was saved, or read again because someone else had: what was being entered in the others stays,
 * with the version it began from.
 */
export function formsAfter(forms: Forms, before: Installation, now: Installation, part: Part | null, saved: boolean): Forms {
  const was = formsOf(before)
  const fresh = formsOf(now)
  const next = { ...fresh }
  const keep = <P extends Part>(p: P) => {
    if (p !== part && JSON.stringify(forms[p]) !== JSON.stringify(was[p])) next[p] = forms[p]
  }
  keep('name')
  keep('mail')
  keep('signup')
  // Saving mail can close sign-up, which is this person's own doing. Anything more is someone else's change.
  const closed = now.signup.signup_mode === 'closed' && besidesClosing(now) === besidesClosing(before)
  if (part === 'mail' && saved && closed && next.signup === forms.signup && forms.signup.version === was.signup.version && fresh.signup.version !== was.signup.version)
    next.signup = { ...forms.signup, version: fresh.signup.version, way: fresh.signup.way }
  return next
}

/** Whether the stored password belongs to another server or user than the one entered now. */
export const passwordNeeded = (form: MailForm, { mail: { own } }: Installation) =>
  !own?.has_password || own.host !== form.host.trim().toLowerCase() || String(own.port) !== form.port.trim() || own.encryption !== form.encryption || own.user !== form.user.trim()

/** What was asked for when a sign-in came in between, to go on with afterwards. */
export type Resume = { save: 'mail' } | { administrator: string; on: boolean }

interface Draft {
  me: string
  until: number
  forms: Forms
  resume: Resume
}

const DRAFT_KEY = 'authway.settings.draft'
const DRAFT_MINUTES = 10

/**
 * Keeps what was entered while the person signs in again: in this tab, for a few minutes, and read once. The password
 * of the mail server is among it only when the save that goes on afterwards needs it.
 */
export const keepDraft = (me: string, forms: Forms, resume: Resume) => {
  const mail = 'save' in resume ? forms.mail : { ...forms.mail, password: '' }
  sessionStorage.setItem(DRAFT_KEY, JSON.stringify({ me, until: Date.now() + DRAFT_MINUTES * 60_000, forms: { ...forms, mail }, resume } satisfies Draft))
}

/** Forgets what was kept, which may hold a password. */
export const dropDraft = () => sessionStorage.removeItem(DRAFT_KEY)

/** Forgets what was kept for a sign-in nobody came back from in time, whatever page is opened next. */
export const dropOldDraft = () => {
  try {
    const raw = sessionStorage.getItem(DRAFT_KEY)
    if (raw && !((JSON.parse(raw) as Draft).until > Date.now())) dropDraft()
  } catch {
    dropDraft()
  }
}

/** What was kept, when it is the same person who came back. */
export const takeDraft = (me: string): Draft | null => {
  const raw = sessionStorage.getItem(DRAFT_KEY)
  dropDraft()
  try {
    const draft = raw ? (JSON.parse(raw) as Draft) : null
    return draft && draft.me === me && draft.until > Date.now() ? draft : null
  } catch {
    return null
  }
}
