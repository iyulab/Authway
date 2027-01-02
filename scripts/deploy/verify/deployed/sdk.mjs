// The built @authway/client signing a person in, renewing, looking for the session, and refusing an answer that is
// not its own. Build it first: pnpm --filter @authway/client build.   node sdk.mjs staging|prod
import { check } from './deployment.mjs'

const storage = () => {
  const items = {}
  const hidden = (value) => ({ value })
  return Object.defineProperties(items, {
    getItem: hidden((key) => items[key] ?? null),
    setItem: hidden((key, value) => void (items[key] = String(value))),
    removeItem: hidden((key) => void delete items[key]),
  })
}

await check('SDK', async (d) => {
  const site = await d.application('site', 'https://site.example.test/callback')
  let sent
  const origin = 'https://site.example.test'
  const location = { origin, pathname: '/', search: '', hash: '', href: `${origin}/`, assign: (url) => (sent = url) }
  globalThis.window = { location, localStorage: storage(), sessionStorage: storage() }
  const { AuthwayClient } = await import(new URL('../../../../packages/client/dist/index.mjs', import.meta.url))

  const open = async (cacheLocation) => {
    const client = new AuthwayClient({ domain: d.api, clientId: site.id, redirectUri: site.back, scope: 'openid email', useRefreshTokens: true, cacheLocation })
    await client.waitForReady()
    return client
  }
  const browser = d.browser()
  const comeBack = async () => {
    const at = await browser.go(sent, site.back)
    return /[?&]flow=/.test(at) ? d.identify(browser, at, site) : at
  }

  const client = await open('sessionstorage')
  await client.loginWithRedirect()
  const { user } = await client.handleRedirectCallback(await comeBack())
  d.step('signs in: the ID token agrees with the request', user.sub === d.person)
  const { iss } = await client.getIdTokenClaims()
  d.step('issuer letter for letter', iss === d.meta.issuer, iss)
  const before = await client.getAccessToken()
  const after = await client.getAccessToken({ ignoreCache: true })
  d.step('renews, as the same person', before !== after && (await client.getUser()).sub === d.person)

  const fresh = await open('memory')
  d.step('looks for the session', await fresh.checkSession())
  await fresh.handleRedirectCallback(await comeBack())
  d.step('and finds it', await fresh.isAuthenticated())

  const fooled = await open('memory')
  await fooled.loginWithRedirect()
  const at = await comeBack()
  const kept = JSON.parse(window.sessionStorage.getItem('authway.pkce'))
  window.sessionStorage.setItem('authway.pkce', JSON.stringify({ ...kept, nonce: 'other' }))
  const refusal = await fooled.handleRedirectCallback(at).catch((e) => e)
  d.step('refuses one that answers another request', refusal.code === 'invalid_id_token' && !(await fooled.isAuthenticated()), refusal.message)
  for (const each of [client, fresh, fooled]) await each.logout({ localOnly: true })
})
