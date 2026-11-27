-- Phase 4D: supplier invoices and the 3-way match (doc 7.6, 8.4).
--
-- A supplier invoice is captured as a draft, compared line by line against
-- the purchase order and the accepted goods receipt (the 3-way match), and
-- only then submitted for approval. Every query is scoped by company_id;
-- the money columns are recomputed in Go and written back with
-- SetSupplierInvoiceTotals, never taken from the caller.

-- --- supplier invoice header -----------------------------------------------------

-- name: CreateSupplierInvoice :execresult
INSERT INTO supplier_invoices (public_id, company_id, internal_reference, invoice_type,
  supplier_id, po_id, project_id, supplier_invoice_number, invoice_date, due_date,
  currency, exchange_rate, subtotal, vat_amount, total_amount, wht_category, wht_rate,
  wht_amount, amount_payable, eis_reference, eis_verified, input_vat_claimable,
  match_status, status, document_id, captured_by_user_id)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('internal_reference'),
  sqlc.arg('invoice_type'), sqlc.arg('supplier_id'), sqlc.narg('po_id'), sqlc.narg('project_id'),
  sqlc.arg('supplier_invoice_number'), sqlc.arg('invoice_date'), sqlc.narg('due_date'),
  sqlc.arg('currency'), sqlc.arg('exchange_rate'), sqlc.arg('subtotal'), sqlc.arg('vat_amount'),
  sqlc.arg('total_amount'), sqlc.arg('wht_category'), sqlc.arg('wht_rate'), sqlc.arg('wht_amount'),
  sqlc.arg('amount_payable'), sqlc.narg('eis_reference'), sqlc.arg('eis_verified'),
  sqlc.arg('input_vat_claimable'), 'not_matched', 'draft', sqlc.narg('document_id'),
  sqlc.arg('captured_by_user_id'));

-- name: GetSupplierInvoice :one
SELECT * FROM supplier_invoices
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetSupplierInvoiceByPublicID :one
SELECT * FROM supplier_invoices
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: LockSupplierInvoiceForUpdate :one
SELECT * FROM supplier_invoices
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: UpdateSupplierInvoiceDraft :exec
UPDATE supplier_invoices
SET invoice_type = sqlc.arg('invoice_type'), po_id = sqlc.narg('po_id'),
  project_id = sqlc.narg('project_id'), supplier_invoice_number = sqlc.arg('supplier_invoice_number'),
  invoice_date = sqlc.arg('invoice_date'), due_date = sqlc.narg('due_date'),
  currency = sqlc.arg('currency'), exchange_rate = sqlc.arg('exchange_rate'),
  eis_reference = sqlc.narg('eis_reference'), document_id = sqlc.narg('document_id'),
  updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- name: SetSupplierInvoiceTotals :exec
UPDATE supplier_invoices
SET subtotal = sqlc.arg('subtotal'), vat_amount = sqlc.arg('vat_amount'),
  total_amount = sqlc.arg('total_amount'), wht_category = sqlc.arg('wht_category'),
  wht_rate = sqlc.arg('wht_rate'), wht_amount = sqlc.arg('wht_amount'),
  amount_payable = sqlc.arg('amount_payable'), eis_verified = sqlc.arg('eis_verified'),
  input_vat_claimable = sqlc.arg('input_vat_claimable'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetSupplierInvoiceMatchResult :exec
UPDATE supplier_invoices
SET match_status = sqlc.arg('match_status'), status = sqlc.arg('status'),
  variance_reason = sqlc.narg('variance_reason'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetSupplierInvoiceApprovalRequest :exec
UPDATE supplier_invoices
SET approval_request_id = sqlc.arg('approval_request_id'), status = 'pending_approval',
  updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetSupplierInvoiceOutcome :exec
UPDATE supplier_invoices
SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ApproveSupplierInvoice :exec
UPDATE supplier_invoices
SET status = 'approved', approved_by_user_id = sqlc.arg('approved_by_user_id'),
  approved_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetSupplierInvoiceDetail :one
SELECT si.*, s.name AS supplier_name, s.supplier_code, s.vat_registered,
  po.po_number,
  p.project_number, p.name AS project_name
FROM supplier_invoices si
JOIN suppliers s ON s.id = si.supplier_id AND s.company_id = si.company_id
LEFT JOIN purchase_orders po ON po.company_id = si.company_id AND po.id = si.po_id
LEFT JOIN projects p ON p.company_id = si.company_id AND p.id = si.project_id
WHERE si.company_id = sqlc.arg('company_id') AND si.id = sqlc.arg('id');

-- name: ListSupplierInvoices :many
SELECT si.*, s.name AS supplier_name, s.supplier_code,
  po.po_number,
  p.project_number, p.name AS project_name,
  (SELECT COUNT(*) FROM supplier_invoice_lines sil WHERE sil.invoice_id = si.id) AS line_count
FROM supplier_invoices si
JOIN suppliers s ON s.id = si.supplier_id AND s.company_id = si.company_id
LEFT JOIN purchase_orders po ON po.company_id = si.company_id AND po.id = si.po_id
LEFT JOIN projects p ON p.company_id = si.company_id AND p.id = si.project_id AND p.deleted_at IS NULL
WHERE si.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR si.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR si.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('po_id') IS NULL OR si.po_id = sqlc.narg('po_id'))
  AND (sqlc.narg('status') IS NULL OR si.status = sqlc.narg('status'))
  AND (sqlc.narg('match_status') IS NULL OR si.match_status = sqlc.narg('match_status'))
  AND (sqlc.arg('view_all') = 1 OR si.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = si.company_id AND pm.project_id = si.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY si.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountSupplierInvoices :one
SELECT COUNT(*) AS total
FROM supplier_invoices si
WHERE si.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR si.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR si.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.narg('po_id') IS NULL OR si.po_id = sqlc.narg('po_id'))
  AND (sqlc.narg('status') IS NULL OR si.status = sqlc.narg('status'))
  AND (sqlc.narg('match_status') IS NULL OR si.match_status = sqlc.narg('match_status'))
  AND (sqlc.arg('view_all') = 1 OR si.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = si.company_id AND pm.project_id = si.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- name: ListSupplierInvoiceExceptions :many
SELECT si.*, s.name AS supplier_name, s.supplier_code,
  po.po_number,
  p.project_number, p.name AS project_name,
  (SELECT COUNT(*) FROM supplier_invoice_lines sil WHERE sil.invoice_id = si.id) AS line_count
FROM supplier_invoices si
JOIN suppliers s ON s.id = si.supplier_id AND s.company_id = si.company_id
LEFT JOIN purchase_orders po ON po.company_id = si.company_id AND po.id = si.po_id
LEFT JOIN projects p ON p.company_id = si.company_id AND p.id = si.project_id AND p.deleted_at IS NULL
WHERE si.company_id = sqlc.arg('company_id')
  AND (si.match_status = 'variance' OR si.status = 'exception')
  AND (sqlc.narg('project_id') IS NULL OR si.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR si.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.arg('view_all') = 1 OR si.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = si.company_id AND pm.project_id = si.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY si.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountSupplierInvoiceExceptions :one
SELECT COUNT(*) AS total
FROM supplier_invoices si
WHERE si.company_id = sqlc.arg('company_id')
  AND (si.match_status = 'variance' OR si.status = 'exception')
  AND (sqlc.narg('project_id') IS NULL OR si.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('supplier_id') IS NULL OR si.supplier_id = sqlc.narg('supplier_id'))
  AND (sqlc.arg('view_all') = 1 OR si.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = si.company_id AND pm.project_id = si.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- --- supplier invoice lines ------------------------------------------------------

-- name: InsertSupplierInvoiceLine :execresult
INSERT INTO supplier_invoice_lines (company_id, invoice_id, po_line_id, grn_line_id,
  budget_line_id, description, quantity, unit_price, vat_rate, line_total)
VALUES (sqlc.arg('company_id'), sqlc.arg('invoice_id'), sqlc.narg('po_line_id'),
  sqlc.narg('grn_line_id'), sqlc.narg('budget_line_id'), sqlc.arg('description'),
  sqlc.arg('quantity'), sqlc.arg('unit_price'), sqlc.arg('vat_rate'), sqlc.arg('line_total'));

-- name: GetSupplierInvoiceLine :one
SELECT * FROM supplier_invoice_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListSupplierInvoiceLines :many
SELECT * FROM supplier_invoice_lines
WHERE company_id = sqlc.arg('company_id') AND invoice_id = sqlc.arg('invoice_id')
ORDER BY id;

-- name: DeleteSupplierInvoiceLines :exec
DELETE FROM supplier_invoice_lines
WHERE company_id = sqlc.arg('company_id') AND invoice_id = sqlc.arg('invoice_id');

-- name: SetSupplierInvoiceLineMatch :exec
UPDATE supplier_invoice_lines
SET matched_quantity = sqlc.arg('matched_quantity'), price_variance = sqlc.arg('price_variance'),
  quantity_variance = sqlc.arg('quantity_variance'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SumAcceptedGoodsReceiptForPoLine :one
SELECT COALESCE(SUM(gl.quantity_accepted), 0) AS total
FROM goods_receipt_lines gl
JOIN goods_receipts gr ON gr.id = gl.grn_id
WHERE gl.company_id = sqlc.arg('company_id') AND gl.po_line_id = sqlc.arg('po_line_id')
  AND gr.status = 'posted';
