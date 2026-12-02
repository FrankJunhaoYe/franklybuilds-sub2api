CREATE TABLE IF NOT EXISTS research_member_credentials (
    user_id BIGINT PRIMARY KEY REFERENCES research_members(user_id) ON DELETE CASCADE,
    password_hash TEXT,
    invite_digest BYTEA UNIQUE CHECK (octet_length(invite_digest) = 32),
    invite_expires_at TIMESTAMPTZ,
    CHECK ((invite_digest IS NULL) = (invite_expires_at IS NULL))
);

CREATE TABLE IF NOT EXISTS research_member_sessions (
    session_digest BYTEA PRIMARY KEY CHECK (octet_length(session_digest) = 32),
    user_id BIGINT NOT NULL REFERENCES research_members(user_id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS research_member_sessions_user_idx ON research_member_sessions(user_id, expires_at);
