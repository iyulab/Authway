// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { AuthwayClient, User } from '@authway/client'
import { AuthwayProvider } from './AuthwayProvider'
import { useAuth } from '../hooks/useAuth'
import { useAccessToken } from '../hooks/useAccessToken'
import { useClaims } from '../hooks/useClaims'
import { withAuthRequired } from '../components/withAuthRequired'

const user = { sub: 'user-1', email: 'mina@example.com' } as User

/** The client as the provider sees it; `end` is a sign-in that ends by itself. */
const client = vi.hoisted(() => ({
  end: () => {},
  waitForReady: vi.fn(),
  isAuthenticated: vi.fn(),
  getUser: vi.fn(),
  checkSession: vi.fn(),
  getClaims: vi.fn(),
  getAccessToken: vi.fn(),
  getAccessTokenWithPopup: vi.fn(),
  loginWithRedirect: vi.fn(),
  logout: vi.fn<AuthwayClient['logout']>(),
  onSessionEnded: vi.fn(),
}))
vi.mock('@authway/client', async (original) => ({
  ...(await original<object>()),
  AuthwayClient: Object.assign(function () { return client }, { handlePopupCallback: () => false }),
}))

beforeEach(() => {
  client.isAuthenticated.mockResolvedValue(true)
  client.getUser.mockResolvedValue(user)
  client.checkSession.mockResolvedValue(false)
  client.getClaims.mockResolvedValue({ team: 'a' })
  client.getAccessToken.mockResolvedValue('token')
  client.getAccessTokenWithPopup.mockResolvedValue('token')
  client.onSessionEnded.mockImplementation((listener: () => void) => {
    client.end = listener
    return () => { client.end = () => {} }
  })
})
afterEach(() => {
  cleanup()
  vi.clearAllMocks()
})

let auth: ReturnType<typeof useAuth>
function Who() {
  auth = useAuth()
  const { token } = useAccessToken()
  return <p>{auth.isLoading ? 'loading' : auth.isAuthenticated ? `${auth.user?.email} ${token}` : `signed out ${token}`}</p>
}
const Protected = withAuthRequired(Who, { onRedirecting: () => <p>redirecting</p> })

const open = async (page: React.ReactNode) => {
  render(<AuthwayProvider config={{ domain: 'https://api.example.com', clientId: 'c' }}>{page}</AuthwayProvider>)
  await screen.findByText('mina@example.com token')
}

describe('a sign-in that is over', () => {
  it('leaves no component showing its user or its token', async () => {
    await open(<Who />)
    act(() => client.end())
    expect(screen.getByText('signed out null')).toBeTruthy()
    expect(auth.user).toBeNull()
  })

  it('sends a page that requires one to sign in', async () => {
    await open(<Protected />)
    expect(client.loginWithRedirect).not.toHaveBeenCalled()
    act(() => client.end())
    expect(client.loginWithRedirect).toHaveBeenCalledTimes(1)
  })

  it('leaves nothing of it to another user who signs in in a popup', async () => {
    const seen: string[] = []
    const Team = () => {
      const { user: now } = useAuth(), { token } = useAccessToken(), { claims } = useClaims()
      seen.push(`${now?.sub} ${token} ${claims.team}`)
      return null
    }
    await open(<><Who /><Team /></>)
    client.getUser.mockResolvedValue({ sub: 'user-2', email: 'bo@example.com' })
    client.getAccessToken.mockResolvedValue('token-2')
    client.getClaims.mockResolvedValue({ team: 'b' })
    await act(() => auth.getAccessTokenWithPopup())
    await screen.findByText('bo@example.com token-2')
    expect(seen.at(-1)).toBe('user-2 token-2 b')
    expect(seen.filter((s) => s.startsWith('user-2') && / token | a$/.test(s))).toEqual([])
  })

  it('is there again after a popup brought a token', async () => {
    await open(<Who />)
    act(() => client.end())
    await act(() => auth.getAccessTokenWithPopup())
    expect(await screen.findByText('mina@example.com token')).toBeTruthy()
  })
})

describe('signing out', () => {
  it('of a page that requires a sign-in does not ask for one while the browser leaves', async () => {
    client.logout.mockResolvedValue(true)
    await open(<Protected />)
    await act(() => auth.logout())
    expect(screen.getByText('redirecting')).toBeTruthy()
    expect(client.loginWithRedirect).not.toHaveBeenCalled()

    // Back with the back button, to the page as the browser kept it.
    act(() => void window.dispatchEvent(Object.assign(new Event('pageshow'), { persisted: true })))
    expect(client.loginWithRedirect).toHaveBeenCalledTimes(1)
  })

  it('shows at once when the browser stays', async () => {
    client.logout.mockResolvedValue(false)
    await open(<Who />)
    await act(() => auth.logout({ localOnly: true }))
    expect(screen.getByText('signed out null')).toBeTruthy()
  })

  it('shows when the provider cannot be found', async () => {
    client.logout.mockRejectedValue(new Error('unreachable'))
    await open(<Who />)
    await act(() => expect(auth.logout()).rejects.toThrow('unreachable'))
    expect(screen.getByText('signed out null')).toBeTruthy()
  })
})
