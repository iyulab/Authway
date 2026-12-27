-- ============================================================
-- Migration 077: The address an account moved away from
-- ============================================================
-- When a person changes the address of their account, the old one is held for a
-- while (dev-docs/changing-the-address.md): no other account of the tenant can
-- take it, and its mailbox can undo the change with a mailed link.
--
-- undo_token_hash finds the change its link undoes. undo_token is the token
-- itself, encrypted, until the mail that carries it has gone out; the mail
-- is worded in locale and tried from tell_after on. A row is removed
-- when its time is up, when the change is undone, and with the account.
--
-- Additive. Reversible: drop the table; addresses held at that moment are free.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

CREATE TABLE IF NOT EXISTS held_addresses (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id       UUID NOT NULL,
    user_id         UUID NOT NULL,
    email           VARCHAR(255) NOT NULL,
    undo_token_hash TEXT NOT NULL UNIQUE,
    undo_token      TEXT,
    locale          VARCHAR(16) NOT NULL DEFAULT '',
    tell_after      TIMESTAMPTZ NOT NULL,
    changed_at      TIMESTAMPTZ NOT NULL,
    held_until      TIMESTAMPTZ NOT NULL,
    CONSTRAINT uq_held_addresses_address UNIQUE (tenant_id, email),
    CONSTRAINT fk_held_addresses_account
        FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_held_addresses_account ON held_addresses (tenant_id, user_id);
CREATE INDEX IF NOT EXISTS idx_held_addresses_until ON held_addresses (held_until);
