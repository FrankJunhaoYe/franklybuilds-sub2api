-- No campaigns are created on upgrade. Snapshot the group name for history.
CREATE TABLE group_rebate_campaigns (
    id BIGSERIAL PRIMARY KEY,
    group_id BIGINT NOT NULL,
    group_name TEXT NOT NULL,
    percent NUMERIC(5,2) NOT NULL CHECK (percent > 0 AND percent <= 100),
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT statement_timestamp(),
    canceled_at TIMESTAMPTZ,
    sealed_at TIMESTAMPTZ,
    settled_at TIMESTAMPTZ,
    CHECK (starts_at < ends_at)
);
CREATE INDEX group_rebate_open ON group_rebate_campaigns(group_id, ends_at)
    WHERE canceled_at IS NULL AND sealed_at IS NULL;
CREATE INDEX group_rebate_due ON group_rebate_campaigns(ends_at)
    WHERE canceled_at IS NULL AND settled_at IS NULL;

-- Each increment is committed together with the request's usage_billing_dedup claim.
CREATE TABLE group_rebate_totals (
    campaign_id BIGINT NOT NULL REFERENCES group_rebate_campaigns(id),
    user_id BIGINT NOT NULL,
    charged NUMERIC(28,8) NOT NULL CHECK (charged > 0),
    paid NUMERIC(28,8) NOT NULL DEFAULT 0 CHECK (paid >= 0),
    processed_at TIMESTAMPTZ,
    skipped BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (campaign_id, user_id)
);

-- A key can move to another group between batch submission and capture.
ALTER TABLE batch_image_jobs ADD COLUMN rebate_group_id BIGINT;
