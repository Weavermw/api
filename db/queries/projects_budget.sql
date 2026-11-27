-- Phase 4B: budget_lines, the procurement bridge (doc 6.2).

-- name: InsertBudgetLine :execresult
INSERT INTO budget_lines (public_id, company_id, project_id, boq_id, resource_key,
  source_item_key, source_item_number, catalog_item_id, description, unit_id,
  resource_type, original_qty, budget_qty, budget_rate, budget_amount,
  status, last_revision_id)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('project_id'),
  sqlc.arg('boq_id'), sqlc.arg('resource_key'), sqlc.narg('source_item_key'),
  sqlc.narg('source_item_number'), sqlc.narg('catalog_item_id'), sqlc.arg('description'),
  sqlc.arg('unit_id'), sqlc.arg('resource_type'), sqlc.arg('original_qty'),
  sqlc.arg('budget_qty'), sqlc.arg('budget_rate'), sqlc.arg('budget_amount'),
  'active', sqlc.arg('last_revision_id'))
ON DUPLICATE KEY UPDATE
  description = VALUES(description),
  unit_id = VALUES(unit_id),
  catalog_item_id = VALUES(catalog_item_id),
  source_item_key = VALUES(source_item_key),
  source_item_number = VALUES(source_item_number),
  budget_qty = VALUES(budget_qty),
  budget_rate = VALUES(budget_rate),
  budget_amount = VALUES(budget_amount),
  status = 'active',
  last_revision_id = VALUES(last_revision_id);

-- name: ListBudgetLinesForBoq :many
SELECT * FROM budget_lines
WHERE company_id = sqlc.arg('company_id')
  AND project_id = sqlc.arg('project_id') AND boq_id = sqlc.arg('boq_id');

-- name: MarkBudgetLinesRemovedExcept :exec
UPDATE budget_lines
SET status = 'removed', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id')
  AND project_id = sqlc.arg('project_id') AND boq_id = sqlc.arg('boq_id')
  AND status = 'active' AND last_revision_id <> sqlc.arg('keep_revision_id');

-- name: GetBudgetLine :one
SELECT * FROM budget_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetBudgetLineByPublicID :one
SELECT * FROM budget_lines
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: ListBudgetLines :many
SELECT bl.*, u.code AS unit_code, u.name AS unit_name,
       ci.item_code AS catalog_item_code, ci.name AS catalog_item_name,
       COALESCE((SELECT SUM(l.quantity)
          FROM material_request_lines l JOIN material_requests r ON r.id = l.request_id
          WHERE l.budget_line_id = bl.id AND l.status <> 'cancelled'
            AND r.status IN ('approved','partially_converted','converted')), 0) AS qty_requested,
       COALESCE((SELECT SUM(pl.quantity)
          FROM purchase_order_lines pl JOIN purchase_orders po ON po.id = pl.po_id
          WHERE pl.budget_line_id = bl.id AND pl.status <> 'cancelled'
            AND po.status IN ('approved','issued','partially_received','received','closed')), 0) AS qty_ordered,
       COALESCE((SELECT SUM(gl.quantity_accepted)
          FROM goods_receipt_lines gl JOIN goods_receipts g ON g.id = gl.grn_id
          WHERE gl.budget_line_id = bl.id AND g.status = 'posted'), 0) AS qty_received
FROM budget_lines bl
JOIN projects p ON p.company_id = bl.company_id AND p.id = bl.project_id AND p.deleted_at IS NULL
LEFT JOIN units_of_measure u ON u.id = bl.unit_id
LEFT JOIN catalog_items ci ON ci.id = bl.catalog_item_id AND ci.company_id = bl.company_id
WHERE bl.company_id = sqlc.arg('company_id')
  AND bl.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('active_only') = 0 OR bl.status = 'active')
  AND (sqlc.narg('resource_type') IS NULL OR bl.resource_type = sqlc.narg('resource_type'))
  AND (sqlc.narg('search') IS NULL
       OR bl.description LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR bl.source_item_number LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = bl.company_id AND pm.project_id = bl.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY bl.source_item_number, bl.id
LIMIT ? OFFSET ?;

-- name: CountBudgetLines :one
SELECT COUNT(*) AS total
FROM budget_lines bl
JOIN projects p ON p.company_id = bl.company_id AND p.id = bl.project_id AND p.deleted_at IS NULL
WHERE bl.company_id = sqlc.arg('company_id')
  AND bl.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('active_only') = 0 OR bl.status = 'active')
  AND (sqlc.narg('resource_type') IS NULL OR bl.resource_type = sqlc.narg('resource_type'))
  AND (sqlc.narg('search') IS NULL
       OR bl.description LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR bl.source_item_number LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = bl.company_id AND pm.project_id = bl.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- Phase 4C additions: the row lock and the progress query (doc 9.1, 9.2).
-- LockBudgetLine must run inside the approval transaction before the progress
-- totals are recomputed - two approvals in the same second then serialise on
-- the line instead of both passing (rule 22.6).

-- name: LockBudgetLine :one
SELECT id, budget_qty FROM budget_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: GetBudgetLineProgress :one
SELECT bl.id, bl.description, bl.original_qty, bl.budget_qty, bl.budget_rate, bl.budget_amount,
  COALESCE((SELECT SUM(l.quantity)
     FROM material_request_lines l JOIN material_requests r ON r.id = l.request_id
     WHERE l.budget_line_id = bl.id AND l.status <> 'cancelled'
       AND r.status IN ('approved','partially_converted','converted')), 0) AS qty_requested,
  COALESCE((SELECT SUM(pl.quantity)
     FROM purchase_order_lines pl JOIN purchase_orders po ON po.id = pl.po_id
     WHERE pl.budget_line_id = bl.id AND pl.status <> 'cancelled'
       AND po.status IN ('approved','issued','partially_received','received','closed')), 0) AS qty_ordered,
  COALESCE((SELECT SUM(gl.quantity_accepted)
     FROM goods_receipt_lines gl JOIN goods_receipts g ON g.id = gl.grn_id
     WHERE gl.budget_line_id = bl.id AND g.status = 'posted'), 0) AS qty_received
FROM budget_lines bl
WHERE bl.company_id = sqlc.arg('company_id') AND bl.id = sqlc.arg('id');

-- name: ListBudgetLineProgressForProject :many
SELECT bl.id, bl.description, bl.original_qty, bl.budget_qty, bl.budget_rate, bl.budget_amount,
  COALESCE((SELECT SUM(l.quantity)
     FROM material_request_lines l JOIN material_requests r ON r.id = l.request_id
     WHERE l.budget_line_id = bl.id AND l.status <> 'cancelled'
       AND r.status IN ('approved','partially_converted','converted')), 0) AS qty_requested,
  COALESCE((SELECT SUM(pl.quantity)
     FROM purchase_order_lines pl JOIN purchase_orders po ON po.id = pl.po_id
     WHERE pl.budget_line_id = bl.id AND pl.status <> 'cancelled'
       AND po.status IN ('approved','issued','partially_received','received','closed')), 0) AS qty_ordered,
  COALESCE((SELECT SUM(gl.quantity_accepted)
     FROM goods_receipt_lines gl JOIN goods_receipts g ON g.id = gl.grn_id
     WHERE gl.budget_line_id = bl.id AND g.status = 'posted'), 0) AS qty_received
FROM budget_lines bl
WHERE bl.company_id = sqlc.arg('company_id')
  AND bl.project_id = sqlc.arg('project_id')
  AND bl.status = 'active';

-- Phase 4 section 9.3 and 15: the report queries.
--
-- Every report is tenant-scoped (company_id) and, where the underlying rows
-- belong to a project, carries the doc 11 data-scope predicate in SQL so a
-- caller never sees a project they are not a member of. Money and quantities
-- are returned raw; the handler renders them with decimal. Filter names are
-- shared across reports (project_id / supplier_id / from / to) so the
-- dispatcher can parse one filter shape for the whole catalogue.

-- name: BoqVsActualReport :many
-- One row per budget line: the quantity chain (doc 1.1) plus the value view
-- (doc 9.3). Committed is the PO line net (qty x price, net of discount, VAT
-- excluded, cancelled lines excluded); received (accrued) is accepted GRN
-- quantity x PO unit price; invoiced is approved supplier invoice line totals
-- (already VAT-exclusive).
SELECT bl.id, bl.public_id, bl.project_id, bl.source_item_number, bl.description,
  bl.original_qty, bl.budget_qty, bl.budget_rate, bl.budget_amount, bl.status,
  u.code AS unit_code, u.name AS unit_name,
  p.project_number, p.name AS project_name,
  COALESCE((SELECT SUM(l.quantity)
     FROM material_request_lines l JOIN material_requests r ON r.id = l.request_id
     WHERE l.budget_line_id = bl.id AND l.status <> 'cancelled'
       AND r.status IN ('approved','partially_converted','converted')), 0) AS qty_requested,
  COALESCE((SELECT SUM(pl.quantity)
     FROM purchase_order_lines pl JOIN purchase_orders po ON po.id = pl.po_id
     WHERE pl.budget_line_id = bl.id AND pl.status <> 'cancelled'
       AND po.status IN ('approved','issued','partially_received','received','closed')), 0) AS qty_ordered,
  COALESCE((SELECT SUM(gl.quantity_accepted)
     FROM goods_receipt_lines gl JOIN goods_receipts g ON g.id = gl.grn_id
     WHERE gl.budget_line_id = bl.id AND g.status = 'posted'), 0) AS qty_received,
  COALESCE((SELECT SUM(pl.quantity * pl.unit_price * (100 - pl.discount_percent) / 100)
     FROM purchase_order_lines pl JOIN purchase_orders po ON po.id = pl.po_id
     WHERE pl.budget_line_id = bl.id AND pl.status <> 'cancelled'
       AND po.status IN ('approved','issued','partially_received','received','closed')), 0) AS committed_cost,
  COALESCE((SELECT SUM(gl.quantity_accepted * pl.unit_price)
     FROM goods_receipt_lines gl JOIN goods_receipts g ON g.id = gl.grn_id
     JOIN purchase_order_lines pl ON pl.company_id = gl.company_id AND pl.id = gl.po_line_id
     WHERE gl.budget_line_id = bl.id AND g.status = 'posted'), 0) AS received_cost,
  COALESCE((SELECT SUM(sil.line_total)
     FROM supplier_invoice_lines sil JOIN supplier_invoices si ON si.id = sil.invoice_id
     WHERE sil.budget_line_id = bl.id AND si.status IN ('approved','paid')), 0) AS invoiced_cost
FROM budget_lines bl
JOIN projects p ON p.company_id = bl.company_id AND p.id = bl.project_id AND p.deleted_at IS NULL
LEFT JOIN units_of_measure u ON u.id = bl.unit_id
WHERE bl.company_id = sqlc.arg('company_id')
  AND bl.status = 'active'
  AND (sqlc.narg('project_id') IS NULL OR bl.project_id = sqlc.narg('project_id'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = bl.company_id AND pm.project_id = bl.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY bl.project_id, bl.source_item_number, bl.id
LIMIT ? OFFSET ?;

-- name: ProjectCommitmentsReport :many
-- Committed spend by project, supplier and catalog category (doc 15).
SELECT p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  COALESCE(cc.name, 'Uncategorised') AS category_name,
  COUNT(DISTINCT po.id) AS po_count,
  COALESCE(SUM(pl.quantity), 0) AS ordered_qty,
  COALESCE(SUM(pl.quantity * pl.unit_price * (100 - pl.discount_percent) / 100), 0) AS committed_net
FROM purchase_order_lines pl
JOIN purchase_orders po ON po.company_id = pl.company_id AND po.id = pl.po_id
JOIN suppliers s ON s.id = po.supplier_id AND s.company_id = po.company_id
LEFT JOIN projects p ON p.company_id = po.company_id AND p.id = po.project_id AND p.deleted_at IS NULL
LEFT JOIN budget_lines bl ON bl.company_id = pl.company_id AND bl.id = pl.budget_line_id
LEFT JOIN catalog_items ci ON ci.company_id = bl.company_id AND ci.id = bl.catalog_item_id
LEFT JOIN catalog_categories cc ON cc.company_id = ci.company_id AND cc.id = ci.category_id
WHERE pl.company_id = sqlc.arg('company_id')
  AND pl.status <> 'cancelled'
  AND po.status IN ('approved','issued','partially_received','received','closed')
  AND (sqlc.narg('project_id') IS NULL OR po.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR po.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR po.order_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR po.order_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
GROUP BY p.public_id, p.project_number, p.name, s.public_id, s.supplier_code, s.name, cc.name
ORDER BY committed_net DESC
LIMIT ? OFFSET ?;

-- name: UnbudgetedLinesReport :many
-- Lines requested or ordered with no budget line, plus budget lines whose
-- ordered quantity has already passed the budget (doc 15).
SELECT 'material_request' AS kind,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  '' AS supplier_name, r.request_number AS reference_number,
  l.description, l.quantity AS quantity, l.status AS status
FROM material_request_lines l
JOIN material_requests r ON r.company_id = l.company_id AND r.id = l.request_id
JOIN projects p ON p.company_id = r.company_id AND p.id = r.project_id AND p.deleted_at IS NULL
WHERE l.company_id = sqlc.arg('company_id')
  AND l.budget_line_id IS NULL
  AND l.status <> 'cancelled'
  AND r.status IN ('approved','partially_converted','converted')
  AND (sqlc.narg('project_id') IS NULL OR r.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('from') IS NULL OR r.request_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR r.request_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = r.company_id AND pm.project_id = r.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
UNION ALL
SELECT 'purchase_order' AS kind,
  p.public_id AS project_public_id, COALESCE(p.project_number, '') AS project_number,
  COALESCE(p.name, '') AS project_name,
  s.name AS supplier_name, po.po_number AS reference_number,
  pl.description, pl.quantity AS quantity, pl.status AS status
FROM purchase_order_lines pl
JOIN purchase_orders po ON po.company_id = pl.company_id AND po.id = pl.po_id
JOIN suppliers s ON s.id = po.supplier_id AND s.company_id = po.company_id
LEFT JOIN projects p ON p.company_id = po.company_id AND p.id = po.project_id AND p.deleted_at IS NULL
WHERE pl.company_id = sqlc.arg('company_id')
  AND pl.budget_line_id IS NULL
  AND pl.status <> 'cancelled'
  AND po.status IN ('approved','issued','partially_received','received','closed')
  AND (sqlc.narg('project_id') IS NULL OR po.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR po.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR po.order_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR po.order_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
UNION ALL
SELECT 'over_budget' AS kind,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  '' AS supplier_name, COALESCE(bl.source_item_number, '') AS reference_number,
  bl.description,
  COALESCE((SELECT SUM(pl.quantity)
     FROM purchase_order_lines pl JOIN purchase_orders po ON po.id = pl.po_id
     WHERE pl.budget_line_id = bl.id AND pl.status <> 'cancelled'
       AND po.status IN ('approved','issued','partially_received','received','closed')), 0) AS quantity,
  'over_budget' AS status
FROM budget_lines bl
JOIN projects p ON p.company_id = bl.company_id AND p.id = bl.project_id AND p.deleted_at IS NULL
WHERE bl.company_id = sqlc.arg('company_id')
  AND bl.status = 'active'
  AND bl.budget_qty > 0
  AND COALESCE((SELECT SUM(pl.quantity)
     FROM purchase_order_lines pl JOIN purchase_orders po ON po.id = pl.po_id
     WHERE pl.budget_line_id = bl.id AND pl.status <> 'cancelled'
       AND po.status IN ('approved','issued','partially_received','received','closed')), 0) > bl.budget_qty
  AND (sqlc.narg('project_id') IS NULL OR bl.project_id = sqlc.narg('project_id'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = bl.company_id AND pm.project_id = bl.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY reference_number
LIMIT ? OFFSET ?;

-- name: OpenPurchaseOrdersReport :many
-- Outstanding quantities and values per open purchase order (doc 15).
SELECT po.public_id AS po_public_id, po.po_number, po.order_date, po.required_date, po.status,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  COUNT(pl.id) AS line_count,
  COALESCE(SUM(pl.quantity - pl.qty_received), 0) AS outstanding_qty,
  COALESCE(SUM((pl.quantity - pl.qty_received) * pl.unit_price), 0) AS outstanding_value
FROM purchase_orders po
JOIN suppliers s ON s.id = po.supplier_id AND s.company_id = po.company_id
LEFT JOIN projects p ON p.company_id = po.company_id AND p.id = po.project_id AND p.deleted_at IS NULL
JOIN purchase_order_lines pl ON pl.company_id = po.company_id AND pl.po_id = po.id
  AND pl.status = 'open' AND pl.qty_received < pl.quantity
WHERE po.company_id = sqlc.arg('company_id')
  AND po.status IN ('approved','issued','partially_received')
  AND (sqlc.narg('project_id') IS NULL OR po.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR po.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR po.order_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR po.order_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
GROUP BY po.id
ORDER BY po.required_date, po.po_number
LIMIT ? OFFSET ?;

-- name: GoodsReceivedRegisterReport :many
-- The goods received register, by date, project and supplier (doc 15).
SELECT gr.public_id AS grn_public_id, gr.grn_number, gr.received_date, gr.status,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  po.po_number,
  (SELECT COUNT(*) FROM goods_receipt_lines gl WHERE gl.grn_id = gr.id) AS line_count,
  COALESCE((SELECT SUM(gl.quantity_accepted) FROM goods_receipt_lines gl WHERE gl.grn_id = gr.id), 0) AS total_accepted_qty
FROM goods_receipts gr
JOIN suppliers s ON s.id = gr.supplier_id AND s.company_id = gr.company_id
JOIN purchase_orders po ON po.company_id = gr.company_id AND po.id = gr.po_id
LEFT JOIN projects p ON p.company_id = gr.company_id AND p.id = gr.project_id AND p.deleted_at IS NULL
WHERE gr.company_id = sqlc.arg('company_id')
  AND gr.status = 'posted'
  AND (sqlc.narg('project_id') IS NULL OR gr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR gr.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR gr.received_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR gr.received_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR gr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = gr.company_id AND pm.project_id = gr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY gr.received_date DESC, gr.id DESC
LIMIT ? OFFSET ?;

-- name: ReceivedNotInvoicedReport :many
-- Posted GRN lines whose accepted value has not been fully invoiced (doc 15).
SELECT gr.public_id AS grn_public_id, gr.grn_number, gr.received_date,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  po.po_number, pl.description,
  gl.quantity_accepted, pl.unit_price,
  COALESCE(gl.quantity_accepted * pl.unit_price, 0) AS received_value,
  COALESCE((SELECT SUM(sil.quantity)
     FROM supplier_invoice_lines sil
     JOIN supplier_invoices si ON si.company_id = sil.company_id AND si.id = sil.invoice_id
     WHERE sil.grn_line_id = gl.id AND si.status IN ('approved','paid')), 0) AS invoiced_qty,
  COALESCE((SELECT SUM(sil.line_total)
     FROM supplier_invoice_lines sil
     JOIN supplier_invoices si ON si.company_id = sil.company_id AND si.id = sil.invoice_id
     WHERE sil.grn_line_id = gl.id AND si.status IN ('approved','paid')), 0) AS invoiced_value
FROM goods_receipt_lines gl
JOIN goods_receipts gr ON gr.company_id = gl.company_id AND gr.id = gl.grn_id
JOIN purchase_order_lines pl ON pl.company_id = gl.company_id AND pl.id = gl.po_line_id
JOIN purchase_orders po ON po.company_id = gr.company_id AND po.id = gr.po_id
JOIN suppliers s ON s.id = gr.supplier_id AND s.company_id = gr.company_id
LEFT JOIN projects p ON p.company_id = gr.company_id AND p.id = gr.project_id AND p.deleted_at IS NULL
WHERE gl.company_id = sqlc.arg('company_id')
  AND gr.status = 'posted'
  AND gl.quantity_accepted > 0
  AND (sqlc.narg('project_id') IS NULL OR gr.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR gr.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR gr.received_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR gr.received_date <= sqlc.narg('to'))
  AND COALESCE(gl.quantity_accepted * pl.unit_price, 0) > COALESCE((SELECT SUM(sil.line_total)
     FROM supplier_invoice_lines sil
     JOIN supplier_invoices si ON si.company_id = sil.company_id AND si.id = sil.invoice_id
     WHERE sil.grn_line_id = gl.id AND si.status IN ('approved','paid')), 0)
  AND (sqlc.arg('view_all') = 1 OR gr.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = gr.company_id AND pm.project_id = gr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY gr.received_date DESC, gl.id
LIMIT ? OFFSET ?;

-- name: InvoiceExceptionsReport :many
-- Invoices whose match is in variance, with the offending line figures (doc 15).
SELECT si.public_id AS invoice_public_id, si.internal_reference, si.supplier_invoice_number,
  si.invoice_date, si.status, si.match_status, si.variance_reason,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  po.po_number, sil.description, sil.quantity, sil.unit_price, sil.line_total,
  sil.matched_quantity, sil.price_variance, sil.quantity_variance
FROM supplier_invoice_lines sil
JOIN supplier_invoices si ON si.company_id = sil.company_id AND si.id = sil.invoice_id
JOIN suppliers s ON s.id = si.supplier_id AND s.company_id = si.company_id
LEFT JOIN purchase_orders po ON po.company_id = si.company_id AND po.id = si.po_id
LEFT JOIN projects p ON p.company_id = si.company_id AND p.id = si.project_id AND p.deleted_at IS NULL
WHERE sil.company_id = sqlc.arg('company_id')
  AND (si.match_status = 'variance' OR si.status = 'exception'
       OR sil.price_variance <> 0 OR sil.quantity_variance <> 0)
  AND (sqlc.narg('project_id') IS NULL OR si.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR si.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR si.invoice_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR si.invoice_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR si.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = si.company_id AND pm.project_id = si.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY si.invoice_date DESC, sil.id
LIMIT ? OFFSET ?;

-- name: SupplierSpendReport :many
-- Spend and performance ranking per supplier (doc 15). The PO-based figures
-- carry the project data scope; evaluations are supplier-level and always
-- company-scoped.
SELECT s.id AS supplier_id, s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  s.status AS supplier_status, s.rating_avg,
  COALESCE((SELECT COUNT(*) FROM purchase_orders po
     WHERE po.company_id = s.company_id AND po.supplier_id = s.id
       AND po.status IN ('approved','issued','partially_received','received','closed')
       AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
             SELECT 1 FROM project_members pm
             WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
               AND pm.user_id = sqlc.narg('member_user_id')
               AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))), 0) AS po_count,
  COALESCE((SELECT SUM(pl.quantity * pl.unit_price * (100 - pl.discount_percent) / 100)
     FROM purchase_order_lines pl
     JOIN purchase_orders po ON po.company_id = pl.company_id AND po.id = pl.po_id
     WHERE po.company_id = s.company_id AND po.supplier_id = s.id AND pl.status <> 'cancelled'
       AND po.status IN ('approved','issued','partially_received','received','closed')
       AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
             SELECT 1 FROM project_members pm
             WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
               AND pm.user_id = sqlc.narg('member_user_id')
               AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))), 0) AS committed_spend,
  COALESCE((SELECT COUNT(*) FROM supplier_invoices si
     WHERE si.company_id = s.company_id AND si.supplier_id = s.id
       AND si.status IN ('approved','paid')), 0) AS invoice_count,
  COALESCE((SELECT COUNT(*) FROM goods_receipts gr
     WHERE gr.company_id = s.company_id AND gr.supplier_id = s.id AND gr.status = 'posted'), 0) AS grn_count,
  COALESCE((SELECT COUNT(*) FROM goods_receipts gr
     JOIN purchase_orders po ON po.company_id = gr.company_id AND po.id = gr.po_id
     WHERE gr.company_id = s.company_id AND gr.supplier_id = s.id AND gr.status = 'posted'
       AND po.required_date IS NOT NULL AND gr.received_date <= po.required_date), 0) AS on_time_count,
  COALESCE((SELECT AVG(e.quality_score) FROM supplier_evaluations e
     WHERE e.company_id = s.company_id AND e.supplier_id = s.id), 0) AS avg_quality,
  COALESCE((SELECT AVG(e.delivery_score) FROM supplier_evaluations e
     WHERE e.company_id = s.company_id AND e.supplier_id = s.id), 0) AS avg_delivery,
  COALESCE((SELECT AVG(e.price_score) FROM supplier_evaluations e
     WHERE e.company_id = s.company_id AND e.supplier_id = s.id), 0) AS avg_price,
  COALESCE((SELECT AVG(e.service_score) FROM supplier_evaluations e
     WHERE e.company_id = s.company_id AND e.supplier_id = s.id), 0) AS avg_service,
  COALESCE((SELECT AVG(e.overall_score) FROM supplier_evaluations e
     WHERE e.company_id = s.company_id AND e.supplier_id = s.id), 0) AS avg_overall,
  COALESCE((SELECT COUNT(*) FROM supplier_evaluations e
     WHERE e.company_id = s.company_id AND e.supplier_id = s.id), 0) AS evaluation_count
FROM suppliers s
WHERE s.company_id = sqlc.arg('company_id')
  AND s.deleted_at IS NULL
  AND (sqlc.narg('supplier_id') IS NULL OR s.id = sqlc.narg('supplier_id'))
ORDER BY committed_spend DESC
LIMIT ? OFFSET ?;

-- name: PriceHistoryReport :many
-- Unit price history from the catalog price book, per item and supplier (doc 15).
SELECT ci.public_id AS item_public_id, ci.item_code, ci.name AS item_name,
  u.code AS unit_code, u.name AS unit_name,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  cip.unit_price, cip.currency, cip.valid_from, cip.valid_to, cip.source
FROM catalog_item_prices cip
JOIN catalog_items ci ON ci.company_id = cip.company_id AND ci.id = cip.catalog_item_id
LEFT JOIN units_of_measure u ON u.id = ci.unit_id
LEFT JOIN suppliers s ON s.company_id = cip.company_id AND s.id = cip.supplier_id
WHERE cip.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('supplier_id') IS NULL OR cip.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR cip.valid_from >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR cip.valid_from <= sqlc.narg('to'))
ORDER BY ci.name, cip.valid_from DESC
LIMIT ? OFFSET ?;

-- name: ProcurementCycleTimeReport :many
-- Request -> approval -> PO -> delivery -> invoice, in days (doc 15).
SELECT po.public_id AS po_public_id, po.po_number, po.order_date, po.status,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  pr.requisition_number, pr.request_date AS requested_date,
  (SELECT MIN(gr.received_date) FROM goods_receipts gr
     WHERE gr.company_id = po.company_id AND gr.po_id = po.id AND gr.status = 'posted') AS delivered_date,
  (SELECT MIN(si.invoice_date) FROM supplier_invoices si
     WHERE si.company_id = po.company_id AND si.po_id = po.id AND si.status IN ('approved','paid')) AS invoiced_date,
  COALESCE(DATEDIFF(po.order_date, COALESCE(pr.request_date, po.order_date)), 0) AS days_request_to_po,
  COALESCE(DATEDIFF((SELECT MIN(gr.received_date) FROM goods_receipts gr
     WHERE gr.company_id = po.company_id AND gr.po_id = po.id AND gr.status = 'posted'), po.order_date), 0) AS days_po_to_delivery,
  COALESCE(DATEDIFF((SELECT MIN(si.invoice_date) FROM supplier_invoices si
     WHERE si.company_id = po.company_id AND si.po_id = po.id AND si.status IN ('approved','paid')),
     (SELECT MIN(gr.received_date) FROM goods_receipts gr
      WHERE gr.company_id = po.company_id AND gr.po_id = po.id AND gr.status = 'posted')), 0) AS days_delivery_to_invoice
FROM purchase_orders po
JOIN suppliers s ON s.id = po.supplier_id AND s.company_id = po.company_id
LEFT JOIN projects p ON p.company_id = po.company_id AND p.id = po.project_id AND p.deleted_at IS NULL
LEFT JOIN purchase_requisitions pr ON pr.company_id = po.company_id AND pr.id = po.requisition_id
WHERE po.company_id = sqlc.arg('company_id')
  AND po.status IN ('approved','issued','partially_received','received','closed')
  AND (sqlc.narg('project_id') IS NULL OR po.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR po.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR po.order_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR po.order_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR po.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = po.company_id AND pm.project_id = po.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY po.order_date DESC, po.id DESC
LIMIT ? OFFSET ?;

-- name: PurchaseRegisterVatReport :many
-- The VAT purchase register: supplier, invoice number, EIS reference, net, VAT
-- and whether the input VAT is claimable (doc 15).
SELECT si.public_id AS invoice_public_id, si.internal_reference, si.supplier_invoice_number,
  si.invoice_date, si.currency, si.eis_reference, si.eis_verified, si.input_vat_claimable,
  si.subtotal, si.vat_amount, si.total_amount, si.wht_amount,
  s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  s.vat_registered, s.tpin,
  p.public_id AS project_public_id, p.project_number, p.name AS project_name,
  po.po_number
FROM supplier_invoices si
JOIN suppliers s ON s.id = si.supplier_id AND s.company_id = si.company_id
LEFT JOIN purchase_orders po ON po.company_id = si.company_id AND po.id = si.po_id
LEFT JOIN projects p ON p.company_id = si.company_id AND p.id = si.project_id AND p.deleted_at IS NULL
WHERE si.company_id = sqlc.arg('company_id')
  AND si.status IN ('approved','paid')
  AND si.invoice_type = 'invoice'
  AND (sqlc.narg('project_id') IS NULL OR si.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR si.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('from') IS NULL OR si.invoice_date >= sqlc.narg('from'))
  AND (sqlc.narg('to') IS NULL OR si.invoice_date <= sqlc.narg('to'))
  AND (sqlc.arg('view_all') = 1 OR si.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = si.company_id AND pm.project_id = si.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY si.invoice_date DESC, si.id DESC
LIMIT ? OFFSET ?;

-- name: SupplierComplianceReport :many
-- Expired or expiring supplier documents (doc 15, 6.3). Supplier compliance
-- papers are Phase 2 documents linked to the supplier through document_links
-- (entity_type = 'supplier'); there is no supplier-specific expiry table.
SELECT s.public_id AS supplier_public_id, s.supplier_code, s.name AS supplier_name,
  s.status AS supplier_status,
  d.public_id AS document_public_id, d.document_number, d.title,
  d.expiry_date, d.status AS document_status,
  dt.code AS document_type_code, dt.name AS document_type_name,
  DATEDIFF(d.expiry_date, CURDATE()) AS days_until_expiry
FROM documents d
JOIN document_links dl ON dl.company_id = d.company_id AND dl.document_id = d.id
  AND dl.entity_type = 'supplier'
JOIN suppliers s ON s.company_id = d.company_id AND s.id = dl.entity_id AND s.deleted_at IS NULL
JOIN document_types dt ON dt.company_id = d.company_id AND dt.id = d.document_type_id
WHERE d.company_id = sqlc.arg('company_id')
  AND d.deleted_at IS NULL
  AND d.expiry_date IS NOT NULL
  AND d.status <> 'archived'
  AND d.expiry_date <= sqlc.arg('horizon')
  AND (sqlc.narg('supplier_id') IS NULL OR s.id = sqlc.narg('supplier_id'))
ORDER BY d.expiry_date
LIMIT ? OFFSET ?;

