-- Phase 4C: purchase requisitions (doc 7.2).

-- name: CreatePurchaseRequisition :execresult
INSERT INTO purchase_requisitions (public_id, company_id, requisition_number, project_id, site_id,
  requested_by_user_id, request_date, required_date, purpose, estimated_total, status)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('requisition_number'),
  sqlc.narg('project_id'), sqlc.narg('site_id'), sqlc.arg('requested_by_user_id'), sqlc.arg('request_date'),
  sqlc.narg('required_date'), sqlc.arg('purpose'), sqlc.arg('estimated_total'), 'draft');

-- name: GetPurchaseRequisition :one
SELECT * FROM purchase_requisitions
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetPurchaseRequisitionByPublicID :one
SELECT * FROM purchase_requisitions
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: UpdatePurchaseRequisitionHeader :exec
UPDATE purchase_requisitions
SET project_id = sqlc.narg('project_id'), site_id = sqlc.narg('site_id'), request_date = sqlc.arg('request_date'),
  required_date = sqlc.narg('required_date'), purpose = sqlc.arg('purpose'),
  estimated_total = sqlc.arg('estimated_total'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status IN ('draft', 'returned');

-- name: SetPurchaseRequisitionStatus :exec
UPDATE purchase_requisitions
SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status = sqlc.arg('expect_status');

-- name: SetPurchaseRequisitionMethod :exec
UPDATE purchase_requisitions
SET procurement_method = sqlc.narg('procurement_method'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetPurchaseRequisitionApprovalRequest :exec
UPDATE purchase_requisitions
SET approval_request_id = sqlc.arg('approval_request_id'), status = 'pending_approval', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetPurchaseRequisitionOutcome :exec
UPDATE purchase_requisitions
SET status = sqlc.arg('status'), rejection_reason = sqlc.narg('rejection_reason'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListPurchaseRequisitions :many
SELECT pr.*, p.project_number, p.name AS project_name,
  COALESCE(BIN_TO_UUID(ps.public_id), '') AS site_public_id, ps.name AS site_name,
  COALESCE(CONCAT(ul.first_name, ' ', ul.last_name), '') AS requested_by_name,
  sr.request_number AS site_request_number, sr.title AS site_request_title,
  (SELECT COALESCE(BIN_TO_UUID(rfq.public_id),'') FROM rfqs rfq
    WHERE rfq.company_id = pr.company_id AND rfq.requisition_id = pr.id
      AND rfq.deleted_at IS NULL
      AND rfq.status IN ('draft','issued','closed','awarded')
    ORDER BY rfq.id DESC LIMIT 1) AS open_rfq_public_id,
  COUNT(l.id) AS line_count
FROM purchase_requisitions pr
LEFT JOIN projects p ON p.company_id = pr.company_id AND p.id = pr.project_id AND p.deleted_at IS NULL
LEFT JOIN project_sites ps ON ps.company_id = pr.company_id
  AND ps.project_id = pr.project_id AND ps.id = pr.site_id
LEFT JOIN users ul ON ul.id = pr.requested_by_user_id
LEFT JOIN site_requests sr ON sr.company_id = pr.company_id AND sr.id = pr.site_request_id
LEFT JOIN purchase_requisition_lines l ON l.requisition_id = pr.id
WHERE pr.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR pr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('status') IS NULL OR pr.status = sqlc.narg('status'))
  AND (sqlc.narg('search') IS NULL
       OR pr.requisition_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR pr.purpose LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.project_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR ps.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR CONCAT(ul.first_name, ' ', ul.last_name) LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR sr.request_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR sr.title LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (sqlc.arg('view_all') = 1 OR pr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = pr.company_id AND pm.project_id = pr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
GROUP BY pr.id
ORDER BY pr.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountPurchaseRequisitions :one
SELECT COUNT(*) AS total
FROM purchase_requisitions pr
LEFT JOIN projects p ON p.company_id = pr.company_id AND p.id = pr.project_id AND p.deleted_at IS NULL
LEFT JOIN project_sites ps ON ps.company_id = pr.company_id
  AND ps.project_id = pr.project_id AND ps.id = pr.site_id
LEFT JOIN users ul ON ul.id = pr.requested_by_user_id
LEFT JOIN site_requests sr ON sr.company_id = pr.company_id AND sr.id = pr.site_request_id
WHERE pr.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR pr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('status') IS NULL OR pr.status = sqlc.narg('status'))
  AND (sqlc.narg('search') IS NULL
       OR pr.requisition_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR pr.purpose LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.project_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR ps.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR CONCAT(ul.first_name, ' ', ul.last_name) LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR sr.request_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR sr.title LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (sqlc.arg('view_all') = 1 OR pr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = pr.company_id AND pm.project_id = pr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- name: InsertPurchaseRequisitionLine :execresult
INSERT INTO purchase_requisition_lines (company_id, requisition_id, line_no,
  material_request_line_id, budget_line_id, catalog_item_id, description, unit_id,
  quantity, estimated_rate, status)
VALUES (sqlc.arg('company_id'), sqlc.arg('requisition_id'), sqlc.arg('line_no'),
  sqlc.narg('material_request_line_id'), sqlc.narg('budget_line_id'),
  sqlc.narg('catalog_item_id'), sqlc.arg('description'), sqlc.arg('unit_id'),
  sqlc.arg('quantity'), sqlc.narg('estimated_rate'), 'open');

-- name: ListPurchaseRequisitionLines :many
SELECT l.*, u.code AS unit_code, u.name AS unit_name,
  ci.item_code AS catalog_item_code, ci.name AS catalog_item_name,
  r.request_number AS material_request_number
FROM purchase_requisition_lines l
LEFT JOIN units_of_measure u ON u.id = l.unit_id
LEFT JOIN catalog_items ci ON ci.id = l.catalog_item_id AND ci.company_id = l.company_id
LEFT JOIN material_request_lines ml ON ml.id = l.material_request_line_id AND ml.company_id = l.company_id
LEFT JOIN material_requests r ON r.id = ml.request_id AND r.company_id = l.company_id
WHERE l.company_id = sqlc.arg('company_id') AND l.requisition_id = sqlc.arg('requisition_id')
ORDER BY l.line_no;

-- name: GetPurchaseRequisitionLine :one
SELECT * FROM purchase_requisition_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: LockPurchaseRequisitionLine :one
SELECT * FROM purchase_requisition_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: DeletePurchaseRequisitionLines :exec
DELETE FROM purchase_requisition_lines
WHERE company_id = sqlc.arg('company_id') AND requisition_id = sqlc.arg('requisition_id');

-- name: AddRequisitionLineOrdered :exec
UPDATE purchase_requisition_lines
SET qty_ordered = qty_ordered + sqlc.arg('delta'),
  status = CASE WHEN qty_ordered + sqlc.arg('delta') >= quantity THEN 'ordered' ELSE 'open' END,
  updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status <> 'cancelled'
  AND qty_ordered + sqlc.arg('delta') <= quantity;

-- name: LockPurchaseRequisitionForUpdate :one
SELECT * FROM purchase_requisitions
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: ListApprovedMaterialRequestLinesForRequisition :many
SELECT l.*, r.project_id, r.id AS request_pk
FROM material_request_lines l
JOIN material_requests r ON r.id = l.request_id AND r.company_id = l.company_id
WHERE l.company_id = sqlc.arg('company_id')
  AND r.status IN ('approved','partially_converted','converted')
  AND l.status <> 'cancelled'
  AND (sqlc.arg('only_project') = 0 OR r.project_id = sqlc.narg('project_id'))
ORDER BY r.request_number, l.line_no;

-- name: GetPurchaseRequisitionDetail :one
SELECT pr.*, p.project_number, p.name AS project_name,
  COALESCE(BIN_TO_UUID(ps.public_id), '') AS site_public_id, ps.name AS site_name,
  COALESCE(CONCAT(ul.first_name, ' ', ul.last_name), '') AS requested_by_name
FROM purchase_requisitions pr
LEFT JOIN projects p ON p.company_id = pr.company_id AND p.id = pr.project_id
LEFT JOIN project_sites ps ON ps.company_id = pr.company_id
  AND ps.project_id = pr.project_id AND ps.id = pr.site_id
LEFT JOIN users ul ON ul.id = pr.requested_by_user_id
WHERE pr.company_id = sqlc.arg('company_id') AND pr.id = sqlc.arg('id');

-- name: GetPurchaseRequisitionBySiteRequest :one
SELECT * FROM purchase_requisitions
WHERE company_id = sqlc.arg('company_id') AND site_request_id = sqlc.arg('site_request_id');

-- name: CreateSiteRequestRequisition :execresult
INSERT INTO purchase_requisitions (public_id, company_id, requisition_number, project_id, site_id,
  requested_by_user_id, request_date, required_date, purpose, estimated_total, status, site_request_id)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('requisition_number'),
  sqlc.narg('project_id'), sqlc.narg('site_id'), sqlc.arg('requested_by_user_id'), sqlc.arg('request_date'),
  sqlc.narg('required_date'), sqlc.arg('purpose'), sqlc.arg('estimated_total'), 'draft',
  sqlc.arg('site_request_id'));
