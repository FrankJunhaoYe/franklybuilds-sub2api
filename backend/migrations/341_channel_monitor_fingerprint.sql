-- Legacy answers stay under their original config keys until retention expires.
ALTER TABLE channel_monitor_v2_candy_results
    ADD COLUMN IF NOT EXISTS fingerprint_model VARCHAR(100) NOT NULL DEFAULT '',
    DROP CONSTRAINT IF EXISTS channel_monitor_v2_candy_results_verdict_check,
    ADD CONSTRAINT channel_monitor_v2_candy_results_verdict_check
        CHECK (verdict IN ('running','correct','incorrect','inconclusive','error'));
