import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw/http'
import { render } from '../test/utils'
import i18n from '../i18n'
import ApprovalAwaitedPage from './ApprovalAwaitedPage'
import { nextScreen } from '../utils/loginFlow'
import { server } from '../test/mocks/server'

const mockSearchParams = new URLSearchParams()
vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router')
  return { ...actual, useSearchParams: () => [mockSearchParams] }
})

const mockFollow = vi.fn()
vi.mock('../utils/loginFlow', async () => {
  const actual = await vi.importActual<typeof import('../utils/loginFlow')>('../utils/loginFlow')
  return { ...actual, followRedirect: (...args: unknown[]) => mockFollow(...args) }
})

const answers = (status: number, body: Record<string, unknown>) =>
  server.use(http.post('http://localhost:8080/api/v1/login-flows/flow-1/approval-awaited', () => HttpResponse.json(body, { status })))

describe('ApprovalAwaitedPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    i18n.changeLanguage('en')
    mockSearchParams.set('flow', 'flow-1')
  })

  it('is where a proved address that has to be approved leads', () => {
    expect(nextScreen({ next: 'approval_awaited', flow: 'flow-1' })).toBe('/approval-awaited?flow=flow-1')
  })

  it('says what happens next, and goes back to the application', async () => {
    answers(200, { next: 'redirect', redirect_to: 'https://app.example/callback?error=access_denied' })
    render(<ApprovalAwaitedPage />)
    expect(screen.getByRole('heading')).toHaveTextContent('Waiting for approval')
    await userEvent.click(screen.getByRole('button', { name: 'Back to the application' }))
    await waitFor(() => expect(mockFollow).toHaveBeenCalledWith('https://app.example/callback?error=access_denied'))
  })

  it('keeps saying it once the sign-in has ended', async () => {
    answers(410, { code: 'flow_expired', detail: 'This sign-in has ended.' })
    render(<ApprovalAwaitedPage />)
    await userEvent.click(screen.getByRole('button', { name: 'Back to the application' }))
    expect(await screen.findByRole('alert')).toBeInTheDocument()
    expect(screen.getByRole('heading')).toHaveTextContent('Waiting for approval')
  })
})
