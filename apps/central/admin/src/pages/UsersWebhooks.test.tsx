import { describe, it, expect, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen } from '@/test/utils'
import toast from 'react-hot-toast'
import UsersPage from './UsersPage'
import WebhooksPage from './WebhooksPage'
import { usersApi } from '@/lib/api'
import { webhooksApi } from '@/lib/features-api'
import { useTenantStore } from '@/stores/tenant'

const answer = <T,>(data: T) => ({ data }) as never

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ selectedTenant: { id: 't1', name: 'Tenant', slug: 'tenant', active: true } as never })
})

describe('users', () => {
  // The badge shows the provider accounts that actually sign in — the stored
  // provider said "local" for everyone.
  it('shows the accounts each user is connected to', async () => {
    vi.spyOn(usersApi, 'list').mockResolvedValue(
      answer({
        users: [
          { id: 'u1', tenant_id: 't1', email: 'g@example.com', name: 'G', email_verified: true, active: true, connections: ['google', 'microsoft'], created_at: '', updated_at: '' },
          { id: 'u2', tenant_id: 't1', email: 'p@example.com', name: 'P', email_verified: true, active: true, connections: [], created_at: '', updated_at: '' },
        ],
        total: 2,
        limit: 10,
        offset: 0,
      }),
    )
    render(<UsersPage />)
    expect(await screen.findByText('Google')).toBeInTheDocument()
    expect(screen.getByText('Microsoft')).toBeInTheDocument()
    expect(screen.getByText('Password / link')).toBeInTheDocument()
  })

  it('searches every user of the tenant, not the page shown', async () => {
    const user = userEvent.setup()
    vi.spyOn(usersApi, 'list').mockResolvedValue(answer({ users: [], total: 40, limit: 10, offset: 0 }))
    const search = vi.spyOn(usersApi, 'search').mockResolvedValue(
      answer({ users: [{ id: 'u9', tenant_id: 't1', email: 'far@example.com', name: 'Far', email_verified: true, active: true, connections: [], created_at: '', updated_at: '' }], total: 1 }),
    )
    render(<UsersPage />)
    await user.type(await screen.findByRole('textbox', { name: /search/i }), ' far ')
    expect(await screen.findByText('far@example.com')).toBeInTheDocument()
    expect(search).toHaveBeenLastCalledWith({ text: 'far', limit: 10, offset: 0 })
  })

  it('suspends a user after asking, and lifts a suspension', async () => {
    const user = userEvent.setup()
    vi.spyOn(usersApi, 'list').mockResolvedValue(
      answer({
        users: [
          { id: 'u1', tenant_id: 't1', email: 'a@example.com', name: 'A', email_verified: true, active: true, connections: [], created_at: '', updated_at: '' },
          { id: 'u2', tenant_id: 't1', email: 's@example.com', name: 'S', email_verified: true, active: false, connections: [], created_at: '', updated_at: '' },
        ],
        total: 2,
        limit: 10,
        offset: 0,
      }),
    )
    const update = vi.spyOn(usersApi, 'update').mockResolvedValue(answer({ message: 'ok', user: {} }))
    render(<UsersPage />)

    expect(await screen.findByText('Suspended')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Suspend a@example.com' }))
    expect(update).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Suspend' }))
    expect(update).toHaveBeenCalledWith('u1', { active: false })

    await user.click(screen.getByRole('button', { name: 'Lift the suspension of s@example.com' }))
    expect(update).toHaveBeenCalledWith('u2', { active: true })
  })

  it('turns off a lost second factor after asking, and offers it only where there is one', async () => {
    const user = userEvent.setup()
    const account = { tenant_id: 't1', name: '', email_verified: true, active: true, connections: [], created_at: '', updated_at: '' }
    vi.spyOn(usersApi, 'list').mockResolvedValue(
      answer({
        users: [
          { ...account, id: 'u1', email: 'a@example.com', totp_enabled: true },
          { ...account, id: 'u2', email: 'b@example.com', totp_enabled: false },
        ],
        total: 2,
        limit: 10,
        offset: 0,
      }),
    )
    const reset = vi.spyOn(usersApi, 'resetSecondFactor').mockResolvedValue(answer(''))
    render(<UsersPage />)

    await user.click(await screen.findByRole('button', { name: 'Turn off two-step verification of a@example.com' }))
    expect(screen.queryByRole('button', { name: /two-step verification of b@/ })).not.toBeInTheDocument()
    expect(reset).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Turn off' }))
    expect(reset).toHaveBeenCalledWith('u1')
  })

  it('names a people manager after asking, and offers it for a person’s account only', async () => {
    const user = userEvent.setup()
    const account = { tenant_id: 't1', name: '', email_verified: true, active: true, connections: [], created_at: '', updated_at: '' }
    vi.spyOn(usersApi, 'list').mockResolvedValue(
      answer({
        users: [
          { ...account, id: 'u1', email: 'a@example.com', people_manager: false },
          { ...account, id: 'u2', email: 'm@example.com', people_manager: true },
          { ...account, id: 'u3', email: 'bot@example.com', account_kind: 'automation' },
          { ...account, id: 'u4', email: 'viewer@example.com', account_kind: 'test' },
        ],
        total: 4,
        limit: 10,
        offset: 0,
      }),
    )
    const update = vi.spyOn(usersApi, 'update').mockResolvedValue(answer({ message: 'ok', user: {} }))
    render(<UsersPage />)

    expect(await screen.findAllByText('People manager')).toHaveLength(1)
    expect(screen.queryByRole('button', { name: /(bot|viewer)@example.com.*people manager/ })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Make a@example.com a people manager' }))
    expect(update).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Make manager' }))
    expect(update).toHaveBeenCalledWith('u1', { people_manager: true })

    await user.click(await screen.findByRole('button', { name: 'Remove m@example.com as people manager' }))
    await user.click(screen.getByRole('button', { name: 'Remove' }))
    expect(update).toHaveBeenCalledWith('u2', { people_manager: false })
  })
})

describe('webhooks', () => {
  it('does not send a blank retry count as "the default"', async () => {
    const user = userEvent.setup()
    const error = vi.spyOn(toast, 'error')
    vi.spyOn(webhooksApi, 'list').mockResolvedValue(answer({ webhooks: [], total: 0, limit: 10, offset: 0 }))
    const create = vi.spyOn(webhooksApi, 'create').mockResolvedValue(answer({}))
    render(<WebhooksPage />)

    await user.click(await screen.findByRole('button', { name: /add webhook/i }))
    await user.type(screen.getByLabelText(/^name/i), 'Hook')
    await user.type(screen.getByLabelText(/^url/i), 'https://example.com/hook')
    const retry = screen.getByLabelText('Retry Count')
    expect(screen.getByLabelText('Timeout (seconds)')).toHaveValue(30)
    expect(screen.getByLabelText('Enabled')).toBeChecked()
    expect(screen.getByRole('group', { name: 'Events' })).toBeInTheDocument()
    await user.clear(retry)
    await user.click(screen.getByRole('button', { name: /^create$|create webhook|save/i }))
    expect(error).toHaveBeenCalledWith('Retry count must be a number from 0 to 10')
    expect(create).not.toHaveBeenCalled()
  })

  it('shows a refusal at the field it names', async () => {
    const user = userEvent.setup()
    vi.spyOn(webhooksApi, 'list').mockResolvedValue(answer({ webhooks: [], total: 0, limit: 10, offset: 0 }))
    vi.spyOn(webhooksApi, 'create').mockRejectedValue({
      response: { status: 400, data: { code: 'invalid_request', field: 'url', detail: 'url must not point at a local or private address' } },
    })
    render(<WebhooksPage />)

    await user.click(await screen.findByRole('button', { name: /add webhook/i }))
    await user.type(screen.getByLabelText(/^name/i), 'Hook')
    await user.type(screen.getByLabelText(/^url/i), 'https://10.0.0.1/hook')
    await user.click(screen.getByLabelText('User Created'))
    await user.click(screen.getByRole('button', { name: /^create$/i }))
    expect(await screen.findByText('url must not point at a local or private address')).toBeInTheDocument()
  })
})
