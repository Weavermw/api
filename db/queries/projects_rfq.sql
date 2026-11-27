-- Phase 4C: RFQs, invitations, quotations (doc 7.3).

-- name: CreateRfq :execresult
INSERT INTO rfqs (public_id, company_id, rfq_number, requisition_id, project_id, title,
  closing_date, delivery_site_id, required_date, terms, status, created_by_user_id)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('rfq_number'),
  sqlc.narg('requisition_id'), sqlc.narg('project_id'), sqlc.arg('title'),
  sqlc.narg('closing_date'), sqlc.narg('delivery_site_id'), sqlc.narg('required_date'),
  sqlc.narg('terms'), 'draft', sqlc.arg('created_by_user_id'));

-- name: GetRfq :one
SELECT * FROM rfqs
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND deleted_at IS NULL;

-- name: GetRfqByPublicID :one
SELECT * FROM rfqs
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id')
  AND deleted_at IS NULL;

-- name: UpdateRfqDraft :exec
UPDATE rfqs
SET title = sqlc.arg('title'), closing_date = sqlc.narg('closing_date'),
  delivery_site_id = sqlc.narg('delivery_site_id'), required_date = sqlc.narg('required_date'),
  terms = sqlc.narg('terms'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- name: SetRfqStatus :exec
UPDATE rfqs
SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status = sqlc.arg('expect_status');

-- name: IssueRfq :exec
UPDATE rfqs
SET status = 'issued', issue_date = sqlc.arg('issue_date'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- name: SetRfqAward :exec
UPDATE rfqs
SET status = 'awarded', award_note = sqlc.narg('award_note'),
  sole_reason = sqlc.narg('sole_reason'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListRfqs :many
SELECT q.*, p.project_number, p.name AS project_name,
  pr.requisition_number,
  (SELECT COUNT(*) FROM rfq_suppliers rs WHERE rs.rfq_id = q.id) AS supplier_count,
  (SELECT COUNT(*) FROM quotations qt WHERE qt.rfq_id = q.id) AS quotation_count
FROM rfqs q
LEFT JOIN projects p ON p.company_id = q.company_id AND p.id = q.project_id AND p.deleted_at IS NULL
LEFT JOIN purchase_requisitions pr ON pr.id = q.requisition_id AND pr.company_id = q.company_id
WHERE q.company_id = sqlc.arg('company_id')
  AND q.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR q.status = sqlc.narg('status'))
  AND (sqlc.narg('requisition_id') IS NULL OR q.requisition_id = sqlc.narg('requisition_id'))
  AND (sqlc.arg('view_all') = 1 OR q.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = q.company_id AND pm.project_id = q.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY q.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountRfqs :one
SELECT COUNT(*) AS total
FROM rfqs q
WHERE q.company_id = sqlc.arg('company_id')
  AND q.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR q.status = sqlc.narg('status'))
  AND (sqlc.narg('requisition_id') IS NULL OR q.requisition_id = sqlc.narg('requisition_id'))
  AND (sqlc.arg('view_all') = 1 OR q.project_id IS NULL OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = q.company_id AND pm.project_id = q.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- name: InsertRfqLine :execresult
INSERT INTO rfq_lines (company_id, rfq_id, line_no, requisition_line_id, catalog_item_id,
  description, specification, unit_id, quantity)
VALUES (sqlc.arg('company_id'), sqlc.arg('rfq_id'), sqlc.arg('line_no'),
  sqlc.narg('requisition_line_id'), sqlc.narg('catalog_item_id'), sqlc.arg('description'),
  sqlc.narg('specification'), sqlc.arg('unit_id'), sqlc.arg('quantity'));

-- name: ListRfqLines :many
SELECT l.*, u.code AS unit_code, u.name AS unit_name,
  ci.item_code AS catalog_item_code, ci.name AS catalog_item_name
FROM rfq_lines l
LEFT JOIN units_of_measure u ON u.id = l.unit_id
LEFT JOIN catalog_items ci ON ci.id = l.catalog_item_id AND ci.company_id = l.company_id
WHERE l.company_id = sqlc.arg('company_id') AND l.rfq_id = sqlc.arg('rfq_id')
ORDER BY l.line_no;

-- name: GetRfqLine :one
SELECT * FROM rfq_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteRfqLines :exec
DELETE FROM rfq_lines WHERE company_id = sqlc.arg('company_id') AND rfq_id = sqlc.arg('rfq_id');

-- name: DeleteRfqSuppliers :exec
DELETE FROM rfq_suppliers WHERE company_id = sqlc.arg('company_id') AND rfq_id = sqlc.arg('rfq_id');

-- name: DeleteRfq :exec
UPDATE rfqs
SET deleted_at = NOW(6), updated_at = NOW(6)
WHERE rfqs.company_id = sqlc.arg('company_id') AND rfqs.id = sqlc.arg('id')
  AND rfqs.deleted_at IS NULL
  AND rfqs.status IN ('draft', 'cancelled')
  AND NOT EXISTS (SELECT 1 FROM quotations q WHERE q.company_id = rfqs.company_id AND q.rfq_id = rfqs.id);

-- name: CountRfqQuotations :one
SELECT COUNT(*) FROM quotations
WHERE company_id = sqlc.arg('company_id') AND rfq_id = sqlc.arg('rfq_id');

-- name: AddRfqSupplier :execresult
INSERT INTO rfq_suppliers (company_id, rfq_id, supplier_id, sent_via, status)
VALUES (sqlc.arg('company_id'), sqlc.arg('rfq_id'), sqlc.arg('supplier_id'),
  sqlc.narg('sent_via'), 'invited');

-- name: ListRfqSuppliers :many
SELECT rs.*, s.name AS supplier_name, s.supplier_code, s.status AS supplier_status
FROM rfq_suppliers rs
JOIN suppliers s ON s.id = rs.supplier_id AND s.company_id = rs.company_id
WHERE rs.company_id = sqlc.arg('company_id') AND rs.rfq_id = sqlc.arg('rfq_id')
ORDER BY s.name;

-- name: GetRfqSupplier :one
SELECT * FROM rfq_suppliers
WHERE company_id = sqlc.arg('company_id') AND rfq_id = sqlc.arg('rfq_id')
  AND supplier_id = sqlc.arg('supplier_id');

-- name: MarkRfqSupplierResponded :exec
UPDATE rfq_suppliers
SET status = 'responded', responded_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND rfq_id = sqlc.arg('rfq_id')
  AND supplier_id = sqlc.arg('supplier_id');

-- name: MarkRfqSupplierDeclined :exec
UPDATE rfq_suppliers
SET status = 'declined', responded_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND rfq_id = sqlc.arg('rfq_id')
  AND supplier_id = sqlc.arg('supplier_id');

-- name: CountRespondedRfqSuppliers :one
SELECT COUNT(DISTINCT supplier_id) AS total
FROM rfq_suppliers
WHERE company_id = sqlc.arg('company_id') AND rfq_id = sqlc.arg('rfq_id')
  AND status = 'responded';

-- name: CreateQuotation :execresult
INSERT INTO quotations (public_id, company_id, rfq_id, supplier_id, quotation_number,
  quote_date, valid_until, currency, exchange_rate, delivery_days, payment_terms_days,
  subtotal, vat_amount, total, status, document_id, created_by_user_id)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('rfq_id'),
  sqlc.arg('supplier_id'), sqlc.arg('quotation_number'), sqlc.arg('quote_date'),
  sqlc.narg('valid_until'), sqlc.arg('currency'), sqlc.arg('exchange_rate'),
  sqlc.narg('delivery_days'), sqlc.narg('payment_terms_days'),
  0, 0, 0, 'received', sqlc.narg('document_id'), sqlc.arg('created_by_user_id'));

-- name: GetQuotation :one
SELECT * FROM quotations
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetQuotationByPublicID :one
SELECT * FROM quotations
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: ListQuotationsForRfq :many
SELECT q.*, s.name AS supplier_name, s.supplier_code,
  COALESCE(CONCAT(ul.first_name, ' ', ul.last_name), '') AS created_by_name
FROM quotations q
JOIN suppliers s ON s.id = q.supplier_id AND s.company_id = q.company_id
LEFT JOIN users ul ON ul.id = q.created_by_user_id
WHERE q.company_id = sqlc.arg('company_id') AND q.rfq_id = sqlc.arg('rfq_id')
ORDER BY q.total;

-- name: SetQuotationTotals :exec
UPDATE quotations
SET subtotal = sqlc.arg('subtotal'), vat_amount = sqlc.arg('vat_amount'),
  total = sqlc.arg('total'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetQuotationStatus :exec
UPDATE quotations
SET status = sqlc.arg('status'), rejection_reason = sqlc.narg('rejection_reason'),
  evaluation_score = sqlc.narg('evaluation_score'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteQuotation :exec
DELETE FROM quotations
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'received';

-- name: InsertQuotationLine :execresult
INSERT INTO quotation_lines (company_id, quotation_id, rfq_line_id, unit_price, quantity,
  vat_rate, line_total, brand_or_spec, lead_time_days, is_selected)
VALUES (sqlc.arg('company_id'), sqlc.arg('quotation_id'), sqlc.arg('rfq_line_id'),
  sqlc.arg('unit_price'), sqlc.arg('quantity'), sqlc.arg('vat_rate'), sqlc.arg('line_total'),
  sqlc.narg('brand_or_spec'), sqlc.narg('lead_time_days'), 0);

-- name: ListQuotationLines :many
SELECT ql.*, l.line_no AS rfq_line_no, l.description AS rfq_line_description,
  l.quantity AS rfq_line_quantity, u.code AS unit_code, u.name AS unit_name
FROM quotation_lines ql
JOIN rfq_lines l ON l.id = ql.rfq_line_id AND l.company_id = ql.company_id
LEFT JOIN units_of_measure u ON u.id = l.unit_id
WHERE ql.company_id = sqlc.arg('company_id') AND ql.quotation_id = sqlc.arg('quotation_id')
ORDER BY l.line_no;

-- name: GetQuotationLine :one
SELECT * FROM quotation_lines
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListQuotationLinesForRfq :many
SELECT ql.*
FROM quotation_lines ql
JOIN quotations q ON q.id = ql.quotation_id AND q.company_id = ql.company_id
WHERE ql.company_id = sqlc.arg('company_id') AND q.rfq_id = sqlc.arg('rfq_id');

-- name: MarkQuotationLineSelected :exec
UPDATE quotation_lines SET is_selected = 1
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ClearQuotationLineSelection :exec
UPDATE quotation_lines SET is_selected = 0
WHERE company_id = sqlc.arg('company_id') AND quotation_id = sqlc.arg('quotation_id');

-- name: GetRfqDetail :one
SELECT q.*, p.project_number, p.name AS project_name, pr.requisition_number,
  COALESCE(CONCAT(ul.first_name, ' ', ul.last_name), '') AS created_by_name
FROM rfqs q
LEFT JOIN projects p ON p.company_id = q.company_id AND p.id = q.project_id
LEFT JOIN purchase_requisitions pr ON pr.id = q.requisition_id AND pr.company_id = q.company_id
LEFT JOIN users ul ON ul.id = q.created_by_user_id
WHERE q.company_id = sqlc.arg('company_id') AND q.id = sqlc.arg('id')
  AND q.deleted_at IS NULL;

-- name: GetQuotationDetail :one
SELECT qt.*, s.name AS supplier_name, s.supplier_code
FROM quotations qt
JOIN suppliers s ON s.id = qt.supplier_id AND s.company_id = qt.company_id
WHERE qt.company_id = sqlc.arg('company_id') AND qt.id = sqlc.arg('id');
