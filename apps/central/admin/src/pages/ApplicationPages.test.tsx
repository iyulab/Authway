import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { Toaster } from 'react-hot-toast'
import { applicationsApi, clientsApi, groupsApi, usersApi } from '@/lib/api'
import { useTenantStore } from '@/stores/tenant'
import ApplicationPage from './ApplicationPage'
import ApplicationsPage from './ApplicationsPage'

const answer = <T,>(data: T) => ({ data }) as never
const refusal = (status: number, code: string, field?: string) => Promise.reject({ response: { status, data: { code, field } } })
const at = '2026-01-02T00:00:00Z'
const shop = { id: 'a1', name: 'Orders', description: '', audience: [], client_count: 1, role_count: 1, created_at: at, updated_at: at }
const editor = { key: 'editor', name: 'Editor', permissions: [{ resource: 'order', action: 'approve', when: { mfa: true, max_age: 600 } }] }

const show = (path: string) =>
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Toaster />
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route path="/applications" element={<ApplicationsPage />} />
          <Route path="/applications/:applicationId" element={<ApplicationPage />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ selectedTenant: { id: 't1', name: 'Tenant', slug: 'tenant', active: true } as never })
  vi.spyOn(applicationsApi, 'get').mockResolvedValue(answer(shop))
  vi.spyOn(applicationsApi, 'roles').mockResolvedValue(answer({ roles: [editor] }))
  vi.spyOn(applicationsApi, 'clients').mockResolvedValue(answer({ clients: [{ id: 'c1', client_id: 'orders-web', name: 'Orders web' }] }))
  vi.spyOn(applicationsApi, 'assignments').mockResolvedValue(answer({ assignments: [], total: 0 }))
  vi.spyOn(clientsApi, 'list').mockResolvedValue(
    answer({ clients: [{ id: 'c1', name: 'Orders web' }, { id: 'c2', name: 'Orders server' }], total: 2 }),
  )
})

describe('applications', () => {
  it('adds the first one, and says a refusal at the field it is about', async () => {
    const user = userEvent.setup()
    vi.spyOn(applicationsApi, 'list').mockResolvedValue(answer({ applications: [], total: 0 }))
    const create = vi
      .spyOn(applicationsApi, 'create')
      .mockImplementationOnce(() => refusal(409, 'audience_taken', 'audience') as never)
      .mockResolvedValue(answer(shop))
    show('/applications')
    await user.click(await screen.findByRole('button', { name: 'Add application' }))
    await user.type(screen.getByLabelText(/^Name/), ' Orders ')
    await user.type(screen.getByLabelText(/servers/), 'https://a.example{Enter}{Enter} https://a.example ')
    await user.click(screen.getByRole('button', { name: 'Add' }))
    expect(await screen.findByText('This server already belongs to another application.')).toBeInTheDocument()
    expect(create).toHaveBeenCalledWith({ name: 'Orders', description: '', audience: ['https://a.example'] })
    await user.click(screen.getByRole('button', { name: 'Add' }))
    expect(await screen.findByRole('heading', { name: 'Orders' })).toBeInTheDocument()
  })
})

describe('an application', () => {
  it('gives a role to a group, and not twice to a person who has it', async () => {
    const user = userEvent.setup()
    const has = [{ id: 'a1', name: 'Orders', roles: [{ key: 'editor', name: 'Editor', direct: true, groups: [] }] }]
    vi.spyOn(usersApi, 'search').mockResolvedValue(answer({ users: [{ id: 'u1', name: 'Mina', email: 'mina@example.com' }], total: 1 }))
    vi.spyOn(usersApi, 'roles').mockResolvedValue(answer({ applications: has }))
    vi.spyOn(groupsApi, 'list').mockResolvedValue(answer({ groups: [{ id: 'g1', name: 'Minis' }], total: 1 }))
    vi.spyOn(groupsApi, 'roles').mockResolvedValue(answer({ applications: [] }))
    const give = vi.spyOn(applicationsApi, 'give').mockResolvedValue(answer(undefined))
    show('/applications/a1')
    expect(await screen.findByText(/second factor, signed in within 10 min/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Give the role Editor' }))
    await user.type(screen.getByRole('combobox', { name: /Find by name/ }), 'min')
    const mina = await screen.findByRole('option', { name: /Mina/ })
    expect(mina).toHaveAttribute('aria-disabled', 'true')
    await user.click(mina)
    expect(give).not.toHaveBeenCalled()
    await user.click(screen.getByRole('option', { name: /Group.*Minis/ }))
    expect(give).toHaveBeenCalledWith('a1', 'editor', 'group', 'g1')
    expect(await screen.findByText('Gave Minis the role Editor')).toBeInTheDocument()
  })

  it('takes a role away and gives it back', async () => {
    const user = userEvent.setup()
    vi.spyOn(applicationsApi, 'assignments').mockResolvedValue(
      answer({ assignments: [{ role: 'editor', user: { id: 'u1', name: 'Mina', email: 'mina@example.com' }, assigned_at: at }], total: 1 }),
    )
    const take = vi.spyOn(applicationsApi, 'take').mockResolvedValue(answer(undefined))
    const give = vi.spyOn(applicationsApi, 'give').mockResolvedValue(answer(undefined))
    show('/applications/a1')
    await user.click(await screen.findByRole('button', { name: 'Take the role Editor from Mina' }))
    expect(take).toHaveBeenCalledWith('a1', 'editor', 'user', 'u1')
    await user.click(await screen.findByRole('button', { name: 'Undo' }))
    await waitFor(() => expect(give).toHaveBeenCalledWith('a1', 'editor', 'user', 'u1'))
  })

  it('lets people managers add to a group that has a role, and gives it back so', async () => {
    const user = userEvent.setup()
    vi.spyOn(applicationsApi, 'assignments').mockResolvedValue(
      answer({
        assignments: [
          { role: 'editor', group: { id: 'g1', name: 'Minis' }, managers_may_add: false, assigned_at: at },
          { role: 'editor', group: { id: 'g2', name: 'Crew' }, managers_may_add: true, assigned_at: at },
          { role: 'editor', user: { id: 'u1', name: 'Mina' }, assigned_at: at },
        ],
        total: 3,
      }),
    )
    const letManagers = vi.spyOn(applicationsApi, 'letManagersAdd').mockResolvedValue(answer(undefined))
    vi.spyOn(applicationsApi, 'take').mockResolvedValue(answer(undefined))
    show('/applications/a1')
    const box = await screen.findByRole('checkbox', { name: /^Minis: people managers/ })
    expect(box).not.toBeChecked()
    expect(screen.getAllByRole('checkbox')).toHaveLength(2)
    expect(screen.getByText(/themselves included/)).toBeInTheDocument()
    await user.click(box)
    expect(letManagers).toHaveBeenLastCalledWith('a1', 'editor', 'g1', true)
    await waitFor(() => expect(screen.getByRole('checkbox', { name: /^Crew/ })).toBeEnabled())
    await user.click(screen.getByRole('checkbox', { name: /^Crew/ }))
    expect(letManagers).toHaveBeenLastCalledWith('a1', 'editor', 'g2', false)
    await user.click(screen.getByRole('button', { name: 'Take the role Editor from Crew' }))
    await user.click(await screen.findByRole('button', { name: 'Undo' }))
    await waitFor(() => expect(letManagers).toHaveBeenLastCalledWith('a1', 'editor', 'g2', true))
  })

  it('shows how to declare roles while it has none, and links a client that is not its own yet', async () => {
    const user = userEvent.setup()
    vi.spyOn(applicationsApi, 'roles').mockResolvedValue(answer({ roles: [] }))
    const link = vi.spyOn(applicationsApi, 'link').mockResolvedValue(answer(undefined))
    show('/applications/a1')
    expect(await screen.findByText(/api\/v1\/application\/roles/)).toBeInTheDocument()
    const choose = await screen.findByRole('combobox', { name: 'Choose a client' })
    await within(choose).findByRole('option', { name: 'Orders server' })
    await screen.findByRole('button', { name: 'Unlink Orders web' })
    expect(within(choose).queryByRole('option', { name: 'Orders web' })).not.toBeInTheDocument()
    await user.selectOptions(choose, 'c2')
    await user.click(screen.getByRole('button', { name: 'Link client' }))
    expect(link).toHaveBeenCalledWith('a1', 'c2')
  })

  it('says one that is gone is gone', async () => {
    vi.spyOn(applicationsApi, 'get').mockImplementation(() => refusal(404, 'not_found') as never)
    show('/applications/a1')
    expect(await screen.findByText(/may have been deleted/)).toBeInTheDocument()
  })
})
