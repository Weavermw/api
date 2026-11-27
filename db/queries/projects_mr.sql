-- Phase 4C: material requests (doc 7.1). Lists carry the data-scope filter
-- from doc 11 in SQL, never in Go.

-- name: CreateMaterialRequest :execresult
INSERT INTO material_requests (public_id, company_id, request_number, project_id, site_id,
  requested_by_user_id, request_date, required_date, priority, reason, status)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('request_number'),
  sqlc.arg('project_id'), sqlc.narg('site_id'), sqlc.arg('requested_by_user_id'),
  sqlc.arg('request_date'), sqlc.narg('required_date'), sqlc.arg('priority'),
  sqlc.narg('reason'), 'draft');

-- name: GetMaterialRequest :one
SELECT * FROM material_requests
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetMaterialRequestByPublicID :one
SELECT * FROM material_requests
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: UpdateMaterialRequestHeader :exec
UPDATE material_requests
SET site_id = sqlc.narg('site_id'), request_date = sqlc.arg('request_date'),
  required_date = sqlc.narg('required_date'), priority = sqlc.arg('priority'),
  reason = sqlc.narg('reason'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status = 'draft';

-- name: SetMaterialRequestStatus :exec
UPDATE material_requests
SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status = sqlc.arg('expect_status');

-- name: SetMaterialRequestApprovalRequest :exec
UPDATE material_requests
SET approval_request_id = sqlc.arg('approval_request_id'), status = 'submitted', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetMaterialRequestOutcome :exec
UPDATE material_requests
SET status = sqlc.arg('status'), rejection_reason = sqlc.narg('rejection_reason'),
  updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListMaterialRequests :many
SELECT m.*, p.project_number, p.name AS project_name, s.name AS site_name,
  COALESCE(CONCAT(ul.first_name, ' ', ul.last_name), '') AS requested_by_name,
  COUNT(l.id) AS line_count
FROM material_requests m
JOIN projects p ON p.company_id = m.company_id AND p.id = m.project_id AND p.deleted_at IS NULL
LEFT JOIN project_sites s ON s.company_id = m.company_id AND s.id = m.site_id
LEFT JOIN users ul ON ul.id = m.requested_by_user_id
LEFT JOIN material_request_lines l ON l.request_id = m.id
WHERE m.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR m.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('status') IS NULL OR m.status = sqlc.narg('status'))
  AND (sqlc.narg('priority') IS NULL OR m.priority = sqlc.narg('priority'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = m.company_id AND pm.project_id = m.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
GROUP BY m.id
ORDER BY m.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountMaterialRequests :one
SELECT COUNT(*) AS total
FROM material_requests m
JOIN projects p ON p.company_id = m.company_id AND p.id = m.project_id AND p.deleted_at IS NULL
WHERE m.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR m.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('status') IS NULL OR m.status = sqlc.narg('status'))
  AND (sqlc.narg('priority') IS NULL OR m.priority = sqlc.narg('priority'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = m.company_id AND pm.project_id = m.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- name: InsertMaterialRequestLine :execresult
INSERT INTO material_request_lines (company_id, request_id, line_no, budget_line_id,
  catalog_item_id, description, unit_id, quantity, estimated_rate, status, notes)
VALUES (sqlc.arg('company_id'), sqlc.arg('request_id'), sqlc.arg('line_no'),
  sqlc.narg('budget_line_id'), sqlc.narg('catalog_item_id'), sqlc.arg('description'),
  sqlc.arg('unit_id'), sqlc.arg('quantity'), sqlc.narg('estimated_rate'),
  'open', sqlc.narg('notes'));

-- name: ListMaterialRequestLines :many
SELECT l.*, u.code AS unit_code, u.name AS unit_name,
  ci.item_code AS catalog_item_code, ci.name AS catalog_item_name,
  bl.description AS budget_line_description, bl.source_item_number
FROM material_request_lines l
LEFT JOIN units_of_measure u ON u.id = l.unit_id
LEFT JOIN catalog_items ci ON ci.id = l.catalog_item_id AND ci.company_id = l.company_id
LEFT JOIN budget_lines bl ON bl.id = l.budget_line_id AND bl.company_id = l.company_id
WHERE l.company_id = sqlc.arg('company_id') AND l.request_id = sqlc.arg('request_id')
ORDER BY l.line_no;

-- name: GetMaterialRequestLine :one
SELECT * FROM material_request_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteMaterialRequestLines :exec
DELETE FROM material_request_lines
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id');

-- name: AddMaterialRequestLineConverted :exec
UPDATE material_request_lines
SET qty_converted = qty_converted + sqlc.arg('delta'),
  status = CASE WHEN qty_converted + sqlc.arg('delta') >= quantity THEN 'converted' ELSE 'open' END,
  updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status <> 'cancelled'
  AND qty_converted + sqlc.arg('delta') <= quantity;

-- name: SumMaterialRequestLineValue :one
SELECT COALESCE(SUM(quantity * COALESCE(estimated_rate, 0)), 0) AS total
FROM material_request_lines
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id')
  AND status <> 'cancelled';

-- name: GetMaterialRequestDetail :one
SELECT m.*, p.project_number, p.name AS project_name, s.name AS site_name,
  COALESCE(CONCAT(ul.first_name, ' ', ul.last_name), '') AS requested_by_name
FROM material_requests m
JOIN projects p ON p.company_id = m.company_id AND p.id = m.project_id
LEFT JOIN project_sites s ON s.company_id = m.company_id AND s.id = m.site_id
LEFT JOIN users ul ON ul.id = m.requested_by_user_id
WHERE m.company_id = sqlc.arg('company_id') AND m.id = sqlc.arg('id');
