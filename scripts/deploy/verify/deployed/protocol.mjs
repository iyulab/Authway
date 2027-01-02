// What a deployment tells applications: the claims each scope names, request objects refused at the application,
// and a sign-out that carries only a state.   node protocol.mjs staging|prod
import { check, claimsOf } from './deployment.mjs'

const NOWHERE = 'https://none.invalid'
const told = (claims) => ['email', 'email_verified', 'name'].filter((name) => name in claims).join(' ')

await check('protocol', async (d) => {
  const { meta } = d
  d.step('discovery: no request objects', meta.request_parameter_supported === false && meta.request_uri_parameter_supported === false)
  const site = await d.application('site', 'https://site.example.test/callback')

  for (const [scope, want] of [
    ['openid', ''],
    ['openid email', 'email email_verified'],
    ['openid profile', 'name'],
    ['openid profile email', 'email email_verified name'],
  ]) {
    const tokens = await d.signIn(d.browser(), site, { scope })
    const res = await fetch(meta.userinfo_endpoint, { headers: { Authorization: `Bearer ${tokens.access_token}` } })
    const [inToken, atUserinfo] = [told(claimsOf(tokens.id_token)), told(await res.json())]
    d.step(`"${scope}" says`, inToken === want && atUserinfo === want, `[${inToken}] [${atUserinfo}]`)
  }

  for (const [name, value, want] of [
    ['request', 'e30.e30.', 'request_not_supported'],
    ['request_uri', 'https://site.example.test/r', 'request_uri_not_supported'],
  ]) {
    const asked = d.authorize(site, { scope: 'openid', state: 'state-of-the-app', [name]: value })
    const at = new URL(await d.browser().go(asked, site.back))
    const answer = at.searchParams
    d.step(`${name} is refused at the application`, at.href.startsWith(site.back) && answer.get('error') === want && answer.get('state') === 'state-of-the-app', answer.get('error') ?? '')
  }

  const here = d.browser()
  await d.signIn(here, site)
  d.step('the session is there', !(await d.signIn(here, site)).asked)
  const out = await here.go(`${meta.end_session_endpoint}?state=only-a-state`, NOWHERE)
  if (!/[?&]flow=/.test(out)) throw new Error(`sign-out ended at ${out.slice(0, 200)}`)
  const asks = await d.answerLogout(out)
  const done = await d.answerLogout(out, { confirmed: true })
  d.step('a sign-out nobody vouches for is asked about first', asks.next === 'confirm' && done.next === 'redirect', `${asks.next} ${done.next}`)
  await here.go(done.redirect_to, NOWHERE)
  d.step('a sign-out with only a state ends the session', (await d.signIn(here, site)).asked)
})
