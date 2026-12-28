import { describe, it, expect, beforeEach, vi } from 'vitest'
import { http, HttpResponse } from 'msw/http'
import { server } from '@/test/mocks/server'
import { useAuthStore } from '@/stores/auth'
import { signOut } from './signOut'

const { signOutOfAccount } = vi.hoisted(() => ({ signOutOfAccount: vi.fn() }))
vi.mock('./consoleSignIn', () => ({ signOutOfAccount }))

const later = () => new Date(Date.now() + 60 * 60 * 1000).toISOString()

const support = 'http://localhost:8080/api/v1/console/support-access'

beforeEach(() => {
  server.use(http.get(support, () => HttpResponse.json({ support_access: [] })))
  signOutOfAccount.mockReset()
  useAuthStore.setState({ token: null, expiresAt: null, signingOut: false })
})

describe('signOut', () => {
  it('ends a console account’s session at Authway', async () => {
    signOutOfAccount.mockResolvedValue(true)
    useAuthStore.getState().login('account-token', later())
    expect(await signOut()).toBe(true)
    expect(signOutOfAccount).toHaveBeenCalledOnce()
    // Leaving: the token is gone, and the console holds on the signing-out
    // screen rather than a sign-in page whose click would cancel the leaving.
    expect(useAuthStore.getState()).toMatchObject({ token: null, signingOut: true })
  })

  it('holds the signing-out screen before it starts to leave', async () => {
    let signingOutWhenLeaving: boolean | undefined
    signOutOfAccount.mockImplementation(async () => {
      signingOutWhenLeaving = useAuthStore.getState().signingOut
      return true
    })
    useAuthStore.getState().login('account-token', later())
    await signOut()
    expect(signingOutWhenLeaving).toBe(true)
  })

  it('shows the sign-in page when there is nowhere to leave for', async () => {
    signOutOfAccount.mockResolvedValue(false)
    useAuthStore.getState().login('account-token', later())
    expect(await signOut()).toBe(false)
    expect(useAuthStore.getState()).toMatchObject({ token: null, signingOut: false })
  })

  it('shows the sign-in page when leaving fails', async () => {
    signOutOfAccount.mockRejectedValue(new Error('discovery unreachable'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    useAuthStore.getState().login('account-token', later())
    expect(await signOut()).toBe(false)
    expect(useAuthStore.getState()).toMatchObject({ token: null, signingOut: false })
  })

  it('ends the support access it holds open, with the token it is giving up', async () => {
    const ended: string[] = []
    server.use(
      http.get(support, () => HttpResponse.json({ support_access: [{ id: 'sa1' }, { id: 'sa2' }] })),
      http.delete(`${support}/:id`, ({ params, request }) => {
        ended.push(`${params.id} ${request.headers.get('authorization')}`)
        return new HttpResponse(null, { status: 204 })
      }),
    )
    signOutOfAccount.mockImplementation(async () => {
      expect(ended).toHaveLength(2)
      return true
    })
    useAuthStore.getState().login('account-token', later())
    expect(await signOut()).toBe(true)
    expect(ended.sort()).toEqual(['sa1 Bearer account-token', 'sa2 Bearer account-token'])
  })

  it('signs out all the same when the support access cannot be read', async () => {
    server.use(http.get(support, () => HttpResponse.json({}, { status: 401 })))
    signOutOfAccount.mockResolvedValue(true)
    useAuthStore.getState().login('account-token', later())
    expect(await signOut()).toBe(true)
  })
})
