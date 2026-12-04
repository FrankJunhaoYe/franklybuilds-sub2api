-- Retain user rows for historical usage while hiding removed members from active user lists.
UPDATE users AS u
SET deleted_at = NOW(), status = 'disabled', updated_at = NOW(),
    password_hash = '!' || md5(random()::text || clock_timestamp()::text || u.id::text)
FROM research_members AS m
JOIN research_workspaces AS w ON w.id = m.workspace_id
WHERE u.id = m.user_id
  AND u.deleted_at IS NULL
  AND (m.deleted_at IS NOT NULL OR w.deleted_at IS NOT NULL);
