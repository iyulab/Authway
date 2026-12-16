-- ============================================================
-- Migration 068: A mail link's token names the host its link opens at
-- ============================================================
-- An invitation that names an application with a proved login domain, and a
-- password reset asked from such an application, are mailed with a link to
-- that host. link_host is that host; '' is the deployment's own screen, which
-- every link sent before this migration opens at.
--
-- The token is redeemed only while link_host is still proved by the token's
-- tenant: a host whose proof lapsed, or that another tenant took, redeems
-- nothing, whatever page or program presents the token.
--
-- Reversible: drop the two columns (the links of hosts then redeem as if they
-- had been sent to the deployment's screen).
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

ALTER TABLE invitations ADD COLUMN IF NOT EXISTS link_host text NOT NULL DEFAULT '';
ALTER TABLE password_resets ADD COLUMN IF NOT EXISTS link_host text NOT NULL DEFAULT '';
