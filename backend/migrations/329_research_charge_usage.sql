ALTER TABLE research_charges
    ADD COLUMN input_tokens INTEGER,
    ADD COLUMN output_tokens INTEGER,
    ADD COLUMN cache_creation_tokens INTEGER,
    ADD COLUMN cache_read_tokens INTEGER,
    ADD COLUMN image_count INTEGER,
    ADD COLUMN total_tokens BIGINT GENERATED ALWAYS AS (
        input_tokens::BIGINT + output_tokens + cache_creation_tokens + cache_read_tokens
    ) STORED;

-- Match the gateway's deduplication key and the owning user. A missing log leaves usage unknown.
UPDATE research_charges c
SET input_tokens = l.input_tokens,
    output_tokens = l.output_tokens,
    cache_creation_tokens = l.cache_creation_tokens,
    cache_read_tokens = l.cache_read_tokens,
    image_count = COALESCE(l.image_count, 0)
FROM usage_logs l
WHERE c.request_id = l.request_id
  AND c.api_key_id = l.api_key_id
  AND c.user_id = l.user_id;
