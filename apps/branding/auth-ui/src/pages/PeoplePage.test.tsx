import { describe, it, expect, vi, afterEach, beforeEach } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { render } from '../test/utils'
import i18n from '../i18n'
import PeoplePage from './PeoplePage'
import { server } from '../test/mocks/server'
import { http, HttpResponse } from 'msw/http'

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
const problem = (status: number, code: string) =>
  HttpResponse.json({ type: 'about:blank', title: 'x', status, detail: code, code }, { status, headers: { 'Content-Type': 'application/problem+json' } })
const person = (id: string, more: object = {}) => ({
  id, email: `${id}@example.com`, name: '', state: 'active', people_manager: false, last_people_manager: false, last_login_at: null, expires_at: null, ...more,
})
const mina = person('mina', { name: 'Mina', people_manager: true, last_people_manager: true })

describe('PeoplePage', () => {
  const user = userEvent.setup()
  let people: object[]
  let total: number | undefined
  let organization: object
  let asked: URLSearchParams[]
  let sent: { method: string; path: string; body: unknown }[]

  /** Records a change and answers it. */
  const answers = (method: 'post' | 'put' | 'delete', path: string, answer: () => Response) =>
    server.use(
      http[method](`${API}/people${path}`, async ({ request }) => {
        const text = await request.text()
        sent.push({ method: request.method, path: new URL(request.url).pathname.replace('/api/v1/people', ''), body: text ? JSON.parse(text) : undefined })
        return answer()
      }),
    )
  const row = async (text: string) => (await screen.findByText(text)).closest('li')!
  const choose = async (name: string, item: string) => {
    await user.click(within(await row(name)).getByRole('button', { name: /^Manage/ }))
    await user.click(screen.getByRole('menuitem', { name: new RegExp(`^${item}`) }))
  }

  beforeEach(() => {
    i18n.changeLanguage('en')
    people = [mina, person('newcomer', { state: 'invited', expires_at: '2026-12-31T00:00:00Z' }), person('ann', { name: 'Ann' }), person('bo', { state: 'suspended' })]
    total = undefined
    organization = { name: 'Hangang', me: 'mina', applications: [{ client_id: 'mate', name: 'Mate' }], sends_mail: true }
    asked = []
    sent = []
    sdk.logins = []
    mockSearchParams.set('client_id', 'mate')
    // jsdom has no modal dialogs.
    HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) { this.open = true }
    HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) { this.open = false }
    server.use(
      http.get(`${API}/account-entry`, () => HttpResponse.json(entry)),
      http.get(`${API}/people/organization`, () => HttpResponse.json(organization)),
      http.get(`${API}/people`, ({ request }) => {
        asked.push(new URL(request.url).searchParams)
        return HttpResponse.json({ people, total: total ?? people.length })
      }),
    )
  })

  afterEach(() => {
    Array.from(mockSearchParams.keys()).forEach((k) => mockSearchParams.delete(k))
    i18n.changeLanguage('ko')
  })

  it('lists people and invitations, and says why the last manager cannot be changed', async () => {
    render(<PeoplePage />)
    expect(await row('Mina')).toHaveTextContent('ManagerYou')
    expect(await row('newcomer@example.com')).toHaveTextContent('Invited')
    expect(await row('bo@example.com')).toHaveTextContent('Suspended')
    expect(screen.getByText('4 people')).toBeInTheDocument()
    expect(screen.getByText('Hangang')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Manage Mina' }))
    for (const act of ['Remove as manager', 'Suspend', 'Delete']) {
      const item = screen.getByRole('menuitem', { name: new RegExp(act) })
      expect(item).toHaveAttribute('aria-disabled', 'true')
      expect(item).toHaveTextContent('The last manager cannot be changed')
      await user.click(item)
    }
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('lets an administrator make a recovery link, shown once, where no mail is sent', async () => {
    organization = { ...organization, sends_mail: false, administrator: true, makes_recovery_links: true }
    people = [person('mina', { name: 'Mina', administrator: true, last_administrator: true }), person('ann', { name: 'Ann' }), person('bo', { state: 'suspended' })]
    let recent = false
    answers('post', '/ann/recovery-link', () =>
      recent ? HttpResponse.json({ url: 'https://login.example/reset-password?token=t', expires_at: '2027-01-02T00:00:00Z' }, { status: 201 }) : problem(401, 'insufficient_user_authentication'),
    )
    render(<PeoplePage />)
    expect(await row('Mina')).toHaveTextContent('AdministratorYou')
    expect(screen.getByRole('link', { name: 'Settings' })).toHaveAttribute('href', '/settings?client_id=mate')
    await user.click(screen.getByRole('button', { name: 'Manage Mina' }))
    expect(screen.queryByRole('menuitem', { name: /recovery link/ })).not.toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: /Suspend/ })).toHaveTextContent('The last administrator cannot be changed')
    await user.keyboard('{Escape}')

    await choose('Ann', 'Create a recovery link')
    const dialog = within(screen.getByRole('dialog'))
    expect(dialog.getByText(/make sure yourself that it is really them/)).toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Create a recovery link' }))
    expect(await dialog.findByRole('button', { name: 'Sign in again' })).toBeInTheDocument()
    await user.click(dialog.getByRole('button', { name: 'Cancel' }))

    recent = true
    await choose('Ann', 'Create a recovery link')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Create a recovery link' }))
    expect(await screen.findByLabelText('Recovery link')).toHaveValue('https://login.example/reset-password?token=t')
    expect(screen.getByText(/Hand this recovery link to Ann yourself/)).toBeInTheDocument()
  })

  it('offers a manager nothing on the account of an administrator', async () => {
    organization = { ...organization, administrator: false }
    people = [mina, person('ann', { name: 'Ann', administrator: true })]
    render(<PeoplePage />)
    expect(await row('Ann')).toHaveTextContent('Administrator')
    await user.click(screen.getByRole('button', { name: 'Manage Ann' }))
    expect(screen.getAllByRole('menuitem')).toHaveLength(1)
    expect(screen.getByRole('menuitem')).toHaveAttribute('aria-disabled', 'true')
    expect(screen.getByRole('menuitem')).toHaveTextContent('Only an administrator can change an administrator’s account')
    expect(screen.queryByRole('link', { name: 'Settings' })).not.toBeInTheDocument()
  })

  it('approves or refuses someone who asked for an account', async () => {
    people = [mina, person('r1', { email: 'yes@example.com', state: 'waiting', expires_at: '2027-01-23T00:00:00Z' }), person('r2', { email: 'no@example.com', name: 'Noah', state: 'waiting', expires_at: '2027-01-23T00:00:00Z' })]
    answers('post', '/signup-requests/r1/approve', () => HttpResponse.json({ message: 'ok' }, { status: 201 }))
    let refuses = true
    answers('post', '/signup-requests/r2/refuse', () => (refuses ? problem(409, 'signup_request_answered') : HttpResponse.json({ message: 'ok' })))
    render(<PeoplePage />)
    expect(await row('yes@example.com')).toHaveTextContent('Asked to join')
    expect(within(await row('yes@example.com')).queryByRole('button', { name: /^Manage/ })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Approve yes@example.com' }))
    expect(await screen.findByText('Invitation sent to yes@example.com.')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Refuse Noah' }))
    expect(screen.getByRole('dialog')).toHaveTextContent('They are not told')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Refuse' }))
    expect(await within(screen.getByRole('dialog')).findByRole('alert')).toHaveTextContent('already answered')
    refuses = false
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Refuse' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(sent.map((s) => s.path)).toEqual(['/signup-requests/r1/approve', '/signup-requests/r2/refuse', '/signup-requests/r2/refuse'])
  })

  it('shows the groups people are in, and lets a manager change them only where the organization does', async () => {
    const design = { id: 'g2', name: 'Design' }
    people = [person('ann', { name: 'Ann', groups: [{ id: 'g1', name: 'Development' }] })]
    const page = render(<PeoplePage />)
    expect(await row('Ann')).toHaveTextContent('Development')
    await user.click(screen.getByRole('button', { name: 'Manage Ann' }))
    expect(screen.queryByRole('menuitem', { name: 'Groups' })).not.toBeInTheDocument()
    page.unmount()

    organization = { ...organization, edits_groups: true }
    server.use(http.get(`${API}/people/groups`, () => HttpResponse.json({ groups: [design, { id: 'g1', name: 'Development' }], total: 25 })))
    answers('put', '/ann/groups/g2', () => new HttpResponse(null, { status: 204 }))
    let refuses = true
    answers('delete', '/ann/groups/g1', () => (refuses ? problem(403, 'groups_not_editable') : new HttpResponse(null, { status: 204 })))
    render(<PeoplePage />)
    await row('Ann')
    await choose('Ann', 'Groups')
    const box = (name: string) => screen.findByRole('checkbox', { name })
    expect(await box('Development')).toBeChecked()
    expect(screen.getByText(/^23 more/)).toBeInTheDocument()
    await user.click(await box('Design'))
    await waitFor(async () => expect(await box('Design')).toBeEnabled())
    expect(await box('Design')).toBeChecked()
    // What the server refuses does not stay on the screen.
    await user.click(await box('Development'))
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(await box('Development')).toBeChecked()
    expect(sent.map((s) => `${s.method} ${s.path}`)).toEqual(['PUT /ann/groups/g2', 'DELETE /ann/groups/g1'])
    // A group taken away keeps its place, to be ticked again.
    refuses = false
    await user.click(await box('Development'))
    await waitFor(async () => expect(await box('Development')).toBeEnabled())
    expect(screen.getAllByRole('checkbox')[0]).toBe(await box('Development'))
    expect(await box('Development')).not.toBeChecked()
    const before = asked.length
    await user.click(screen.getByRole('button', { name: 'Close' }))
    await waitFor(() => expect(asked.length).toBeGreaterThan(before))
  })

  it('offers a new sign-in when putting someone in a group needs one', async () => {
    organization = { ...organization, edits_groups: true }
    server.use(http.get(`${API}/people/groups`, () => HttpResponse.json({ groups: [{ id: 'g2', name: 'Design' }], total: 1 })))
    people = [person('ann', { name: 'Ann' })]
    answers('put', '/ann/groups/g2', () => problem(401, 'insufficient_user_authentication'))
    render(<PeoplePage />)
    await row('Ann')
    await choose('Ann', 'Groups')
    await user.click(await screen.findByRole('checkbox', { name: 'Design' }))
    expect(await screen.findByRole('button', { name: 'Sign in again' })).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Design' })).not.toBeChecked()
  })

  it('invites with the only application, without asking which', async () => {
    answers('post', '/invitations', () => HttpResponse.json({ message: 'ok' }, { status: 201 }))
    render(<PeoplePage />)
    await row('Mina')
    expect(screen.queryByLabelText('Application')).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Email address to invite'), 'not an address')
    await user.click(screen.getByRole('button', { name: 'Send invitation' }))
    expect(screen.getByRole('alert')).toHaveTextContent('Check the email address.')
    expect(sent).toEqual([])

    await user.clear(screen.getByLabelText('Email address to invite'))
    await user.type(screen.getByLabelText('Email address to invite'), 'new@example.com')
    await user.click(screen.getByRole('button', { name: 'Send invitation' }))
    expect(await screen.findByText('Invitation sent to new@example.com.')).toBeInTheDocument()
    expect(sent).toEqual([{ method: 'POST', path: '/invitations', body: { email: 'new@example.com', client_id: 'mate' } }])
  })

  it('asks which application when there are two, and shows the link once where no mail is sent', async () => {
    organization = { ...organization, sends_mail: false, applications: [{ client_id: 'mate', name: 'Mate' }, { client_id: 'expense', name: 'Expense' }] }
    answers('post', '/invitations', () => HttpResponse.json({ message: 'ok', accept_url: 'https://login.example/invitation/accept?token=t' }, { status: 201 }))
    render(<PeoplePage />)
    await row('Ann')
    await user.selectOptions(screen.getByLabelText('Application'), 'Expense')
    await user.type(screen.getByLabelText('Email address to invite'), 'new@example.com')
    await user.click(screen.getByRole('button', { name: 'Create invitation link' }))
    expect(await screen.findByLabelText('Invitation link')).toHaveValue('https://login.example/invitation/accept?token=t')
    expect(sent[0].body).toEqual({ email: 'new@example.com', client_id: 'expense' })

    await user.click(screen.getByRole('button', { name: 'Manage Ann' }))
    expect(screen.queryByRole('menuitem', { name: /password reset/ })).not.toBeInTheDocument()
  })

  it('signs a person out everywhere after asking, but not whoever is asking or cannot sign in', async () => {
    answers('delete', '/ann/sessions', () => new HttpResponse(null, { status: 204 }))
    render(<PeoplePage />)
    for (const who of ['Mina', 'bo@example.com']) {
      await user.click(within(await row(who)).getByRole('button', { name: /^Manage/ }))
      expect(screen.queryByRole('menuitem', { name: /^Sign out everywhere/ })).not.toBeInTheDocument()
      await user.keyboard('{Escape}')
    }
    await choose('Ann', 'Sign out everywhere')
    expect(screen.getByRole('dialog')).toHaveTextContent('can sign in again at once')
    expect(sent).toEqual([])
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Sign out everywhere' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(sent).toEqual([{ method: 'DELETE', path: '/ann/sessions', body: undefined }])
  })

  it('suspends only after asking, and lifts, resets and cancels at once', async () => {
    answers('put', '/:id', () => HttpResponse.json({}))
    answers('post', '/:id/password-reset', () => HttpResponse.json({}))
    answers('delete', '/invitations/:id', () => HttpResponse.json({}))
    render(<PeoplePage />)
    await choose('Ann', 'Suspend')
    const dialog = screen.getByRole('dialog', { name: 'Suspend Ann?' })
    expect(sent).toEqual([])
    await user.click(within(dialog).getByRole('button', { name: 'Suspend' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    await choose('bo@example.com', 'Lift the suspension')
    await waitFor(() => expect(sent).toHaveLength(2))
    await choose('Ann', 'Send a password reset email')
    await waitFor(() => expect(sent).toHaveLength(3))
    await choose('newcomer@example.com', 'Cancel the invitation')
    await waitFor(() => expect(sent).toHaveLength(4))
    expect(sent.map((s) => [s.method, s.path, s.body])).toEqual([
      ['PUT', '/ann', { active: false }],
      ['PUT', '/bo', { active: true }],
      ['POST', '/ann/password-reset', undefined],
      ['DELETE', '/invitations/newcomer', undefined],
    ])
  })

  it('asks for a new sign-in when a deletion needs a recent one', async () => {
    answers('delete', '/:id', () => problem(401, 'insufficient_user_authentication'))
    render(<PeoplePage />)
    await choose('Ann', 'Delete')
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }))
    await user.click(await screen.findByRole('button', { name: i18n.t('auth:account.signInAgainButton') }))
    expect(sdk.logins).toEqual([{ prompt: 'login' }])
  })

  it('searches on the server, by state, and shows more', async () => {
    total = 340
    render(<PeoplePage />)
    await row('Ann')
    await user.type(screen.getByRole('searchbox'), 'kim')
    await waitFor(() => expect(asked.at(-1)!.get('q')).toBe('kim'))
    await user.click(screen.getByRole('button', { name: 'Suspended' }))
    await waitFor(() => expect(asked.at(-1)!.get('state')).toBe('suspended'))
    await user.click(screen.getByRole('button', { name: 'Show more' }))
    await waitFor(() => expect(asked.at(-1)!.get('limit')).toBe('100'))
  })

  it('says so to someone who is not a manager', async () => {
    server.use(
      http.get(`${API}/people`, () => problem(403, 'people_manager_required')),
      http.get(`${API}/people/organization`, () => problem(403, 'people_manager_required')),
    )
    render(<PeoplePage />)
    expect(await screen.findByText(/Only your company’s managers/)).toBeInTheDocument()
    expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
  })

  it('offers to try again when the list could not be loaded', async () => {
    server.use(http.get(`${API}/people`, () => new HttpResponse(null, { status: 500 }), { once: true }))
    render(<PeoplePage />)
    await user.click(await screen.findByRole('button', { name: 'Try again' }))
    expect(await row('Ann')).toBeInTheDocument()
  })

  it('works by keyboard: the menu opens, moves and closes back to its button', async () => {
    render(<PeoplePage />)
    await row('Ann')
    const button = screen.getByRole('button', { name: 'Manage Ann' })
    button.focus()
    await user.keyboard('{Enter}')
    expect(screen.getAllByRole('menuitem')[0]).toHaveFocus()
    await user.keyboard('{ArrowUp}')
    expect(screen.getByRole('menuitem', { name: 'Delete' })).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(button).toHaveFocus()
    expect(screen.queryByRole('menu')).not.toBeInTheDocument()
  })
})
