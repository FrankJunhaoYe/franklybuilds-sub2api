ALTER TABLE groups
    ADD COLUMN IF NOT EXISTS minimum_balance NUMERIC(20,8) NOT NULL DEFAULT 0
    CHECK (minimum_balance >= 0 AND minimum_balance < 'NaN'::numeric);
