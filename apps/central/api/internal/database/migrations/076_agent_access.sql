-- ============================================================
-- Migration 076: Agents given access by one approval
-- ============================================================
-- A service credential of the kind "agent" has an end, says who approved it,
-- and reaches less than the others (dev-docs/agent-access.md). An agent asks
-- for one in agent_access_requests, and an owner of a tenant decides.
--
-- clients.registered_by is the credential that registered an application: an
-- agent may change and remove those it registered. users.operated_by is the
-- agent that last made or signed in an automation account: once its access ends,
-- the account gets no more tokens until an administrator, or another agent,
-- asks for a ticket of it.
--
-- Additive. Reversible: revoke the agent credentials first (without the code
-- that knows them, their permissions match no route and they reach nothing),
-- then drop the table and the columns.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE service_clients ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'service';
ALTER TABLE service_clients ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
ALTER TABLE service_clients ADD COLUMN IF NOT EXISTS approved_by TEXT NOT NULL DEFAULT '';
ALTER TABLE service_clients DROP CONSTRAINT IF EXISTS chk_service_clients_kind;
ALTER TABLE service_clients ADD CONSTRAINT chk_service_clients_kind
    CHECK (kind = 'service' OR (kind = 'agent' AND expires_at IS NOT NULL));

ALTER TABLE clients ADD COLUMN IF NOT EXISTS registered_by UUID REFERENCES service_clients(id) ON DELETE SET NULL;

ALTER TABLE users ADD COLUMN IF NOT EXISTS operated_by UUID REFERENCES service_clients(id) ON DELETE SET NULL;

CREATE TABLE IF NOT EXISTS agent_access_requests (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    secret_hash  TEXT NOT NULL UNIQUE,
    user_code    TEXT NOT NULL,
    name         TEXT NOT NULL,
    permissions  TEXT[] NOT NULL,
    days         INTEGER NOT NULL,
    status       TEXT NOT NULL DEFAULT 'waiting'
        CONSTRAINT chk_agent_access_requests_status CHECK (status IN ('waiting', 'approved', 'refused', 'collected')),
    -- What was approved: the tenant, the permissions and days in their final
    -- form (above), and by whom.
    tenant_id    UUID REFERENCES tenants(id) ON DELETE CASCADE,
    approved_by  TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_access_requests_expires ON agent_access_requests (expires_at);
