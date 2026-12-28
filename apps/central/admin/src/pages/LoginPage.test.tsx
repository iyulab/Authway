import { describe, it, expect, beforeEach, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { http, HttpResponse } from 'msw/http'
import { server } from '@/test/mocks/server'
import LoginPage from './LoginPage'
import { inLanguage } from '@/test/language'

inLanguage('ko')

const { signInWithAccount } = vi.hoisted(() => ({ signInWithAccount: vi.fn() }))
vi.mock('../lib/consoleSignIn', async (actual) => ({
  ...(await actual<typeof import('../lib/consoleSignIn')>()),
  signInWithAccount,
}))

const entryAt = 'http://localhost:8080/api/v1/console/entry'
const entry = {
  client_id: 'console-client',
  redirect_uri: 'http://localhost:3000/callback',
  scope: 'openid email profile',
  audience: 'urn:authway:console',
}

const show = () =>
  render(
    <MemoryRouter>
      <LoginPage />
    </MemoryRouter>,
  )

beforeEach(() => signInWithAccount.mockReset())

describe('LoginPage', () => {
  it('offers the console account sign-in when the deployment has one', async () => {
    server.use(http.get(entryAt, () => HttpResponse.json(entry)))
    show()
    const button = await screen.findByRole('button', { name: '콘솔 계정으로 로그인' })
    await userEvent.click(button)
    expect(signInWithAccount).toHaveBeenCalledWith(entry)
    expect(document.querySelector('input')).toBeNull()
  })

  it('says why nobody can sign in when the deployment has no console sign-in', async () => {
    server.use(http.get(entryAt, () => HttpResponse.json({ code: 'console_sign_in_unavailable' }, { status: 404 })))
    show()
    expect(await screen.findByText(/첫 운영자를 초대해야/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '콘솔 계정으로 로그인' })).not.toBeInTheDocument()
  })

  it('offers to ask again when Authway did not answer', async () => {
    server.use(http.get(entryAt, () => HttpResponse.json({}, { status: 502 })))
    show()
    const retry = await screen.findByRole('button', { name: '다시 시도' })
    server.use(http.get(entryAt, () => HttpResponse.json(entry)))
    await userEvent.click(retry)
    expect(await screen.findByRole('button', { name: '콘솔 계정으로 로그인' })).toBeEnabled()
  })
})
