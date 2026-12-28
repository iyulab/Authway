-- ============================================================
-- Migration 081: A login domain whose screen is served from elsewhere
-- ============================================================
-- A host may show the login screen without pointing at the deployment's own
-- hosting: an operator serves it another way, or the tenant serves a copy.
-- Such a host was kept as pending for ever, as if something were left to do.
--
-- Additive: one more value of login_domain_hosting.status.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE login_domain_hosting DROP CONSTRAINT IF EXISTS login_domain_hosting_status_check;
ALTER TABLE login_domain_hosting ADD CONSTRAINT login_domain_hosting_status_check
    CHECK (status IN ('pending', 'active', 'elsewhere', 'failed'));
