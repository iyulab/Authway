import { describe, it, expect, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@/test/utils'
import toast from 'react-hot-toast'
import LoginDomainsSection from './LoginDomainsSection'
import { ClientForm } from '@/components/clients/ClientForm'
import { capabilitiesApi, loginDomainsApi, type Client, type LoginDomain } from '@/lib/api'
import { useTenantStore } from '@/stores/tenant'
import { inLanguage } from '@/test/language'

inLanguage('ko')

// A tenant registers a host, is shown the record that proves it, proves it,
// and then a client can choose it.

const answer = <T,>(data: T) => ({ data }) as never

const waiting: LoginDomain = {
  host: 'login.example.com',
  proved: false,
  proved_at: null,
  checked_at: null,
  record_name: '_authway-challenge.login.example.com',
  record_type: 'TXT',
  record_value: 'challenge-value',
  created_at: '2026-12-15T00:00:00Z',
}

beforeEach(() => {
  vi.restoreAllMocks()
  useTenantStore.setState({ selectedTenant: { id: 't1', name: 'Tenant', slug: 'tenant', active: true } as never })
})

describe('login domains', () => {
  it('shows the CNAME of a proved host this deployment serves, until it is served', async () => {
    const proved = { ...waiting, proved: true }
    vi.spyOn(loginDomainsApi, 'list').mockResolvedValue(
      answer({
        login_domains: [
          { ...proved, hosting: { status: 'pending', target: 'screens.example.net', message: 'CNAME record not set' } },
          { ...proved, host: 'ready.example.com', hosting: { status: 'active', target: 'screens.example.net' } },
          { ...proved, host: 'own.example.com', hosting: { status: 'elsewhere', target: 'screens.example.net' } },
        ],
      })
    )
    render(<LoginDomainsSection tenantId="t1" />)

    expect(await screen.findAllByText('screens.example.net')).toHaveLength(1)
    expect(screen.getByText('호스팅의 답: CNAME record not set')).toBeInTheDocument()
    expect(screen.getByText('이 호스트에서 로그인 화면이 열립니다.')).toBeInTheDocument()
    expect(screen.getByText(/이미 로그인 화면이 열립니다.*더 할 일은 없습니다/)).toBeInTheDocument()
  })

  it('registers a host and shows the TXT record that proves it', async () => {
    const user = userEvent.setup()
    const list = vi.spyOn(loginDomainsApi, 'list').mockResolvedValueOnce(answer({ login_domains: [] }))
    const add = vi.spyOn(loginDomainsApi, 'add').mockResolvedValue(answer(waiting))
    render(<LoginDomainsSection tenantId="t1" />)

    expect(await screen.findByText('등록한 호스트가 없습니다.')).toBeInTheDocument()
    list.mockResolvedValue(answer({ login_domains: [waiting] }))
    await user.type(screen.getByLabelText('호스트'), ' Login.Example.com ')
    await user.click(screen.getByRole('button', { name: '등록' }))

    expect(add).toHaveBeenCalledWith('t1', 'login.example.com')
    expect(await screen.findByText('_authway-challenge.login.example.com')).toBeInTheDocument()
    expect(screen.getByText('challenge-value')).toBeInTheDocument()
    expect(screen.getByText('증명 대기')).toBeInTheDocument()
  })

  it('says why a host was not proved, and shows a proved one without its record', async () => {
    const user = userEvent.setup()
    const error = vi.spyOn(toast, 'error')
    const list = vi.spyOn(loginDomainsApi, 'list').mockResolvedValue(answer({ login_domains: [waiting] }))
    const verify = vi
      .spyOn(loginDomainsApi, 'verify')
      .mockRejectedValueOnce({ response: { status: 409, data: { code: 'not_proved', detail: 'The TXT record was not found' } } })
      .mockResolvedValueOnce(answer({ ...waiting, proved: true }))
    render(<LoginDomainsSection tenantId="t1" />)

    await user.click(await screen.findByRole('button', { name: '증명 확인' }))
    await waitFor(() => expect(error).toHaveBeenCalledWith(expect.stringContaining('TXT 레코드에서 값을 찾지 못했습니다')))

    list.mockResolvedValue(answer({ login_domains: [{ ...waiting, proved: true }] }))
    await user.click(screen.getByRole('button', { name: '증명 확인' }))
    expect(await screen.findByText('증명됨')).toBeInTheDocument()
    expect(verify).toHaveBeenLastCalledWith('t1', 'login.example.com')
    expect(screen.queryByText('challenge-value')).not.toBeInTheDocument()
  })

  it('removes a host after asking', async () => {
    const user = userEvent.setup()
    vi.spyOn(loginDomainsApi, 'list').mockResolvedValue(answer({ login_domains: [waiting] }))
    const remove = vi.spyOn(loginDomainsApi, 'remove').mockResolvedValue(answer(undefined))
    render(<LoginDomainsSection tenantId="t1" />)

    await user.click(await screen.findByRole('button', { name: '삭제' }))
    expect(remove).not.toHaveBeenCalled()
    // The dialog's own button, after the row's.
    await waitFor(() => expect(screen.getAllByRole('button', { name: '삭제' }).length).toBeGreaterThan(1))
    await user.click(screen.getAllByRole('button', { name: '삭제' }).at(-1)!)
    await waitFor(() => expect(remove).toHaveBeenCalledWith('t1', 'login.example.com'))
  })

  it('lets a client choose one of the tenant’s hosts, and offers nothing where the deployment has none', async () => {
    const user = userEvent.setup()
    const caps = vi.spyOn(capabilitiesApi, 'get').mockResolvedValue(answer({ providers: [], magic_link: false, passkeys: true, login_domains: true }))
    vi.spyOn(loginDomainsApi, 'list').mockResolvedValue(answer({ login_domains: [{ ...waiting, proved: true }, { ...waiting, host: 'other.example.com' }] }))
    const onSubmit = vi.fn()
    // A machine client, so the form asks for no redirect address.
    const machine = { name: 'Worker', grant_types: ['client_credentials'], scopes: ['openid'], public: false, redirect_uris: [] } as unknown as Client
    const { unmount } = render(<ClientForm initialData={machine} onSubmit={onSubmit} onCancel={() => {}} submitLabel="Save" />)

    const select = await screen.findByLabelText('로그인 도메인')
    expect(within(select).getByRole('option', { name: /other\.example\.com \(증명 대기/ })).toBeInTheDocument()
    await user.selectOptions(select, 'login.example.com')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(onSubmit).toHaveBeenCalled())
    expect(onSubmit.mock.calls[0][0]).toMatchObject({ login_domain: 'login.example.com' })
    unmount()

    caps.mockResolvedValue(answer({ providers: [], magic_link: false, passkeys: true, login_domains: false }))
    render(<ClientForm onSubmit={onSubmit} onCancel={() => {}} submitLabel="Save" />)
    await screen.findByRole('button', { name: 'Save' })
    expect(screen.queryByLabelText('로그인 도메인')).not.toBeInTheDocument()
  })
})
