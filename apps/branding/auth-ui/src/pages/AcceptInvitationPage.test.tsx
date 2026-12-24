import { describe, it, expect } from 'vitest'
import { screen, waitFor, render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Routes, Route } from 'react-router'
import { I18nextProvider } from 'react-i18next'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import i18n from '../i18n'
import AcceptInvitationPage, { continueTo } from './AcceptInvitationPage'
import { server } from '../test/mocks/server'
import { http, HttpResponse } from 'msw/http'

const API = 'http://localhost:8080'
const invitation = { id: 'i-1', email: 'user@example.com', tenant_name: 'Acme', inviter_name: 'Admin', role: 'member', expires_at: '2030-01-01T00:00:00Z' }

const renderAt = (path: string) => {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <I18nextProvider i18n={i18n}>
      <MemoryRouter initialEntries={[path]}>
        <QueryClientProvider client={queryClient}>
          <Routes>
            <Route path="/invitation/accept" element={<AcceptInvitationPage />} />
            <Route path="/login" element={<p>sign-in screen</p>} />
          </Routes>
        </QueryClientProvider>
      </MemoryRouter>
    </I18nextProvider>
  )
}

// An invitation is usually opened from its email, outside any sign-in an app
// started. The sign-in screen means nothing without the app's flow, so after
// accepting such an invitation the person is told to sign in from the app
// rather than sent to an empty sign-in screen.
describe('accepting an invitation', () => {
  const user = userEvent.setup()

  const accept = async (path: string, shown: Record<string, unknown> = invitation) => {
    server.use(
      http.get(`${API}/.well-known/authway-config`, () =>
        HttpResponse.json({ issuer: 'https://issuer.example', api_url: API, auth_ui: 'http://localhost:3001', version: 'x' }),
      ),
      http.get(`${API}/api/v1/invitations/token/:token`, () => HttpResponse.json({ invitation: shown, password_min_length: 8 })),
      http.post(`${API}/api/v1/invitations/accept`, () => HttpResponse.json({ user: { id: 'u-1' } })),
    )
    renderAt(path)
    await waitFor(() => expect(document.querySelector('input[name="password"]')).not.toBeNull())
    await user.type(screen.getByLabelText(i18n.t('auth:register.firstNameLabel')), 'Kim')
    await user.type(screen.getByLabelText(i18n.t('auth:register.lastNameLabel')), 'Lee')
    await user.type(screen.getByLabelText(i18n.t('auth:register.passwordLabel')), 'long-enough-1')
    await user.type(screen.getByLabelText(i18n.t('auth:register.confirmPasswordLabel')), 'long-enough-1')
    await user.click(document.querySelector('button[type="submit"]')!)
    await screen.findByText(i18n.t('auth:invitation.success.title'))
  }

  it('from its email, ends on the account-created screen that says to sign in from the app', async () => {
    await accept('/invitation/accept?token=tok')

    // It names the organization and who invited them — whom to ask for the app's address.
    expect(screen.getByText(i18n.t('auth:invitation.success.signInFromAppInviter', { tenant: 'Acme', inviter: 'Admin' }))).toBeInTheDocument()
    expect(screen.queryByText(i18n.t('auth:invitation.success.redirect'))).toBeNull()
    // It stays: nothing takes the person on to the sign-in screen.
    await new Promise((r) => setTimeout(r, 3200))
    expect(screen.queryByText('sign-in screen')).toBeNull()
    expect(screen.getByText(i18n.t('auth:invitation.success.title'))).toBeInTheDocument()
  }, 15000)

  it('sent by no person, says to ask whoever invited them', async () => {
    await accept('/invitation/accept?token=tok', { ...invitation, inviter_name: 'system' })
    expect(screen.getByText(i18n.t('auth:invitation.success.signInFromApp', { tenant: 'Acme' }))).toBeInTheDocument()
  })

  it('asked for by the person themselves, speaks of signing up and not of an invitation', async () => {
    server.use(http.get(`${API}/api/v1/invitations/token/:token`, () => HttpResponse.json({ invitation: { ...invitation, inviter_name: 'system', self_requested: true }, password_min_length: 8 })))
    renderAt('/invitation/accept?token=tok')
    expect(await screen.findByText(i18n.t('auth:signUp.finishTitle'))).toBeInTheDocument()
    expect(screen.getByRole('button', { name: i18n.t('auth:signUp.finishSubmit') })).toBeInTheDocument()
    expect(screen.queryByText(i18n.t('auth:invitation.title'))).toBeNull()
  })

  it('where somebody approves each person, asks for a name and no password, and says that a mail comes', async () => {
    let sent: unknown
    server.use(
      http.get(`${API}/api/v1/invitations/token/:token`, () =>
        HttpResponse.json({ invitation: { ...invitation, inviter_name: 'system', self_requested: true, needs_approval: true }, password_min_length: 8 }),
      ),
      http.post(`${API}/api/v1/invitations/accept`, async ({ request }) => {
        sent = await request.json()
        return HttpResponse.json({ next: 'approval_awaited' }, { status: 202 })
      }),
    )
    renderAt('/invitation/accept?token=tok')
    await user.type(await screen.findByLabelText(i18n.t('auth:signUp.nameLabel')), 'Kim Lee')
    expect(document.querySelector('input[type="password"]')).toBeNull()
    await user.click(screen.getByRole('button', { name: i18n.t('auth:signUp.confirmSubmit') }))
    expect(await screen.findByText(i18n.t('auth:approvalAwaited.title'))).toBeInTheDocument()
    expect(sent).toEqual({ token: 'tok', name: 'Kim Lee' })
    // The link belongs to no sign-in: there is nothing to go back to.
    expect(screen.queryByRole('button', { name: i18n.t('auth:approvalAwaited.back') })).toBeNull()
  })

  it('for an application with nowhere to send them, names the application', async () => {
    await accept('/invitation/accept?token=tok', { ...invitation, client: { client_id: 'app-1', name: 'Filer Desktop' } })
    expect(screen.getByText(i18n.t('auth:invitation.success.signInFromNamedApp', { tenant: 'Acme', name: 'Filer Desktop' }))).toBeInTheDocument()
  })

  it("shows what the sender wrote on the account-created screen, as plain text and never as a link", async () => {
    const written = 'Open https://demo.example/app to start.\n<a href="https://evil.example">click</a>'
    await accept('/invitation/accept?token=tok', { ...invitation, message: written })
    expect(screen.getByText(i18n.t('auth:invitation.success.senderMessage'))).toBeInTheDocument()
    const quote = document.querySelector('blockquote')!
    expect(quote.textContent).toBe(written)
    expect(quote.querySelector('a')).toBeNull()
  })

  it('shows no message box when the sender wrote nothing', async () => {
    await accept('/invitation/accept?token=tok', { ...invitation, message: '  ' })
    expect(screen.queryByText(i18n.t('auth:invitation.success.senderMessage'))).toBeNull()
  })

  it('for an invitation sent by no person, points at the administrator and not at a person who is not there', async () => {
    await accept('/invitation/accept?token=tok', { ...invitation, inviter_name: 'system' })
    expect(screen.getByText(i18n.t('auth:invitation.success.signInFromApp', { tenant: 'Acme' }))).toBeInTheDocument()
    expect(i18n.t('auth:invitation.success.signInFromApp', { tenant: 'Acme' })).toMatch(/관리자|administrator/)
  })

  describe('with a provider', () => {
    const show = (shown: Record<string, unknown>) =>
      server.use(
        http.get(`${API}/.well-known/authway-config`, () =>
          HttpResponse.json({ issuer: 'https://issuer.example', api_url: API, auth_ui: 'http://localhost:3001', version: 'x' }),
        ),
        http.get(`${API}/api/v1/invitations/token/:token`, () => HttpResponse.json({ invitation: shown, password_min_length: 8 })),
      )

    it('offers "continue with Google" above the password form only when the invitation can be accepted with it', async () => {
      show({ ...invitation, sign_in_with: ['google'] })
      renderAt('/invitation/accept?token=tok')
      expect(await screen.findByRole('button', { name: i18n.t('auth:invitation.continueWithGoogle') })).toBeInTheDocument()
      expect(document.querySelector('input[name="password"]')).not.toBeNull()
    })

    it('shows the password form alone when the invitation names no provider', async () => {
      show(invitation)
      renderAt('/invitation/accept?token=tok')
      await waitFor(() => expect(document.querySelector('input[name="password"]')).not.toBeNull())
      expect(screen.queryByRole('button', { name: i18n.t('auth:invitation.continueWithGoogle') })).toBeNull()
    })

    it('says why it did not work when the browser comes back from the provider with a reason, and keeps the form', async () => {
      show({ ...invitation, sign_in_with: ['google'] })
      renderAt('/invitation/accept?token=tok&error=address_mismatch')
      expect(await screen.findByText(i18n.t('auth:invitation.providerErrors.address_mismatch'))).toBeInTheDocument()
      expect(document.querySelector('input[name="password"]')).not.toBeNull()
    })

    it('names a reason it does not know as a plain failure, never as the raw code', async () => {
      show(invitation)
      renderAt('/invitation/accept?token=tok&error=%3Cb%3Eodd%3C%2Fb%3E')
      expect(await screen.findByText(i18n.t('auth:invitation.providerErrors.failed'))).toBeInTheDocument()
    })

    it('after it was accepted with the provider, shows the account-created screen from the receipt and goes on to the application', async () => {
      server.use(
        http.get(`${API}/.well-known/authway-config`, () =>
          HttpResponse.json({ issuer: 'https://issuer.example', api_url: API, auth_ui: 'http://localhost:3001', version: 'x' }),
        ),
        http.get(`${API}/api/v1/invitations/receipts/:id`, () =>
          HttpResponse.json({
            invitation: {
              tenant_name: 'Acme',
              inviter_name: 'Admin',
              email: 'user@example.com',
              message: 'Welcome aboard',
              client: { client_id: 'app-1', name: 'Filer', initiate_login_uri: 'https://filer.example/login' },
            },
          }),
        ),
      )
      renderAt('/invitation/accept?receipt=r-1')
      await screen.findByText(i18n.t('auth:invitation.success.title'))
      expect(document.querySelector('blockquote')!.textContent).toBe('Welcome aboard')
      const link = await screen.findByRole('link', { name: i18n.t('auth:invitation.success.continueTo', { name: 'Filer' }) })
      const to = new URL(link.getAttribute('href')!)
      expect(to.origin + to.pathname).toBe('https://filer.example/login')
      expect(to.searchParams.get('login_hint')).toBe('user@example.com')
    })

    it('treats a receipt that is gone as an invitation that cannot be used', async () => {
      server.use(http.get(`${API}/api/v1/invitations/receipts/:id`, () => HttpResponse.json({ detail: 'gone' }, { status: 404 })))
      renderAt('/invitation/accept?receipt=old')
      expect(await screen.findByText(i18n.t('auth:invitation.invalidTitle'))).toBeInTheDocument()
    })
  })

  it('inside a sign-in an app started, goes on to that sign-in', async () => {
    await accept('/invitation/accept?token=tok&flow=f-1')

    expect(screen.getByText(i18n.t('auth:invitation.success.redirect'))).toBeInTheDocument()
    expect(await screen.findByText('sign-in screen', {}, { timeout: 5000 })).toBeInTheDocument()
  }, 15000)

  it('that cannot be used, offers the way back to sign-in only when there is a sign-in to go back to', async () => {
    server.use(http.get(`${API}/api/v1/invitations/token/:token`, () => HttpResponse.json({ detail: 'gone' }, { status: 404 })))
    renderAt('/invitation/accept?token=used')
    await screen.findByText(i18n.t('auth:invitation.invalidTitle'))
    expect(screen.queryByText(i18n.t('auth:invitation.backToLogin'))).toBeNull()
  })

  it('for an application, goes on to where it starts a sign-in, telling it the issuer and the address', async () => {
    await accept('/invitation/accept?token=tok', {
      ...invitation,
      client: { client_id: 'app-1', name: 'Filer', initiate_login_uri: 'https://filer.example/login?from=invite', client_uri: 'https://filer.example' },
    })
    const link = await screen.findByRole('link', { name: i18n.t('auth:invitation.success.continueTo', { name: 'Filer' }) })
    const to = new URL(link.getAttribute('href')!)
    expect(to.origin + to.pathname).toBe('https://filer.example/login')
    expect(to.searchParams.get('from')).toBe('invite')
    expect(to.searchParams.get('iss')).toBe('https://issuer.example')
    expect(to.searchParams.get('login_hint')).toBe('user@example.com')
  })
})

describe('continueTo', () => {
  const app = { client_id: 'a', name: 'A' }
  it('falls back to the home page, and follows only https', () => {
    expect(continueTo({ ...app, client_uri: 'https://a.example/' }, 'https://iss', 'u@x')).toBe('https://a.example/')
    expect(continueTo({ ...app, initiate_login_uri: 'https://a.example/start' }, undefined, 'u@x')).toBeUndefined()
    expect(continueTo({ ...app, initiate_login_uri: 'javascript:alert(1)', client_uri: 'http://a.example' }, 'https://iss', 'u@x')).toBeUndefined()
  })
})
