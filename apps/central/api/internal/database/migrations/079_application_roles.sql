-- ============================================================
-- Migration 079: Roles of a tenant's applications
-- ============================================================
-- An application is what several clients (its web screens, its mobile app, its
-- backend) are ways into. It declares its roles, and the tenant gives them to
-- people and groups (dev-docs/application-roles.md).
--
-- The tenant is part of every key, so neither a client, an account nor a group
-- of another tenant can be tied to an application. A role somebody has cannot
-- be deleted: the foreign key of an assignment holds it. Deleting the
-- application, the account or the group takes the assignments with it.
--
-- Additive. Reversible: drop the five tables, role_assignments first, then the
-- index on clients.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

CREATE UNIQUE INDEX IF NOT EXISTS uq_clients_tenant_id_id ON clients (tenant_id, id);

CREATE TABLE IF NOT EXISTS applications (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id   UUID NOT NULL REFERENCES tenants(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_applications_tenant_name ON applications (tenant_id, lower(name));
CREATE UNIQUE INDEX IF NOT EXISTS uq_applications_tenant_id_id ON applications (tenant_id, id);

-- The primary key is the client: it is of one application at most.
CREATE TABLE IF NOT EXISTS application_clients (
    tenant_id      UUID NOT NULL,
    client_id      UUID PRIMARY KEY,
    application_id UUID NOT NULL,
    CONSTRAINT fk_application_clients_application
        FOREIGN KEY (tenant_id, application_id) REFERENCES applications (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_application_clients_client
        FOREIGN KEY (tenant_id, client_id) REFERENCES clients (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_application_clients_application ON application_clients (tenant_id, application_id);

-- The resource servers that are an application's own, by the value they check in
-- a token's aud. An access token says roles only when it is for these.
CREATE TABLE IF NOT EXISTS application_audiences (
    tenant_id      UUID NOT NULL,
    audience       TEXT NOT NULL,
    application_id UUID NOT NULL,
    PRIMARY KEY (tenant_id, audience),
    CONSTRAINT fk_application_audiences_application
        FOREIGN KEY (tenant_id, application_id) REFERENCES applications (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_application_audiences_application ON application_audiences (tenant_id, application_id);

CREATE TABLE IF NOT EXISTS application_roles (
    tenant_id      UUID NOT NULL,
    application_id UUID NOT NULL,
    key            TEXT NOT NULL,
    name           TEXT NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    -- [{"resource": …, "action": …, "when": {…}}]
    permissions    JSONB NOT NULL DEFAULT '[]',
    position       INTEGER NOT NULL,
    PRIMARY KEY (tenant_id, application_id, key),
    CONSTRAINT fk_application_roles_application
        FOREIGN KEY (tenant_id, application_id) REFERENCES applications (tenant_id, id) ON DELETE CASCADE
);

-- A role given to one person or to one group.
CREATE TABLE IF NOT EXISTS role_assignments (
    tenant_id      UUID NOT NULL,
    application_id UUID NOT NULL,
    role_key       TEXT NOT NULL,
    user_id        UUID,
    group_id       UUID,
    assigned_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT chk_role_assignments_one CHECK ((user_id IS NULL) <> (group_id IS NULL)),
    CONSTRAINT fk_role_assignments_application
        FOREIGN KEY (tenant_id, application_id) REFERENCES applications (tenant_id, id) ON DELETE CASCADE,
    -- No CASCADE: a role somebody has stays declared.
    CONSTRAINT fk_role_assignments_role
        FOREIGN KEY (tenant_id, application_id, role_key) REFERENCES application_roles (tenant_id, application_id, key),
    CONSTRAINT fk_role_assignments_account
        FOREIGN KEY (tenant_id, user_id) REFERENCES users (tenant_id, id) ON DELETE CASCADE,
    CONSTRAINT fk_role_assignments_group
        FOREIGN KEY (tenant_id, group_id) REFERENCES groups (tenant_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX IF NOT EXISTS uq_role_assignments_user ON role_assignments (user_id, application_id, role_key) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_role_assignments_group ON role_assignments (group_id, application_id, role_key) WHERE group_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_role_assignments_role ON role_assignments (tenant_id, application_id, role_key);
