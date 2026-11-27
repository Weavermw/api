-- Tenders: procurement opportunities a company issues against a project.
-- Documents attach through document_links with entity_type='tender'; approval
-- routing reuses the engine v2 with entity_type='tender' and entity_id = the
-- tender's internal id.

-- name: ListTenders :many
SELECT t.*,
       s.name AS awarded_supplier_name,
       BIN_TO_UUID(s.public_id) AS awarded_supplier_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS created_by_name
FROM tenders t
LEFT JOIN suppliers s ON s.company_id = t.company_id AND s.id = t.awarded_supplier_id
LEFT JOIN users u ON u.id = t.created_by_user_id
WHERE t.company_id = sqlc.arg('company_id')
  AND t.project_id = sqlc.arg('project_id')
  AND (sqlc.narg('status') IS NULL OR t.status = sqlc.narg('status'))
ORDER BY t.created_at DESC, t.id DESC
LIMIT ? OFFSET ?;

-- name: CountTenders :one
SELECT COUNT(*) FROM tenders
WHERE company_id = sqlc.arg('company_id')
  AND project_id = sqlc.arg('project_id')
  AND (sqlc.narg('status') IS NULL OR status = sqlc.narg('status'));

-- name: GetTenderByPublicID :one
SELECT t.*,
       s.name AS awarded_supplier_name,
       BIN_TO_UUID(s.public_id) AS awarded_supplier_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS created_by_name,
       COALESCE(CONCAT(a.first_name, ' ', a.last_name), '') AS approved_by_name
FROM tenders t
LEFT JOIN suppliers s ON s.company_id = t.company_id AND s.id = t.awarded_supplier_id
LEFT JOIN users u ON u.id = t.created_by_user_id
LEFT JOIN users a ON a.id = t.approved_by_user_id
WHERE t.company_id = sqlc.arg('company_id')
  AND t.public_id = sqlc.arg('public_id')
  AND t.project_id = sqlc.arg('project_id');

-- name: GetTenderByID :one
SELECT * FROM tenders
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CreateTender :execresult
INSERT INTO tenders (
  public_id, company_id, project_id, tender_number, title, description,
  status, closing_date, estimated_value, currency, awarded_supplier_id,
  created_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, 'draft', ?, ?, ?, ?, ?);

-- Only a draft is editable; once submitted the record belongs to the
-- approval chain and corrections mean a return-for-changes, not an edit.
-- name: UpdateTender :exec
UPDATE tenders
SET tender_number = ?, title = ?, description = ?, closing_date = ?,
    estimated_value = ?, currency = ?, awarded_supplier_id = ?,
    updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND project_id = ? AND status = 'draft';

-- name: SetTenderSubmitted :exec
UPDATE tenders
SET status = 'submitted', submitted_by_user_id = ?, updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'draft';

-- Approval engine outcomes. "approved" is the last step of the chain and lands
-- the tender in under_review; rejected/returned/cancelled send it back to
-- draft so the requester can fix and resubmit (a resubmission opens a new
-- request, so no approval_request_id column is needed).
-- name: MarkTenderUnderReview :exec
UPDATE tenders
SET status = 'under_review',
    approved_by_user_id = sqlc.narg('approved_by_user_id'),
    approved_at = NOW(6),
    updated_at = NOW(6)
WHERE company_id = ? AND id = ?;

-- name: ResetTenderToDraft :exec
UPDATE tenders
SET status = 'draft', submitted_by_user_id = NULL, updated_at = NOW(6)
WHERE company_id = ? AND id = ?;

-- Manual lifecycle verbs, all guarded by their expected source status so two
-- clicks cannot double-transition.
-- name: AwardTender :exec
UPDATE tenders
SET status = 'awarded', awarded_supplier_id = ?,
    approved_by_user_id = ?, approved_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'under_review';

-- name: DeclineTender :exec
UPDATE tenders
SET status = 'declined', approved_by_user_id = ?, approved_at = NOW(6),
    updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'under_review';

-- name: CloseTender :exec
UPDATE tenders
SET status = 'closed', approved_by_user_id = ?, approved_at = NOW(6),
    updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status IN ('under_review', 'awarded', 'declined');

-- name: CancelTender :exec
UPDATE tenders
SET status = 'cancelled', updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status IN ('draft', 'submitted', 'under_review');
