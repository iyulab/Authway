-- ============================================================
-- Migration 066: A passkey names the relying party it was made for
-- ============================================================
-- A tenant's login domain gets passkeys of its own: a passkey made on the
-- screen at a client's host is bound to that host and works nowhere else.
-- rp_id is that host; '' is the deployment's own login screen, which every
-- passkey made before this migration belongs to.
--
-- Reversible: drop the column (passkeys of hosts then look like the
-- deployment's and fail at its screen, so delete rows with rp_id <> '' first).
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

ALTER TABLE user_passkeys ADD COLUMN IF NOT EXISTS rp_id text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_user_passkeys_tenant_rp ON user_passkeys (tenant_id, rp_id) WHERE rp_id <> '';
