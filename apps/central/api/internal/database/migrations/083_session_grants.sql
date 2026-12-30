-- ============================================================
-- Migration 083: Which grants were made in which login session
-- ============================================================
-- Signing out ends what was issued in the session that is signed out, and a
-- change of password what was issued in the others. The authorization server
-- ends the tokens of a consent named by its id, but lists only the consents a
-- person was asked for: one that was remembered is on no list, nor is a session
-- that has no other. The token hook writes each down here as its tokens are
-- issued.
--
-- browser_id is the browser the session was opened in, '' when it is not known: a
-- person who signs in again there has a new session, and signing out ends what
-- was given in both.
--
-- ends_at is when the last token of the grant has run out and its session is
-- over; after that the row says nothing and is removed. The session counts too:
-- its applications are told of a sign-out.
--
-- Additive. Reversible: drop the table.
--
-- NOTE: No BEGIN/COMMIT here. RunMigrations wraps the whole run in a single
-- outer transaction.
-- ============================================================

CREATE TABLE IF NOT EXISTS session_grants (
    consent_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    browser_id TEXT NOT NULL DEFAULT '',
    user_id    UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id  TEXT NOT NULL,
    ends_at    TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_session_grants_user ON session_grants (user_id);
CREATE INDEX IF NOT EXISTS idx_session_grants_ends_at ON session_grants (ends_at);
