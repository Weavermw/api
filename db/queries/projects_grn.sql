-- Phase 4D: goods receipts and goods returns (doc 7.5, 9.2).
--
-- A goods receipt (GRN) is the evidence goods arrived against a purchase
-- order. Posting one is what moves the order's received quantities, so the
-- header, its lines and the purchase-order lines they touch are only ever
-- written inside one transaction that locks the PO lines it consumes.

-- --- goods receipts --------------------------------------------------------------

-- name: CreateGoodsReceipt :execresult
INSERT INTO goods_receipts (public_id, company_id, grn_number, po_id, supplier_id,
  project_id, site_id, received_date, received_by_user_id, delivery_note_number,
  vehicle_registration, driver_name, inspection_status, notes, status)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('grn_number'),
  sqlc.arg('po_id'), sqlc.arg('supplier_id'), sqlc.narg('project_id'), sqlc.narg('site_id'),
  sqlc.arg('received_date'), sqlc.arg('received_by_user_id'), sqlc.narg('delivery_note_number'),
  sqlc.narg('vehicle_registration'), sqlc.narg('driver_name'), sqlc.arg('inspection_status'),
  sqlc.narg('notes'), 'draft');

-- name: GetGoodsReceipt :one
SELECT * FROM goods_receipts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetGoodsReceiptByPublicID :one
SELECT * FROM goods_receipts
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: LockGoodsReceiptForUpdate :one
SELECT * FROM goods_receipts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: PostGoodsReceipt :exec
UPDATE goods_receipts
SET status = 'posted', posted_at = NOW(6), posted_by_user_id = sqlc.arg('posted_by_user_id'),
  updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- name: CancelGoodsReceipt :exec
UPDATE goods_receipts
SET status = 'cancelled', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- name: GetGoodsReceiptDetail :one
SELECT gr.*, s.name AS supplier_name, s.supplier_code,
  po.po_number,
  p.project_number, p.name AS project_name
FROM goods_receipts gr
JOIN suppliers s ON s.id = gr.supplier_id AND s.company_id = gr.company_id
JOIN purchase_orders po ON po.company_id = gr.company_id AND po.id = gr.po_id
LEFT JOIN projects p ON p.company_id = gr.company_id AND p.id = gr.project_id
WHERE gr.company_id = sqlc.arg('company_id') AND gr.id = sqlc.arg('id');

-- name: ListGoodsReceipts :many
SELECT gr.*, s.name AS supplier_name, s.supplier_code,
  po.po_number,
  p.project_number, p.name AS project_name,
  (SELECT COUNT(*) FROM goods_receipt_lines gl WHERE gl.grn_id = gr.id) AS line_count
FROM goods_receipts gr
JOIN suppliers s ON s.id = gr.supplier_id AND s.company_id = gr.company_id
JOIN purchase_orders po ON po.company_id = gr.company_id AND po.id = gr.po_id
LEFT JOIN projects p ON p.company_id = gr.company_id AND p.id = gr.project_id AND p.deleted_at IS NULL
WHERE gr.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR gr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR gr.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('status') IS NULL OR gr.status = sqlc.narg('status'))
  AND (sqlc.arg('view_all') = 1 OR gr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = gr.company_id AND pm.project_id = gr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY gr.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountGoodsReceipts :one
SELECT COUNT(*) AS total
FROM goods_receipts gr
WHERE gr.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR gr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR gr.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('status') IS NULL OR gr.status = sqlc.narg('status'))
  AND (sqlc.arg('view_all') = 1 OR gr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = gr.company_id AND pm.project_id = gr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- --- goods receipt lines ---------------------------------------------------------

-- name: InsertGoodsReceiptLine :execresult
INSERT INTO goods_receipt_lines (company_id, grn_id, po_line_id, budget_line_id,
  quantity_delivered, quantity_accepted, quantity_rejected, rejection_reason,
  batch_or_lot, storage_location, inventory_status)
VALUES (sqlc.arg('company_id'), sqlc.arg('grn_id'), sqlc.arg('po_line_id'),
  sqlc.narg('budget_line_id'), sqlc.arg('quantity_delivered'), sqlc.arg('quantity_accepted'),
  sqlc.arg('quantity_rejected'), sqlc.narg('rejection_reason'), sqlc.narg('batch_or_lot'),
  sqlc.narg('storage_location'), 'pending');

-- name: GetGoodsReceiptLine :one
SELECT * FROM goods_receipt_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListGoodsReceiptLines :many
SELECT gl.*, pl.line_no, pl.description,
  u.code AS unit_code, u.name AS unit_name
FROM goods_receipt_lines gl
JOIN purchase_order_lines pl ON pl.company_id = gl.company_id AND pl.id = gl.po_line_id
LEFT JOIN units_of_measure u ON u.id = pl.unit_id
WHERE gl.company_id = sqlc.arg('company_id') AND gl.grn_id = sqlc.arg('grn_id')
ORDER BY pl.line_no;

-- name: SetGoodsReceiptLinesPosted :exec
UPDATE goods_receipt_lines
SET inventory_status = 'posted'
WHERE company_id = sqlc.arg('company_id') AND grn_id = sqlc.arg('grn_id');

-- --- goods returns ---------------------------------------------------------------

-- name: CreateGoodsReturn :execresult
INSERT INTO goods_returns (public_id, company_id, return_number, grn_id, supplier_id,
  return_date, reason, status, notes)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('return_number'),
  sqlc.arg('grn_id'), sqlc.arg('supplier_id'), sqlc.arg('return_date'), sqlc.arg('reason'),
  'draft', sqlc.narg('notes'));

-- name: GetGoodsReturn :one
SELECT * FROM goods_returns
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetGoodsReturnByPublicID :one
SELECT * FROM goods_returns
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetGoodsReturnDetail :one
SELECT r.*, s.name AS supplier_name, s.supplier_code,
  gr.grn_number, gr.project_id,
  p.project_number, p.name AS project_name
FROM goods_returns r
JOIN suppliers s ON s.id = r.supplier_id AND s.company_id = r.company_id
JOIN goods_receipts gr ON gr.company_id = r.company_id AND gr.id = r.grn_id
LEFT JOIN projects p ON p.company_id = r.company_id AND p.id = gr.project_id
WHERE r.company_id = sqlc.arg('company_id') AND r.id = sqlc.arg('id');

-- name: ListGoodsReturns :many
SELECT r.*, s.name AS supplier_name, s.supplier_code,
  gr.grn_number, gr.project_id,
  p.project_number, p.name AS project_name,
  (SELECT COUNT(*) FROM goods_return_lines rl WHERE rl.return_id = r.id) AS line_count
FROM goods_returns r
JOIN suppliers s ON s.id = r.supplier_id AND s.company_id = r.company_id
JOIN goods_receipts gr ON gr.company_id = r.company_id AND gr.id = r.grn_id
LEFT JOIN projects p ON p.company_id = r.company_id AND p.id = gr.project_id AND p.deleted_at IS NULL
WHERE r.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR gr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR r.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('status') IS NULL OR r.status = sqlc.narg('status'))
  AND (sqlc.arg('view_all') = 1 OR gr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = r.company_id AND pm.project_id = gr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY r.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountGoodsReturns :one
SELECT COUNT(*) AS total
FROM goods_returns r
JOIN goods_receipts gr ON gr.company_id = r.company_id AND gr.id = r.grn_id
WHERE r.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR gr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR r.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('status') IS NULL OR r.status = sqlc.narg('status'))
  AND (sqlc.arg('view_all') = 1 OR gr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = r.company_id AND pm.project_id = gr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- name: InsertGoodsReturnLine :execresult
INSERT INTO goods_return_lines (company_id, return_id, grn_line_id, quantity, reason)
VALUES (sqlc.arg('company_id'), sqlc.arg('return_id'), sqlc.arg('grn_line_id'),
  sqlc.arg('quantity'), sqlc.narg('reason'));

-- name: ListGoodsReturnLines :many
SELECT rl.*, gl.quantity_accepted,
  pl.line_no, pl.description,
  u.code AS unit_code, u.name AS unit_name
FROM goods_return_lines rl
JOIN goods_receipt_lines gl ON gl.company_id = rl.company_id AND gl.id = rl.grn_line_id
JOIN purchase_order_lines pl ON pl.company_id = gl.company_id AND pl.id = gl.po_line_id
LEFT JOIN units_of_measure u ON u.id = pl.unit_id
WHERE rl.company_id = sqlc.arg('company_id') AND rl.return_id = sqlc.arg('return_id')
ORDER BY pl.line_no;

-- name: SumGoodsReturnedForGRNLine :one
SELECT COALESCE(SUM(quantity), 0) AS total
FROM goods_return_lines
WHERE company_id = sqlc.arg('company_id') AND grn_line_id = sqlc.arg('grn_line_id');
