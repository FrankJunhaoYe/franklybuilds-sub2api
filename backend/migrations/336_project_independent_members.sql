ALTER TABLE research_members ADD COLUMN legacy_managed BOOLEAN NOT NULL DEFAULT TRUE;

-- Legacy credentials and holds retain their user IDs. New members use the
-- site account and project billing paths with an explicit workspace ID.
ALTER TABLE research_member_credentials DROP CONSTRAINT research_member_credentials_user_id_fkey;
ALTER TABLE research_member_sessions DROP CONSTRAINT research_member_sessions_user_id_fkey;
ALTER TABLE research_reservations DROP CONSTRAINT research_reservations_user_id_fkey;
ALTER TABLE research_members DROP CONSTRAINT research_members_pkey;
ALTER TABLE research_members ADD PRIMARY KEY (workspace_id, user_id);
ALTER TABLE research_member_credentials ADD FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE research_member_sessions ADD FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE;
ALTER TABLE research_reservations ADD FOREIGN KEY (user_id) REFERENCES users(id);

CREATE UNIQUE INDEX research_members_one_current_workspace
    ON research_members(user_id) WHERE deleted_at IS NULL;
CREATE INDEX research_members_user_idx ON research_members(user_id);

ALTER TABLE research_grant_allocations ADD COLUMN reclaim_pending BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE research_project_invitations (
    id BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT NOT NULL REFERENCES research_workspaces(id),
    email VARCHAR(255) NOT NULL CHECK (email = lower(email) AND email LIKE '%@qq.com'),
    token_digest BYTEA NOT NULL UNIQUE CHECK (octet_length(token_digest) = 32),
    expires_at TIMESTAMPTZ NOT NULL,
    last_sent_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    accepted_at TIMESTAMPTZ,
    accepted_by BIGINT REFERENCES users(id),
    revoked_at TIMESTAMPTZ,
    CHECK ((accepted_at IS NULL) = (accepted_by IS NULL))
);

CREATE UNIQUE INDEX research_project_invitations_pending
    ON research_project_invitations(workspace_id, email)
    WHERE accepted_at IS NULL AND revoked_at IS NULL;
CREATE INDEX research_project_invitations_email
    ON research_project_invitations(email, expires_at)
    WHERE accepted_at IS NULL AND revoked_at IS NULL;
