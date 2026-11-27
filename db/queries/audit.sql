-- Audit log. Append-only: the API account has no UPDATE/DELETE on this table,
-- so only inserts and selects live here.

-- name: CreateAuditLog :exec
INSERT INTO audit_logs (public_id, company_id, user_id, action, entity_type, entity_public_id, metadata, ip_address, user_agent)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAuditLogs :many
SELECT al.public_id, al.action, al.entity_type, al.entity_public_id, al.metadata,
       al.ip_address, al.user_agent, al.created_at,
       u.public_id AS actor_public_id,
       -- CONCAT_WS, not CONCAT: user_id is nullable, and an action with no account
       -- behind it would make CONCAT return NULL for the whole name while sqlc types
       -- the column NOT NULL, failing the scan. CONCAT_WS skips NULL arguments, so
       -- an unattributed action arrives as an empty name instead of an error.
       CONCAT_WS(' ', u.first_name, u.last_name) AS actor_name,
       u.email AS actor_email
FROM audit_logs al
LEFT JOIN users u ON u.id = al.user_id
WHERE al.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('action') IS NULL OR al.action = sqlc.narg('action'))
  AND (sqlc.narg('module') IS NULL OR SUBSTRING_INDEX(al.action, '.', 1) = sqlc.narg('module'))
  AND (sqlc.narg('entity_type') IS NULL OR al.entity_type = sqlc.narg('entity_type'))
  AND (sqlc.narg('entity_public_id') IS NULL OR al.entity_public_id = sqlc.narg('entity_public_id'))
  AND (sqlc.narg('from_date') IS NULL OR al.created_at >= sqlc.narg('from_date'))
  AND (sqlc.narg('to_date') IS NULL OR al.created_at <= sqlc.narg('to_date'))
ORDER BY al.created_at DESC, al.id DESC
LIMIT ? OFFSET ?;

-- name: CountAuditLogs :one
SELECT COUNT(*) AS total
FROM audit_logs al
WHERE al.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('action') IS NULL OR al.action = sqlc.narg('action'))
  AND (sqlc.narg('module') IS NULL OR SUBSTRING_INDEX(al.action, '.', 1) = sqlc.narg('module'))
  AND (sqlc.narg('entity_type') IS NULL OR al.entity_type = sqlc.narg('entity_type'))
  AND (sqlc.narg('entity_public_id') IS NULL OR al.entity_public_id = sqlc.narg('entity_public_id'))
  AND (sqlc.narg('from_date') IS NULL OR al.created_at >= sqlc.narg('from_date'))
  AND (sqlc.narg('to_date') IS NULL OR al.created_at <= sqlc.narg('to_date'));
