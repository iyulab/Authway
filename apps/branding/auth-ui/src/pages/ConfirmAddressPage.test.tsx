import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw/http'
import { render } from '../test/utils'
import i18n from '../i18n'
import ConfirmAddressPage from './ConfirmAddressPage'
import { server } from '../test/mocks/server'

const mockSearchParams = new URLSearchParams()
vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router')
  return { ...actual, useSearchParams: () => [mockSearchParams] }
})

const mockStart = vi.fn()
vi.mock('../utils/loginFlow', async () => {
  const actual = await vi.importActual<typeof import('../utils/loginFlow')>('../utils/loginFlow')
  return { ...actual, startSocialSignIn: (...args: unknown[]) => mockStart(...args) }
})

const answers = (status: number, body: Record<string, unknown>) =>
  server.use(http.post('http://localhost:8080/api/v1/login-flows/flow-1/address-proof', () => HttpResponse.json(body, { status })))

describe('ConfirmAddressPage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    i18n.changeLanguage('en')
    mockSearchParams.set('flow', 'flow-1')
    mockSearchParams.set('provider', 'google')
  })

  it('mails the link, then continues the same sign-in with the provider', async () => {
    answers(200, { next: 'email_sent', mail: 'verification' })
    render(<ConfirmAddressPage />)
    expect(screen.queryByRole('button', { name: /google/i })).toBeNull()

    await userEvent.click(screen.getByRole('button', { name: 'Send the link' }))
    expect(await screen.findByRole('status')).toHaveTextContent('confirms it')

    await userEvent.click(screen.getByRole('button', { name: /google/i }))
    expect(mockStart).toHaveBeenCalledWith('flow-1', 'google')
  })

  it('says a new password is needed when the account already had one', async () => {
    answers(200, { next: 'email_sent', mail: 'password_reset' })
    render(<ConfirmAddressPage />)
    await userEvent.click(screen.getByRole('button', { name: 'Send the link' }))
    expect(await screen.findByRole('status')).toHaveTextContent('new password')
  })

  it('goes straight on when the address was confirmed meanwhile', async () => {
    answers(200, { next: 'form' })
    render(<ConfirmAddressPage />)
    await userEvent.click(screen.getByRole('button', { name: 'Send the link' }))
    expect(await screen.findByRole('button', { name: /google/i })).toBeEnabled()
  })

  it('offers nothing once the sign-in has ended', async () => {
    answers(410, { code: 'flow_expired' })
    render(<ConfirmAddressPage />)
    await userEvent.click(screen.getByRole('button', { name: 'Send the link' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Start again from the application')
    expect(screen.queryByRole('button')).toBeNull()
  })

  it('keeps the button when the mail could not be sent', async () => {
    answers(429, { code: 'too_many_requests' })
    render(<ConfirmAddressPage />)
    await userEvent.click(screen.getByRole('button', { name: 'Send the link' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Try again later')
    expect(screen.getByRole('button', { name: 'Send the link' })).toBeEnabled()
  })

  it('does not take a provider it does not know from the address', () => {
    mockSearchParams.set('provider', 'elsewhere')
    render(<ConfirmAddressPage />)
    expect(screen.getByRole('alert')).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })
})
