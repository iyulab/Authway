// What a sign-out in a browser ends, and what goes on: two browsers, two web applications and a tool installed on
// the device.   node sign-out.mjs staging|prod
import { check } from './deployment.mjs'

const NOWHERE = 'https://none.invalid'

await check('sign-out', async (d) => {
  const { meta } = d
  const site = await d.application('site', 'https://site.example.test/callback')
  const other = await d.application('other', 'https://other.example.test/callback')
  const tool = await d.application('tool', 'http://127.0.0.1:47821/callback')

  const works = async (tokens) => {
    const info = await fetch(meta.userinfo_endpoint, { headers: { Authorization: `Bearer ${tokens.access_token}` } })
    const [refreshed] = await d.token({ grant_type: 'refresh_token', client_id: tokens.client.id, refresh_token: tokens.refresh_token })
    return `${info.status === 200}/${refreshed === 200}`
  }

  const phone = await d.signIn(d.browser(), site)
  const here = d.browser()
  const first = await d.signIn(here, site)
  const installed = await d.signIn(here, tool)
  const neighbour = await d.signIn(here, other)
  d.step('one sign-in serves the browser', first.asked && !installed.asked && !neighbour.asked)
  const again = await d.signIn(here, site, { prompt: 'login' })
  d.step('and they sign in again there', again.asked)

  const out = await here.go(`${meta.end_session_endpoint}?${new URLSearchParams({ id_token_hint: again.id_token })}`, NOWHERE)
  const done = await d.answerLogout(out)
  d.step('signs out', done.next === 'redirect', done.next)
  await here.go(done.redirect_to, NOWHERE)

  for (const [what, tokens, want] of [
    ['the last sign-in ends', again, 'false/false'],
    ['the first in this browser ends', first, 'false/false'],
    ['another web application ends', neighbour, 'false/false'],
    ['the installed tool goes on', installed, 'true/true'],
    ['another device goes on', phone, 'true/true'],
  ]) {
    const got = await works(tokens)
    d.step(what, got === want, got)
  }

  const { logs } = await d.admin('GET', `/api/v1/audit/logs?action=user.logout&resource_id=${d.person}&limit=5`)
  const said = logs.map((log) => JSON.parse(log.details || '{}'))
  d.step('recorded: how far, and who asked', said.some((details) => details.scope === 'session' && details.client_id === site.id))
})
