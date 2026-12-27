import '@testing-library/jest-dom'
import { beforeAll, afterAll, beforeEach, afterEach } from 'vitest'
import { cleanup, configure } from '@testing-library/react'
import { server } from './mocks/server'
import i18n from '../i18n'

// A screen waits for its first answer from the mock server; with every test file running at once that
// answer can take longer than Testing Library's default second, so a find waits up to five.
configure({ asyncUtilTimeout: 5000 })

// Every test starts in English; a test about another language sets it itself
// (see `inLanguage` in ./language).
beforeEach(async () => {
  await i18n.changeLanguage('en')
})

// Mock server setup
// A call no test answers fails here, whatever happens to be listening on this machine.
beforeAll(() => server.listen({ onUnhandledRequest: 'error' }))
afterEach(() => {
  server.resetHandlers()
  cleanup()
})
afterAll(() => server.close())

// Mock window.matchMedia
Object.defineProperty(window, 'matchMedia', {
  writable: true,
  value: vi.fn().mockImplementation(query => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: vi.fn(), // Deprecated
    removeListener: vi.fn(), // Deprecated
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
    dispatchEvent: vi.fn(),
  })),
})

// Mock localStorage
const localStorageMock = {
  getItem: vi.fn(),
  setItem: vi.fn(),
  removeItem: vi.fn(),
  clear: vi.fn(),
  length: 0,
  key: vi.fn(),
}
Object.defineProperty(window, 'localStorage', {
  value: localStorageMock,
})

// Mock sessionStorage
Object.defineProperty(window, 'sessionStorage', {
  value: localStorageMock,
})

// Mock window.location
delete (window as any).location
window.location = {
  ...window.location,
  href: 'http://localhost:3000',
  origin: 'http://localhost:3000',
  pathname: '/',
  search: '',
  hash: '',
  assign: vi.fn(),
  replace: vi.fn(),
  reload: vi.fn(),
}

// Mock alert, confirm, prompt
window.alert = vi.fn()
window.confirm = vi.fn()
window.prompt = vi.fn()