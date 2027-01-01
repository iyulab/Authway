// A real browser, driven over the DevTools protocol with what Node has built in:
// an installed Chrome, Chromium or Edge (CHROME names another).
import { spawn } from 'node:child_process'
import { existsSync, mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const INSTALLED = [
  process.env.CHROME,
  '/usr/bin/google-chrome', '/usr/bin/chromium', '/usr/bin/chromium-browser',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
]
export const sleep = (ms) => new Promise((done) => setTimeout(done, ms))

export async function launch(hosts) {
  const executable = INSTALLED.find((path) => path && existsSync(path))
  if (!executable) throw new Error('No Chrome, Chromium or Edge found; name one in CHROME')
  const profile = mkdtempSync(join(tmpdir(), 'authway-openid-'))
  const child = spawn(executable, [
    '--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--no-first-run', '--lang=en-US',
    '--ignore-certificate-errors', `--host-resolver-rules=${hosts.map((host) => `MAP ${host} 127.0.0.1`).join(',')}`, 'about:blank',
  ], { stdio: ['ignore', 'ignore', 'pipe'] })
  const address = await new Promise((found, failed) => {
    let said = ''
    child.stderr.on('data', (chunk) => {
      said += chunk
      const match = said.match(/DevTools listening on (ws:\S+)/)
      if (match) found(match[1])
    })
    child.once('exit', () => failed(new Error(`The browser did not start: ${said}`)))
  })
  const socket = new WebSocket(address)
  await new Promise((open, failed) => { socket.onopen = open; socket.onerror = failed })
  let last = 0
  const waiting = new Map()
  socket.onmessage = ({ data }) => {
    const { id, result, error } = JSON.parse(data)
    if (!waiting.has(id)) return
    const { done, failed } = waiting.get(id)
    waiting.delete(id)
    if (error) failed(new Error(error.message))
    else done(result)
  }
  const send = (method, params = {}, sessionId) => new Promise((done, failed) => {
    const late = setTimeout(() => failed(new Error(`The browser did not answer ${method}`)), 20_000)
    waiting.set(++last, { done: (result) => { clearTimeout(late); done(result) }, failed: (error) => { clearTimeout(late); failed(error) } })
    socket.send(JSON.stringify({ id: last, method, params, sessionId }))
  })

  return {
    version: (await send('Browser.getVersion')).product,
    /** A page in a profile of its own: nobody is signed in and nothing is remembered. */
    async freshPage() {
      const { browserContextId } = await send('Target.createBrowserContext')
      const { targetId } = await send('Target.createTarget', { url: 'about:blank', browserContextId, width: 1000, height: 800 })
      const { sessionId } = await send('Target.attachToTarget', { targetId, flatten: true })
      const page = (method, params) => send(method, params, sessionId)
      await page('Page.enable')
      return {
        goto: (url) => page('Page.navigate', { url }),
        /** What an expression is in the page; nothing while the page is being replaced by the next. */
        async evaluate(expression) {
          const { result } = await page('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true }).catch(() => ({}))
          return result?.value
        },
        async type(selector, text) {
          await this.evaluate(`document.querySelector(${JSON.stringify(selector)}).focus(); document.execCommand('selectAll')`)
          await page('Input.insertText', { text })
        },
        async screenshot() {
          const { data } = await page('Page.captureScreenshot', { format: 'jpeg', quality: 70 })
          return `data:image/jpeg;base64,${data}`
        },
        close: () => send('Target.disposeBrowserContext', { browserContextId }),
      }
    },
    async close() {
      await send('Browser.close').catch(() => {})
      await new Promise((gone) => (child.exitCode === null ? child.once('exit', gone) : gone()))
      try { rmSync(profile, { recursive: true, force: true, maxRetries: 5 }) } catch { /* the system's temporary folder */ }
    },
  }
}
