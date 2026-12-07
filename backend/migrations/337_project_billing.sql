ALTER TABLE api_keys ADD COLUMN project_workspace_id BIGINT REFERENCES research_workspaces(id);
ALTER TABLE api_keys ADD COLUMN project_billing_mode TEXT NOT NULL DEFAULT 'personal';
ALTER TABLE api_keys ADD CONSTRAINT api_keys_project_billing_check CHECK (
    (project_billing_mode = 'personal' AND project_workspace_id IS NULL)
    OR (project_billing_mode IN ('project_only', 'project_first') AND project_workspace_id IS NOT NULL)
);
CREATE INDEX api_keys_project_workspace_idx ON api_keys(project_workspace_id, user_id)
    WHERE project_workspace_id IS NOT NULL AND deleted_at IS NULL;

CREATE TABLE research_workspace_group_rates (
    workspace_id BIGINT NOT NULL REFERENCES research_workspaces(id),
    group_id BIGINT NOT NULL REFERENCES groups(id),
    rate_multiplier NUMERIC(20,8) NOT NULL CHECK (rate_multiplier >= 0),
    PRIMARY KEY (workspace_id, group_id)
);

CREATE TABLE project_reservations (
    id TEXT PRIMARY KEY,
    workspace_id BIGINT NOT NULL,
    owner_id BIGINT NOT NULL REFERENCES users(id),
    user_id BIGINT NOT NULL REFERENCES users(id),
    key_id BIGINT NOT NULL,
    mode TEXT NOT NULL CHECK (mode IN ('project_only', 'project_first')),
    entitlement NUMERIC(20,8) NOT NULL CHECK (entitlement >= 0),
    project_amount NUMERIC(20,8) NOT NULL CHECK (project_amount >= 0 AND project_amount <= entitlement),
    personal_amount NUMERIC(20,8) NOT NULL CHECK (personal_amount >= 0),
    base_amount NUMERIC(20,8) NOT NULL CHECK (base_amount >= 0 AND base_amount <= project_amount),
    accepted_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (workspace_id, user_id) REFERENCES research_members(workspace_id, user_id)
);
CREATE INDEX project_reservations_workspace_idx ON project_reservations(workspace_id, expires_at);
CREATE INDEX project_reservations_owner_idx ON project_reservations(owner_id, expires_at);
CREATE INDEX project_reservations_member_idx ON project_reservations(user_id, expires_at);

CREATE TABLE project_reservation_grants (
    reservation_id TEXT NOT NULL REFERENCES project_reservations(id) ON DELETE CASCADE,
    allocation_id BIGINT NOT NULL REFERENCES research_grant_allocations(id),
    amount NUMERIC(20,8) NOT NULL CHECK (amount > 0),
    PRIMARY KEY (reservation_id, allocation_id)
);
CREATE INDEX project_reservation_grants_allocation_idx ON project_reservation_grants(allocation_id);

CREATE TABLE project_wallet_personal_reservations (
    id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id),
    amount NUMERIC(20,8) NOT NULL CHECK (amount > 0),
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX project_wallet_personal_reservations_wallet_idx ON project_wallet_personal_reservations(user_id, expires_at);

-- Private payment details. Owner reporting reads only research_charges.
CREATE TABLE project_request_payments (
    api_key_id BIGINT NOT NULL,
    request_id TEXT NOT NULL,
    workspace_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    estimated NUMERIC(20,8) NOT NULL CHECK (estimated >= 0),
    quoted NUMERIC(20,8) NOT NULL CHECK (quoted >= 0),
    project_paid NUMERIC(20,8) NOT NULL CHECK (project_paid >= 0),
    personal_paid NUMERIC(20,8) NOT NULL CHECK (personal_paid >= 0),
    unfunded NUMERIC(20,8) NOT NULL CHECK (unfunded >= 0),
    accepted_at TIMESTAMPTZ NOT NULL,
    CHECK (quoted = project_paid + personal_paid + unfunded),
    PRIMARY KEY (api_key_id, request_id),
    FOREIGN KEY (workspace_id, user_id) REFERENCES research_members(workspace_id, user_id)
);
CREATE INDEX project_request_payments_member_idx ON project_request_payments(user_id, accepted_at DESC);
