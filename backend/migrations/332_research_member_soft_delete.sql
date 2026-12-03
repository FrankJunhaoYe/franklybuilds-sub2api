ALTER TABLE research_members ADD COLUMN deleted_at TIMESTAMPTZ;
ALTER TABLE research_members DROP CONSTRAINT research_members_workspace_id_name_key;
CREATE UNIQUE INDEX research_members_live_name_idx
    ON research_members(workspace_id, name) WHERE deleted_at IS NULL;
