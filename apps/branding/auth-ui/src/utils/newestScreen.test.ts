import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderHook } from '@testing-library/react'
import { screenOpened, useNewestScreen, type OpenScreen } from './newestScreen'
import { followRedirect } from './loginFlow'

vi.mock('./loginFlow', () => ({ followRedirect: vi.fn() }))

const login = (flow: string, extra: Partial<OpenScreen> = {}): OpenScreen => ({
  kind: 'login',
  client: 'app-1',
  flow,
  restartTo: `https://issuer.example/oauth2/auth?of=${flow}`,
  ...extra,
})

describe('a screen that is not the newest', () => {
  let focused = true
  const kept = new Map<string, string>()
  /** Another tab opens a screen: the browser tells this one through storage. */
  const elsewhere = (flow: string, key = 'authway_screens:login:app-1') => {
    kept.set(key, JSON.stringify([flow, ...(JSON.parse(kept.get(key) ?? '[]') as string[])]))
    window.dispatchEvent(new Event('storage'))
  }

  beforeEach(() => {
    focused = true
    kept.clear()
    vi.mocked(followRedirect).mockClear()
    vi.spyOn(document, 'hasFocus').mockImplementation(() => focused)
    vi.mocked(localStorage.getItem).mockImplementation((k) => kept.get(k) ?? null)
    vi.mocked(localStorage.setItem).mockImplementation((k, v) => void kept.set(k, v))
    renderHook(() => useNewestScreen())
  })
  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('starts over when the user comes back to it, once', () => {
    screenOpened(login('one'))
    focused = false
    elsewhere('two')
    expect(followRedirect).not.toHaveBeenCalled()

    focused = true
    window.dispatchEvent(new Event('focus'))
    window.dispatchEvent(new Event('focus'))
    expect(followRedirect).toHaveBeenCalledExactlyOnceWith('https://issuer.example/oauth2/auth?of=one')
  })

  it.each(['focusin', 'pointerdown', 'keydown'])('starts over on %s when it was in front all along, and not before', (use) => {
    screenOpened(login('one'))
    elsewhere('two')
    expect(followRedirect).not.toHaveBeenCalled()
    window.dispatchEvent(new Event(use))
    expect(followRedirect).toHaveBeenCalledOnce()
  })

  it('starts over when it is reloaded', () => {
    screenOpened(login('one'))
    focused = false
    elsewhere('two')
    focused = true
    screenOpened(login('one'))
    expect(followRedirect).toHaveBeenCalledOnce()
  })

  it('stays when it is the newest, and when it is shown again', () => {
    screenOpened(login('one'))
    screenOpened(login('two'))
    screenOpened(login('two'))
    window.dispatchEvent(new Event('focus'))
    expect(followRedirect).not.toHaveBeenCalled()
  })

  it('is not concerned by another application, or by a consent screen', () => {
    screenOpened(login('one'))
    elsewhere('two', 'authway_screens:login:app-2')
    elsewhere('three', 'authway_screens:consent:app-1')
    window.dispatchEvent(new Event('focus'))
    expect(followRedirect).not.toHaveBeenCalled()
  })

  it('stays where the provider can finish any screen', () => {
    screenOpened(login('one', { restartTo: undefined }))
    elsewhere('two')
    window.dispatchEvent(new Event('focus'))
    expect(followRedirect).not.toHaveBeenCalled()
  })

  it('stays when the browser keeps nothing', () => {
    vi.mocked(localStorage.getItem).mockImplementation(() => {
      throw new Error('denied')
    })
    vi.mocked(localStorage.setItem).mockImplementation(() => {
      throw new Error('denied')
    })
    screenOpened(login('one'))
    window.dispatchEvent(new Event('focus'))
    expect(followRedirect).not.toHaveBeenCalled()
  })
})
