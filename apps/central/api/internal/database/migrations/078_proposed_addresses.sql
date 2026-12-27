-- ============================================================
-- Migration 078: The address an administrator proposes for an account
-- ============================================================
-- An administrator starts a change of address and the account's person finishes
-- it (dev-docs/changing-the-address.md). proposed_addresses keeps what waits
-- for the person; it holds for the address the account had (from_email), and a
-- new proposal replaces it.
--
-- As both agreed, such a change has no undo: held_addresses.undo_token_hash is
-- null for it. The mail to the old address is due while tell_after is set.
--
-- Additive. Reversible: drop the table; delete the held addresses without an
-- undo, set tell_after to changed_at where it is null, and put both NOT NULL
-- back.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

CREATE TABLE IF NOT EXISTS proposed_addresses (
    user_id    UUID PRIMARY KEY,
    tenant_id  UUID NOT NULL,
    from_email VARCHAR(255) NOT NULL,
    email      VARCHAR(255) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT fk_proposed_addresses_account
        FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_proposed_addresses_expires ON proposed_addresses (expires_at);

ALTER TABLE held_addresses ALTER COLUMN undo_token_hash DROP NOT NULL;
ALTER TABLE held_addresses ALTER COLUMN tell_after DROP NOT NULL;
UPDATE held_addresses SET tell_after = NULL WHERE undo_token IS NULL;
