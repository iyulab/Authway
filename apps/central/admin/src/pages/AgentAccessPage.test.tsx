import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@/test/utils'
import AgentAccessPage from './AgentAccessPage'
import { agentAccessApi, api, consoleApi, tenantsApi } from '@/lib/api'
import { keepRequest, takeRequest } from '@/lib/agentAccess'

const answer = <T,>(data: T) => ({ data }) as never
const request = {
  id: 'r1',
  name: 'Build helper',
  user_code: 'BCDF-GHJK',
  permissions: ['agent.accounts', 'agent.clients:all'],
  days: 30,
  status: 'waiting',
  created_at: '2026-12-25T00:00:00Z',
  expires_at: '2026-12-25T00:10:00Z',
}

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(agentAccessApi, 'get').mockResolvedValue(answer(request))
  vi.spyOn(consoleApi, 'me').mockResolvedValue(
    answer({ actor_type: 'console_user', operator: false, memberships: [{ tenant_id: 't1', role: 'owner' }, { tenant_id: 't2', role: 'admin' }] }),
  )
  vi.spyOn(tenantsApi, 'list').mockResolvedValue(
    answer([
      { id: 't1', name: 'Acme', slug: 'acme', active: true },
      { id: 't2', name: 'Borrowed', slug: 'borrowed', active: true },
    ]),
  )
})

describe('deciding on an agent’s request', () => {
  it('shows the code, offers only tenants the person owns, and approves what is left ticked', async () => {
    const approve = vi.spyOn(agentAccessApi, 'approve').mockResolvedValue(answer({ ...request, status: 'approved' }))
    const user = userEvent.setup()
    render(<AgentAccessPage requestId="r1" />)

    expect(await screen.findByTestId('user-code')).toHaveTextContent('BCDF-GHJK')
    expect(await screen.findByRole('option', { name: 'Acme' })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'Borrowed' })).not.toBeInTheDocument()
    const allow = screen.getByRole('button', { name: 'Allow' })
    expect(allow).toBeDisabled()

    await user.selectOptions(screen.getByLabelText('Tenant'), 't1')
    await user.click(screen.getByLabelText('Change every application'))
    const days = screen.getByLabelText('For how many days')
    await user.clear(days)
    await user.type(days, '31')
    expect(allow).toBeDisabled()
    await user.clear(days)
    await user.type(days, '7')
    await user.click(allow)

    await waitFor(() => expect(approve).toHaveBeenCalledWith('r1', { tenant_id: 't1', permissions: ['agent.accounts'], days: 7 }))
    expect(await screen.findByRole('status')).toHaveTextContent('go back to the agent')
  })

  it('approves in the tenant picked, whichever one the console has selected', async () => {
    const request = vi.spyOn(api, 'request').mockResolvedValue(answer({}))
    await agentAccessApi.approve('r1', { tenant_id: 't1', permissions: ['agent.accounts'], days: 7 })
    expect(request).toHaveBeenCalledWith(expect.objectContaining({ headers: { 'X-Tenant-ID': 't1' } }))
  })

  it('refuses without a tenant', async () => {
    const refuse = vi.spyOn(agentAccessApi, 'refuse').mockResolvedValue(answer({ ...request, status: 'refused' }))
    const user = userEvent.setup()
    render(<AgentAccessPage requestId="r1" />)
    await user.click(await screen.findByRole('button', { name: 'Refuse' }))
    await waitFor(() => expect(refuse).toHaveBeenCalledWith('r1'))
    expect(await screen.findByRole('status')).toHaveTextContent('gets nothing')
  })

  it('says so when the request is gone', async () => {
    vi.spyOn(agentAccessApi, 'get').mockRejectedValue(new Error('404'))
    render(<AgentAccessPage requestId="r1" />)
    expect(await screen.findByRole('alert')).toHaveTextContent('ask again')
  })

  it('keeps the request while the person signs in, once, and no other page', () => {
    const kept = new Map<string, string>()
    vi.stubGlobal('sessionStorage', {
      getItem: (key: string) => kept.get(key) ?? null,
      setItem: (key: string, value: string) => kept.set(key, value),
      removeItem: (key: string) => kept.delete(key),
    })
    keepRequest('/users')
    expect(takeRequest()).toBeNull()
    keepRequest('/agent-access/r1')
    expect(takeRequest()).toBe('/agent-access/r1')
    expect(takeRequest()).toBeNull()
  })
})
