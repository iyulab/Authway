-- ============================================================
-- Migration 074: Test accounts
-- ============================================================
-- A third kind of account: one that is signed in to by being chosen on the
-- login screen, on an installation that is not production and has the option
-- on (AUTHWAY_TEST_ACCOUNTS_ENABLED). A test account's key names it to the
-- screen, scripts and tests.
--
-- Additive. Reversible: delete the accounts of kind 'test', drop the table and
-- put the constraint of 062 back.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE users DROP CONSTRAINT IF EXISTS chk_users_account_kind;
ALTER TABLE users ADD CONSTRAINT chk_users_account_kind
    CHECK (account_kind IN ('person', 'automation', 'test'));

CREATE TABLE IF NOT EXISTS test_accounts (
    user_id   UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    key       TEXT NOT NULL,
    note      TEXT NOT NULL DEFAULT '',
    CONSTRAINT uq_test_accounts_key UNIQUE (tenant_id, key),
    CONSTRAINT fk_test_accounts_account
        FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id) ON DELETE CASCADE
);
