import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import AuditLogsPage from './AuditLogsPage'
import { usersApi } from '@/lib/api'
import { auditLogsApi } from '@/lib/features-api'
import { useTenantStore } from '@/stores/tenant'

const answer = <T,>(data: T) => ({ data }) as never
const entry = (id: string, more: object) => ({
  id, tenant_id: 't1', actor_id: null, actor_type: 'anonymous', action: 'user.login_failed', severity: 'warning', resource_type: 'user', resource_id: 'u1', success: false, created_at: '2026-12-27T00:00:00Z', ...more,
})

const show = (at: string) =>
  render(
    <MemoryRouter initialEntries={[at]}>
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <AuditLogsPage />
      </QueryClientProvider>
    </MemoryRouter>,
  )

describe('the audit log', () => {
  const summary = { total_24h: 1, total_7d: 1, total_30d: 1, security_events: 1, failed_operations: 1 }
  beforeEach(() => {
    vi.restoreAllMocks()
    useTenantStore.setState({ selectedTenant: { id: 't1', name: 'Tenant', slug: 'tenant', active: true } as never })
    vi.spyOn(auditLogsApi, 'actions').mockResolvedValue(answer({ actions: [], severities: [] }))
    vi.spyOn(auditLogsApi, 'summary').mockResolvedValue(answer({ summary }))
  })

  it('names the account an entry is about, and shows that account’s entries alone', async () => {
    const user = userEvent.setup()
    const list = vi.spyOn(auditLogsApi, 'list').mockResolvedValue(
      answer({ logs: [entry('e1', { resource_email: 'pat@example.com' }), entry('e2', { resource_id: 'gone' })], total: 45, limit: 20, offset: 0 }),
    )
    vi.spyOn(usersApi, 'get').mockResolvedValue(answer({ user: { id: 'u1', email: 'pat@example.com' } }))
    show('/audit-logs')

    expect(await screen.findByText('gone')).toBeInTheDocument()
    // Nobody proved who they were: not the system's doing.
    expect(screen.getAllByText('Not identified')).toHaveLength(2)
    expect(screen.getByText('Last 7 days')).toBeInTheDocument()
    await user.click(screen.getAllByRole('button', { name: /next/i })[0])
    await waitFor(() => expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ user_id: undefined, offset: 20 })))

    await user.click(screen.getByRole('link', { name: 'pat@example.com' }))
    await waitFor(() => expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ user_id: 'u1', offset: 0 })))
    expect(await screen.findByText(/Showing only what/)).toHaveTextContent('pat@example.com')
    // The counts are the whole tenant's.
    expect(screen.queryByText('Last 7 days')).not.toBeInTheDocument()

    await user.click(screen.getByRole('link', { name: 'Show all' }))
    await waitFor(() => expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ user_id: undefined })))
  })

  it('shows the entries of a deleted account by its id', async () => {
    vi.spyOn(auditLogsApi, 'list').mockResolvedValue(answer({ logs: [], total: 0, limit: 20, offset: 0 }))
    vi.spyOn(usersApi, 'get').mockRejectedValue(new Error('404'))
    show('/audit-logs?user=gone')
    expect(await screen.findByText(/Showing only what/)).toHaveTextContent('gone')
  })
})
