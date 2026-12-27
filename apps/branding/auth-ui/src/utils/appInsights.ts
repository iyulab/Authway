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
    appInsights.loadAppInsights()
    appInsights.trackPageView()
  } catch (error) {
    console.error('Application Insights: Failed to initialize', error)
  }
}

function pageLoaded(): Promise<void> {
  if (document.readyState === 'complete') return Promise.resolve()
  return new Promise((resolve) => window.addEventListener('load', () => resolve(), { once: true }))
}
