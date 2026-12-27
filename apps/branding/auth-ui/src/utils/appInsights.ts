import { getConfig } from '../config'

/**
 * Starts Application Insights where the deployment names a connection string.
 * The library is loaded on its own, after the page: it is a large part of the code
 * and no screen needs it. Failing to load or start leaves the page as
 * it is without telemetry.
 */
export async function initializeAppInsights(): Promise<void> {
  const connectionString = getConfig().appInsightsConnectionString
  if (!connectionString) return

  await pageLoaded()
  try {
    const { ApplicationInsights } = await import('@microsoft/applicationinsights-web')
    const appInsights = new ApplicationInsights({
      config: {
        connectionString,
        enableAutoRouteTracking: true,
        enableCorsCorrelation: true,
        enableRequestHeaderTracking: true,
        enableResponseHeaderTracking: true,
        enableAjaxErrorStatusText: true,
      },
    })
    appInsights.addTelemetryInitializer(withoutSecrets)
    appInsights.loadAppInsights()
    appInsights.trackPageView()
  } catch (error) {
    console.error('Application Insights: Failed to initialize', error)
  }
}

// A piece of a path that is not a word of the route: a token, a flow, an id.
// Fixed parts of our paths are lower-case words joined by hyphens.
const PATH_VALUE = /(?<!\/)\/(?![a-z]+(?:-[a-z]+)*(?:[/\s]|$))[^/\s]{16,}/g

/**
 * Takes out of a telemetry item what an address may carry that signs someone
 * in: the query and the fragment (the token of an emailed link, an
 * authorization code), and in the path everything that is not the route's own.
 */
export function withoutSecrets(item: object): void {
  const fields = item as Record<string, unknown>
  for (const [key, value] of Object.entries(fields)) {
    if (typeof value === 'string') {
      fields[key] = value.replace(/[?#]\S*/g, '').replace(PATH_VALUE, '/:value')
    } else if (value && typeof value === 'object') {
      withoutSecrets(value)
    }
  }
}

function pageLoaded(): Promise<void> {
  if (document.readyState === 'complete') return Promise.resolve()
  return new Promise((resolve) => window.addEventListener('load', () => resolve(), { once: true }))
}
