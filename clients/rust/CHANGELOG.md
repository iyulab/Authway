# Changelog

All notable changes to `authway-native` are recorded here. It is released together with `Authway.Native` (the same client for
another language), under the same version, apart from the Authway service.

## Unreleased

### Changed

- The minimum supported Rust version is 1.88 (was 1.85): `sha2` 0.11, which the PKCE challenge is computed with, needs it.
  `base64` 0.23 and `getrandom` 0.4 come along; nothing in the client's API changes.

## 0.1.1 — 2026-10-24

### Changed

- The stored session no longer holds the access token — only the refresh token and the ID token's claims; the access
  token stays in the client, and the first call after a start refreshes it. A real sign-in's stored value carried a
  JWT access token and passed one Windows Credential Manager entry (2,560 bytes), so a store adapter over it refused
  the sign-in. A session without a refresh token still stores its access token, since nothing else could resume it.
  Sessions stored by 0.1.0 are read as they are: no new sign-in is needed.

### Documentation

- Both READMEs say that calls from several threads of one process need no lock of the app's own: they take turns, and
  when the access token is due the first caller refreshes while the others get the renewed token. A test in each client
  holds this.

## 0.1.0 — 2026-10-18

### Added

- `NativeClient` — signs a desktop or command-line app's user in through the system browser (OAuth 2.0 for Native Apps:
  a loopback port the operating system picks, PKCE `S256`, `state` and `nonce`), with endpoints from OpenID Connect
  discovery. `begin_sign_in` → `PendingSignIn::url` / `wait` (and a `Cancel` handle), `access_token` (refreshed before
  it expires; `None` once the server no longer accepts the refresh token), `session`, `sign_out` (revokes at the server
  and clears the store; `SignedOut::revoked` says whether the server confirmed).
- `TokenStore` — where the session is kept (get/set/delete of one value); `MemoryStore`.
- `Error`, including the OAuth error code of a refusal.
