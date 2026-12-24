import assert from 'node:assert/strict'
import { mkdtemp, readFile, rm } from 'node:fs/promises'
import { createServer } from 'node:http'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { after, before, beforeEach, test } from 'node:test'
import { apiAddress, claimOf, Failure, run } from './authway.mjs'

// The commands against a stand-in for the API. That the API answers so is the
// conformance suite's (packages/conformance/test/agent-access.test.ts).
let server, url, home, seen, answers
const env = () => ({ AUTHWAY_HOME: home })

before(async () => {
  home = await mkdtemp(join(tmpdir(), 'authway-cli-'))
  server = createServer(async (req, res) => {
    let body = ''
    for await (const chunk of req) body += chunk
    const key = `${req.method} ${req.url.split('?')[0]}`
    seen.push({ key, url: req.url, body, authorization: req.headers.authorization })
    const answer = answers[key]
    const [status, json] = typeof answer === 'function' ? answer(body, req.url) : (answer ?? [404, { code: 'not_found', detail: `no ${key}` }])
    res.writeHead(status, { 'Content-Type': 'application/json' })
    res.end(status === 204 ? undefined : JSON.stringify(json))
  })
  await new Promise((ready) => server.listen(0, '127.0.0.1', ready))
  url = `http://127.0.0.1:${server.address().port}`
})
after(async () => {
  server.close()
  await rm(home, { recursive: true, force: true })
})
beforeEach(() => {
  seen = []
  answers = {
    'POST /oauth2/token': (body) => {
      const form = new URLSearchParams(body)
      return form.get('grant_type') === 'client_credentials' ? [200, { access_token: 'admin' }] : [200, { access_token: `of-${form.get('subject_token')}` }]
    },
  }
})

const connected = async (credential = {}) => {
  let asks = 0
  answers['POST /api/v1/agent-access-requests'] = [201, { request_secret: 's', user_code: 'BCDF-GHJK', approve_url: `${url}/agent-access/1`, expires_in: 600, interval: 0 }]
  answers['POST /api/v1/agent-access-requests/collect'] = () =>
    ++asks < 3
      ? [200, { status: 'waiting' }]
      : [200, { status: 'approved', credential: { id: 'c', tenant_id: 't', client_id: 'id', client_secret: 'shh', permissions: ['agent.accounts'], expires_at: '2999-01-01T00:00:00Z', ...credential } }]
  return run(['connect', '--url', `${url}/`, '--name', 'Tester', '--allow', 'accounts'], env())
}

test('connect waits for the person, keeps the credential, and does not print the secret', async () => {
  const answer = await connected()
  assert.deepEqual(answer, { tenant_id: 't', permissions: ['agent.accounts'], expires_at: '2999-01-01T00:00:00Z' })
  const kept = JSON.parse(await readFile(join(home, 'credentials.json'), 'utf8'))
  assert.equal(kept.default.client_secret, 'shh')
  assert.equal(kept.default.url, url)
  assert.equal((await run(['status'], env())).client_secret, undefined)
})

test('connect says so when the person refuses, and when nobody decides', async () => {
  answers['POST /api/v1/agent-access-requests'] = [201, { request_secret: 's', user_code: 'X', approve_url: url, expires_in: 600, interval: 0 }]
  answers['POST /api/v1/agent-access-requests/collect'] = [200, { status: 'refused' }]
  await assert.rejects(run(['connect', '--url', url, '--name', 'T'], env()), /refused/)
  answers['POST /api/v1/agent-access-requests/collect'] = [404, { code: 'not_found' }]
  await assert.rejects(run(['connect', '--url', url, '--name', 'T'], env()), /Nobody decided/)
})

test('an account is made with its groups and claims, and not at all when a group does not exist', async () => {
  await connected()
  answers['GET /api/v1/groups'] = [200, { groups: [{ id: 'g1', name: 'Admins' }], total: 1 }]
  answers['POST /api/v1/users'] = [201, { user: { id: 'u1', email: 'bot@example.com' } }]
  answers['PATCH /api/v1/users/u1/claims'] = [200, {}]
  answers['PUT /api/v1/groups/g1/members/u1'] = [204]
  seen = []
  await assert.rejects(run(['account', 'create', 'bot@example.com', '--group', 'nobody'], env()), /no group "nobody".*Admins/)
  assert.ok(!seen.some((r) => r.key === 'POST /api/v1/users'))

  const made = await run(['account', 'create', 'bot@example.com', '--group', 'admins', '--claim', 'plan=trial', '--claim', 'seats=5'], env())
  assert.deepEqual(made, { id: 'u1', email: 'bot@example.com', groups: ['Admins'], claims: { plan: 'trial', seats: 5 } })
  assert.equal(JSON.parse(seen.find((r) => r.key === 'POST /api/v1/users').body).account_kind, 'automation')
})

test('a token is of the account named by its address, on whichever page it is', async () => {
  await connected()
  answers['GET /api/v1/users'] = (_, address) =>
    address.includes('offset=0') ? [200, { users: [{ id: 'u0', email: 'a@example.com' }], total: 2 }] : [200, { users: [{ id: 'u1', email: 'Bot@example.com' }], total: 2 }]
  answers['POST /api/v1/users/u1/sign-in-tickets'] = [201, { ticket: 'tk' }]
  assert.equal(await run(['token', '--client', 'app', '--account', 'bot@example.com', '--scope', 'openid'], env()), 'of-tk')
  const exchanged = new URLSearchParams(seen.at(-1).body)
  assert.equal(exchanged.get('client_id'), 'app')
  assert.equal(exchanged.get('scope'), 'openid')
  await assert.rejects(run(['token', '--client', 'app', '--account', 'none@example.com'], env()), /No automation account/)
})

test('login answers where to send the browser', async () => {
  await connected()
  answers['POST /api/v1/users/u1/sign-in-tickets'] = [201, { ticket: 'tk' }]
  answers['POST /api/v1/login-flows/f1/ticket'] = [200, { next: 'redirect', redirect_to: 'https://auth.example.com/go' }]
  assert.equal(await run(['login', 'https://login.example.com/login?flow=f1', '--client', 'app', '--account', 'u1'], env()), 'https://auth.example.com/go')
  await assert.rejects(run(['login', 'https://login.example.com/', '--client', 'app', '--account', 'u1'], env()), /flow/)
})

test('a refusal is told in the words of the API', async () => {
  await connected()
  answers['POST /api/v1/users'] = [403, { code: 'automation_accounts_off', detail: 'The tenant allows no such accounts' }]
  await assert.rejects(run(['account', 'create', 'bot@example.com'], env()), /allows no such accounts \(403 automation_accounts_off\)/)
})

test('an access past its end is not used', async () => {
  await connected({ expires_at: '2020-01-01T00:00:00Z' })
  seen = []
  await assert.rejects(run(['account', 'list'], env()), /ended/)
  assert.equal(seen.length, 0)
})

test('a pipeline gives its credential in the environment', async () => {
  answers['GET /api/v1/users'] = [200, { users: [], total: 0 }]
  assert.deepEqual(await run(['account', 'list'], { AUTHWAY_HOME: join(home, 'none'), AUTHWAY_URL: url, AUTHWAY_CLIENT_ID: 'i', AUTHWAY_CLIENT_SECRET: 's' }), [])
})

test('a secret goes only where it is safe to send', () => {
  assert.equal(apiAddress('https://api.example.com/'), 'https://api.example.com')
  assert.throws(() => apiAddress('http://api.example.com'), Failure)
  assert.throws(() => apiAddress('http://localhost.example.com'), Failure)
  assert.throws(() => apiAddress(''), Failure)
})

test('a claim is JSON where it is, and otherwise a string', () => {
  assert.deepEqual(claimOf('a=1'), ['a', 1])
  assert.deepEqual(claimOf('a=b=c'), ['a', 'b=c'])
  assert.throws(() => claimOf('a'), Failure)
})
