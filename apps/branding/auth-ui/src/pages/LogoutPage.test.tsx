import { locationStandIn } from '../test/location'
import { describe, it, expect, vi, afterEach } from 'vitest'
import { screen, waitFor } from '@testing-library/react'
import { render } from '../test/utils'
import LogoutPage from './LogoutPage'
import { server } from '../test/mocks/server'
import { http, HttpResponse } from 'msw/http'

const mockSearchParams = new URLSearchParams()

vi.mock('react-router', async () => {
  const actual = await vi.importActual('react-router')
  return { ...actual, useSearchParams: () => [mockSearchParams] }
})

describe('LogoutPage', () => {
  afterEach(() => {
    Array.from(mockSearchParams.keys()).forEach((k) => mockSearchParams.delete(k))
  })

  it('completes the logout flow once and follows the redirect', async () => {
    mockSearchParams.set('flow', 'lf-1=')
    const requested: string[] = []
    server.use(
      http.post('http://localhost:8080/api/v1/logout-flows/:flow', ({ request }) => {
        requested.push(new URL(request.url).pathname)
        return HttpResponse.json({ next: 'redirect', redirect_to: 'http://example.com/signed-out' })
      })
    )
    delete (window as any).location
    window.location = locationStandIn()

    render(<LogoutPage />)

    await waitFor(() => {
      expect(window.location.href).toBe('http://example.com/signed-out')
    })
    expect(requested).toEqual(['/api/v1/logout-flows/lf-1%3D'])
  })

  it('asks before a sign-out no application vouches for, and signs out once told to', async () => {
    mockSearchParams.set('flow', 'lf-2')
    const sent: string[] = []
    server.use(
      http.post('http://localhost:8080/api/v1/logout-flows/:flow', async ({ request }) => {
        const body = await request.text()
        sent.push(body)
        return HttpResponse.json(body ? { next: 'redirect', redirect_to: 'http://example.com/out' } : { next: 'confirm' })
      })
    )
    delete (window as any).location
    window.location = locationStandIn()

    render(<LogoutPage />)

    const button = await screen.findByRole('button', { name: '로그아웃' })
    expect(sent).toEqual([''])
    expect(window.location.href).toBe('')
    button.click()
    await waitFor(() => expect(window.location.href).toBe('http://example.com/out'))
    expect(sent.map((b) => b && JSON.parse(b))).toEqual(['', { confirmed: true }])
  })

  it('ends nothing when the person stays signed in', async () => {
    mockSearchParams.set('flow', 'lf-3')
    let calls = 0
    server.use(
      http.post('http://localhost:8080/api/v1/logout-flows/:flow', () => {
        calls++
        return HttpResponse.json({ next: 'confirm' })
      })
    )
    const back = vi.spyOn(window.history, 'back').mockImplementation(() => {})
    const length = vi.spyOn(window.history, 'length', 'get')

    for (const [entries, goesBack] of [[1, 0], [2, 1]]) {
      back.mockClear()
      length.mockReturnValue(entries)
      const { unmount } = render(<LogoutPage />)
      ;(await screen.findByRole('button', { name: '로그인 유지' })).click()
      expect(await screen.findByText('로그인 상태를 유지합니다')).toBeInTheDocument()
      expect(back).toHaveBeenCalledTimes(goesBack)
      unmount()
    }
    expect(calls).toBe(2)
    back.mockRestore()
    length.mockRestore()
  })

  it('says that a sign-out is over at its spent address, not that it failed', async () => {
    mockSearchParams.set('flow', 'spent')
    server.use(
      http.post('http://localhost:8080/api/v1/logout-flows/:flow', () =>
        HttpResponse.json({ detail: 'This sign-in has expired or was already completed.', code: 'flow_expired' }, { status: 410 })
      )
    )

    render(<LogoutPage />)

    expect(await screen.findByRole('heading', { name: '이 로그아웃은 끝났습니다' })).toBeInTheDocument()
    expect(screen.queryByText('로그아웃 오류')).not.toBeInTheDocument()
  })

  it('says in the language of the screen why the flow cannot be completed', async () => {
    mockSearchParams.set('flow', 'unknown')
    server.use(
      http.post('http://localhost:8080/api/v1/logout-flows/:flow', () =>
        HttpResponse.json({ detail: 'This sign-in link is not valid.', code: 'invalid_flow' }, { status: 400 })
      )
    )

    render(<LogoutPage />)

    expect(await screen.findByRole('heading', { name: '로그아웃 오류' })).toBeInTheDocument()
    expect(screen.queryByText('This sign-in link is not valid.')).not.toBeInTheDocument()
  })
})
