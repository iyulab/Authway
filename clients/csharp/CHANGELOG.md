# Changelog

All notable changes to `Authway.Client` are recorded here. The package follows its own version line, apart from the
Authway service.

## Unreleased

### Added

- `M2MClients` — issue, list, read and revoke machine-to-machine clients: `client_credentials` clients a tenant's
  backend issues for its own APIs, within what an administrator registered for the tenant. The secret is in the
  answer to `IssueAsync` only. Needs an Authway that offers `capabilities.m2m_clients`.

- `Invitations.CreateAsync(..., locale:)` and `Invitations.ResendAsync(id, locale)` name the language of the
  invitation email (`ko`, `en`). A server sends no `Accept-Language`, so without it the email is in English.
  `CreateAsync` gains `locale` before `cancellationToken`: a caller passing the token positionally names it.

## 0.1.0 — 2026-10-16

### Added

- `AuthwayClient` for the administration API, calling with the admin key or a tenant service credential's token:
  applications (`Clients`), invitations (`Invitations`, optionally for one application), users and their claims and
  terms acceptances (`Users`), webhooks (`Webhooks`) and a tenant's terms (`Terms`).
- `AuthwayException` with the refusal as `AuthwayProblem` — RFC 9457 problem details: `Code`, `Detail`, `Field`,
  `Hint`, `RetryAfter` and the remaining members.
- `AuthwayWebhook` — verifies Standard Webhooks deliveries and reads their `WebhookEvent`; `WebhookEventTypes`.
