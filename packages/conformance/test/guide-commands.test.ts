import { readdirSync, readFileSync } from 'node:fs'
import { join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { afterAll, beforeAll, describe, expect, it } from 'vitest'
import { loadConfig } from '../src/config.js'
import { randomToken } from '../src/pkce.js'
import { Provider } from '../src/provider.js'

/*
 * The guides' own administrator calls, as they are printed: a reader pastes
 * them. Everything between ```bash fences that is a curl to the local API's
 * /api/v1 runs here with only its placeholders filled in, so a header left out
 * or a member the API came to require fails the suite rather than the reader.
 */
const config = loadConfig()
const provider = new Provider(config)
const root = fileURLToPath(new URL('../../../', import.meta.url))
const LOCAL_API = 'http://localhost:8080'

interface Command {
  where: string
  text: string
}

/** The words of a shell command, quotes resolved. `$NAME` is left as it is. */
function words(command: string): string[] {
  const found = command.replace(/\\\r?\n/g, ' ').matchAll(/(?:'[^']*'|"(?:\\.|[^"\\])*"|[^\s'"])+/g)
  return [...found].map(([word]) =>
    word.replace(/'([^']*)'|"((?:\\.|[^"\\])*)"/g, (_, single?: string, double?: string) => single ?? double!.replace(/\\(.)/g, '$1')),
  )
}

/** The curl commands of a guide, each from its `curl` to the end of the command. */
function commandsOf(file: string): Command[] {
  const text = readFileSync(file, 'utf8').replace(/\r\n/g, '\n')
  const commands: Command[] = []
  for (const block of text.matchAll(/^```(?:bash|sh)\n([\s\S]*?)^```/gm)) {
    for (const curl of block[1].matchAll(/^curl\b(?:'[^']*'|"(?:\\.|[^"\\])*"|\\\n|[^\n'"\\])*/gm)) {
      const line = text.slice(0, block.index).split('\n').length + block[1].slice(0, curl.index).split('\n').length
      commands.push({ where: `${relative(root, file).split(sep).join('/')}:${line}`, text: curl[0].trim() })
    }
  }
  return commands
}

const markdownIn = (dir: string) =>
  readdirSync(join(root, dir))
    .filter((name) => name.endsWith('.md'))
    .map((name) => join(root, dir, name))

const samples = readdirSync(join(root, 'samples'), { withFileTypes: true })
  .filter((entry) => entry.isDirectory())
  .flatMap((entry) => markdownIn(`samples/${entry.name}`))

// A sign-in in progress (<flow>) is not something a guide's reader has at hand.
const commands = [join(root, 'README.md'), ...markdownIn('docs'), ...markdownIn('docs/api'), ...samples]
  .flatMap(commandsOf)
  .filter(({ text }) => text.includes(`${LOCAL_API}/api/v1/`) && !text.includes('<flow>'))

const multiTenant = await provider.offers('multi_tenant')
const testAccounts = await provider.offers('test_accounts')

describe.skipIf(!multiTenant)('the guides: administrator calls as they are printed', () => {
  let tenant = ''
  const clients: string[] = []
  const accounts: string[] = []

  beforeAll(async () => {
    const slug = `conformance-${randomToken(4).toLowerCase()}`
    const res = await provider.admin('/api/v1/tenants', { method: 'POST', body: JSON.stringify({ name: 'Guide reader', slug }) })
    expect(res.status).toBe(201)
    tenant = ((await res.json()) as { id: string }).id
  })

  afterAll(async () => {
    const remove = async (path: string) => {
      const res = await fetch(`${config.api}/api/v1${path}`, {
        method: 'DELETE',
        headers: { Authorization: `Bearer ${config.adminKey}`, 'X-Tenant-ID': tenant },
      })
      if (!res.ok) throw new Error(`DELETE ${path}: ${res.status} ${await res.text()}`)
    }
    for (const key of accounts) await remove(`/test-accounts/${key}`)
    for (const id of clients) await remove(`/clients/${id}`)
    await remove(`/tenants/${tenant}`)
  })

  const filled = (text: string) =>
    text
      .replaceAll('$AUTHWAY_ADMIN_API_KEY', config.adminKey)
      .replaceAll(LOCAL_API, config.api)
      .replace(/<tenant-id>|<your tenant id>|YOUR_TENANT_ID/g, tenant)
      .replace(/("tenant_id": )"\.\.\."/, `$1"${tenant}"`)
      .replaceAll('<client id>', clients[0] ?? '')
      // A client_id is unique across the installation, and the reader may have registered this one.
      .replace(/("client_id": ")([^"]+)"/, `$1$2_${randomToken(4)}"`)

  // The commands that change a client come after the ones that register one.
  const inOrder = [...commands].sort((a, b) => Number(a.text.includes('<client id>')) - Number(b.text.includes('<client id>')))

  it.each(inOrder)('$where', async ({ text }) => {
    let [method, url, body] = ['GET', '', undefined as string | undefined]
    const headers = new Headers()
    const args = words(filled(text)).slice(1)
    while (args.length > 0) {
      const arg = args.shift()!
      if (arg === '-X') method = args.shift()!
      else if (arg === '-H') headers.append(...(args.shift()!.split(/:\s*(.*)/s, 2) as [string, string]))
      else if (arg === '-d') body = args.shift()!
      else if (arg.startsWith('-')) throw new Error(`This suite does not know curl's ${arg}`)
      else url = arg
    }
    const testAccount = url.match(/\/test-accounts\/([^/]+)$/)?.[1]
    const res = await fetch(url, { method, headers, body })
    const answer = await res.text()
    if (testAccount && !testAccounts) return expect(res.status).toBe(404)
    expect(res.ok, `${res.status} ${answer}`).toBe(true)
    if (method === 'POST' && url.endsWith('/clients')) clients.push((JSON.parse(answer) as { client: { id: string } }).client.id)
    if (testAccount) accounts.push(testAccount)
  })

  it('finds the calls it is here to run', () => {
    expect(commands.length).toBeGreaterThan(0)
  })
})
