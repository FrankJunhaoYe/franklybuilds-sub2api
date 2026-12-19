-- Keep existing budgets as historical data. New projects use zero in both
-- legacy columns so older readers can still scan non-null numeric values.
ALTER TABLE research_workspaces
    DROP CONSTRAINT IF EXISTS research_workspaces_monthly_budget_check,
    ADD CONSTRAINT research_workspaces_monthly_budget_check CHECK (monthly_budget >= 0),
    ALTER COLUMN monthly_budget SET DEFAULT 0,
    ALTER COLUMN project_budget SET DEFAULT 0;
