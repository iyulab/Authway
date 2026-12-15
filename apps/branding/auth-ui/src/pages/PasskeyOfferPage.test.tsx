import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { http, HttpResponse } from 'msw/http'
import { render } from '../test/utils'
import i18n from '../i18n'
import PasskeyOfferPage from './PasskeyOfferPage'
import { server } from '../test/mocks/server'
import { keptPasskeyOffer, nextScreen } from '../utils/loginFlow'

const mockSearchParams = new URLSearchParams()
vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router')
  return { ...actual, useSearchParams: () => [mockSearchParams] }
})

const mockFollowRedirect = vi.fn()
vi.mock('../utils/loginFlow', async () => {
  const actual = await vi.importActual<typeof import('../utils/loginFlow')>('../utils/loginFlow')
  return { ...actual, followRedirect: (...args: unknown[]) => mockFollowRedirect(...args) }
})

const API = 'http://localhost:8080/api/v1/login-flows'
const CALLBACK = 'https://app.example/callback'
const bytes = (...values: number[]) => new Uint8Array(values).buffer

/** The sign-in answer that offers a passkey, followed as a screen does. */
function offered(flow = 'test-flow') {
  return nextScreen({ next: 'passkey_offer', flow, passkey_offer: 'offer-1', redirect_to: CALLBACK }, flow)
}

describe('PasskeyOfferPage', () => {
  const credentials = { create: vi.fn(), get: vi.fn() }

  // The setup's storage keeps nothing; here it keeps, for this file's tests only.
  const storage = vi.mocked(window.sessionStorage)
  const kept = new Map<string, string>()

  beforeEach(() => {
    vi.clearAllMocks()
    kept.clear()
    storage.getItem.mockImplementation((key) => kept.get(key) ?? null)
    storage.setItem.mockImplementation((key, value) => void kept.set(key, value))
    storage.removeItem.mockImplementation((key) => void kept.delete(key))
    i18n.changeLanguage('en')
    mockSearchParams.set('flow', 'test-flow')
    vi.stubGlobal('PublicKeyCredential', class {})
    Object.defineProperty(navigator, 'credentials', { value: credentials, configurable: true })
  })
  afterEach(() => {
    storage.getItem.mockReset()
    storage.setItem.mockReset()
    storage.removeItem.mockReset()
    vi.unstubAllGlobals()
    Array.from(mockSearchParams.keys()).forEach((k) => mockSearchParams.delete(k))
  })

  it('keeps the offer out of the address', () => {
    expect(offered()).toBe('/passkey-offer?flow=test-flow')
    expect(keptPasskeyOffer('test-flow')).toEqual({ flow: 'test-flow', offer: 'offer-1', redirectTo: CALLBACK })
    expect(keptPasskeyOffer('another-flow')).toBeUndefined()
  })

  it('makes a passkey with the offer, then goes on to the application', async () => {
    offered()
    const finished = vi.fn()
    server.use(
      http.post(`${API}/:flow/passkey-offer/begin`, async ({ request }) => {
        expect(await request.json()).toEqual({ passkey_offer: 'offer-1' })
        return HttpResponse.json({ ceremony_id: 'c-1', options: { challenge: 'AQID', rp: { id: 'login.example', name: 'x' }, user: { id: 'AQ', name: 'u', displayName: 'u' }, pubKeyCredParams: [] } })
      }),
      http.post(`${API}/:flow/passkey-offer/finish`, async ({ request }) => {
        finished(await request.json())
        return HttpResponse.json({ next: 'redirect', redirect_to: CALLBACK })
      }),
    )
    credentials.create.mockResolvedValue({
      id: 'AQID',
      rawId: bytes(1, 2, 3),
      type: 'public-key',
      response: { clientDataJSON: bytes(9), attestationObject: bytes(8), getTransports: () => ['internal'] },
      getClientExtensionResults: () => ({}),
    })
    render(<PasskeyOfferPage />)

    await userEvent.click(await screen.findByRole('button', { name: 'Make a passkey' }))

    await waitFor(() => expect(mockFollowRedirect).toHaveBeenCalledWith(CALLBACK))
    expect(finished).toHaveBeenCalledWith(expect.objectContaining({ passkey_offer: 'offer-1', ceremony_id: 'c-1' }))
    expect(keptPasskeyOffer('test-flow')).toBeUndefined()
  })

  it('goes on at once when the person says not now', async () => {
    offered()
    render(<PasskeyOfferPage />)
    await userEvent.click(await screen.findByRole('button', { name: 'Not now' }))
    expect(mockFollowRedirect).toHaveBeenCalledWith(CALLBACK)
    expect(credentials.create).not.toHaveBeenCalled()
  })

  it('still lets the person go on when no passkey was made', async () => {
    offered()
    server.use(
      http.post(`${API}/:flow/passkey-offer/begin`, () => HttpResponse.json({ ceremony_id: 'c-1', options: { challenge: 'AQID', user: { id: 'AQ', name: 'u', displayName: 'u' } } })),
    )
    credentials.create.mockRejectedValue(new DOMException('closed', 'NotAllowedError'))
    render(<PasskeyOfferPage />)

    await userEvent.click(await screen.findByRole('button', { name: 'Make a passkey' }))
    expect(await screen.findByText('No passkey was made.')).toBeInTheDocument()
    expect(mockFollowRedirect).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Continue' }))
    expect(mockFollowRedirect).toHaveBeenCalledWith(CALLBACK)
  })

  it('says the offer ended when none is kept for the flow', async () => {
    render(<PasskeyOfferPage />)
    expect(await screen.findByText('This offer has ended. Return to the application.')).toBeInTheDocument()
    expect(screen.queryByRole('button')).toBeNull()
  })
})
