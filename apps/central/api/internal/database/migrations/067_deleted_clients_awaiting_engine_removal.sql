-- ============================================================
-- Migration 067: A deleted client whose removal did not reach the
-- authorization server is marked
-- ============================================================
-- A client is deleted from the authorization server first and then soft
-- deleted here. When the first step fails the client stays at the server,
-- able to take tokens. engine_removal_pending marks exactly those rows, so
-- reconciliation (sync-hydra) and the drift report revisit only them instead
-- of every client ever deleted.
--
-- Rows deleted before this migration cannot tell whether their removal
-- reached the server, so each is marked once; the next reconciliation clears
-- the mark of every one the server no longer holds.
--
-- Reversible: drop the column (reconciliation then no longer removes what a
-- failed delete left behind).
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

ALTER TABLE clients ADD COLUMN IF NOT EXISTS engine_removal_pending boolean NOT NULL DEFAULT false;
UPDATE clients SET engine_removal_pending = true WHERE deleted_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_clients_engine_removal_pending ON clients (id) WHERE engine_removal_pending;
