import { describe, it, expect, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@/test/utils'
import TenantSelectionPage from './TenantSelectionPage'
import { consoleApi, supportAccessApi, tenantsApi, type ConsoleMe, type SupportAccess } from '@/lib/api'
import { useTenantStore } from '@/stores/tenant'

// An operator signed in with a console account enters a tenant through
// support access: it gives a reason, and the tenant's audit log records it.
// The admin key enters any tenant.

const answer = <T,>(data: T) => ({ data }) as never
const tenant = { id: 't1', name: 'Acme', slug: 'acme', active: true } as never
const access: SupportAccess = {
  id: 'sa1',
  tenant_id: 't1',
  reason: 'ticket 7',
  started_at: '2026-10-24T08:00:00Z',
  expires_at: new Date(Date.now() + 3_600_000).toISOString(),
}
// The tenant's card — not the button that turns it off or on.
const card = () => screen.findByRole('button', { name: (name) => /acme/i.test(name) && !/^turn (off|on) /i.test(name) })
const me = (over: Partial<ConsoleMe>): ConsoleMe => ({ actor_type: 'console_user', operator: true, memberships: [], ...over })

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ selectedTenant: null, supportAccess: null })
  vi.spyOn(tenantsApi, 'list').mockResolvedValue(answer([tenant]))
})

describe('entering a tenant', () => {
  it('asks an operator’s account for a reason and opens support access', async () => {
    vi.spyOn(consoleApi, 'me').mockResolvedValue(answer(me({})))
    vi.spyOn(supportAccessApi, 'list').mockResolvedValue(answer({ support_access: [] }))
    const start = vi.spyOn(supportAccessApi, 'start').mockResolvedValue(answer({ support_access: access }))
    const user = userEvent.setup()
    render(<TenantSelectionPage />)

    await waitFor(() => expect(supportAccessApi.list).toHaveBeenCalled())
    await user.click(await card())
    expect(useTenantStore.getState().selectedTenant).toBeNull()
    const open = screen.getByRole('button', { name: 'Open support access' })
    expect(open).toBeDisabled()
    await user.type(screen.getByLabelText('Reason'), 'ticket 7')
    await user.click(open)

    await waitFor(() => expect(useTenantStore.getState().supportAccess).toEqual(access))
    expect(start).toHaveBeenCalledWith('t1', 'ticket 7')
    expect(useTenantStore.getState().selectedTenant).toMatchObject({ id: 't1' })
  })

  it('reuses support access the operator already holds open', async () => {
    vi.spyOn(consoleApi, 'me').mockResolvedValue(answer(me({})))
    vi.spyOn(supportAccessApi, 'list').mockResolvedValue(answer({ support_access: [access] }))
    const start = vi.spyOn(supportAccessApi, 'start')
    const user = userEvent.setup()
    render(<TenantSelectionPage />)

    await waitFor(() => expect(supportAccessApi.list).toHaveBeenCalled())
    await waitFor(async () => {
      await user.click(await card())
      expect(useTenantStore.getState().supportAccess).toEqual(access)
    })
    expect(start).not.toHaveBeenCalled()
  })

  it('lets the admin key in without support access', async () => {
    vi.spyOn(consoleApi, 'me').mockResolvedValue(answer(me({ actor_type: 'api_key' })))
    const list = vi.spyOn(supportAccessApi, 'list')
    const user = userEvent.setup()
    render(<TenantSelectionPage />)

    await waitFor(() => expect(consoleApi.me).toHaveBeenCalled())
    await user.click(await card())
    expect(useTenantStore.getState().selectedTenant).toMatchObject({ id: 't1' })
    expect(useTenantStore.getState().supportAccess).toBeNull()
    expect(list).not.toHaveBeenCalled()
  })
  it('asks an operator’s account for a reason to enter the tenant it just created', async () => {
    vi.spyOn(consoleApi, 'me').mockResolvedValue(answer(me({})))
    vi.spyOn(supportAccessApi, 'list').mockResolvedValue(answer({ support_access: [] }))
    vi.spyOn(tenantsApi, 'create').mockResolvedValue(answer({ id: 't2', name: 'Fresh', slug: 'fresh', active: true }))
    const user = userEvent.setup()
    render(<TenantSelectionPage />)

    await waitFor(() => expect(supportAccessApi.list).toHaveBeenCalled())
    await user.click(await screen.findByRole('button', { name: /new tenant|create/i }))
    const [name] = screen.getAllByRole('textbox')
    await user.type(name, 'Fresh')
    const submit = screen.getAllByRole('button', { name: /create/i }).at(-1)!
    await user.click(submit)

    expect(await screen.findByLabelText('Reason')).toBeInTheDocument()
    expect(useTenantStore.getState().selectedTenant).toBeNull()
  })
})

describe('turning a tenant off or on from the list', () => {
  it('lets an operator’s account turn a tenant off without support access, after confirming', async () => {
    vi.spyOn(consoleApi, 'me').mockResolvedValue(answer(me({})))
    vi.spyOn(supportAccessApi, 'list').mockResolvedValue(answer({ support_access: [] }))
    const start = vi.spyOn(supportAccessApi, 'start')
    const update = vi.spyOn(tenantsApi, 'update').mockResolvedValue(answer({ ...(tenant as object), active: false }))
    const user = userEvent.setup()
    render(<TenantSelectionPage />)

    await user.click(await screen.findByRole('button', { name: 'Turn off Acme' }))
    expect(update).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Turn off' }))

    await waitFor(() => expect(update).toHaveBeenCalledWith('t1', { active: false }))
    expect(start).not.toHaveBeenCalled()
    expect(useTenantStore.getState().selectedTenant).toBeNull()
  })

  it('turns an inactive tenant on at once', async () => {
    vi.spyOn(tenantsApi, 'list').mockResolvedValue(answer([{ ...(tenant as object), active: false }]))
    vi.spyOn(consoleApi, 'me').mockResolvedValue(answer(me({ actor_type: 'api_key' })))
    const update = vi.spyOn(tenantsApi, 'update').mockResolvedValue(answer(tenant))
    const user = userEvent.setup()
    render(<TenantSelectionPage />)

    await user.click(await screen.findByRole('button', { name: 'Turn on Acme' }))
    await waitFor(() => expect(update).toHaveBeenCalledWith('t1', { active: true }))
  })

  it('offers it only to the platform — not to a tenant’s own administrator', async () => {
    vi.spyOn(consoleApi, 'me').mockResolvedValue(answer(me({ operator: false, memberships: [{ tenant_id: 't1', role: 'owner' }] })))
    render(<TenantSelectionPage />)

    await screen.findByText('Acme')
    await waitFor(() => expect(consoleApi.me).toHaveBeenCalled())
    expect(screen.queryByRole('button', { name: 'Turn off Acme' })).toBeNull()
  })
})
