-- ============================================================
-- Migration 070: Login domains the deployment's own hosting serves
-- ============================================================
-- One row per host the login screen's hosting is to serve, while a tenant
-- proves the host. managed says Authway added the host there itself: only such
-- a host is ever taken off again, never one an operator added by hand.
-- Empty unless the deployment configures its hosting (login_hosting).
--
-- The hosts of tenants deleted before go: deleting a tenant removes them now.
--
-- Reversible: drop the table. The removed hosts belonged to no one.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

CREATE TABLE IF NOT EXISTS login_domain_hosting (
    host       text PRIMARY KEY,
    managed    boolean NOT NULL,
    status     text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'active', 'failed')),
    message    text NOT NULL DEFAULT '',
    checked_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now()
);

DELETE FROM login_domains d USING tenants t WHERE t.id = d.tenant_id AND t.deleted_at IS NOT NULL;
