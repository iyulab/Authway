-- ============================================================
-- Migration 064: A login domain belongs to the tenant that proved it
-- ============================================================
-- 063 made a host unique across the deployment as soon as one tenant
-- registered it, so a tenant could keep a host's owner out by registering it
-- first. A registration now claims nothing: each tenant registers a host once,
-- with its own challenge, and only a proved host is unique.
--
-- Reversible: recreate uq_login_domains_host after leaving one row per host.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

DROP INDEX IF EXISTS uq_login_domains_host;
CREATE UNIQUE INDEX IF NOT EXISTS uq_login_domains_tenant_host ON login_domains (tenant_id, host);
CREATE UNIQUE INDEX IF NOT EXISTS uq_login_domains_proved_host ON login_domains (host) WHERE proved_at IS NOT NULL;
