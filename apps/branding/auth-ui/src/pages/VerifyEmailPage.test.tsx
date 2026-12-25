import { beforeEach, describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { I18nextProvider } from 'react-i18next'
import { http, HttpResponse } from 'msw/http'
import i18n from '../i18n'
import VerifyEmailPage from './VerifyEmailPage'
import ResetPasswordPage from './ResetPasswordPage'
import { server } from '../test/mocks/server'

const open = (query = 'token=mailed') =>
  render(
    <I18nextProvider i18n={i18n}>
      <MemoryRouter initialEntries={[`/verify-email?${query}`]}>
        <Routes>
          <Route path="/verify-email" element={<VerifyEmailPage />} />
          <Route path="/reset-password" element={<ResetPasswordPage />} />
        </Routes>
      </MemoryRouter>
    </I18nextProvider>
  )

const answers = (status: number, body: Record<string, unknown>) =>
  server.use(http.get('http://localhost:8080/api/v1/email/verify', () => HttpResponse.json(body, { status })))

describe('VerifyEmailPage', () => {
  beforeEach(() => {
    i18n.changeLanguage('en')
  })

  it('says the address is confirmed', async () => {
    answers(200, { message: 'ok' })
    open()
    expect(await screen.findByText(i18n.t('auth:verifyEmail.success.message'))).toBeInTheDocument()
  })

  it('has a new password chosen when the account was used before its address was confirmed', async () => {
    answers(409, { code: 'password_reset_required', status: 409, title: 'Conflict', reset_token: 'chooses-a-password' })
    let checked: string | null = null
    server.use(
      http.get('http://localhost:8080/api/v1/email/verify-reset-token', ({ request }) => {
        checked = new URL(request.url).searchParams.get('token')
        return HttpResponse.json({ valid: true, password_min_length: 8 })
      })
    )
    open()
    expect(await screen.findByText(i18n.t('password:reset.firstProof'))).toBeInTheDocument()
    expect(checked).toBe('chooses-a-password')
  })

  it.each([
    ['token=old&client_id=app%261', '/resend-verification?client_id=app%261'],
    ['token=old', '/resend-verification'],
  ])('asks for another link from the application the first was asked from (%s)', async (query, to) => {
    answers(400, { code: 'token_expired', status: 400, title: 'Bad Request' })
    open(query)
    expect(await screen.findByRole('link', { name: i18n.t('auth:verifyEmail.resendButton') })).toHaveAttribute('href', to)
  })
})
