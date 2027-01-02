-- ============================================================
-- Migration 086: A client that exchanges a person's access token
-- ============================================================
-- exchanges_tokens_for names the resource servers a client is. It may exchange
-- the access token of a person for one of them for one of another resource
-- server (RFC 8693). Empty is how every client stays: the token exchange grant
-- alone is for what people delegated, and does not become more by an upgrade.
--
-- Additive. Reversible: drop the column. An older version of the API does not
-- read it, and refuses such an exchange.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE clients ADD COLUMN IF NOT EXISTS exchanges_tokens_for TEXT[] NOT NULL DEFAULT '{}';
