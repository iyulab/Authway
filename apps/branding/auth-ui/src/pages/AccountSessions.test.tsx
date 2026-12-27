import { describe, it, expect, vi, beforeEach } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { render } from '../test/utils'
import i18n from '../i18n'
import AccountSessions from './AccountSessions'

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

describe('AccountSessions', () => {
  const user = userEvent.setup()
  beforeEach(() => {
    i18n.changeLanguage('en')
  })

  it('ends every session once the person confirms, and leaves the screen', async () => {
    const call = vi.fn(async () => json(200, { success: true, message: 'ok' }))
    const left = vi.fn()
    render(<AccountSessions call={call} onSignedOut={left} />)

    await user.click(screen.getByRole('button', { name: 'Sign out everywhere' }))
    expect(call).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Yes, sign out everywhere' }))
    expect(call).toHaveBeenCalledWith('/api/v1/logout', { method: 'POST' })
    expect(left).toHaveBeenCalledOnce()
  })

  it('ends nothing when the person changes their mind', async () => {
    const call = vi.fn()
    render(<AccountSessions call={call} onSignedOut={vi.fn()} />)

    await user.click(screen.getByRole('button', { name: 'Sign out everywhere' }))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(screen.getByRole('button', { name: 'Sign out everywhere' })).toBeInTheDocument()
    expect(call).not.toHaveBeenCalled()
  })

  it('stays, and says so, when the sessions could not be ended', async () => {
    const call = vi.fn(async () => json(500, { code: 'internal_server_error', detail: 'x' }))
    const left = vi.fn()
    render(<AccountSessions call={call} onSignedOut={left} />)

    await user.click(screen.getByRole('button', { name: 'Sign out everywhere' }))
    await user.click(screen.getByRole('button', { name: 'Yes, sign out everywhere' }))
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(left).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Yes, sign out everywhere' })).toBeEnabled()
  })
})
