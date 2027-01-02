/**
 * The issuer's browser endpoints a deployment may route to its API, and where
 * (CONFORMANCE_EDGE_API). The suite then plays the routing, as an edge in front
 * of the issuer does: the browser asks the issuer's address and keeps its
 * cookies for it, and the API answers.
 */
const ROUTED = new Set(['/oauth2/auth', '/oauth2/device/verify', '/oauth2/sessions/logout'])

function routed(url: URL): URL {
  const { CONFORMANCE_EDGE_API: api, CONFORMANCE_ISSUER: issuer } = process.env
  if (!api || !issuer || url.origin !== new URL(issuer).origin || !ROUTED.has(url.pathname)) return url
  return new URL(url.pathname + url.search, api)
}

/**
 * A minimal user agent: a cookie jar plus manual redirect handling.
 *
 * The authorization-code flow depends on cookies the authorization server sets
 * on the authorize request and checks again when the login and consent steps
 * redirect back to it, so every request in one login must share a jar.
 */
export class Browser {
  private readonly jar = new Map<string, Map<string, { value: string; until: number }>>()

  /** Whether a cookie past its end is still sent: true for whoever copied it, false for a browser. */
  keepsCookies = false

  /** What it calls itself. */
  constructor(private readonly userAgent?: string) {}

  /** Every address this user agent has been redirected to, in order — followed or not. */
  readonly sentTo: URL[] = []

  async fetch(url: string, init: RequestInit = {}): Promise<Response> {
    const target = new URL(url)
    const headers = new Headers(init.headers)
    const cookie = this.cookieHeader(target)
    if (cookie) headers.set('cookie', cookie)
    if (this.userAgent) headers.set('user-agent', this.userAgent)
    const res = await fetch(routed(target), { ...init, headers, redirect: 'manual' })
    this.store(target, res)
    return res
  }

  /** Issues a GET and returns the Location of the redirect it must produce. */
  async redirectFrom(url: string): Promise<URL> {
    const res = await this.fetch(url)
    const location = res.headers.get('location')
    if (res.status < 300 || res.status >= 400 || !location) {
      const body = await res.text()
      throw new Error(`Expected a redirect from ${url}, got ${res.status}: ${body.slice(0, 300)}`)
    }
    const to = new URL(location, url)
    this.sentTo.push(to)
    return to
  }

  private cookieHeader(url: URL): string {
    const cookies = this.jar.get(url.host)
    if (!cookies) return ''
    return [...cookies]
      .filter(([, { until }]) => this.keepsCookies || until > Date.now())
      .map(([name, { value }]) => `${name}=${value}`)
      .join('; ')
  }

  private store(url: URL, res: Response): void {
    const setCookies = res.headers.getSetCookie()
    if (setCookies.length === 0) return
    let cookies = this.jar.get(url.host)
    if (!cookies) {
      cookies = new Map()
      this.jar.set(url.host, cookies)
    }
    for (const line of setCookies) {
      const [pair] = line.split(';')
      const eq = pair.indexOf('=')
      if (eq <= 0) continue
      cookies.set(pair.slice(0, eq).trim(), { value: pair.slice(eq + 1).trim(), until: keptUntil(line) })
    }
  }
}

/** When a cookie ends: by its Max-Age, else its Expires, else with the browser. */
function keptUntil(setCookie: string): number {
  const attribute = (name: string) =>
    setCookie
      .split(';')
      .slice(1)
      .map((part) => part.trim())
      .find((part) => part.toLowerCase().startsWith(`${name}=`))
      ?.slice(name.length + 1)
  const maxAge = attribute('max-age')
  if (maxAge !== undefined && /^-?\d+$/.test(maxAge)) return Date.now() + Number(maxAge) * 1000
  const expires = Date.parse(attribute('expires') ?? '')
  return Number.isNaN(expires) ? Infinity : expires
}
