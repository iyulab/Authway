-- ============================================================
-- Migration 059: What a tenant's service credential may issue as machine-to-
-- machine clients — the APIs it may name and the limits it works within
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
