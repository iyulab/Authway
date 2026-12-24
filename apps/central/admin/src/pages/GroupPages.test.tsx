import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { Toaster } from 'react-hot-toast'
import { groupsApi, usersApi } from '@/lib/api'
import { useTenantStore } from '@/stores/tenant'
import GroupPage from './GroupPage'
import GroupsPage from './GroupsPage'

const answer = <T,>(data: T) => ({ data }) as never
const refusal = (status: number, code: string) => Promise.reject({ response: { status, data: { code } } })
const at = '2026-01-02T00:00:00Z'
const team = { id: 'g1', name: 'Development', description: 'Makes the product', member_count: 1, created_at: at, updated_at: at }
const mina = { id: 'u1', name: 'Mina', email: 'mina@example.com' }
const jun = { id: 'u2', name: 'Jun', email: 'jun@example.com' }

const show = (path: string) => {
  render(
    <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
      <Toaster />
      <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/groups" element={<GroupsPage />} />
        <Route path="/groups/:groupId" element={<GroupPage />} />
      </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ selectedTenant: { id: 't1', name: 'Tenant', slug: 'tenant', active: true } as never })
  vi.spyOn(groupsApi, 'get').mockResolvedValue(answer(team))
})

describe('groups', () => {
  it('searches the whole list, not the page shown', async () => {
    const user = userEvent.setup()
    const list = vi.spyOn(groupsApi, 'list').mockImplementation(async (query) =>
      answer(query?.q ? { groups: [], total: 0 } : { groups: [team], total: 40 }),
    )
    show('/groups')
    expect(await screen.findByRole('link', { name: 'Development' })).toHaveAttribute('href', '/groups/g1')
    await user.type(screen.getByRole('searchbox', { name: 'Find a group by name' }), 'sales')
    expect(await screen.findByText('No group matches')).toBeInTheDocument()
    expect(list).toHaveBeenLastCalledWith({ q: 'sales', limit: 20, offset: 0 })
  })

  it('creates the first group, and says at the name when it is taken', async () => {
    const user = userEvent.setup()
    vi.spyOn(groupsApi, 'list').mockResolvedValue(answer({ groups: [], total: 0 }))
    vi.spyOn(groupsApi, 'members').mockResolvedValue(answer({ members: [], total: 0 }))
    const create = vi.spyOn(groupsApi, 'create').mockImplementationOnce(() => refusal(409, 'group_name_taken') as never).mockResolvedValue(answer(team))
    show('/groups')
    await user.click(await screen.findByRole('button', { name: 'Create group' }))
    await user.type(screen.getByLabelText(/^Name/), ' Development ')
    await user.click(screen.getByRole('button', { name: 'Create' }))
    expect(await screen.findByText('A group with this name already exists.')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Create' }))
    expect(create).toHaveBeenLastCalledWith({ name: 'Development', description: '' })
    expect(await screen.findByRole('heading', { name: 'Development' })).toBeInTheDocument()
  })
})

describe('a group', () => {
  it('finds a person to add, and does not offer one who is in it', async () => {
    const user = userEvent.setup()
    vi.spyOn(groupsApi, 'members').mockResolvedValue(answer({ members: [{ ...mina, added_at: at }], total: 1 }))
    const search = vi.spyOn(usersApi, 'search').mockResolvedValue(answer({ users: [mina, jun], total: 9 }))
    vi.spyOn(usersApi, 'groups').mockImplementation(async (id) => answer({ groups: id === 'u1' ? [team] : [] }))
    const add = vi.spyOn(groupsApi, 'add').mockResolvedValue(answer(undefined))
    show('/groups/g1')
    const find = await screen.findByRole('combobox', { name: /Find someone/ })
    await user.type(find, 'example')
    const found = await screen.findAllByRole('option')
    expect(search).toHaveBeenCalledWith({ text: 'example', limit: 8 })
    expect(found[0]).toHaveAttribute('aria-disabled', 'true')
    expect(within(found[0]).getByText('Already in')).toBeInTheDocument()
    expect(screen.getByText('7 more match. Type more to narrow them down.')).toBeInTheDocument()
    await user.click(found[0])
    expect(add).not.toHaveBeenCalled()
    await user.type(find, '{Enter}')
    expect(add).toHaveBeenCalledWith('g1', 'u2')
    expect(await screen.findByText('Added Jun')).toBeInTheDocument()
    expect(find).toHaveValue('')
  })

  it('removes a person and takes it back', async () => {
    const user = userEvent.setup()
    vi.spyOn(groupsApi, 'members').mockResolvedValue(answer({ members: [{ ...mina, suspended: true, added_at: at }], total: 1 }))
    const remove = vi.spyOn(groupsApi, 'remove').mockResolvedValue(answer(undefined))
    const add = vi.spyOn(groupsApi, 'add').mockResolvedValue(answer(undefined))
    show('/groups/g1')
    expect(await screen.findByText(/Suspended/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove Mina' }))
    expect(remove).toHaveBeenCalledWith('g1', 'u1')
    await user.click(await screen.findByRole('button', { name: 'Undo' }))
    await waitFor(() => expect(add).toHaveBeenCalledWith('g1', 'u1'))
  })

  it('says what deleting does before it does it', async () => {
    const user = userEvent.setup()
    vi.spyOn(groupsApi, 'list').mockResolvedValue(answer({ groups: [], total: 0 }))
    vi.spyOn(groupsApi, 'members').mockResolvedValue(answer({ members: [], total: 0 }))
    const drop = vi.spyOn(groupsApi, 'delete').mockResolvedValue(answer(undefined))
    show('/groups/g1')
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    expect(drop).not.toHaveBeenCalled()
    const asked = screen.getByRole('dialog', { name: 'Delete “Development”?' })
    await user.click(within(asked).getByRole('button', { name: 'Delete' }))
    expect(drop).toHaveBeenCalledWith('g1')
    expect(await screen.findByText('No groups yet')).toBeInTheDocument()
  })

  it('says a group that is gone is gone', async () => {
    vi.spyOn(groupsApi, 'get').mockImplementation(() => refusal(404, 'not_found') as never)
    show('/groups/g1')
    expect(await screen.findByText(/may have been deleted/)).toBeInTheDocument()
  })
})
