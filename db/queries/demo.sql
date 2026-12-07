-- name: InsertDemoRequest :exec
INSERT INTO demo_requests (company_name, contact_name, email, phone, project_size, message)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListDemoRequests :many
SELECT id, company_name, contact_name, email, phone, project_size, message, status, created_at, updated_at
FROM demo_requests
ORDER BY created_at DESC
LIMIT 500;

-- name: UpdateDemoRequestStatus :exec
UPDATE demo_requests
SET status = ?
WHERE id = ?;
