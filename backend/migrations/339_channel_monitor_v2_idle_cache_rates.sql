ALTER TABLE channel_monitor_v2_config
    ADD COLUMN IF NOT EXISTS idle_cache_rates JSONB NOT NULL DEFAULT '{}'::jsonb;
