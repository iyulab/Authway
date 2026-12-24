-- ============================================================
-- Migration 071: An emailed sign-in link names the host it opens at
-- ============================================================
-- A sign-in link asked from an application with a proved login domain opens
-- at that host, as an invitation's and a password reset's do (068). link_host
-- is that host; '' is the deployment's own screen, which every link sent
-- before this migration opens at.
--
-- Reversible: drop the column (links live for 15 minutes).
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

ALTER TABLE magic_link_tokens ADD COLUMN IF NOT EXISTS link_host text NOT NULL DEFAULT '';
