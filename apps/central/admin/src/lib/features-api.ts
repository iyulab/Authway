import { send } from './api'
import type { AuditLog, Invitation, Webhook, WebhookDelivery } from './contract'
import type { Query, RequestBody } from './route'

// The shapes below are the contract's (contract.ts); the screens import them from here.
export type { AuditLog, Invitation, Webhook, WebhookDelivery }
export type { AuditSeverity } from './contract'

/** An event a webhook can subscribe to, by the contract's names. */
export type WebhookEvent = RequestBody<'post', '/api/v1/webhooks'>['events'][number]
/** Where an invitation stands. */
export type InvitationStatus = Invitation['status']

// Webhooks API
export const webhooksApi = {
  list: (query?: Query<'get', '/api/v1/webhooks'>) => send('get', '/api/v1/webhooks', { query }),

  get: (id: string) => send('get', '/api/v1/webhooks/{id}', { path: { id } }),

  // Created in the selected tenant, which the API client sends as X-Tenant-ID.
  create: (body: RequestBody<'post', '/api/v1/webhooks'>) => send('post', '/api/v1/webhooks', { body }),

  // PATCH: the API changes only the fields the body names.
  update: (id: string, body: RequestBody<'patch', '/api/v1/webhooks/{id}'>) =>
    send('patch', '/api/v1/webhooks/{id}', { path: { id }, body }),

  delete: (id: string) => send('delete', '/api/v1/webhooks/{id}', { path: { id } }),

  // The old secret stops signing as soon as this answers.
  rotateSecret: (id: string) => send('post', '/api/v1/webhooks/{id}/rotate-secret', { path: { id } }),

  // Sends one test event; a receiver that refuses or cannot be reached still
  // answers 200, and the delivery says how it went.
  test: (id: string) => send('post', '/api/v1/webhooks/{id}/test', { path: { id } }),

  deliveries: (id: string, query?: Query<'get', '/api/v1/webhooks/{id}/deliveries'>) =>
    send('get', '/api/v1/webhooks/{id}/deliveries', { path: { id }, query }),
}

// Audit Logs API
export const auditLogsApi = {
  list: (query?: Query<'get', '/api/v1/audit/logs'>) => send('get', '/api/v1/audit/logs', { query }),

  get: (id: string) => send('get', '/api/v1/audit/logs/{id}', { path: { id } }),

  userActivity: (userId: string, query?: Query<'get', '/api/v1/audit/users/{userId}/activity'>) =>
    send('get', '/api/v1/audit/users/{userId}/activity', { path: { userId }, query }),

  security: (query?: Query<'get', '/api/v1/audit/security'>) => send('get', '/api/v1/audit/security', { query }),

  summary: (query?: Query<'get', '/api/v1/audit/summary'>) => send('get', '/api/v1/audit/summary', { query }),

  actions: () => send('get', '/api/v1/audit/actions'),
}

// Invitations API
export const invitationsApi = {
  list: (query?: Query<'get', '/api/v1/invitations'>) => send('get', '/api/v1/invitations', { query }),

  get: (id: string) => send('get', '/api/v1/invitations/{id}', { path: { id } }),

  // Created in the selected tenant, which the API client sends as X-Tenant-ID.
  // client_id names the application the invitation is for; locale is the language of the mail.
  create: (body: RequestBody<'post', '/api/v1/invitations'>) => send('post', '/api/v1/invitations', { body }),

  revoke: (id: string) => send('delete', '/api/v1/invitations/{id}', { path: { id } }),

  resend: (id: string) => send('post', '/api/v1/invitations/{id}/resend', { path: { id } }),
}

// The people who asked for an account where each one is approved.
export const signupRequestsApi = {
  list: (query?: Query<'get', '/api/v1/signup-requests'>) => send('get', '/api/v1/signup-requests', { query }),

  // Sends an invitation; accept_url never comes: an installation without mail takes no requests.
  approve: (id: string) => send('post', '/api/v1/signup-requests/{id}/approve', { path: { id } }),

  refuse: (id: string) => send('post', '/api/v1/signup-requests/{id}/refuse', { path: { id } }),
}
