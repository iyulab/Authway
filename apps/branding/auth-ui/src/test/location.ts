/**
 * Stands in for window.location where a screen is expected to leave: `replace`
 * is noted in `href`. A screen that assigns `href` would leave itself in the
 * history, so that throws.
 */
export function locationStandIn(): any {
  let at = ''
  return {
    origin: 'http://localhost:3001',
    hostname: 'localhost',
    pathname: '/',
    search: '',
    hash: '',
    get href() {
      return at
    },
    set href(to: string) {
      throw new Error(`left by href, which keeps the finished screen in the history: ${to}`)
    },
    replace(to: string) {
      at = to
    },
  }
}
