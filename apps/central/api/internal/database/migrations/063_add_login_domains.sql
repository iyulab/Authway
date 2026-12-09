-- ============================================================
-- Migration 063: An application's own sign-in address
-- ============================================================
-- login_domains holds the hosts a tenant has registered for its login screen
-- and whether the tenant proved it controls each one (a DNS TXT record whose
-- value is the challenge). A host belongs to one tenant across the deployment.
-- checked_at is when the proof was last read; a proved host is read again at
-- most once a day.
--
-- clients.login_domain names the host whose login screen the client's flows
-- open; '' is the deployment's own.
--
-- Additive: an API that does not know them ignores the table and the column.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

CREATE TABLE IF NOT EXISTS login_domains (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    host        TEXT NOT NULL,
    challenge   TEXT NOT NULL,
    proved_at   TIMESTAMPTZ,
    checked_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS uq_login_domains_host ON login_domains (host);
CREATE INDEX IF NOT EXISTS idx_login_domains_tenant ON login_domains (tenant_id);

ALTER TABLE clients ADD COLUMN IF NOT EXISTS login_domain TEXT NOT NULL DEFAULT '';
