import axios, { type AxiosResponse } from 'axios'
import { useAuthStore } from '@/stores/auth'
import { useTenantStore } from '@/stores/tenant'
import { consolePath, getConfig } from '../config'
import i18n from '@/i18n'
import type { Capabilities, Client, ConsoleMe, LoginDomain, SupportAccess, Tenant, TenantSettings, User } from './contract'
import { route, type Answer, type CallOptions, type Method, type PathsWith, type Query, type RequestBody } from './route'

// The shapes of the API are the contract's (contract.ts); the screens import them from here.
export type { Capabilities, Client, ConsoleMe, LoginDomain, SupportAccess, Tenant, TenantSettings, User }

const API_BASE_URL = getConfig().apiUrl

// Create axios instance
export const api = axios.create({
  baseURL: API_BASE_URL,
  timeout: 30000, // 30 seconds for operations like OAuth client creation
})

// Request interceptor to add the auth token and the selected tenant.
// Reads the stores rather than mirrored localStorage keys, so there is exactly
// one answer to "are we authenticated" — see stores/auth.ts.
//
// Tenant-scoped admin calls (invitations, webhooks, audit) act on
// the tenant named by X-Tenant-ID. Sending it on every request means no single
// call can forget it; a list call's tenant_id query parameter still decides its
// filter.
//
// The language of the console goes with every request: a request that sends
// mail (an invitation) is worded in the language the administrator reads.
api.interceptors.request.use(
  (config) => {
    config.headers['Accept-Language'] = i18n.resolvedLanguage ?? i18n.language
    const token = useAuthStore.getState().token
    if (token) {
      config.headers.Authorization = `Bearer ${token}`
    }
    const tenant = useTenantStore.getState().selectedTenant
    if (tenant && !config.headers['X-Tenant-ID']) {
      config.headers['X-Tenant-ID'] = tenant.id
    }
    return config
  },
  (error) => {
    return Promise.reject(error)
  }
)

// Response interceptor to handle errors
api.interceptors.response.use(
  (response) => response,
  (error) => {
    // An operator's support access ended (expired, or ended elsewhere): back
    // to the tenant list, where it can open another.
    if (error.response?.status === 403 && error.response?.data?.code === 'support_access_required') {
      useTenantStore.getState().clearSelectedTenant()
    }
    if (error.response?.status === 401) {
      // logout() clears token AND expiry together. Clearing only the token
      // while the app still considered itself signed in is what produced the
      // /login -> /dashboard -> 401 -> /login reload loop.
      useAuthStore.getState().logout()
      // Already on the login page? Then this 401 is a failed sign-in attempt,
      // and reloading would throw away the error the user needs to see.
      if (window.location.pathname !== consolePath('login')) {
        window.location.href = consolePath('login')
      }
    }
    return Promise.reject(error)
  }
)

/**
 * A call the contract has. Its address, query and body are checked against the contract
 * (packages/contract/openapi.yaml), and so is the body it answers with — a shape written out
 * a second time here would be left behind when the contract changes. `tenant` is for a call about
 * another tenant than the one selected.
 */
export function send<M extends Method, P extends PathsWith<M> & string>(
  method: M,
  path: P,
  // eslint-disable-next-line @typescript-eslint/no-empty-object-type -- {} is "nothing required"
  ...[options]: {} extends CallOptions<M, P> ? [CallOptions<M, P>?] : [CallOptions<M, P>]
): Promise<AxiosResponse<Answer<M, P>>> {
  const given = (options ?? {}) as { path?: Record<string, string>; query?: unknown; body?: unknown; tenant?: string }
  const address = route as (method: Method, path: string, values?: Record<string, string>) => string
  return api.request<Answer<M, P>>({
    method,
    url: address(method, path, given.path),
    params: given.query,
    data: given.body,
    headers: given.tenant ? { 'X-Tenant-ID': given.tenant } : undefined,
  })
}

// The API's refusals, and their words in the console's language.
export { serverRefusal, refusalMessage, refusalAt, apiErrorMessage } from '@/i18n/problem'
export type { ServerRefusal } from '@/i18n/problem'

// Who the caller is (GET /api/v1/console/me), whichever way it came in: ConsoleMe, from the contract.

export const consoleApi = {
  me: () => send('get', '/api/v1/console/me'),
  /** Who administers what, each with its account: everybody for the platform, its tenants' for an owner. */
  memberships: () => send('get', '/api/v1/console/memberships'),
  give: (body: RequestBody<'put', '/api/v1/console/memberships'>) => send('put', '/api/v1/console/memberships', { body }),
  remove: (id: string) => send('delete', '/api/v1/console/memberships/{id}', { path: { id } }),
  /** The open invitations to administer; the platform's, as the three below. */
  invitations: () => send('get', '/api/v1/console/invitations'),
  /** Mails an invitation, in place of an open one; an address with an account gets the role at once. */
  invite: (body: RequestBody<'post', '/api/v1/console/invitations'>) => send('post', '/api/v1/console/invitations', { body }),
  /** Mails an open invitation again, with a new link. */
  resendInvitation: (id: string, locale: string) =>
    send('post', '/api/v1/console/invitations/{id}/resend', { path: { id }, body: { locale } }),
  revokeInvitation: (id: string) => send('delete', '/api/v1/console/invitations/{id}', { path: { id } }),
}

/**
 * An operator's entry into one tenant's contents: an hour, with a reason the
 * tenant's audit log records. An operator signed in with a console account
 * reaches into a tenant only while it holds one open.
 */
/** Whether the caller reaches into a tenant only through support access. */
export const needsSupportAccess = (me: ConsoleMe | undefined) =>
  Boolean(me && me.operator && me.actor_type === 'console_user')

/** Whether the caller changes who administers: the platform anywhere, an owner in its tenants. */
export const managesAdministrators = (me: ConsoleMe | undefined) =>
  Boolean(me && (me.operator || me.memberships.some((m) => m.role === 'owner')))

export const supportAccessApi = {
  list: () => send('get', '/api/v1/console/support-access'),
  start: (tenantId: string, reason: string) =>
    send('post', '/api/v1/console/support-access', { body: { tenant_id: tenantId, reason } }),
  end: (id: string) => send('delete', '/api/v1/console/support-access/{id}', { path: { id } }),
}

// Users API
export const usersApi = {
  list: (query?: Query<'get', '/api/v1/users'>) => send('get', '/api/v1/users', { query }),

  /** The roles the account has, by application: its own and those of its groups. */
  roles: (id: string) => send('get', '/api/v1/users/{id}/roles', { path: { id } }),

  /** The groups the account is in. */
  groups: (id: string) => send('get', '/api/v1/users/{id}/groups', { path: { id } }),

  /** Accounts whose name or address holds the text; it goes in the body, out of URLs and their logs. */
  search: (body: RequestBody<'post', '/api/v1/users/search'>) => send('post', '/api/v1/users/search', { body }),

  get: (id: string) => send('get', '/api/v1/users/{id}', { path: { id } }),

  update: (id: string, body: RequestBody<'put', '/api/v1/users/{id}'>) =>
    send('put', '/api/v1/users/{id}', { path: { id }, body }),

  delete: (id: string) => send('delete', '/api/v1/users/{id}', { path: { id } }),

  /** Ends every session of the account, which may sign in again at once. */
  endSessions: (id: string) => send('delete', '/api/v1/users/{id}/sessions', { path: { id } }),

  /** Turns off a second factor its owner has lost; the account's sessions end. */
  resetSecondFactor: (id: string) => send('delete', '/api/v1/users/{id}/mfa', { path: { id } }),

  /** The account's address, the one proposed for it and those held for it. */
  address: (id: string) => send('get', '/api/v1/users/{id}/email-change', { path: { id } }),

  /** Proposes an address to a person, who finishes the change; an automation account has it at once. */
  changeAddress: (id: string, email: string) => send('post', '/api/v1/users/{id}/email-change', { path: { id }, body: { email } }),

  withdrawAddress: (id: string) => send('delete', '/api/v1/users/{id}/email-change', { path: { id } }),

  /** Frees an address the account moved away from, for others to have. */
  releaseAddress: (id: string, held: string) => send('delete', '/api/v1/users/{id}/held-addresses/{held}', { path: { id, held } }),
}

/** The roles somebody has in one application. */
export type HeldRoles = Answer<'get', '/api/v1/users/{id}/roles'>['applications'][number]

export type Application = Answer<'get', '/api/v1/applications/{id}'>
export type ApplicationRole = Answer<'get', '/api/v1/applications/{id}/roles'>['roles'][number]

/** Applications that leave their roles to the tenant (docs/api/application-roles.md). Offered when capabilities.application_roles is true. */
export const applicationsApi = {
  list: (query?: Query<'get', '/api/v1/applications'>) => send('get', '/api/v1/applications', { query }),

  get: (id: string) => send('get', '/api/v1/applications/{id}', { path: { id } }),

  create: (body: RequestBody<'post', '/api/v1/applications'>) => send('post', '/api/v1/applications', { body }),

  update: (id: string, body: RequestBody<'put', '/api/v1/applications/{id}'>) =>
    send('put', '/api/v1/applications/{id}', { path: { id }, body }),

  delete: (id: string) => send('delete', '/api/v1/applications/{id}', { path: { id } }),

  roles: (id: string) => send('get', '/api/v1/applications/{id}/roles', { path: { id } }),

  clients: (id: string) => send('get', '/api/v1/applications/{id}/clients', { path: { id } }),

  link: (id: string, client: string) => send('put', '/api/v1/applications/{id}/clients/{client}', { path: { id, client } }),

  unlink: (id: string, client: string) => send('delete', '/api/v1/applications/{id}/clients/{client}', { path: { id, client } }),

  /** Who was given its roles, people and groups. */
  assignments: (id: string, query?: Query<'get', '/api/v1/applications/{id}/assignments'>) =>
    send('get', '/api/v1/applications/{id}/assignments', { path: { id }, query }),

  give: (id: string, role: string, to: 'user' | 'group', holder: string) =>
    to === 'user'
      ? send('put', '/api/v1/applications/{id}/roles/{role}/users/{user_id}', { path: { id, role, user_id: holder } })
      : send('put', '/api/v1/applications/{id}/roles/{role}/groups/{group_id}', { path: { id, role, group_id: holder } }),

  /** Whether people managers may put somebody in a group although it has the role. */
  letManagersAdd: (id: string, role: string, group: string, managers_may_add: boolean) =>
    send('put', '/api/v1/applications/{id}/roles/{role}/groups/{group_id}', { path: { id, role, group_id: group }, body: { managers_may_add } }),

  take: (id: string, role: string, from: 'user' | 'group', holder: string) =>
    from === 'user'
      ? send('delete', '/api/v1/applications/{id}/roles/{role}/users/{user_id}', { path: { id, role, user_id: holder } })
      : send('delete', '/api/v1/applications/{id}/roles/{role}/groups/{group_id}', { path: { id, role, group_id: holder } }),
}

export type Group = Answer<'get', '/api/v1/groups/{id}'>
export type GroupMember = Answer<'get', '/api/v1/groups/{id}/members'>['members'][number]

// Groups API
export const groupsApi = {
  list: (query?: Query<'get', '/api/v1/groups'>) => send('get', '/api/v1/groups', { query }),

  get: (id: string) => send('get', '/api/v1/groups/{id}', { path: { id } }),

  create: (body: RequestBody<'post', '/api/v1/groups'>) => send('post', '/api/v1/groups', { body }),

  update: (id: string, body: RequestBody<'put', '/api/v1/groups/{id}'>) =>
    send('put', '/api/v1/groups/{id}', { path: { id }, body }),

  delete: (id: string) => send('delete', '/api/v1/groups/{id}', { path: { id } }),

  members: (id: string, query?: Query<'get', '/api/v1/groups/{id}/members'>) =>
    send('get', '/api/v1/groups/{id}/members', { path: { id }, query }),

  /** The roles the group gives whoever is in it, by application. */
  roles: (id: string) => send('get', '/api/v1/groups/{id}/roles', { path: { id } }),

  add: (id: string, user_id: string) => send('put', '/api/v1/groups/{id}/members/{user_id}', { path: { id, user_id } }),

  remove: (id: string, user_id: string) =>
    send('delete', '/api/v1/groups/{id}/members/{user_id}', { path: { id, user_id } }),
}

// What this deployment offers (GET /api/v1/capabilities).
export const capabilitiesApi = {
  get: () => send('get', '/api/v1/capabilities'),
}

/** What the API says about itself (GET /health): the deployed version and the database migrations it ships. */
export type Health = Answer<'get', '/health'>

export const healthApi = {
  get: () => send('get', '/health'),
}

// Clients API
export const clientsApi = {
  list: (query?: Query<'get', '/api/v1/clients'>) => send('get', '/api/v1/clients', { query }),

  get: (id: string) => send('get', '/api/v1/clients/{id}', { path: { id } }),

  create: (body: RequestBody<'post', '/api/v1/clients'>) => send('post', '/api/v1/clients', { body }),

  // access_token_strategy accepts '' on update, which the API reads as "clear the
  // pin and go back to inheriting the server setting". The response never uses ''.
  update: (id: string, body: RequestBody<'put', '/api/v1/clients/{id}'>) =>
    send('put', '/api/v1/clients/{id}', { path: { id }, body }),

  delete: (id: string) => send('delete', '/api/v1/clients/{id}', { path: { id } }),

  regenerateSecret: (id: string) => send('post', '/api/v1/clients/{id}/regenerate-secret', { path: { id } }),
}

// Tenants API
export const tenantsApi = {
  list: (query?: Query<'get', '/api/v1/tenants'>) => send('get', '/api/v1/tenants', { query }),

  get: (id: string) => send('get', '/api/v1/tenants/{id}', { path: { id } }),

  create: (body: RequestBody<'post', '/api/v1/tenants'>) => send('post', '/api/v1/tenants', { body }),

  update: (id: string, body: RequestBody<'put', '/api/v1/tenants/{id}'>) =>
    send('put', '/api/v1/tenants/{id}', { path: { id }, body }),

  delete: (id: string) => send('delete', '/api/v1/tenants/{id}', { path: { id } }),
}

/**
 * What agents ask for, and the credentials given to them (dev-docs/agent-access.md).
 * Offered when capabilities.agent_access is true.
 */
export const agentAccessApi = {
  get: (id: string) => send('get', '/api/v1/agent-access-requests/{id}', { path: { id } }),
  approve: (id: string, body: RequestBody<'post', '/api/v1/agent-access-requests/{id}/approve'>) =>
    send('post', '/api/v1/agent-access-requests/{id}/approve', { path: { id }, body, tenant: body.tenant_id }),
  refuse: (id: string) => send('post', '/api/v1/agent-access-requests/{id}/refuse', { path: { id } }),
  credentials: (tenantId: string) =>
    send('get', '/api/v1/tenants/{id}/service-clients', { path: { id: tenantId }, query: { limit: 100 } }),
  revoke: (tenantId: string, id: string) =>
    send('delete', '/api/v1/tenants/{id}/service-clients/{service_client_id}', {
      path: { id: tenantId, service_client_id: id },
    }),
}

/**
 * The hosts a tenant shows its login screen at (dev-docs/login-domains.md):
 * registered, then proved with a DNS TXT record, then named by a client as
 * its login_domain. Offered when capabilities.login_domains is true.
 */
export const loginDomainsApi = {
  list: (tenantId: string) => send('get', '/api/v1/tenants/{id}/login-domains', { path: { id: tenantId } }),
  add: (tenantId: string, host: string) =>
    send('post', '/api/v1/tenants/{id}/login-domains', { path: { id: tenantId }, body: { host } }),
  verify: (tenantId: string, host: string) =>
    send('post', '/api/v1/tenants/{id}/login-domains/{host}/verify', { path: { id: tenantId, host } }),
  remove: (tenantId: string, host: string) =>
    send('delete', '/api/v1/tenants/{id}/login-domains/{host}', { path: { id: tenantId, host } }),
}
