import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { render } from '../test/utils'
import i18n from '../i18n'
import SettingsPage from './SettingsPage'
import type { Installation } from './settingsForms'
import { server } from '../test/mocks/server'
import { http, HttpResponse } from 'msw/http'
import { dropOldDraft, keepDraft, type Forms } from './settingsForms'

const mockSearchParams = new URLSearchParams()
vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router')
  return { ...actual, useSearchParams: () => [mockSearchParams] }
})

const sdk = { logins: [] as unknown[] }
vi.mock('@authway/client', () => ({
  AuthwayClient: class {
    isAuthenticated = async () => true
    checkSession = async () => false
    loginWithRedirect = async (options?: unknown) => {
      sdk.logins.push(options ?? {})
    }
    getUser = async () => ({ email: 'mina@example.com' })
    getAccessToken = async () => 'user-token'
  },
}))

const API = 'http://localhost:8080/api/v1'
const entry = { client_id: 'authway_account', redirect_uri: 'http://localhost:3001/account/callback', scope: 'openid email', app: { name: 'Mate', client_uri: 'https://mate.example' } }
const problem = (status: number, code: string, more: object = {}) =>
  HttpResponse.json({ type: 'about:blank', title: 'x', status, detail: code, code, ...more }, { status, headers: { 'Content-Type': 'application/problem+json' } })

const own = { host: 'smtp.company.example', port: 587, encryption: 'starttls' as const, user: 'authway', has_password: true, from: 'no-reply@company.example' }
const mina = { id: 'mina', name: 'Mina', email: 'mina@example.com', active: true, last: false }
const installation = (): Installation => ({
  name: { version: 'n1', name: 'Hangang', shown: 'Hangang' },
  mail: { version: 'm1', mode: 'own', installed: { from: 'no-reply@mail.example' }, own },
  signup: { version: 's1', available: true, signup_mode: 'domains', signup_approval: 'admin', invite_scope: 'any', allowed_domains: ['company.example'], signup_contact: '' },
  administrators: [mina, { id: 'bo', name: 'Bo', email: 'bo@example.com', active: true, last: false }],
  me: { id: 'mina', email: 'mina@example.com' },
})

describe('SettingsPage', () => {
  const user = userEvent.setup()
  let now: Installation
  let sent: { path: string; body: any }[]

  /** Records a save and answers it; what it answers is what is read afterwards. */
  const answers = (path: string, answer: () => Response) =>
    server.use(
      http.put(`${API}${path}`, async ({ request }) => {
        sent.push({ path: new URL(request.url).pathname.replace('/api/v1', ''), body: await request.json() })
        return answer()
      }),
    )
  const saved = () => HttpResponse.json(now)
  const section = async (name: string) => within(await screen.findByRole('region', { name }))
  const click = async (within: { getByRole: typeof screen.getByRole }, name: string) => user.click(within.getByRole('button', { name }))
  const dialog = () => within(screen.getByRole('dialog'))

  /** Opens the page as the comeback from a sign-in does, which the router keeps in the browser's history. */
  const comeBack = (signedIn = true) => window.history.replaceState({ usr: signedIn ? { signedIn: true } : null }, '')

  beforeEach(() => {
    i18n.changeLanguage('en')
    comeBack(false)
    now = installation()
    sent = []
    sdk.logins = []
    // The test setup's storage keeps nothing; what is kept over a sign-in has to be there afterwards.
    const kept = new Map<string, string>()
    vi.mocked(sessionStorage.getItem).mockImplementation((k) => kept.get(k) ?? null)
    vi.mocked(sessionStorage.setItem).mockImplementation((k, v) => void kept.set(k, v))
    vi.mocked(sessionStorage.removeItem).mockImplementation((k) => void kept.delete(k))
    mockSearchParams.set('client_id', 'mate')
    // jsdom has no modal dialogs.
    HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) { this.open = true }
    HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) { this.open = false }
    server.use(
      http.get(`${API}/account-entry`, () => HttpResponse.json(entry)),
      http.get(`${API}/installation`, () => HttpResponse.json(now)),
    )
  })

  afterEach(() => {
    for (const mock of [sessionStorage.getItem, sessionStorage.setItem, sessionStorage.removeItem]) vi.mocked(mock).mockReset()
    Array.from(mockSearchParams.keys()).forEach((k) => mockSearchParams.delete(k))
    i18n.changeLanguage('ko')
  })

  it('names the organization, and says what people see until someone does', async () => {
    now.name = { version: 'n1', name: null, shown: 'Default' }
    answers('/installation/name', () => {
      now = { ...now, name: { version: 'n2', name: '한강건설', shown: '한강건설' } }
      return saved()
    })
    render(<SettingsPage />)
    const name = await section('Name of the organization')
    expect(name.getByText('Not chosen yet, so people see “Default”.')).toBeInTheDocument()
    await user.type(name.getByRole('textbox'), 'x')
    await click(name, 'Save')
    expect(name.getByRole('alert')).toHaveTextContent('at least two characters')
    expect(sent).toEqual([])

    await user.clear(name.getByRole('textbox'))
    await user.type(name.getByRole('textbox'), ' 한강건설 ')
    await click(name, 'Save')
    expect(await screen.findByText('Saved.')).toBeInTheDocument()
    expect(sent).toEqual([{ path: '/installation/name', body: { version: 'n1', name: '한강건설' } }])
    expect(name.queryByText(/Not chosen yet/)).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'People' })).toHaveAttribute('href', '/people?client_id=mate')
    expect(screen.getByRole('link', { name: 'Settings' })).toHaveAttribute('aria-current', 'page')
  })

  it('sends a test to save mail, and keeps the earlier connection when the server refuses', async () => {
    let refuses = true
    answers('/installation/mail', () => {
      if (refuses) return problem(409, 'mail_not_accepted', { reason: 'credentials_refused', server_said: '535 5.7.8 Authentication credentials invalid' })
      now = { ...now, mail: { ...now.mail, version: 'm2', own: { ...own, host: 'mail.company.example' } } }
      return saved()
    })
    render(<SettingsPage />)
    const mail = await section('Email')
    expect(mail.getByText(/A test message goes to mina@example.com/)).toBeInTheDocument()
    expect(mail.getByText('Stored. Enter one only to change it.')).toBeInTheDocument()

    // Another server needs the password again, which was stored for the first one.
    await user.clear(mail.getByLabelText('Server'))
    await user.type(mail.getByLabelText('Server'), 'mail.company.example')
    expect(mail.getByLabelText('Password')).toHaveAccessibleDescription('Another server or user needs the password entered again.')
    await click(mail, 'Send a test and save')
    expect(mail.getByRole('alert')).toHaveTextContent('needs the password entered again')
    expect(mail.getByLabelText('Password')).toHaveFocus()
    expect(sent).toEqual([])

    await user.type(mail.getByLabelText('Password'), 'pass')
    await click(mail, 'Send a test and save')
    expect(await mail.findByRole('alert')).toHaveTextContent('refused the user name or password. The earlier settings stay in use.535 5.7.8')
    expect(mail.getByLabelText('Server')).toHaveValue('mail.company.example')

    refuses = false
    await click(mail, 'Send a test and save')
    expect(await mail.findByRole('status')).toHaveTextContent('Check that it reached mina@example.com')
    expect(sent[1].body).toEqual({ version: 'm1', mode: 'own', host: 'mail.company.example', port: 587, encryption: 'starttls', user: 'authway', password: 'pass', from: 'no-reply@company.example' })
    expect(mail.getByLabelText('Password')).toHaveValue('')
  })

  it('sends no password without encryption, and asks for what is missing', async () => {
    now.mail = { version: 'm1', mode: 'none', installed: null, own: null }
    now.signup.available = false
    render(<SettingsPage />)
    const mail = await section('Email')
    expect(mail.queryByRole('radio', { name: /connected at installation/ })).not.toBeInTheDocument()
    await user.click(mail.getByRole('radio', { name: /Our own mail server/ }))
    await click(mail, 'Send a test and save')
    expect(mail.getByRole('alert')).toHaveTextContent('Fill in the empty fields.')
    expect(mail.getByLabelText('Server')).toBeInvalid()
    await user.type(mail.getByLabelText('User name'), 'authway')
    await user.selectOptions(mail.getByLabelText('Encryption'), 'none')
    await click(mail, 'Send a test and save')
    expect(mail.getByRole('alert')).toHaveTextContent('not sent without encryption')
    expect(sent).toEqual([])
  })

  it('asks before turning mail off, and closes sign-up with the reason', async () => {
    answers('/installation/mail', () => {
      now = { ...now, mail: { ...now.mail, version: 'm2', mode: 'none', own: null }, signup: { ...now.signup, version: 's2', available: false, signup_mode: 'closed' } }
      return saved()
    })
    render(<SettingsPage />)
    const mail = await section('Email')
    const signup = await section('How new people get in')
    expect(signup.getByRole('radio', { name: /manager’s approval/ })).toBeChecked()
    await user.click(mail.getByRole('radio', { name: /^Send none/ }))
    await click(mail, 'Save')
    expect(sent).toEqual([])
    await click(dialog(), 'Send none')
    expect(await signup.findByText(/Connect email above first/)).toBeInTheDocument()
    expect(sent).toEqual([{ path: '/installation/mail', body: { version: 'm1', mode: 'none' } }])
    expect(signup.getByRole('radio', { name: /Invited people only/ })).toBeChecked()
    expect(signup.getByRole('radio', { name: /At once/ })).toBeDisabled()
  })

  it('takes company domains, and refuses one that anyone can have an address at by name', async () => {
    answers('/installation/signup', () => (sent.length === 1 ? problem(400, 'public_mail_domain', { field: 'allowed_domains', domain: 'gmail.com' }) : ((now = { ...now, signup: { ...now.signup, version: 's2' } }), saved())))
    render(<SettingsPage />)
    const signup = await section('How new people get in')
    const box = signup.getByLabelText('Company email domains')
    await user.type(box, 'not a domain{Enter}')
    expect(signup.getByRole('alert')).toHaveTextContent('Enter the domain only')
    await user.clear(box)
    await user.type(box, '@Site.Example,')
    expect(signup.getByRole('button', { name: 'Remove site.example' })).toBeInTheDocument()
    await user.type(box, 'gmail.com')
    await click(signup, 'Save')
    expect(await signup.findByRole('alert')).toHaveTextContent('Anyone can get an address at gmail.com')
    expect(box).toHaveValue('gmail.com')

    await user.clear(box)
    await click(signup, 'Remove company.example')
    await user.click(signup.getByRole('radio', { name: /At once/ }))
    await user.click(signup.getByLabelText('Invite only addresses in these domains'))
    await click(signup, 'Save')
    expect(await screen.findByText('Saved.')).toBeInTheDocument()
    expect(sent[1].body).toEqual({ version: 's1', signup_mode: 'domains', signup_approval: 'auto', invite_scope: 'domains', allowed_domains: ['site.example'], signup_contact: '' })
  })

  it('shows what someone else saved meanwhile, and keeps what is being entered elsewhere', async () => {
    answers('/installation/signup', () => {
      now = { ...now, signup: { ...now.signup, version: 's2', allowed_domains: ['other.example'] } }
      return problem(409, 'settings_changed')
    })
    render(<SettingsPage />)
    const signup = await section('How new people get in')
    const name = await section('Name of the organization')
    await user.type(name.getByRole('textbox'), ' Group')
    await user.click(signup.getByRole('radio', { name: /At once/ }))
    await click(signup, 'Save')
    expect(await signup.findByRole('alert')).toHaveTextContent('Another administrator changed this')
    expect(signup.getByText('other.example')).toBeInTheDocument()
    expect(signup.getByRole('radio', { name: /manager’s approval/ })).toBeChecked()
    expect(name.getByRole('textbox')).toHaveValue('Hangang Group')
  })

  it('goes on after another sign-in with what was entered, and only for the same person', async () => {
    let recent = false
    answers('/installation/mail', () => {
      if (!recent) return problem(401, 'insufficient_user_authentication', { max_age: 600 })
      now = { ...now, mail: { ...now.mail, version: 'm2', own: { ...own, from: 'hello@company.example' } } }
      return saved()
    })
    const first = render(<SettingsPage />)
    const mail = await section('Email')
    await user.clear(mail.getByLabelText('Sender address'))
    await user.type(mail.getByLabelText('Sender address'), 'hello@company.example')
    await click(mail, 'Send a test and save')
    expect(await screen.findByRole('dialog')).toHaveTextContent('What you entered is kept.')
    await click(dialog(), 'Sign in again')
    expect(sdk.logins).toEqual([{ prompt: 'login' }])
    first.unmount()

    recent = true
    comeBack()
    render(<SettingsPage />)
    expect(await (await section('Email')).findByRole('status')).toHaveTextContent('Check that it reached')
    expect(sent.map((s) => s.body.from)).toEqual(['hello@company.example', 'hello@company.example'])
    expect(sessionStorage.getItem('authway.settings.draft')).toBeNull()
  })

  it('does not go on for another person', async () => {
    answers('/installation/mail', () => problem(401, 'insufficient_user_authentication', { max_age: 600 }))
    const first = render(<SettingsPage />)
    await click(await section('Email'), 'Send a test and save')
    await screen.findByRole('dialog')
    await click(dialog(), 'Sign in again')
    first.unmount()

    now.me = { id: 'bo', email: 'bo@example.com' }
    comeBack()
    render(<SettingsPage />)
    await section('Email')
    await waitFor(() => expect(sessionStorage.getItem('authway.settings.draft')).toBeNull())
    expect(sent).toHaveLength(1)
  })

  it('does not go on when the page is opened some other way, and forgets what was kept', async () => {
    answers('/installation/mail', () => problem(401, 'insufficient_user_authentication', { max_age: 600 }))
    const first = render(<SettingsPage />)
    await click(await section('Email'), 'Send a test and save')
    await screen.findByRole('dialog')
    await click(dialog(), 'Sign in again')
    first.unmount()

    render(<SettingsPage />)
    await section('Email')
    await waitFor(() => expect(sessionStorage.getItem('authway.settings.draft')).toBeNull())
    expect(sent).toHaveLength(1)
  })

  it('keeps the mail password over a sign-in only for the save that needs it, and for ten minutes', () => {
    const forms = { mail: { password: 'of-the-server' } } as Forms
    keepDraft('mina', forms, { administrator: 'bo', on: true })
    expect(sessionStorage.getItem('authway.settings.draft')).not.toContain('of-the-server')
    keepDraft('mina', forms, { save: 'mail' })
    dropOldDraft()
    expect(sessionStorage.getItem('authway.settings.draft')).toContain('of-the-server')
    vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 10 * 60_000)
    dropOldDraft()
    expect(sessionStorage.getItem('authway.settings.draft')).toBeNull()
    vi.mocked(Date.now).mockRestore()
  })

  it('sends how people get in over its own closing of sign-up, and over nobody else’s change', async () => {
    let meanwhile: object = {}
    answers('/installation/mail', () => {
      now = { ...now, mail: { ...now.mail, version: `${now.mail.version}+` }, signup: { ...now.signup, version: `${now.signup.version}+`, signup_mode: 'closed', ...meanwhile } }
      return saved()
    })
    answers('/installation/signup', saved)
    const first = render(<SettingsPage />)
    let signup = await section('How new people get in')
    await user.type(signup.getByLabelText('Company email domains'), 'site.example,')
    await click(await section('Email'), 'Send a test and save')
    await (await section('Email')).findByRole('status')
    await click(signup, 'Save')
    await waitFor(() => expect(sent).toHaveLength(2))
    expect(sent[1].body).toMatchObject({ version: 's1+', signup_mode: 'closed', allowed_domains: ['company.example', 'site.example'] })
    first.unmount()

    // Another administrator named a domain in the same moment: the save is theirs to see first.
    now = installation()
    meanwhile = { allowed_domains: ['other.example'] }
    render(<SettingsPage />)
    signup = await section('How new people get in')
    await user.type(signup.getByLabelText('Company email domains'), 'site.example,')
    await click(await section('Email'), 'Send a test and save')
    await (await section('Email')).findByRole('status')
    await click(signup, 'Save')
    await waitFor(() => expect(sent).toHaveLength(4))
    expect(sent[3].body.version).toBe('s1')
  })

  it('does not take a form kept over a sign-in for a newer one than it is', async () => {
    let recent = false
    answers('/installation/mail', () => {
      if (!recent) return problem(401, 'insufficient_user_authentication', { max_age: 600 })
      now = { ...now, mail: { ...now.mail, version: 'm2' }, signup: { ...now.signup, version: 's3', signup_mode: 'closed' } }
      return saved()
    })
    answers('/installation/signup', () => problem(409, 'settings_changed'))
    const first = render(<SettingsPage />)
    await user.type((await section('How new people get in')).getByLabelText('Company email domains'), 'site.example,')
    await click(await section('Email'), 'Send a test and save')
    await screen.findByRole('dialog')
    await click(dialog(), 'Sign in again')
    first.unmount()

    // Another administrator names a domain while this one signs in.
    now.signup = { ...now.signup, version: 's2', allowed_domains: ['other.example'] }
    recent = true
    comeBack()
    render(<SettingsPage />)
    await (await section('Email')).findByRole('status')
    expect(window.history.state?.usr).toBeNull()
    await click(await section('How new people get in'), 'Save')
    await waitFor(() => expect(sent).toHaveLength(3))
    expect(sent[2].body.version).toBe('s1')
    expect(await (await section('How new people get in')).findByText('other.example')).toBeInTheDocument()
  })

  it('adds and removes administrators, and keeps the last one', async () => {
    const ann = { id: 'ann', name: 'Ann', email: 'ann@example.com', active: true, last: false }
    server.use(http.get(`${API}/people`, () => HttpResponse.json({ people: [{ ...mina, administrator: true }, ann], total: 2 })))
    answers('/people/ann', () => {
      now = { ...now, administrators: [...now.administrators, ann] }
      return HttpResponse.json({ message: 'ok' })
    })
    answers('/people/bo', () => {
      now = { ...now, administrators: [{ ...mina, last: true }] }
      return HttpResponse.json({ message: 'ok' })
    })
    render(<SettingsPage />)
    const admins = await section('Administrators')
    await click(admins, 'Add an administrator')
    expect(dialog().getByRole('button', { name: 'Add' })).toBeDisabled()
    await user.click(await dialog().findByRole('radio', { name: /Ann/ }))
    expect(dialog().queryByRole('radio', { name: /Mina/ })).not.toBeInTheDocument()
    await click(dialog(), 'Add')
    expect(await admins.findByText('ann@example.com')).toBeInTheDocument()

    await click(admins, 'Remove Bo')
    expect(screen.getByRole('dialog')).toHaveTextContent('They keep their account and lose this page.')
    await click(dialog(), 'Remove')
    expect(await admins.findByText(/There is only one administrator/)).toBeInTheDocument()
    expect(admins.getByRole('button', { name: 'Remove Mina' })).toBeDisabled()
    expect(sent).toEqual([{ path: '/people/ann', body: { administrator: true } }, { path: '/people/bo', body: { administrator: false } }])
  })

  it('shows someone who looks after people the way to that page, and nothing to anybody else', async () => {
    let manages = true
    server.use(
      http.get(`${API}/installation`, () => problem(403, 'administrator_required')),
      http.get(`${API}/people/organization`, () => (manages ? HttpResponse.json({ name: 'Hangang' }) : problem(403, 'people_manager_required'))),
    )
    const first = render(<SettingsPage />)
    expect(await screen.findByText(/Only administrators can use this page/)).toBeInTheDocument()
    expect(screen.getByText('Hangang')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'People' })).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Settings' })).not.toBeInTheDocument()
    first.unmount()

    manages = false
    render(<SettingsPage />)
    expect(await screen.findByText(/Only your company’s managers/)).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'People' })).not.toBeInTheDocument()
  })

  it('tries again after a failure, and says so where there is no such page', async () => {
    let fails = true
    server.use(http.get(`${API}/installation`, () => (fails ? new HttpResponse(null, { status: 500 }) : problem(404, 'not_found'))))
    render(<SettingsPage />)
    expect(await screen.findByRole('alert')).toHaveTextContent('could not be loaded')
    fails = false
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText(/installations a company runs itself/)).toBeInTheDocument()
  })
})
