-- ============================================================
-- Migration 072: Groups of a tenant's people
-- ============================================================
-- A group is something the tenant says about a person; what it may do inside
-- an application stays the application's. Its id never changes and is never
-- used again. Its name is unique in the tenant regardless of case.
--
-- The tenant is part of both of a membership's keys, so an account cannot be
-- in a group of another tenant. Deleting a group or an account takes its
-- memberships with it.
--
-- Additive. Reversible: drop both tables, group_members first.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction; migration files must contain no transaction-control
-- statements.
-- ============================================================

CREATE TABLE IF NOT EXISTS groups (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_groups_tenant_name ON groups (tenant_id, lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS uq_groups_tenant_id_id ON groups (tenant_id, id);

CREATE TABLE IF NOT EXISTS group_members (
    tenant_id UUID NOT NULL,
    group_id  UUID NOT NULL,
    user_id   UUID NOT NULL,
    added_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, user_id),
    CONSTRAINT fk_group_members_group
        FOREIGN KEY (tenant_id, group_id) REFERENCES groups (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_group_members_account
        FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_group_members_account ON group_members (tenant_id, user_id);
