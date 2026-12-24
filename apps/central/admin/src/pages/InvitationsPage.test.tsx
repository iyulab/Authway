import { describe, it, expect, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@/test/utils'
import InvitationsPage from './InvitationsPage'
import { clientsApi, type Client } from '@/lib/api'
import { invitationsApi, signupRequestsApi } from '@/lib/features-api'
import { useTenantStore } from '@/stores/tenant'

// An invitation can name the application it is for; after accepting, the
// user is sent on to that application to sign in.

const answer = <T,>(data: T) => ({ data }) as never

const app = (over: Partial<Client>) =>
  ({
    id: over.client_id,
    tenant_id: 't1',
    redirect_uris: [],
    grant_types: ['authorization_code'],
    scopes: ['openid'],
    public: false,
    active: true,
    ...over,
  }) as Client

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ selectedTenant: { id: 't1', name: 'Tenant', slug: 'tenant' } as never })
  vi.spyOn(invitationsApi, 'list').mockResolvedValue(answer({ invitations: [], total: 0, limit: 10, offset: 0 }))
  vi.spyOn(signupRequestsApi, 'list').mockResolvedValue(answer({ signup_requests: [], total: 0, limit: 10, offset: 0 }))
  vi.spyOn(clientsApi, 'list').mockResolvedValue(
    answer({
      clients: [
        app({ client_id: 'notes', name: 'Notes', initiate_login_uri: 'https://notes.example/login' }),
        app({ client_id: 'bare', name: 'Bare' }),
        app({ client_id: 'authway_account', name: 'Account', system: true }),
      ],
      total: 3,
      limit: 200,
      offset: 0,
    }),
  )
})

const openDialog = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(await screen.findByRole('button', { name: /invite user/i }))
  await user.type(screen.getByLabelText(/^email/i), 'person@example.com')
}

describe('inviting a user to an application', () => {
  it('offers the tenant’s own applications, not the account screen’s', async () => {
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)

    expect(await screen.findByRole('option', { name: 'Notes' })).toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'Bare' })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'Account' })).not.toBeInTheDocument()
  })

  it('chooses the one application that can receive the user, until another is picked', async () => {
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)
    // Notes has a sign-in start URL; Bare has nowhere to send the user.
    await waitFor(() => expect(screen.getByLabelText('Application (optional)')).toHaveValue('notes'))
  })

  it('sends the chosen application’s client_id', async () => {
    const create = vi.spyOn(invitationsApi, 'create').mockResolvedValue(answer({ invitation: {}, message: 'ok' }))
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)

    await user.selectOptions(screen.getByLabelText('Application (optional)'), await screen.findByRole('option', { name: 'Notes' }))
    await user.click(screen.getByRole('button', { name: 'Send Invitation' }))

    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    expect(create.mock.calls[0][0]).toMatchObject({ email: 'person@example.com', client_id: 'notes' })
  })

  it('sends no client_id when the administrator picks no application', async () => {
    const create = vi.spyOn(invitationsApi, 'create').mockResolvedValue(answer({ invitation: {}, message: 'ok' }))
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)
    await user.selectOptions(screen.getByLabelText('Application (optional)'), await screen.findByRole('option', { name: 'No particular application' }))
    expect(screen.getByText(/has to be told where to sign in/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Send Invitation' }))

    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    expect(create.mock.calls[0][0]).not.toHaveProperty('client_id')
  })

  it('writes the invitation in the console’s language unless the administrator picks the invited person’s', async () => {
    const create = vi.spyOn(invitationsApi, 'create').mockResolvedValue(answer({ invitation: {}, message: 'ok' }))
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)

    expect(screen.getByLabelText('Language of the email')).toHaveValue('en')
    await user.click(screen.getByRole('button', { name: 'Send Invitation' }))
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1))
    expect(create.mock.calls[0][0]).toMatchObject({ locale: 'en' })

    // The dialog closed on success; the next one starts from the console's language again.
    await openDialog(user)
    expect(screen.getByLabelText('Language of the email')).toHaveValue('en')
    await user.selectOptions(screen.getByLabelText('Language of the email'), '한국어')
    await user.click(screen.getByRole('button', { name: 'Send Invitation' }))
    await waitFor(() => expect(create).toHaveBeenCalledTimes(2))
    expect(create.mock.calls[1][0]).toMatchObject({ locale: 'ko' })
  })

  it('says so when the chosen application has nowhere to send the user', async () => {
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)

    await user.selectOptions(screen.getByLabelText('Application (optional)'), await screen.findByRole('option', { name: 'Bare' }))
    expect(screen.getByText(/has no sign-in start URL or home page yet/)).toBeInTheDocument()
  })

  it('shows a refusal at the field it names, until that is changed', async () => {
    vi.spyOn(invitationsApi, 'create').mockRejectedValue({
      response: { status: 400, data: { code: 'email_domain_not_allowed', field: 'email', detail: 'this address is not in a domain the organization allows' } },
    })
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)
    await user.click(screen.getByRole('button', { name: 'Send Invitation' }))

    expect(await screen.findByText('This tenant only accepts email addresses from its allowed domains.')).toBeInTheDocument()
    await user.type(screen.getByLabelText(/^email/i), 'x')
    expect(screen.queryByText('This tenant only accepts email addresses from its allowed domains.')).not.toBeInTheDocument()
  })
})

describe('the invitation list', () => {
  it('shows the application each invitation is for, and offers no role', async () => {
    const user = userEvent.setup()
    vi.spyOn(invitationsApi, 'list').mockResolvedValue(
      answer({
        invitations: [
          { id: 'i1', tenant_id: 't1', email: 'a@example.com', inviter_id: null, inviter_name: 'system', tenant_name: 'Tenant', status: 'pending', expires_at: '2026-10-22T00:00:00Z', created_at: '2026-10-15T00:00:00Z', client: { client_id: 'notes', name: 'Notes' } },
        ],
        total: 1,
        limit: 10,
        offset: 0,
      }),
    )
    render(<InvitationsPage />)
    expect(await screen.findByText('a@example.com')).toBeInTheDocument()
    expect(screen.getByRole('columnheader', { name: 'Application' })).toBeInTheDocument()
    expect(screen.getByRole('cell', { name: 'Notes' })).toBeInTheDocument()

    await openDialog(user)
    expect(screen.queryByText('Role')).not.toBeInTheDocument()
    expect(screen.queryByText(/Expires In/)).not.toBeInTheDocument()
  })
})

describe('an installation that sends no mail', () => {
  const pending = { id: 'i1', tenant_id: 't1', email: 'a@example.com', inviter_id: null, inviter_name: 'system', tenant_name: 'Tenant', status: 'pending', expires_at: '2026-10-22T00:00:00Z', created_at: '2026-10-15T00:00:00Z' }

  it('hands the administrator the link of a new invitation, once', async () => {
    vi.spyOn(invitationsApi, 'create').mockResolvedValue(
      answer({ invitation: {}, message: 'sends no mail', accept_url: 'https://auth.example/invitation/accept?token=abc' }),
    )
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)
    await user.click(screen.getByRole('button', { name: 'Send Invitation' }))

    const dialog = await screen.findByRole('dialog', { name: 'Give the person this link' })
    expect(dialog).toHaveTextContent('person@example.com')
    expect(dialog).toHaveTextContent('https://auth.example/invitation/accept?token=abc')
    await user.click(screen.getByRole('button', { name: 'Done' }))
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Give the person this link' })).not.toBeInTheDocument())
  })

  it('hands over the new link when an invitation is sent again', async () => {
    vi.spyOn(invitationsApi, 'list').mockResolvedValue(answer({ invitations: [pending], total: 1, limit: 10, offset: 0 }))
    const resend = vi.spyOn(invitationsApi, 'resend').mockResolvedValue(
      answer({ message: 'sends no mail', accept_url: 'https://auth.example/invitation/accept?token=new' }),
    )
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await user.click(await screen.findByTitle('Resend'))

    expect(resend).toHaveBeenCalledWith('i1')
    const dialog = await screen.findByRole('dialog', { name: 'Give the person this link' })
    expect(dialog).toHaveTextContent('a@example.com')
    expect(dialog).toHaveTextContent('token=new')
  })

  it('shows no link where the installation mails it', async () => {
    vi.spyOn(invitationsApi, 'create').mockResolvedValue(answer({ invitation: {}, message: 'mailed' }))
    const user = userEvent.setup()
    render(<InvitationsPage />)
    await openDialog(user)
    await user.click(screen.getByRole('button', { name: 'Send Invitation' }))

    await waitFor(() => expect(invitationsApi.create).toHaveBeenCalled())
    expect(screen.queryByRole('dialog', { name: 'Give the person this link' })).not.toBeInTheDocument()
  })
})

describe('people who asked for an account', () => {
  const asked = { id: 'r1', tenant_id: 't1', email: 'mina@example.com', name: 'Mina', status: 'waiting', client: { client_id: 'notes', name: 'Notes' }, created_at: '2026-12-24T00:00:00Z', expires_at: '2027-01-23T00:00:00Z', answered_at: null }

  it('are not mentioned while nobody waits', async () => {
    render(<InvitationsPage />)
    await screen.findByRole('button', { name: /invite user/i })
    expect(screen.queryByRole('region', { name: /sign-up requests/i })).not.toBeInTheDocument()
  })

  it('are approved at once, and refused after a question', async () => {
    vi.spyOn(signupRequestsApi, 'list').mockResolvedValue(answer({ signup_requests: [asked, { ...asked, id: 'r2', email: 'no@example.com', name: '' }], total: 2, limit: 10, offset: 0 }))
    const approve = vi.spyOn(signupRequestsApi, 'approve').mockResolvedValue(answer({ invitation: {}, message: 'ok' }))
    const refuse = vi.spyOn(signupRequestsApi, 'refuse').mockResolvedValue(answer({ message: 'ok' }))
    const user = userEvent.setup()
    render(<InvitationsPage />)
    expect(await screen.findByRole('region', { name: 'Sign-up requests (2)' })).toHaveTextContent('Mina')
    await user.click(screen.getByRole('button', { name: 'Approve mina@example.com' }))
    await waitFor(() => expect(approve).toHaveBeenCalledWith('r1'))

    await user.click(await screen.findByRole('button', { name: 'Refuse no@example.com' }))
    expect(refuse).not.toHaveBeenCalled()
    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent('They are not told')
    await user.click(within(dialog).getByRole('button', { name: 'Refuse' }))
    await waitFor(() => expect(refuse).toHaveBeenCalledWith('r2'))
  })
})
