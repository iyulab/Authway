/** Where an agent sends the person who decides on its request: /agent-access/{id} of the console. */
export const AGENT_ACCESS = '/agent-access/'

const KEY = 'authway.console.agent-access'

/**
 * The request the person came for is kept while they sign in, which leaves the
 * console and comes back to its first page.
 */
export function keepRequest(path: string): void {
  if (path.startsWith(AGENT_ACCESS)) sessionStorage.setItem(KEY, path)
}

/** The kept request's page, once. */
export function takeRequest(): string | null {
  const path = sessionStorage.getItem(KEY)
  if (path) sessionStorage.removeItem(KEY)
  return path
}

/** The words for a permission: `agent.clients:all` is agents:permission.agent_clients_all. */
export const permissionKey = (permission: string, part: 'name' | 'says') =>
  `permission.${permission.replace(/[.:]/g, '_')}.${part}` as const
