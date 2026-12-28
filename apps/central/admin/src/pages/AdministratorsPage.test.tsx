import { describe, it, expect, vi, beforeEach } from 'vitest'
import userEvent from '@testing-library/user-event'
import { render, screen, waitFor, within } from '@/test/utils'
import AdministratorsPage from './AdministratorsPage'
import { consoleApi, tenantsApi, type ConsoleMe } from '@/lib/api'
import type { ConsoleAdministrator } from '@/lib/contract'
import { inLanguage } from '@/test/language'

inLanguage('ko')

const answer = <T,>(data: T) => ({ data }) as never
const member = (id: string, over: Partial<ConsoleAdministrator> = {}): ConsoleAdministrator => ({
  id: `m-${id}`,
  user_id: id,
  tenant_id: 't1',
  role: 'admin',
  created_at: '2026-12-28T00:00:00Z',
  account: { email: `${id}@example.com`, name: '', active: true },
  ...over,
})
const operator = (id: string, active = true) =>
  member(id, { tenant_id: null, role: 'operator', account: { email: `${id}@example.com`, name: id, active } })
const invitation = { id: 'i1', email: 'new@example.com', console_role: 'owner', console_tenant_id: 't1', message: 'hello', expires_at: '2027-01-04T00:00:00Z' }

const show = (me: Partial<ConsoleMe>, memberships: ConsoleAdministrator[], open: object[] = []) => {
  vi.spyOn(consoleApi, 'me').mockResolvedValue(answer({ actor_type: 'console_user', operator: true, user_id: 'me', memberships: [], ...me }))
  vi.spyOn(consoleApi, 'memberships').mockResolvedValue(answer({ memberships }))
  const invitations = vi.spyOn(consoleApi, 'invitations').mockResolvedValue(answer({ invitations: open }))
  render(<AdministratorsPage />)
  return { invitations }
}
const section = (name: string) => screen.findByRole('region', { name })

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(tenantsApi, 'list').mockResolvedValue(
    answer([
      { id: 't1', name: 'Acme', slug: 'acme', active: true },
      { id: 't2', name: 'Blue', slug: 'blue', active: true },
      { id: 'sys', name: 'Console accounts', slug: 'console', active: true, is_system: true },
    ]),
  )
})

describe('who administers', () => {
  it('invites with a role, to a tenant or to all of them', async () => {
    const user = userEvent.setup()
    show({}, [operator('me')])
    const invite = vi.spyOn(consoleApi, 'invite').mockResolvedValue(answer({ invitation }))

    await user.click(await screen.findByRole('button', { name: '관리할 사람 초대' }))
    const dialog = await screen.findByRole('dialog')
    await waitFor(() => expect(within(dialog).getByRole('option', { name: 'Blue' })).toBeInTheDocument())
    expect(within(dialog).queryByRole('option', { name: 'Console accounts' })).not.toBeInTheDocument()
    await user.type(within(dialog).getByLabelText(/이메일/), 'new@example.com')
    await user.selectOptions(within(dialog).getByLabelText(/^테넌트/), 't2')
    await user.click(within(dialog).getByRole('button', { name: '초대 보내기' }))
    await waitFor(() => expect(invite).toHaveBeenCalledWith({ email: 'new@example.com', role: 'admin', tenant_id: 't2', message: '', locale: 'ko' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    await user.click(screen.getByRole('button', { name: '관리할 사람 초대' }))
    await user.selectOptions(await screen.findByLabelText('맡길 일'), 'operator')
    expect(within(screen.getByRole('dialog')).queryByLabelText(/^테넌트/)).not.toBeInTheDocument()
    await user.type(screen.getByLabelText(/이메일/), 'op@example.com')
    invite.mockRejectedValueOnce({ response: { status: 409, data: { code: 'account_not_eligible', field: 'email' } } })
    await user.click(screen.getByRole('button', { name: '초대 보내기' }))
    expect(await screen.findByText(/정지되었거나 프로그램이 쓰거나/)).toBeInTheDocument()
    expect(invite).toHaveBeenLastCalledWith(expect.objectContaining({ role: 'operator', tenant_id: undefined }))
  })

  it('sends an open invitation again and takes it back', async () => {
    const user = userEvent.setup()
    show({}, [operator('me')], [invitation])
    const resend = vi.spyOn(consoleApi, 'resendInvitation').mockResolvedValue(answer({ message: '' }))
    const revoke = vi.spyOn(consoleApi, 'revokeInvitation').mockResolvedValue(answer({ message: '' }))

    const open = await section('수락을 기다리는 초대')
    await waitFor(() => expect(within(open).getByText(/소유자 · Acme/)).toBeInTheDocument())
    await user.click(within(open).getByRole('button', { name: /다시 보내기/ }))
    expect(resend).toHaveBeenCalledWith('i1', 'ko')
    await user.click(within(open).getByRole('button', { name: /초대 취소/ }))
    expect(revoke).not.toHaveBeenCalled()
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '초대 취소' }))
    await waitFor(() => expect(revoke).toHaveBeenCalledWith('i1'))
  })

  it('changes a role, and takes one away after asking', async () => {
    const user = userEvent.setup()
    show({}, [operator('me'), operator('second'), member('mina')])
    const give = vi.spyOn(consoleApi, 'give').mockResolvedValue(answer({ membership: {} }))
    const remove = vi.spyOn(consoleApi, 'remove').mockResolvedValue(answer(undefined))

    const administrators = await section('테넌트 관리자')
    await user.selectOptions(await within(administrators).findByLabelText(/mina@example.com 님의 역할 \(Acme\)/), 'owner')
    expect(await screen.findByText(/다른 관리자를 정할 수 있게 됩니다/)).toBeInTheDocument()
    expect(give).not.toHaveBeenCalled()
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: '바꾸기' }))
    await waitFor(() => expect(give).toHaveBeenCalledWith({ user_id: 'mina', tenant_id: 't1', role: 'owner' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())

    await user.click(within(await section('운영자')).getByRole('button', { name: /^me 님/ }))
    expect(await screen.findByText(/지금 쓰고 있는 내 역할입니다/)).toBeInTheDocument()
    expect(remove).not.toHaveBeenCalled()
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: '거두기' }))
    await waitFor(() => expect(remove).toHaveBeenCalledWith('m-me'))
  })

  it('does not offer to take away the last operator in force', async () => {
    show({}, [operator('me'), operator('gone', false)])
    const operators = await section('운영자')
    expect(within(operators).getByText(/마지막 운영자는 거둘 수 없습니다/)).toBeInTheDocument()
    expect(within(operators).getByText('정지')).toBeInTheDocument()
    expect(within(operators).getAllByRole('button')).toHaveLength(1)
  })

  it('finds somebody among many', async () => {
    const user = userEvent.setup()
    show({}, Array.from({ length: 12 }, (_, i) => member(`person${i}`, i === 7 ? { tenant_id: 't2' } : {})))
    const administrators = await section('테넌트 관리자')
    await user.type(await within(administrators).findByRole('searchbox'), 'blue')
    expect(within(administrators).getAllByRole('listitem')).toHaveLength(1)
    await user.type(within(administrators).getByRole('searchbox'), 'zzz')
    expect(within(administrators).getByText('찾는 사람이 없습니다.')).toBeInTheDocument()
  })

  it('shows an owner the administrators of its tenants, and no invitations', async () => {
    const mine = member('me', { role: 'owner' })
    const { invitations } = show({ operator: false, memberships: [mine, member('me', { id: 'other', tenant_id: 't2' })] }, [
      mine,
      member('mina'),
      member('blue-admin', { tenant_id: 't2' }),
    ])
    const administrators = await section('테넌트 관리자')
    expect(within(administrators).getAllByRole('listitem')).toHaveLength(2)
    expect(within(administrators).queryByText('blue-admin@example.com')).not.toBeInTheDocument()
    expect(screen.queryByRole('region', { name: '운영자' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '관리할 사람 초대' })).not.toBeInTheDocument()
    expect(invitations).not.toHaveBeenCalled()
  })

  it('tells somebody who took away their own last role', async () => {
    const user = userEvent.setup()
    const mine = member('me', { role: 'owner' })
    show({ operator: false, memberships: [mine] }, [mine])
    vi.spyOn(consoleApi, 'remove').mockResolvedValue(answer(undefined))
    await user.click(within(await section('테넌트 관리자')).getByRole('button', { name: /거두기$/ }))
    vi.mocked(consoleApi.me).mockRejectedValue({ response: { status: 403, data: { code: 'no_console_access' } } })
    vi.mocked(consoleApi.memberships).mockRejectedValue({ response: { status: 403, data: { code: 'no_console_access' } } })
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: '거두기' }))
    expect(await screen.findByText(/이 계정이 맡은 일이 이제 없습니다/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '다시 시도' })).not.toBeInTheDocument()
  })

  it('says so when the list could not be read, and asks again', async () => {
    const user = userEvent.setup()
    show({}, [operator('me')])
    vi.mocked(consoleApi.memberships).mockRejectedValue(new Error('down'))
    await user.click(await screen.findByRole('button', { name: '다시 시도' }))
    vi.mocked(consoleApi.memberships).mockResolvedValue(answer({ memberships: [operator('me')] }))
    await user.click(await screen.findByRole('button', { name: '다시 시도' }))
    expect(await section('운영자')).toBeInTheDocument()
  })
})
