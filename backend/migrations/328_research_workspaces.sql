CREATE TABLE research_workspaces (
    id BIGSERIAL PRIMARY KEY,
    owner_id BIGINT NOT NULL REFERENCES users(id),
    name VARCHAR(80) NOT NULL,
    monthly_budget NUMERIC(20,8) NOT NULL CHECK (monthly_budget > 0),
    project_budget NUMERIC(20,8) NOT NULL CHECK (project_budget >= 0 AND project_budget <= monthly_budget),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX research_workspaces_owner_idx ON research_workspaces(owner_id);

CREATE TABLE research_workspace_groups (
    workspace_id BIGINT NOT NULL REFERENCES research_workspaces(id) ON DELETE CASCADE,
    group_id BIGINT NOT NULL REFERENCES groups(id),
    PRIMARY KEY (workspace_id, group_id)
);

CREATE TABLE research_members (
    user_id BIGINT PRIMARY KEY REFERENCES users(id),
    workspace_id BIGINT NOT NULL REFERENCES research_workspaces(id),
    name VARCHAR(60) NOT NULL,
    base_limit NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (base_limit >= 0),
    weekly_limit NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (weekly_limit >= 0),
    monthly_limit NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (monthly_limit >= 0),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (workspace_id, name),
    UNIQUE (workspace_id, user_id)
);

CREATE TABLE research_grant_rules (
    id BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    amount NUMERIC(20,8) NOT NULL CHECK (amount > 0),
    schedule TEXT NOT NULL CHECK (schedule IN ('once', 'weekly', 'monthly')),
    note VARCHAR(120) NOT NULL DEFAULT '',
    starts_on DATE NOT NULL,
    cancelled BOOLEAN NOT NULL DEFAULT FALSE,
    FOREIGN KEY (workspace_id, user_id) REFERENCES research_members(workspace_id, user_id)
);
CREATE INDEX research_grant_rules_workspace_idx ON research_grant_rules(workspace_id, id);

CREATE TABLE research_grant_allocations (
    id BIGSERIAL PRIMARY KEY,
    rule_id BIGINT NOT NULL REFERENCES research_grant_rules(id),
    period_start DATE NOT NULL,
    amount NUMERIC(20,8) NOT NULL CHECK (amount > 0),
    spent NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (spent >= 0),
    reclaimed NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (reclaimed >= 0),
    CHECK (spent + reclaimed <= amount),
    UNIQUE (rule_id, period_start)
);

CREATE TABLE research_charges (
    id BIGSERIAL PRIMARY KEY,
    workspace_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL,
    api_key_id BIGINT NOT NULL,
    model TEXT NOT NULL,
    request_id TEXT NOT NULL,
    base_charged NUMERIC(20,8) NOT NULL CHECK (base_charged >= 0),
    project_charged NUMERIC(20,8) NOT NULL CHECK (project_charged >= 0),
    quoted NUMERIC(20,8) NOT NULL CHECK (quoted >= base_charged + project_charged),
    created_at TIMESTAMPTZ NOT NULL,
    FOREIGN KEY (workspace_id, user_id) REFERENCES research_members(workspace_id, user_id)
);
CREATE INDEX research_charges_workspace_time_idx ON research_charges(workspace_id, created_at DESC, id DESC);
CREATE INDEX research_charges_member_time_idx ON research_charges(user_id, created_at DESC);

CREATE TABLE research_reservations (
    id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES research_members(user_id),
    amount NUMERIC(20,8) NOT NULL CHECK (amount > 0),
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX research_reservations_member_expiry_idx ON research_reservations(user_id, expires_at);
