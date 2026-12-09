-- ============================================================
-- Migration 062: Accounts an administrator creates, and sign-in tickets
-- ============================================================
-- An account no longer has to start from an invitation: an administrator may
-- create one outright. Its kind says who operates it — a person, or a program
-- (automation) that signs in only by ticket. Every existing account is a
-- person's.
--
-- A sign-in ticket is a single-use, short-lived secret bound to one account
-- and one client. Only its hash is stored; a ticket is used by setting
-- used_at in the statement that checks it.
--
-- Additive only: an API that does not know the column or the table keeps
-- working.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS account_kind TEXT NOT NULL DEFAULT 'person';

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'chk_users_account_kind') THEN
        ALTER TABLE users ADD CONSTRAINT chk_users_account_kind
            CHECK (account_kind IN ('person', 'automation'));
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS sign_in_tickets (
    id          UUID PRIMARY KEY,
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id   TEXT NOT NULL,
    token_hash  TEXT NOT NULL UNIQUE,
    expires_at  TIMESTAMPTZ NOT NULL,
    used_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_sign_in_tickets_user ON sign_in_tickets (user_id);
