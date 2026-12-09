-- ============================================================
-- Migration 061: The access token format a tenant gives clients that bring
-- their own registration
-- ============================================================
-- A client registered from its metadata document takes its audience and
-- scopes from its tenant's policy, never from the document. The access token
-- format its tokens have is the tenant's to choose too: a resource server that
-- validates tokens itself needs a JWT. Empty means the deployment's own
-- format, as on a registered client.
--
-- Additive only: an API that does not know the column keeps working.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE tenant_client_metadata_policy
    ADD COLUMN IF NOT EXISTS access_token_strategy TEXT NOT NULL DEFAULT '';
