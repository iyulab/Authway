import { locationStandIn } from '../test/location'
import { describe, it, expect, vi, afterEach } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { render } from '../test/utils'
import MagicLinkPage from './MagicLinkPage'
import { server } from '../test/mocks/server'
import { http, HttpResponse } from 'msw/http'

const mockSearchParams = new URLSearchParams()
const mockNavigate = vi.fn()

vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router')
  return { ...actual, useSearchParams: () => [mockSearchParams], useNavigate: () => mockNavigate }
})

describe('MagicLinkPage', () => {
  const user = userEvent.setup()

  afterEach(() => {
    Array.from(mockSearchParams.keys()).forEach((k) => mockSearchParams.delete(k))
    mockNavigate.mockReset()
    vi.mocked(window.localStorage.getItem).mockReset()
    vi.mocked(window.localStorage.setItem).mockClear()
  })

  it('sends a sign-in link for the login flow', async () => {
    mockSearchParams.set('flow', 'flow-1=')
    let sent: { path: string; body: unknown } | null = null
    server.use(
      http.post('http://localhost:8080/api/v1/login-flows/:flow/magic-link', async ({ request }) => {
        sent = { path: new URL(request.url).pathname, body: await request.json() }
        return HttpResponse.json({ next: 'email_sent' })
      })
    )

    render(<MagicLinkPage />)
    await user.type(screen.getByRole('textbox'), 'user@example.com')
    await user.click(screen.getByRole('button', { name: /link|링크/i }))

    await screen.findByText('user@example.com')
    expect(sent).toEqual({ path: '/api/v1/login-flows/flow-1%3D/magic-link', body: { email: 'user@example.com' } })
    // Remembered, so that the link opened in this browser can finish the sign-in.
    expect(window.localStorage.setItem).toHaveBeenCalledWith('authway.magicLinkFlows', JSON.stringify(['flow-1=']))
  })

  it('signs up only addresses of the domains the tenant takes, and says which', async () => {
    mockSearchParams.set('flow', 'flow-1=')
    const sent: unknown[] = []
    server.use(
      http.get('http://localhost:8080/api/v1/login-flows/:flow', () =>
        HttpResponse.json({ next: 'form', signup_mode: 'domains', signup_domains: ['example.com'] })
      ),
      http.post('http://localhost:8080/api/v1/login-flows/:flow/magic-link', async ({ request }) => {
        sent.push(await request.json())
        return HttpResponse.json({ next: 'email_sent', signup_mode: 'open' })
      })
    )

    render(<MagicLinkPage signUp />)
    expect(await screen.findByTestId('signup-domains')).toHaveTextContent('@example.com 주소로 가입할 수 있습니다.')

    await user.type(screen.getByRole('textbox'), 'user@elsewhere.example')
    await user.click(screen.getByRole('button', { name: '가입 메일 받기' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('@example.com 주소만 가입할 수 있습니다.')
    expect(sent).toEqual([])

    await user.clear(screen.getByRole('textbox'))
    await user.type(screen.getByRole('textbox'), 'user@Example.com')
    await user.click(screen.getByRole('button', { name: '가입 메일 받기' }))
    await screen.findByText('user@Example.com')
    expect(sent).toEqual([{ email: 'user@Example.com' }])
  })

  it('signs up by a link that asks for a password, where that is how it is done', async () => {
    mockSearchParams.set('flow', 'flow-1=')
    let sent: unknown
    server.use(
      http.get('http://localhost:8080/api/v1/login-flows/:flow', () =>
        HttpResponse.json({ next: 'form', signup_mode: 'domains', signup_domains: ['example.com'], signup_link: true })
      ),
      http.post('http://localhost:8080/api/v1/login-flows/:flow/sign-up', async ({ request }) => {
        sent = await request.json()
        return HttpResponse.json({ next: 'email_sent', signup_mode: 'domains' })
      })
    )

    render(<MagicLinkPage signUp />)
    await screen.findByText('메일로 받은 링크를 열고 비밀번호를 정하면 가입이 끝납니다.')
    await user.type(screen.getByRole('textbox'), 'new@example.com')
    await user.click(screen.getByRole('button', { name: '가입 메일 받기' }))

    await screen.findByText('new@example.com')
    expect(sent).toEqual({ email: 'new@example.com' })
    // The mail carries no code, and the link does not go on with this sign-in.
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(window.localStorage.setItem).not.toHaveBeenCalled()
  })

  it('does not use the link up until the user continues, then completes the login', async () => {
    mockSearchParams.set('token', 'tok-1')
    const calls: string[] = []
    server.use(
      http.post('http://localhost:8080/api/v1/magic-links/inspect', () => {
        calls.push('inspect')
        return HttpResponse.json({ valid: true, email: 'user@example.com' })
      }),
      http.post('http://localhost:8080/api/v1/magic-links/redeem', () => {
        calls.push('redeem')
        return HttpResponse.json({ next: 'redirect', redirect_to: 'http://example.com/after-login' })
      })
    )
    delete (window as any).location
    window.location = locationStandIn()

    render(<MagicLinkPage />)

    expect(await screen.findByText('user@example.com')).toBeInTheDocument()
    expect(calls).toEqual(['inspect'])

    await user.click(screen.getByRole('button', { name: /continue|계속/i }))
    await waitFor(() => expect(window.location.href).toBe('http://example.com/after-login'))
    expect(calls).toEqual(['inspect', 'redeem'])
  })

  // The link is one factor. A user who also has an authenticator is taken to
  // the code step — not signed in, and not shown an error.
  it('goes on to the second factor step when the user has one', async () => {
    mockSearchParams.set('token', 'tok-1')
    server.use(
      http.post('http://localhost:8080/api/v1/magic-links/inspect', () =>
        HttpResponse.json({ valid: true, email: 'user@example.com' })
      ),
      http.post('http://localhost:8080/api/v1/magic-links/redeem', () =>
        HttpResponse.json({ next: 'mfa', mfa_challenge: 'chal-1', flow: 'flow-1=' })
      )
    )
    delete (window as any).location
    window.location = locationStandIn()

    render(<MagicLinkPage />)
    await screen.findByText('user@example.com')
    await user.click(screen.getByRole('button', { name: /continue|계속/i }))

    await waitFor(() => expect(mockNavigate).toHaveBeenCalledWith('/mfa/verify?flow=flow-1%3D&mfa_challenge=chal-1', { replace: true }))
    expect(window.location.href).toBe('')
  })

  // The email also carries a code: read on a phone, it is typed here, in the
  // browser that asked for it, and signs in like the link.
  it('takes the code from the email in the browser that asked for it', async () => {
    mockSearchParams.set('flow', 'flow-1=')
    const codes: unknown[] = []
    server.use(
      http.post('http://localhost:8080/api/v1/login-flows/:flow/magic-link', () => HttpResponse.json({ next: 'email_sent' })),
      http.post('http://localhost:8080/api/v1/login-flows/:flow/magic-link/code', async ({ request }) => {
        const body = (await request.json()) as { code: string }
        codes.push(body)
        if (body.code !== 'BCDF-GHJK') {
          return HttpResponse.json({ status: 400, code: 'invalid_code', detail: 'this code is not valid' }, { status: 400 })
        }
        return HttpResponse.json({ next: 'redirect', redirect_to: 'http://example.com/after-code' })
      })
    )
    delete (window as any).location
    window.location = locationStandIn()

    render(<MagicLinkPage />)
    await user.type(screen.getByRole('textbox'), 'user@example.com')
    await user.click(screen.getByRole('button', { name: /link|링크/i }))
    const input = await screen.findByLabelText(/code from the email|메일의 코드/i)

    await user.type(input, 'bcdf-ghjx')
    await user.click(screen.getByRole('button', { name: /continue|계속/i }))
    expect(await screen.findByText('유효하지 않은 코드입니다.')).toBeInTheDocument()

    await user.clear(input)
    await user.type(input, 'bcdf-ghjk')
    await user.click(screen.getByRole('button', { name: /continue|계속/i }))
    await waitFor(() => expect(window.location.href).toBe('http://example.com/after-code'))
    expect(codes).toEqual([{ code: 'BCDF-GHJX' }, { code: 'BCDF-GHJK' }])
  })

  // Opened in another browser — the email read on a phone — the link cannot
  // finish the sign-in, so the page shows its code and uses nothing up.
  it('shows the code where the link cannot finish the sign-in', async () => {
    vi.mocked(window.localStorage.getItem).mockReturnValue(JSON.stringify(['flow-mine']))
    mockSearchParams.set('token', 'tok-1')
    mockSearchParams.set('code', 'BCDF-GHJK')
    const calls: string[] = []
    server.use(
      http.post('http://localhost:8080/api/v1/magic-links/inspect', () => {
        calls.push('inspect')
        return HttpResponse.json({ valid: true, email: 'user@example.com', flow: 'flow-elsewhere' })
      }),
      http.post('http://localhost:8080/api/v1/magic-links/redeem', () => {
        calls.push('redeem')
        return HttpResponse.json({ next: 'redirect', redirect_to: 'http://example.com/x' })
      })
    )

    render(<MagicLinkPage />)

    expect(await screen.findByTestId('link-code')).toHaveTextContent('BCDF-GHJK')
    expect(screen.queryByRole('button', { name: /continue|계속/i })).not.toBeInTheDocument()
    expect(calls).toEqual(['inspect'])
  })

  it('offers to continue in the browser that asked for the link', async () => {
    vi.mocked(window.localStorage.getItem).mockImplementation((key) =>
      key === 'authway.magicLinkFlows' ? JSON.stringify(['flow-here']) : null
    )
    mockSearchParams.set('token', 'tok-1')
    mockSearchParams.set('code', 'BCDF-GHJK')
    server.use(
      http.post('http://localhost:8080/api/v1/magic-links/inspect', () =>
        HttpResponse.json({ valid: true, email: 'user@example.com', flow: 'flow-here' })
      )
    )

    render(<MagicLinkPage />)

    expect(await screen.findByRole('button', { name: /continue|계속/i })).toBeInTheDocument()
    expect(screen.queryByTestId('link-code')).not.toBeInTheDocument()
  })

  it('explains a link that can no longer be used', async () => {
    mockSearchParams.set('token', 'spent')
    server.use(
      http.post('http://localhost:8080/api/v1/magic-links/inspect', () =>
        HttpResponse.json({ valid: false, code: 'invalid_link', detail: 'magic link has already been used' })
      )
    )

    render(<MagicLinkPage />)

    expect(await screen.findByText('이 링크는 더 이상 유효하지 않습니다. 처음부터 다시 시작하세요.')).toBeInTheDocument()
  })

  it('says the service is for invited people once a link was asked for, where the tenant is invite-only', async () => {
    mockSearchParams.set('flow', 'flow-1=')
    server.use(
      http.post('http://localhost:8080/api/v1/login-flows/:flow/magic-link', () =>
        HttpResponse.json({ next: 'email_sent', signup_mode: 'closed' })
      )
    )

    render(<MagicLinkPage />)
    await user.type(screen.getByRole('textbox'), 'nobody@example.com')
    await user.click(screen.getByRole('button', { name: /link|링크/i }))

    expect(await screen.findByTestId('invite-only-note')).toHaveTextContent('초대를 받은 분만 쓸 수 있습니다')
  })
})
