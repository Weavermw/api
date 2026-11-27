-- Phase 4C: purchase orders (doc 7.4).

-- name: CreatePurchaseOrder :execresult
INSERT INTO purchase_orders (public_id, company_id, po_number, order_type, project_id,
  supplier_id, rfq_id, quotation_id, requisition_id, order_date, required_date,
  delivery_site_id, delivery_address, currency, exchange_rate, payment_terms_days,
  subtotal, discount_amount, vat_amount, total_amount, total_amount_base,
  terms_and_conditions, notes, status, created_by_user_id, vat_inclusive)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('po_number'),
  sqlc.arg('order_type'), sqlc.narg('project_id'), sqlc.arg('supplier_id'),
  sqlc.narg('rfq_id'), sqlc.narg('quotation_id'), sqlc.narg('requisition_id'),
  sqlc.arg('order_date'), sqlc.narg('required_date'), sqlc.narg('delivery_site_id'),
  sqlc.narg('delivery_address'), sqlc.arg('currency'), sqlc.arg('exchange_rate'),
  sqlc.narg('payment_terms_days'), 0, 0, 0, 0, 0,
  sqlc.narg('terms_and_conditions'), sqlc.narg('notes'), 'draft', sqlc.arg('created_by_user_id'), sqlc.arg('vat_inclusive'));

-- name: GetPurchaseOrder :one
SELECT * FROM purchase_orders
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetPurchaseOrderByPublicID :one
SELECT * FROM purchase_orders
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: UpdatePurchaseOrderDraft :exec
UPDATE purchase_orders
SET order_type = sqlc.arg('order_type'), project_id = sqlc.narg('project_id'),
  supplier_id = sqlc.arg('supplier_id'), required_date = sqlc.narg('required_date'),
  delivery_site_id = sqlc.narg('delivery_site_id'), delivery_address = sqlc.narg('delivery_address'),
  currency = sqlc.arg('currency'), exchange_rate = sqlc.arg('exchange_rate'),
  payment_terms_days = sqlc.narg('payment_terms_days'),
  terms_and_conditions = sqlc.narg('terms_and_conditions'), notes = sqlc.narg('notes'),
  vat_inclusive = sqlc.arg('vat_inclusive'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status IN ('draft', 'returned');

-- name: LockPurchaseOrderForUpdate :one
SELECT * FROM purchase_orders
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: SetPurchaseOrderTotals :exec
UPDATE purchase_orders
SET subtotal = sqlc.arg('subtotal'), discount_amount = sqlc.arg('discount_amount'),
  vat_amount = sqlc.arg('vat_amount'), total_amount = sqlc.arg('total_amount'),
  total_amount_base = sqlc.arg('total_amount_base'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetPurchaseOrderStatus :exec
UPDATE purchase_orders
SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status = sqlc.arg('expect_status');

-- name: SetPurchaseOrderApprovalRequest :exec
UPDATE purchase_orders
SET approval_request_id = sqlc.arg('approval_request_id'), status = 'pending_approval', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetPurchaseOrderOutcome :exec
UPDATE purchase_orders
SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetPurchaseOrderReturned :exec
UPDATE purchase_orders
SET status = 'returned', rejection_reason = sqlc.arg('rejection_reason'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: IssuePurchaseOrder :exec
UPDATE purchase_orders
SET status = 'issued', issued_at = NOW(6), issued_by_user_id = sqlc.arg('issued_by_user_id'),
  updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'approved';

-- name: AcknowledgePurchaseOrder :exec
UPDATE purchase_orders
SET supplier_acknowledged_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status IN ('issued','partially_received','received');

-- name: CancelPurchaseOrder :exec
UPDATE purchase_orders
SET status = 'cancelled', cancelled_reason = sqlc.arg('reason'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status IN ('draft','approved','issued','partially_received');

-- name: BumpPurchaseOrderRevision :exec
UPDATE purchase_orders
SET revision_number = revision_number + 1, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListPurchaseOrders :many
SELECT po.*, p.project_number, p.name AS project_name,
  s.name AS supplier_name, s.supplier_code,
  (SELECT COUNT(*) FROM purchase_order_lines pl WHERE pl.po_id = po.id) AS line_count
FROM purchase_orders po
LEFT JOIN suppliers s ON s.id = po.supplier_id AND s.company_id = po.company_id
LEFT JOIN projects p ON p.company_id = po.company_id AND p.id = po.project_id AND p.deleted_at IS NULL
WHERE po.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR po.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR po.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('status') IS NULL OR po.status = sqlc.narg('status'))
  AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY po.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountPurchaseOrders :one
SELECT COUNT(*) AS total
FROM purchase_orders po
WHERE po.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR po.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR po.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('status') IS NULL OR po.status = sqlc.narg('status'))
  AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- name: InsertPurchaseOrderLine :execresult
INSERT INTO purchase_order_lines (company_id, po_id, line_no, budget_line_id,
  requisition_line_id, quotation_line_id, catalog_item_id, description, unit_id,
  quantity, unit_price, discount_percent, vat_rate, line_total, required_date, status)
VALUES (sqlc.arg('company_id'), sqlc.arg('po_id'), sqlc.arg('line_no'),
  sqlc.narg('budget_line_id'), sqlc.narg('requisition_line_id'), sqlc.narg('quotation_line_id'),
  sqlc.narg('catalog_item_id'), sqlc.arg('description'), sqlc.arg('unit_id'),
  sqlc.arg('quantity'), sqlc.arg('unit_price'), sqlc.arg('discount_percent'),
  sqlc.arg('vat_rate'), sqlc.arg('line_total'), sqlc.narg('required_date'), 'open');

-- name: ListPurchaseOrderLines :many
SELECT l.*, u.code AS unit_code, u.name AS unit_name,
  ci.item_code AS catalog_item_code, ci.name AS catalog_item_name
FROM purchase_order_lines l
LEFT JOIN units_of_measure u ON u.id = l.unit_id
LEFT JOIN catalog_items ci ON ci.id = l.catalog_item_id AND ci.company_id = l.company_id
WHERE l.company_id = sqlc.arg('company_id') AND l.po_id = sqlc.arg('po_id')
ORDER BY l.line_no;

-- name: GetPurchaseOrderLine :one
SELECT * FROM purchase_order_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: LockPurchaseOrderLine :one
SELECT * FROM purchase_order_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: DeletePurchaseOrderLines :exec
DELETE FROM purchase_order_lines
WHERE company_id = sqlc.arg('company_id') AND po_id = sqlc.arg('po_id');

-- name: AddPurchaseOrderLineReceived :exec
UPDATE purchase_order_lines
SET qty_received = qty_received + sqlc.arg('delta'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SumPurchaseOrderLineNet :one
SELECT COALESCE(SUM(line_total), 0) AS total
FROM purchase_order_lines
WHERE company_id = sqlc.arg('company_id') AND po_id = sqlc.arg('po_id')
  AND status <> 'cancelled';

-- name: CreatePurchaseOrderSnapshot :execresult
INSERT INTO purchase_order_snapshots (company_id, po_id, revision_number, snapshot,
  reason, created_by_user_id)
VALUES (sqlc.arg('company_id'), sqlc.arg('po_id'), sqlc.arg('revision_number'),
  sqlc.arg('snapshot'), sqlc.narg('reason'), sqlc.arg('created_by_user_id'));

-- name: ListPurchaseOrderSnapshots :many
SELECT * FROM purchase_order_snapshots
WHERE company_id = sqlc.arg('company_id') AND po_id = sqlc.arg('po_id')
ORDER BY revision_number DESC;

-- name: GetPurchaseOrderDetail :one
SELECT po.*, p.project_number, p.name AS project_name,
  s.name AS supplier_name, s.supplier_code
FROM purchase_orders po
JOIN suppliers s ON s.id = po.supplier_id AND s.company_id = po.company_id
LEFT JOIN projects p ON p.company_id = po.company_id AND p.id = po.project_id
WHERE po.company_id = sqlc.arg('company_id') AND po.id = sqlc.arg('id');

-- name: ResourcingPurchaseOrder :exec
UPDATE purchase_orders
SET supplier_id = sqlc.arg('supplier_id'), quotation_id = sqlc.arg('quotation_id'),
  currency = sqlc.arg('currency'), exchange_rate = sqlc.arg('exchange_rate'),
  payment_terms_days = sqlc.narg('payment_terms_days'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status IN ('draft', 'returned');
