-- ============================================================
-- Migration 060: Clients that bring their own registration — the URL prefixes
-- a tenant trusts as client metadata documents, and the mark on the clients
-- registered from one
-- ============================================================
-- A client may use an https URL as its client_id; the URL serves a document
-- describing it (OAuth Client ID Metadata Document). A tenant opts in by
-- listing URL prefixes it trusts, with the audience and scopes such a client
-- is registered with — never taken from the document itself:
--
--   tenant_client_metadata_policy  one row per tenant that opted in
--   clients.metadata_document_*    set on a client registered from a document:
--                                  when it was last read, for how long that
--                                  reading holds, when the document last
--                                  refused it, and the localhost redirect URIs
--                                  with a port it used, with when
--
-- Additive only: nothing reads these until the authorization endpoint that
-- uses them ships, and an API that does not know them keeps working.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

CREATE TABLE IF NOT EXISTS tenant_client_metadata_policy (
    tenant_id   UUID PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
    prefixes    TEXT[] NOT NULL DEFAULT '{}',
    audience    TEXT[] NOT NULL DEFAULT '{}',
    scopes      TEXT[] NOT NULL DEFAULT '{}',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

ALTER TABLE clients ADD COLUMN IF NOT EXISTS metadata_document_read_at TIMESTAMPTZ;
ALTER TABLE clients ADD COLUMN IF NOT EXISTS metadata_document_fresh_until TIMESTAMPTZ;
ALTER TABLE clients ADD COLUMN IF NOT EXISTS metadata_document_refused_at TIMESTAMPTZ;
ALTER TABLE clients ADD COLUMN IF NOT EXISTS metadata_document_ports JSONB;
