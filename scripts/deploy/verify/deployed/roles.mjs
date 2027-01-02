// Roles of an application, end to end: declared by it, in the tokens, after a refresh, asked about, and through a
// group.   node roles.mjs staging|prod
import { check, claimsOf } from './deployment.mjs'

const BACK = 'http://localhost:5199/callback'
const same = (a, b) => JSON.stringify(a) === JSON.stringify(b)

await check('roles', async (d) => {
  const { api, meta, person } = d
  const audience = `https://orders-${d.stamp}.example.test`
  const capabilities = await (await fetch(`${api}/api/v1/capabilities`)).json()
  d.step('capabilities offer it', capabilities.application_roles === true && capabilities.access_evaluation === true)
  d.step('discovery names the scope and the claim', meta.scopes_supported.includes('roles') && meta.claims_supported.includes('roles'))

  const client = await d.application('orders', BACK, {
    public: false,
    audience: [audience],
    access_token_strategy: 'jwt',
    scopes: ['openid', 'email', 'offline_access', 'roles', 'groups'],
  })
  const basic = (secret) => 'Basic ' + Buffer.from(`${client.id}:${secret}`).toString('base64')
  const asClient = (method, path, body, secret = client.secret) =>
    fetch(api + path, { method, headers: { Authorization: basic(secret), 'Content-Type': 'application/json' }, body: JSON.stringify(body) })

  const app = (await d.admin('POST', '/api/v1/applications', { name: 'Orders', audience: [audience] })).id
  d.made.push(['applications', app])
  await d.admin('PUT', `/api/v1/applications/${app}/clients/${client.recordId}`)
  const declared = await asClient('PUT', '/api/v1/application/roles', {
    roles: [
      { key: 'editor', name: 'Editor', permissions: [{ resource: 'order', action: 'write' }, { resource: 'order', action: 'approve', when: { mfa: true } }] },
      { key: 'viewer', permissions: [{ resource: 'order', action: 'read' }] },
    ],
  })
  d.step('the application declares its own roles', declared.ok, declared.status)
  await d.admin('PUT', `/api/v1/applications/${app}/roles/editor/users/${person}`)

  const one = await d.signIn(d.browser(), client, { scope: 'openid email offline_access roles groups', audience })
  const access = claimsOf(one.access_token)
  d.step('the first tokens say the role', same(claimsOf(one.id_token).roles, ['editor']) && same(access.roles, ['editor']), JSON.stringify(access.roles))
  d.step('the access token says how they signed in', Array.isArray(access.amr), JSON.stringify(access.amr))

  const ask = async (action) => {
    const subject = { type: 'user', id: access.sub, properties: { auth_time: access.auth_time, amr: access.amr } }
    return (await asClient('POST', '/access/v1/evaluation', { subject, action: { name: action }, resource: { type: 'order', id: '42' } })).json()
  }
  d.step('asking: a permission of the role', (await ask('write')).decision === true)
  const approve = await ask('approve')
  d.step('asking: one that needs a second factor', approve.decision === false && approve.context.reason === 'second_factor_needed', approve.context?.reason)
  d.step('asking: one of another role', (await ask('read')).decision === false)
  d.step('a wrong secret is refused', (await asClient('POST', '/access/v1/evaluation', {}, 'wrong')).status === 401)

  const refresh = async (tokens) => {
    const [status, body] = await d.token({ grant_type: 'refresh_token', client_id: client.id, client_secret: client.secret, refresh_token: tokens.refresh_token })
    if (status !== 200) throw new Error(`refresh: ${status} ${body.error}`)
    return body
  }
  const group = (await d.admin('POST', '/api/v1/groups', { name: 'Deploy check' })).id
  d.made.push(['groups', group])
  await d.admin('PUT', `/api/v1/applications/${app}/roles/viewer/groups/${group}`)
  await d.admin('PUT', `/api/v1/groups/${group}/members/${person}`)
  await d.admin('DELETE', `/api/v1/applications/${app}/roles/editor/users/${person}`)
  const two = await refresh(one)
  const both = (tokens, claim, want) => same(claimsOf(tokens.access_token)[claim], want) && same(claimsOf(tokens.id_token)[claim], want)
  d.step("a refresh reads them again, a group's too", both(two, 'roles', ['viewer']))
  d.step('and the groups: none at the sign-in, one after the refresh', same(claimsOf(one.id_token).groups, []) && both(two, 'groups', [group]))
  await d.admin('DELETE', `/api/v1/groups/${group}/members/${person}`)
  d.step('taken out of the group: gone at the next refresh', both(await refresh(two), 'groups', []))
  d.step('asking follows at once', (await ask('write')).decision === false)
})
