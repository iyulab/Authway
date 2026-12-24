-- ============================================================
-- Migration 075: Signing up with an administrator's approval
-- ============================================================
-- Where a tenant's signup_approval is "admin", a first sign-in whose address
-- signup_mode lets in makes a request here instead of an account, once the
-- address is proved. Approving it sends an invitation.
--
-- signup_requests_told_at is when those who answer requests were last mailed
-- that some wait.
--
-- invitations.signup_request_id outlives the request (no foreign key): it says
-- which setting the invitation is held to when it is used.
--
-- Additive. Reversible: drop the columns and the table; an invitation that
-- answered a request is then held to invite_scope, like any other.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

CREATE TABLE IF NOT EXISTS signup_requests (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    email       VARCHAR(255) NOT NULL,
    name        TEXT NOT NULL DEFAULT '',
    client_id   UUID REFERENCES clients(id) ON DELETE SET NULL,
    locale      TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'waiting'
        CONSTRAINT chk_signup_requests_status CHECK (status IN ('waiting', 'approved', 'refused', 'expired')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL,
    answered_at TIMESTAMPTZ
);

-- One request waits per address.
CREATE UNIQUE INDEX IF NOT EXISTS uq_signup_requests_waiting
    ON signup_requests (tenant_id, email) WHERE status = 'waiting';
CREATE INDEX IF NOT EXISTS idx_signup_requests_address ON signup_requests (tenant_id, email, answered_at);

ALTER TABLE invitations ADD COLUMN IF NOT EXISTS signup_request_id UUID;
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS signup_requests_told_at TIMESTAMPTZ;
