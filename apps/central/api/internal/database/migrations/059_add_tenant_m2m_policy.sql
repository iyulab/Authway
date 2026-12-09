-- ============================================================
-- Migration 059: What a tenant's service credential may issue as machine-to-
-- machine clients — the APIs it may name, the limits it works within, and the
-- clients issued within them
-- ============================================================
-- A tenant's service credential (scope admin.m2m-clients:write) will be able to
-- issue client_credentials clients for the tenant's own APIs. It may name only
-- the APIs an administrator registered, and give each only the scopes the
-- administrator allowed for it. This migration holds that registration:
--
--   tenant_m2m_resources  one row per API (audience) the tenant may issue for,
--                         with the scopes allowed on it
--   tenant_m2m_policy     the limits: how many clients the tenant may hold and
--                         how long one may live; a tenant with no row works
--                         within the server's defaults
--
-- An audience is registered once per tenant. Two tenants may register the same
-- audience: a token carries its tenant_id, and the API that receives it tells
-- the tenants apart by that.
--
-- Additive only: nothing reads these tables until the endpoints that use them
-- ship, and an API that does not know them keeps working.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

CREATE TABLE IF NOT EXISTS tenant_m2m_resources (
    id         UUID PRIMARY KEY,
    tenant_id  UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    audience   TEXT NOT NULL,
    scopes     TEXT[] NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT tenant_m2m_resources_audience_unique UNIQUE (tenant_id, audience)
);

CREATE TABLE IF NOT EXISTS tenant_m2m_policy (
    tenant_id            UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    max_clients          INTEGER,
    max_lifetime_seconds INTEGER,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT tenant_m2m_policy_max_clients_positive CHECK (max_clients IS NULL OR max_clients > 0),
    CONSTRAINT tenant_m2m_policy_max_lifetime_positive CHECK (max_lifetime_seconds IS NULL OR max_lifetime_seconds > 0)
);

-- ============================================================
-- The clients issued within that registration
-- ============================================================
-- A machine-to-machine client is a client_credentials OAuth2 client in the
-- authorization server (the credential store: client_id and client_secret) plus
-- this row, which holds what the authorization server has no place for: the
-- tenant it belongs to, the credential that issued it, the metadata its tokens
-- carry, when it ends and whether it was revoked. It is its own table, not a
-- row of clients: an application's client is something a person edits and a
-- console lists, and a machine client is neither — up to a thousand of them
-- would crowd the first, and editing one could step outside the registration
-- it was issued within. (service_clients, the credentials for the admin API,
-- are kept the same way.)
--
-- issued_by is the service credential that issued it, null when an
-- administrator did; it is kept for the audit trail and outlives the
-- credential.
-- ============================================================

CREATE TABLE IF NOT EXISTS m2m_clients (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    hydra_client_id TEXT NOT NULL,
    name            TEXT NOT NULL,
    audience        TEXT[] NOT NULL,
    scopes          TEXT[] NOT NULL DEFAULT '{}',
    metadata        JSONB NOT NULL DEFAULT '{}'::jsonb,
    -- How the client sends its secret at the token endpoint: in the body
    -- (client_secret_post) or as HTTP Basic (client_secret_basic).
    token_endpoint_auth_method TEXT NOT NULL DEFAULT 'client_secret_post',
    issued_by       UUID REFERENCES service_clients(id) ON DELETE SET NULL,
    expires_at      TIMESTAMPTZ,
    revoked_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT m2m_clients_hydra_client_id_unique UNIQUE (hydra_client_id)
);

CREATE INDEX IF NOT EXISTS m2m_clients_tenant_idx ON m2m_clients (tenant_id, created_at DESC);
