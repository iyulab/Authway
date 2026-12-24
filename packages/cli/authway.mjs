#!/usr/bin/env node
// Authway for an agent or a pipeline: one approval by a person, and from then
// on accounts, access tokens and sign-ins without one (docs/api/agent-access.md).
// No dependencies. What a command answers goes to stdout, what it says to the
// person goes to stderr.
import { realpathSync } from 'node:fs'
import { chmod, mkdir, readFile, rename, writeFile } from 'node:fs/promises'
import { homedir } from 'node:os'
import { dirname, join } from 'node:path'
import { setTimeout as sleep } from 'node:timers/promises'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'

const USAGE = `authway — accounts, access tokens and sign-ins for an agent

  authway connect --url <Authway API> --name <who you are>
                  [--allow accounts,clients,all-clients] [--days 90]
      Ask a person for access, wait for them, and keep the credential.
  authway account create <email> [--name <name>] [--group <name>]... [--claim <key>=<json>]...
  authway account list
  authway account delete <id or email>
  authway token --client <client_id> --account <id or email> [--scope "..."] [--audience <uri>]
                [--client-secret-env <variable>]
      An access token of the account, good for five minutes.
  authway login <login screen URL> --client <client_id> --account <id or email>
      Sign the account in to an open login screen: prints the address to send
      the browser that opened it to.
  authway api <method> <path> [JSON body]
      Any call the credential may make, as POST /api/v1/clients.
  authway status

  --profile <name>   keep and use several credentials (AUTHWAY_PROFILE)

Credentials are kept in AUTHWAY_HOME (~/.authway)/credentials.json. A pipeline
can give one instead: AUTHWAY_URL, AUTHWAY_CLIENT_ID, AUTHWAY_CLIENT_SECRET.`

const PERMISSIONS = { accounts: 'agent.accounts', clients: 'agent.clients', 'all-clients': 'agent.clients:all' }
const TICKET = 'urn:authway:params:oauth:token-type:sign-in-ticket'
const EXCHANGE = 'urn:ietf:params:oauth:grant-type:token-exchange'

/** What went wrong, in words for whoever ran the command. */
export class Failure extends Error {}

const say = (text) => process.stderr.write(`${text}\n`)
const keptIn = (env) => join(env.AUTHWAY_HOME || join(homedir(), '.authway'), 'credentials.json')

async function readKept(env) {
  try {
    return JSON.parse(await readFile(keptIn(env), 'utf8'))
  } catch (error) {
    if (error.code === 'ENOENT') return {}
    throw new Failure(`${keptIn(env)} cannot be read: ${error.message}`)
  }
}

/** Written beside and moved over, for its owner alone: a stop half way leaves the old file. */
async function keep(env, all) {
  const path = keptIn(env)
  await mkdir(dirname(path), { recursive: true, mode: 0o700 })
  const beside = `${path}.${process.pid}`
  await writeFile(beside, JSON.stringify(all, null, 2), { mode: 0o600 })
  await chmod(beside, 0o600)
  await rename(beside, path)
}

async function credentialOf(env, profile) {
  if (env.AUTHWAY_URL && env.AUTHWAY_CLIENT_ID && env.AUTHWAY_CLIENT_SECRET) {
    return { url: apiAddress(env.AUTHWAY_URL), client_id: env.AUTHWAY_CLIENT_ID, client_secret: env.AUTHWAY_CLIENT_SECRET }
  }
  const credential = (await readKept(env))[profile]
  if (!credential) throw new Failure(`No access yet${profile === 'default' ? '' : ` as "${profile}"`}. Ask for it with: authway connect --url <Authway API> --name <who you are>`)
  if (credential.expires_at && new Date(credential.expires_at) <= new Date()) {
    throw new Failure(`The access ended on ${credential.expires_at}. Ask again with: authway connect --url ${credential.url} --name <who you are>`)
  }
  return credential
}

/** A secret goes to this address: over TLS, or to this machine. */
export function apiAddress(url) {
  let parsed
  try {
    parsed = new URL(url)
  } catch {
    throw new Failure(`"${url}" is not an address. Give the one of the Authway API, such as https://api.example.com`)
  }
  const here = ['localhost', '127.0.0.1', '[::1]'].includes(parsed.hostname)
  if (parsed.protocol !== 'https:' && !(parsed.protocol === 'http:' && here)) throw new Failure(`${url} is not https, and a secret would go there in the clear`)
  return parsed.href.replace(/\/+$/, '')
}

async function ask(address, init) {
  let res
  try {
    res = await fetch(address, { ...init, redirect: 'error', signal: AbortSignal.timeout(30_000) })
  } catch (error) {
    throw new Failure(`${new URL(address).origin} did not answer: ${error.cause?.message ?? error.message}`)
  }
  const text = await res.text()
  let body = null
  try {
    body = text ? JSON.parse(text) : null
  } catch {
    // Left null: an answer that is not JSON is told by its status.
  }
  if (!res.ok) {
    const why = body?.error_description ?? body?.detail ?? body?.error ?? body?.title ?? 'no reason given'
    throw Object.assign(new Failure(`${why} (${res.status}${body?.code || body?.error ? ` ${body.code ?? body.error}` : ''})`), { status: res.status })
  }
  return body
}

const post = (address, body) => ask(address, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
const form = (address, fields) => ask(address, { method: 'POST', body: new URLSearchParams(fields) })

/** Calls the administration API as the credential. */
async function admin(credential) {
  const { access_token } = await form(`${credential.url}/oauth2/token`, {
    grant_type: 'client_credentials',
    client_id: credential.client_id,
    client_secret: credential.client_secret,
    ...(credential.permissions ? { scope: credential.permissions.join(' ') } : {}),
  })
  return (method, path, body) =>
    ask(`${credential.url}${path}`, {
      method,
      headers: { Authorization: `Bearer ${access_token}`, ...(body === undefined ? {} : { 'Content-Type': 'application/json' }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
}

/** Every one of a list the API answers a page at a time. */
async function all(call, path, member) {
  const found = []
  for (;;) {
    const page = await call('GET', `${path}${path.includes('?') ? '&' : '?'}limit=100&offset=${found.length}`)
    found.push(...page[member])
    if (page[member].length === 0 || found.length >= page.total) return found
  }
}

async function accountId(call, account) {
  if (!account) throw new Failure('Say which account: --account <id or email>')
  if (!account.includes('@')) return account
  const found = (await all(call, '/api/v1/users', 'users')).find((u) => u.email.toLowerCase() === account.toLowerCase())
  if (!found) throw new Failure(`No automation account has the address ${account}. Make one with: authway account create ${account}`)
  return found.id
}

async function ticketFor(credential, client, account) {
  if (!client) throw new Failure('Say which application: --client <client_id>')
  const call = await admin(credential)
  const id = await accountId(call, account)
  return (await call('POST', `/api/v1/users/${encodeURIComponent(id)}/sign-in-tickets`, { client_id: client })).ticket
}

async function connect(options, env, profile) {
  const url = apiAddress(options.url ?? env.AUTHWAY_URL ?? '')
  if (!options.name) throw new Failure('Say who asks, for the person who decides: --name "<who you are>"')
  const permissions = (options.allow ?? 'accounts,clients').split(',').map((word) => {
    const permission = PERMISSIONS[word.trim()]
    if (!permission) throw new Failure(`"${word}" is not something to allow. There are: ${Object.keys(PERMISSIONS).join(', ')}`)
    return permission
  })
  const asked = await post(`${url}/api/v1/agent-access-requests`, { name: options.name, permissions, days: Number(options.days ?? 90) })
  say(`Someone who owns the tenant has to allow this, once:\n\n  ${asked.approve_url}\n\n  The page must show this code: ${asked.user_code}\n\nWaiting (${Math.round(asked.expires_in / 60)} minutes)...`)

  const until = Date.now() + asked.expires_in * 1000
  for (;;) {
    await sleep(asked.interval * 1000)
    let answer
    try {
      answer = await post(`${url}/api/v1/agent-access-requests/collect`, { request_secret: asked.request_secret })
    } catch (error) {
      // A break in the connection, or a restart, is no answer: the person may be deciding meanwhile.
      if (error.status === 404) throw new Failure('Nobody decided in time. Ask again.')
      if ((error.status && error.status < 500 && error.status !== 429) || Date.now() > until + Number(asked.expires_in) * 1000) throw error
      continue
    }
    if (answer.status === 'waiting') continue
    if (answer.status !== 'approved') throw new Failure(answer.status === 'refused' ? 'The person refused.' : 'The access was collected already. Ask again.')
    const kept = await readKept(env)
    await keep(env, { ...kept, [profile]: { url, name: options.name, ...answer.credential } })
    const { tenant_id, permissions: allowed, expires_at } = answer.credential
    say(`Allowed until ${expires_at}: ${allowed.join(', ')}`)
    return { tenant_id, permissions: allowed, expires_at }
  }
}

async function account([what, which], options, credential) {
  const call = await admin(credential)
  if (what === 'list') {
    return (await all(call, '/api/v1/users', 'users')).map(({ id, email, name, active }) => ({ id, email, name, active }))
  }
  if (what === 'delete') {
    if (!which) throw new Failure('Say which: authway account delete <id or email>')
    const id = await accountId(call, which)
    await call('DELETE', `/api/v1/users/${encodeURIComponent(id)}`)
    return { deleted: id }
  }
  if (what !== 'create' || !which) throw new Failure('authway account create <email> | list | delete <id or email>')

  // Read before anything is made: a slip here leaves no account behind.
  const claims = Object.fromEntries((options.claim ?? []).map(claimOf))
  const wanted = options.group ?? []
  const groups = wanted.length ? await all(call, '/api/v1/groups', 'groups') : []
  const joining = wanted.map((name) => {
    const group = groups.find((g) => g.name.toLowerCase() === name.toLowerCase())
    if (!group) throw new Failure(`The tenant has no group "${name}". It has: ${groups.map((g) => g.name).join(', ') || 'none'}`)
    return group
  })
  const { user } = await call('POST', '/api/v1/users', { email: which, name: options.name ?? which.split('@')[0], account_kind: 'automation' })
  if (Object.keys(claims).length) await call('PATCH', `/api/v1/users/${user.id}/claims`, { claims })
  for (const group of joining) await call('PUT', `/api/v1/groups/${group.id}/members/${user.id}`)
  return { id: user.id, email: user.email, groups: joining.map((g) => g.name), claims }
}

/** `plan=trial` and `seats=5`: JSON where it is JSON, and otherwise a string. */
export function claimOf(text) {
  const at = text.indexOf('=')
  if (at < 1) throw new Failure(`"${text}" is not <key>=<value>`)
  const value = text.slice(at + 1)
  try {
    return [text.slice(0, at), JSON.parse(value)]
  } catch {
    return [text.slice(0, at), value]
  }
}

async function token(options, credential, env) {
  const ticket = await ticketFor(credential, options.client, options.account)
  const answer = await form(`${credential.url}/oauth2/token`, {
    grant_type: EXCHANGE,
    subject_token: ticket,
    subject_token_type: TICKET,
    client_id: options.client,
    ...(options['client-secret-env'] ? { client_secret: secretIn(env, options['client-secret-env']) } : {}),
    ...(options.scope ? { scope: options.scope } : {}),
    ...(options.audience ? { audience: options.audience } : {}),
  })
  return answer.access_token
}

function secretIn(env, name) {
  const secret = env[name]
  if (!secret) throw new Failure(`${name} is empty: put the application's secret in it`)
  return secret
}

async function login(screen, options, credential) {
  let flow
  try {
    flow = new URL(screen).searchParams.get('flow')
  } catch {
    // Told below.
  }
  if (!flow) throw new Failure('Give the address of the login screen the browser is at; it has a flow in it')
  const ticket = await ticketFor(credential, options.client, options.account)
  const answer = await post(`${credential.url}/api/v1/login-flows/${encodeURIComponent(flow)}/ticket`, { ticket })
  if (!answer.redirect_to) throw new Failure(`The sign-in asks for something more than a ticket: ${answer.next}`)
  say('Send the browser that opened the login screen to:')
  return answer.redirect_to
}

const OPTIONS = {
  url: { type: 'string' },
  name: { type: 'string' },
  allow: { type: 'string' },
  days: { type: 'string' },
  group: { type: 'string', multiple: true },
  claim: { type: 'string', multiple: true },
  client: { type: 'string' },
  'client-secret-env': { type: 'string' },
  account: { type: 'string' },
  scope: { type: 'string' },
  audience: { type: 'string' },
  profile: { type: 'string' },
  help: { type: 'boolean', short: 'h' },
}

/** Runs one command and answers what goes to stdout. */
export async function run(argv, env = process.env) {
  let parsed
  try {
    parsed = parseArgs({ args: argv, options: OPTIONS, allowPositionals: true })
  } catch (error) {
    throw new Failure(error.message)
  }
  const { values: options, positionals } = parsed
  const [command, ...rest] = positionals
  if (options.help || !command) return USAGE
  const profile = options.profile ?? env.AUTHWAY_PROFILE ?? 'default'
  if (command === 'connect') return connect(options, env, profile)

  if (!['account', 'token', 'login', 'api', 'status'].includes(command)) throw new Failure(`There is no "${command}".\n\n${USAGE}`)
  const credential = await credentialOf(env, profile)
  switch (command) {
    case 'account':
      return account(rest, options, credential)
    case 'token':
      return token(options, credential, env)
    case 'login':
      return login(rest[0], options, credential)
    case 'api': {
      const [method, path, body] = rest
      if (!method || !path?.startsWith('/')) throw new Failure('authway api <method> <path> [JSON body]')
      return (await admin(credential))(method.toUpperCase(), path, body === undefined ? undefined : JSON.parse(body))
    }
    default: {
      // Asked for, not read from the file: it may have been ended meanwhile.
      await admin(credential)
      const { client_secret: _, ...shown } = credential
      return shown
    }
  }
}

// Run as a program — also through the link a package manager makes — and not when imported.
if (process.argv[1] && realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) {
  run(process.argv.slice(2)).then(
    (answer) => process.stdout.write(`${typeof answer === 'string' ? answer : JSON.stringify(answer, null, 2)}\n`),
    (error) => {
      say(error instanceof Failure ? error.message : (error.stack ?? String(error)))
      process.exitCode = 1
    },
  )
}
