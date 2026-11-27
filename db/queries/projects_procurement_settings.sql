-- Phase 4C: procurement settings and policy rules (doc 7.7).
-- The settings row is created on first touch; Get falls back to no rows and
-- the handler answers with the built-in defaults, same rule as numbering.

-- name: GetProcurementSettings :one
SELECT * FROM procurement_settings WHERE company_id = sqlc.arg('company_id');

-- name: UpsertProcurementSettings :exec
INSERT INTO procurement_settings (company_id, default_vat_rate, default_payment_terms_days,
  over_budget_action, block_unapproved_suppliers, expired_supplier_docs_action,
  grn_over_delivery_tolerance_percent, invoice_price_tolerance_percent,
  invoice_qty_tolerance_percent, require_separate_grn_and_po_users,
  require_separate_invoice_capture_and_approval, auto_close_po_on_full_receipt,
  allow_unmatched_invoices)
VALUES (sqlc.arg('company_id'), sqlc.arg('default_vat_rate'), sqlc.narg('default_payment_terms_days'),
  sqlc.arg('over_budget_action'), sqlc.arg('block_unapproved_suppliers'),
  sqlc.arg('expired_supplier_docs_action'), sqlc.arg('grn_over_delivery_tolerance_percent'),
  sqlc.arg('invoice_price_tolerance_percent'), sqlc.arg('invoice_qty_tolerance_percent'),
  sqlc.arg('require_separate_grn_and_po_users'), sqlc.arg('require_separate_invoice_capture_and_approval'),
  sqlc.arg('auto_close_po_on_full_receipt'), sqlc.arg('allow_unmatched_invoices'))
ON DUPLICATE KEY UPDATE
  default_vat_rate = VALUES(default_vat_rate),
  default_payment_terms_days = VALUES(default_payment_terms_days),
  over_budget_action = VALUES(over_budget_action),
  block_unapproved_suppliers = VALUES(block_unapproved_suppliers),
  expired_supplier_docs_action = VALUES(expired_supplier_docs_action),
  grn_over_delivery_tolerance_percent = VALUES(grn_over_delivery_tolerance_percent),
  invoice_price_tolerance_percent = VALUES(invoice_price_tolerance_percent),
  invoice_qty_tolerance_percent = VALUES(invoice_qty_tolerance_percent),
  require_separate_grn_and_po_users = VALUES(require_separate_grn_and_po_users),
  require_separate_invoice_capture_and_approval = VALUES(require_separate_invoice_capture_and_approval),
  auto_close_po_on_full_receipt = VALUES(auto_close_po_on_full_receipt),
  allow_unmatched_invoices = VALUES(allow_unmatched_invoices);

-- name: ListProcurementPolicyRules :many
SELECT * FROM procurement_policy_rules
WHERE company_id = sqlc.arg('company_id')
ORDER BY amount_from;

-- name: GetProcurementPolicyRule :one
SELECT * FROM procurement_policy_rules
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetProcurementPolicyRuleByPublicID :one
SELECT * FROM procurement_policy_rules
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateProcurementPolicyRule :execresult
INSERT INTO procurement_policy_rules (public_id, company_id, amount_from, amount_to,
  method, min_quotes, require_justification_if_not_lowest, is_active)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('amount_from'),
  sqlc.narg('amount_to'), sqlc.arg('method'), sqlc.arg('min_quotes'),
  sqlc.arg('require_justification_if_not_lowest'), sqlc.arg('is_active'));

-- name: UpdateProcurementPolicyRule :exec
UPDATE procurement_policy_rules
SET amount_from = sqlc.arg('amount_from'), amount_to = sqlc.narg('amount_to'),
  method = sqlc.arg('method'), min_quotes = sqlc.arg('min_quotes'),
  require_justification_if_not_lowest = sqlc.arg('require_justification_if_not_lowest'),
  is_active = sqlc.arg('is_active'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteProcurementPolicyRule :exec
DELETE FROM procurement_policy_rules
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: MatchProcurementPolicyRule :one
SELECT * FROM procurement_policy_rules
WHERE company_id = sqlc.arg('company_id')
  AND is_active = 1
  AND amount_from <= sqlc.narg('amount')
  AND (amount_to IS NULL OR amount_to > sqlc.narg('amount'))
ORDER BY amount_from DESC
LIMIT 1;
