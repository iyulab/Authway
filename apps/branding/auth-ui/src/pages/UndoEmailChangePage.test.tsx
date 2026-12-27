import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw/http'
import { render } from '../test/utils'
import i18n from '../i18n'
import UndoEmailChangePage from './UndoEmailChangePage'
import { server } from '../test/mocks/server'

const mockSearchParams = new URLSearchParams()
vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router')
  return { ...actual, useSearchParams: () => [mockSearchParams] }
})

describe('UndoEmailChangePage', () => {
  let sent: unknown[]
  const answers = (status: number, body: Record<string, unknown>) =>
    server.use(
      http.post('http://localhost:8080/api/v1/email-changes/undo', async ({ request }) => {
        sent.push(await request.json())
        return HttpResponse.json(body, { status })
      }),
    )
  const takeBack = () => userEvent.click(screen.getByRole('button', { name: 'Take it back' }))

  beforeEach(() => {
    sent = []
    i18n.changeLanguage('en')
    mockSearchParams.set('token', 'token-1')
  })

  it('changes nothing until the person says so, then tells them to set a password', async () => {
    answers(200, { email: 'old@example.com', reset_mailed: true, sessions_ended: 'all' })
    render(<UndoEmailChangePage />)
    expect(screen.getByText(/its password stops working/)).toBeInTheDocument()
    expect(sent).toEqual([])

    await takeBack()
    expect(await screen.findByRole('status')).toHaveTextContent('has the address old@example.com again')
    expect(screen.getByRole('status')).toHaveTextContent('Set a new password with the link in it')
    expect(sent).toEqual([{ token: 'token-1' }])
  })

  it('says where to ask for a password when the mail for it did not go, and what to do about sessions that may go on', async () => {
    answers(200, { email: 'old@example.com', reset_mailed: false, sessions_ended: 'none' })
    render(<UndoEmailChangePage />)
    await takeBack()
    expect(await screen.findByRole('status')).toHaveTextContent('Forgot password?')
    expect(screen.getByRole('status')).toHaveTextContent('sign out everywhere')
  })

  it('says a link that no longer works, and offers no button', async () => {
    answers(400, { code: 'invalid_token', detail: 'x' })
    render(<UndoEmailChangePage />)
    await takeBack()
    expect(await screen.findByRole('alert')).toHaveTextContent('does not work any more')
    expect(screen.queryByRole('button', { name: 'Take it back' })).toBeNull()
  })

  it('can be tried again when the server failed', async () => {
    answers(500, { code: 'internal_error', detail: 'x' })
    render(<UndoEmailChangePage />)
    await takeBack()
    expect(await screen.findByRole('alert')).toHaveTextContent('could not be undone')
    expect(screen.getByRole('button', { name: 'Take it back' })).toBeEnabled()
  })

  it('has nothing to undo without a token', () => {
    mockSearchParams.delete('token')
    render(<UndoEmailChangePage />)
    expect(screen.getByRole('alert')).toHaveTextContent('does not work any more')
  })
})
