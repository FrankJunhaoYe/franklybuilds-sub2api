UPDATE users u
SET email = 'rw-' || u.id || '@research-workspace.invalid', updated_at = NOW()
FROM research_members m
WHERE m.user_id = u.id
  AND u.email ~ '^[0-9a-f]{64}@research-workspace[.]invalid$'
  AND NOT EXISTS (
      SELECT 1 FROM users existing
      WHERE existing.email = 'rw-' || u.id || '@research-workspace.invalid'
        AND existing.deleted_at IS NULL
  );
