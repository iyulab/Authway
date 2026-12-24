-- ============================================================
-- Migration 073: Who may sign up and who may be invited are two settings
-- ============================================================
-- allowed_domains held both: a tenant that named its domains could not invite
-- anyone outside them. invite_scope says it for invitations now, and
-- signup_mode is closed, domains or open. Every tenant goes on as it was: one
-- that names domains keeps its invitations inside them, and one that was open
-- to them is "domains".
--
-- An earlier version reads "domains" as invitation only, so after a rollback
-- set signup_mode back to "open" where it is "domains".
--
UPDATE tenants t
SET settings = COALESCE(t.settings, '{}'::jsonb) || jsonb_build_object(
    'signup_mode', CASE
        WHEN t.settings->>'signup_mode' IN ('open', 'domains') AND d.named THEN 'domains'
        WHEN t.settings->>'signup_mode' = 'open' THEN 'open'
        ELSE 'closed' END,
    'invite_scope', CASE WHEN d.named THEN 'domains' ELSE 'any' END)
FROM (
    SELECT id, EXISTS (
        SELECT 1 FROM jsonb_array_elements_text(
            CASE WHEN jsonb_typeof(settings->'allowed_domains') = 'array' THEN settings->'allowed_domains' ELSE '[]'::jsonb END) AS named(domain)
        WHERE btrim(domain) <> '') AS named
    FROM tenants) d
WHERE d.id = t.id AND (t.settings->>'invite_scope') IS NULL;
