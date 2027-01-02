-- ============================================================
-- Migration 084: A service credential held to one application's roles
-- ============================================================
-- application_id is the application whose roles the credential may read and
-- give; NULL is every application of the tenant, as before.
--
-- It is no foreign key on purpose. When the application is deleted the
-- credential has to reach none: with SET NULL it would reach all of them, and
-- with CASCADE the row would go while the authorization server still knew the
-- credential.
--
-- Additive. Reversible: drop the column. Before that, and before running an
-- older version of the API, revoke the credentials that have one: an older
-- version does not read it, and they would reach every application.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE service_clients ADD COLUMN IF NOT EXISTS application_id UUID;
