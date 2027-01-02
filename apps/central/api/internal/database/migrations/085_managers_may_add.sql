-- ============================================================
-- Migration 085: People managers may add to a group that has a role
-- ============================================================
-- managers_may_add is on one role given to one group: whoever may give that
-- role has let the tenant's people managers put people in the group all the
-- same. false is as before, and what a role that is given later starts with, so
-- a group that was opened does not open the next role it is given.
--
-- Additive. Reversible: drop the column. An older version of the API does not
-- read it and refuses people managers every group that has a role. It also
-- answers a request to shut a group without doing so: after going back to one
-- and forward again, look at the rows that are true.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

ALTER TABLE role_assignments ADD COLUMN IF NOT EXISTS managers_may_add BOOLEAN NOT NULL DEFAULT false;
