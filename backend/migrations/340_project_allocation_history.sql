-- Keep the installment and its (rule_id, period_start) key for settlement and
-- refreshGrants, even after its owner removes it from the allocation list.
ALTER TABLE research_grant_allocations
    ADD COLUMN IF NOT EXISTS history_deleted_at TIMESTAMPTZ;
