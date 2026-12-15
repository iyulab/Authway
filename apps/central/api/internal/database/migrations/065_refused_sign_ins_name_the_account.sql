-- ============================================================
-- Migration 065: Refused sign-ins name the account they were made against
-- ============================================================
-- A refused sign-in (user.login_failed, resource type "user") is now recorded
-- with the account it was made against as its resource_id, so an
-- administrator can ask for one account's refused sign-ins with the audit
-- filters (resource_type, resource_id, action). Entries written before kept
-- that account only in details.user_id; this copies it to resource_id.
-- Entries whose address had no account carry no user_id and stay as they are.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

UPDATE audit_logs
SET resource_id = details->>'user_id'
WHERE action = 'user.login_failed'
  AND resource_type = 'user'
  AND COALESCE(resource_id, '') = ''
  AND COALESCE(details->>'user_id', '') <> '';
