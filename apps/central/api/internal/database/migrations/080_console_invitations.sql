-- ============================================================
-- Migration 080: Invitations that give a console role
-- ============================================================
-- Whoever is to administer had to be invited, wait until they had an account,
-- and then be given a membership. An invitation into the system tenant may now
-- carry the membership, which its acceptance gives.
--
-- console_by_key says the deployment's admin key sent it. An invitation an
-- operator sent gives the role only while its inviter is still an operator, and
-- inviter_id alone cannot tell the key from an inviter who was deleted.
--
-- Additive. An API that does not know the columns accepts such an invitation as
-- an ordinary one: an account that administers nothing.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE invitations ADD COLUMN IF NOT EXISTS console_role VARCHAR(16);
ALTER TABLE invitations ADD COLUMN IF NOT EXISTS console_tenant_id UUID REFERENCES tenants(id) ON DELETE CASCADE;
ALTER TABLE invitations ADD COLUMN IF NOT EXISTS console_by_key BOOLEAN NOT NULL DEFAULT false;

-- As console_memberships_role.
ALTER TABLE invitations DROP CONSTRAINT IF EXISTS chk_invitations_console_role;
ALTER TABLE invitations ADD CONSTRAINT chk_invitations_console_role CHECK (
    (console_role IS NULL AND console_tenant_id IS NULL AND NOT console_by_key)
    OR (console_role = 'operator' AND console_tenant_id IS NULL)
    OR (console_role IN ('owner', 'admin') AND console_tenant_id IS NOT NULL)
);

COMMENT ON COLUMN invitations.console_role IS 'The console membership accepting the invitation gives; NULL gives none.';
