import { afterEach, describe, expect, it, vi } from 'vitest'

const sdk = vi.hoisted(() => ({ loaded: 0, started: vi.fn(), cleanedBy: vi.fn(), fails: false }))
vi.mock('@microsoft/applicationinsights-web', () => {
  sdk.loaded++
  return {
    ApplicationInsights: class {
      constructor(options: unknown) {
        if (sdk.fails) throw new Error('no telemetry')
        sdk.started(options)
      }
      addTelemetryInitializer(clean: unknown) {
        sdk.cleanedBy(clean)
      }
      loadAppInsights() {}
      trackPageView() {}
    },
  }
})

import { initializeAppInsights, withoutSecrets } from './appInsights'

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
    expect(sdk.cleanedBy).toHaveBeenCalledWith(withoutSecrets)
  })

  it('sends no address with what it carries', () => {
    const item = {
      name: 'Microsoft.ApplicationInsights.Pageview',
      time: '2026-01-01T00:00:00Z',
      baseData: { uri: 'https://login.example.test/reset-password?token=s3cret#code=s3cret', refUri: 'https://app.example.test/?code=s3cret', properties: { note: 'GET https://api.example.test/api/v1/login-flows/s3cret-0123456789-ABC/magic-link' }, target: 'https://api.a-long-host-name.example.test/api/v1/invitations/token/s3cret_0123456789abcdef' },
      tags: [{ 'ai.operation.name': '/invitation/accept?token=s3cret' }],
    }
    withoutSecrets(item)
    expect(JSON.stringify(item)).not.toContain('s3cret')
    expect(item.baseData.uri).toBe('https://login.example.test/reset-password')
    expect(item.baseData.properties.note).toBe('GET https://api.example.test/api/v1/login-flows/:value/magic-link')
    expect(item.baseData.target).toBe('https://api.a-long-host-name.example.test/api/v1/invitations/token/:value')
    expect(item.time).toBe('2026-01-01T00:00:00Z')
  })

  it('leaves the page alone when it cannot start', async () => {
    window.__AUTHWAY_CONFIG__ = { appInsightsConnectionString: 'InstrumentationKey=test' }
    sdk.fails = true
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await expect(initializeAppInsights()).resolves.toBeUndefined()
  })
})
