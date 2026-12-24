-- ============================================================
-- Migration 069: Who manages a tenant's people
-- ============================================================
-- people_manager marks an ordinary account of the tenant that may invite,
-- suspend and remove the tenant's other people on the people page. It is not a
-- console role. An account a program operates never carries it.
--
-- Nobody is a people manager until an administrator, or another people
-- manager, names them.
--
-- Reversible: drop the column.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

ALTER TABLE users ADD COLUMN IF NOT EXISTS people_manager boolean NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS idx_users_people_managers ON users (tenant_id) WHERE people_manager;
