import { afterEach, describe, expect, it, vi } from 'vitest'

const sdk = vi.hoisted(() => ({ loaded: 0, started: vi.fn(), fails: false }))
vi.mock('@microsoft/applicationinsights-web', () => {
  sdk.loaded++
  return {
    ApplicationInsights: class {
      constructor(options: unknown) {
        if (sdk.fails) throw new Error('no telemetry')
        sdk.started(options)
      }
      loadAppInsights() {}
      trackPageView() {}
    },
  }
})

import { initializeAppInsights } from './appInsights'

describe('telemetry', () => {
  afterEach(() => {
    delete window.__AUTHWAY_CONFIG__
    sdk.fails = false
    vi.restoreAllMocks()
  })

  it('is not even loaded where the deployment names no connection string', async () => {
    window.__AUTHWAY_CONFIG__ = { appInsightsConnectionString: '' }
    await initializeAppInsights()
    expect(sdk.loaded).toBe(0)
  })

  it('waits for the page, then starts with the connection string', async () => {
    window.__AUTHWAY_CONFIG__ = { appInsightsConnectionString: 'InstrumentationKey=test' }
    const state = vi.spyOn(document, 'readyState', 'get').mockReturnValue('loading')
    const done = initializeAppInsights()
    await Promise.resolve()
    expect(sdk.loaded).toBe(0)
    state.mockReturnValue('complete')
    window.dispatchEvent(new Event('load'))
    await done
    expect(sdk.started).toHaveBeenCalledWith({ config: expect.objectContaining({ connectionString: 'InstrumentationKey=test' }) })
  })

  it('leaves the page alone when it cannot start', async () => {
    window.__AUTHWAY_CONFIG__ = { appInsightsConnectionString: 'InstrumentationKey=test' }
    sdk.fails = true
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await expect(initializeAppInsights()).resolves.toBeUndefined()
  })
})
