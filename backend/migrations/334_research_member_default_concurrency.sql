WITH updated_members AS (
    UPDATE users AS u
    SET concurrency = 50, updated_at = NOW()
    FROM research_members AS m
    JOIN research_workspaces AS w ON w.id = m.workspace_id
    WHERE u.id = m.user_id
      AND u.concurrency = 2
      AND u.deleted_at IS NULL
      AND m.deleted_at IS NULL
      AND w.deleted_at IS NULL
    RETURNING u.id
)
INSERT INTO auth_cache_invalidation_outbox (cache_key)
SELECT encode(sha256(convert_to(k.key, 'UTF8')), 'hex')
FROM api_keys AS k
JOIN updated_members AS m ON m.id = k.user_id
WHERE k.deleted_at IS NULL AND k.key <> '';
