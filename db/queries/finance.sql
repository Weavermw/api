-- Finance (Phase 7): accounts, periods, journals, posting outbox, bank
-- accounts, payment batches, receivables scaffolding.

-- Chart of accounts ---------------------------------------------------------

-- name: ListAccounts :many
SELECT a.*, p.code AS parent_code, p.name AS parent_name
FROM accounts a
LEFT JOIN accounts p ON p.company_id = a.company_id AND p.id = a.parent_id
WHERE a.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('account_type') = '' OR a.account_type = sqlc.arg('account_type'))
  AND (sqlc.arg('is_active') = '' OR a.is_active = sqlc.arg('is_active'))
ORDER BY a.code;

-- name: GetAccountByPublicID :one
SELECT * FROM accounts WHERE company_id = ? AND public_id = ?;

-- name: GetAccountByID :one
SELECT * FROM accounts WHERE company_id = ? AND id = ?;

-- name: GetAccountByCode :one
SELECT * FROM accounts WHERE company_id = ? AND code = ?;

-- name: CreateAccount :execresult
INSERT INTO accounts (public_id, company_id, code, name, account_type, account_subtype,
    parent_id, normal_balance, report_group, is_control_account, control_type,
    allow_manual_posting, requires_project, is_active, currency)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateAccount :exec
UPDATE accounts
SET code = ?, name = ?, account_type = ?, account_subtype = ?, parent_id = ?,
    normal_balance = ?, report_group = ?, is_control_account = ?, control_type = ?,
    allow_manual_posting = ?, requires_project = ?, is_active = ?, currency = ?
WHERE company_id = ? AND id = ?;

-- Fiscal years and periods ----------------------------------------------------

-- name: ListFiscalYears :many
SELECT * FROM fiscal_years WHERE company_id = ? ORDER BY start_date DESC;

-- name: CreateFiscalYear :execresult
INSERT INTO fiscal_years (company_id, name, start_date, end_date, status) VALUES (?, ?, ?, ?, ?);

-- name: ListAccountingPeriods :many
SELECT ap.*, fy.name AS fiscal_year_name
FROM accounting_periods ap
JOIN fiscal_years fy ON fy.company_id = ap.company_id AND fy.id = ap.fiscal_year_id
WHERE ap.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('fiscal_year_id') = 0 OR ap.fiscal_year_id = sqlc.arg('fiscal_year_id'))
ORDER BY ap.start_date;

-- name: GetPeriodForDate :one
SELECT ap.* FROM accounting_periods ap
WHERE ap.company_id = sqlc.arg('company_id')
  AND sqlc.arg('entry_date') >= ap.start_date
  AND sqlc.arg('entry_date') <= ap.end_date;

-- name: CreateAccountingPeriod :execresult
INSERT INTO accounting_periods (company_id, fiscal_year_id, period_no, start_date, end_date, status)
VALUES (?, ?, ?, ?, ?, ?);

-- name: SetPeriodStatus :exec
UPDATE accounting_periods SET status = ? WHERE company_id = ? AND id = ?;

-- name: CountPostedEntriesInPeriod :one
SELECT COUNT(*) FROM journal_entries
WHERE company_id = ? AND period_id = ? AND status = 'posted';

-- Cost codes and tax codes ----------------------------------------------------

-- name: ListCostCodes :many
SELECT * FROM cost_codes
WHERE company_id = sqlc.arg('company_id') AND (sqlc.arg('is_active') = '' OR is_active = sqlc.arg('is_active'))
ORDER BY code;

-- name: CreateCostCode :execresult
INSERT INTO cost_codes (company_id, parent_id, code, name, cost_type, default_account_id, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: ListTaxCodes :many
SELECT * FROM tax_codes
WHERE company_id = sqlc.arg('company_id') AND (sqlc.arg('is_active') = '' OR is_active = sqlc.arg('is_active'))
ORDER BY code;

-- name: CreateTaxCode :execresult
INSERT INTO tax_codes (company_id, code, name, tax_type, rate, effective_from, effective_to,
    is_recoverable, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- Journals -------------------------------------------------------------------

-- name: ListJournalEntries :many
SELECT je.*, CONCAT(u.first_name, ' ', u.last_name) AS created_by_name,
       ap.period_no, fy.name AS fiscal_year_name
FROM journal_entries je
JOIN users u ON u.id = je.created_by_user_id
JOIN accounting_periods ap ON ap.company_id = je.company_id AND ap.id = je.period_id
JOIN fiscal_years fy ON fy.company_id = ap.company_id AND fy.id = ap.fiscal_year_id
WHERE je.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR je.status = sqlc.arg('status'))
  AND (sqlc.arg('journal_type') = '' OR je.journal_type = sqlc.arg('journal_type'))
  AND (sqlc.arg('search') = '' OR je.entry_number LIKE CONCAT('%', sqlc.arg('search'), '%'))
ORDER BY je.entry_date DESC, je.id DESC
LIMIT ? OFFSET ?;

-- name: CountJournalEntries :one
SELECT COUNT(*) FROM journal_entries je
WHERE je.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR je.status = sqlc.arg('status'))
  AND (sqlc.arg('journal_type') = '' OR je.journal_type = sqlc.arg('journal_type'))
  AND (sqlc.arg('search') = '' OR je.entry_number LIKE CONCAT('%', sqlc.arg('search'), '%'));

-- name: GetJournalByPublicID :one
SELECT * FROM journal_entries WHERE company_id = ? AND public_id = ?;

-- name: GetJournalByID :one
SELECT * FROM journal_entries WHERE company_id = ? AND id = ?;

-- name: CreateJournalEntry :execresult
INSERT INTO journal_entries (public_id, company_id, journal_type, entry_number, entry_date,
    period_id, description, source_type, source_id, currency, exchange_rate, status,
    approval_request_id, reversal_of_id, total_debit, total_credit, created_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateJournalEntryTotals :exec
UPDATE journal_entries SET total_debit = ?, total_credit = ?
WHERE company_id = ? AND id = ?;

-- name: SetJournalStatus :exec
UPDATE journal_entries SET status = ?, posted_by_user_id = ?, posted_at = ?
WHERE company_id = ? AND id = ?;

-- name: AddJournalLine :execresult
INSERT INTO journal_lines (company_id, entry_id, line_no, account_id, debit, credit,
    currency_debit, currency_credit, tax_code_id, project_id, site_id, cost_code_id,
    budget_line_id, supplier_id, client_id, employee_id, department_id, description)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListJournalLines :many
SELECT jl.*, a.code AS account_code, a.name AS account_name
FROM journal_lines jl
JOIN accounts a ON a.company_id = jl.company_id AND a.id = jl.account_id
WHERE jl.company_id = ? AND jl.entry_id = ?
ORDER BY jl.line_no;

-- name: TrialBalance :many
-- Sum of posted journal lines per account for a period range.
SELECT a.id, a.public_id, a.code, a.name, a.account_type, a.normal_balance,
       COALESCE(SUM(jl.debit), 0) AS total_debit,
       COALESCE(SUM(jl.credit), 0) AS total_credit
FROM accounts a
LEFT JOIN journal_lines jl ON jl.company_id = a.company_id AND jl.account_id = a.id
LEFT JOIN journal_entries je ON je.company_id = jl.company_id AND je.id = jl.entry_id
    AND je.status = 'posted'
    AND je.entry_date BETWEEN ? AND ?
WHERE a.company_id = ? AND a.is_active = 1
GROUP BY a.id, a.code, a.name, a.account_type, a.normal_balance
ORDER BY a.code;

-- Posting outbox --------------------------------------------------------------

-- name: InsertPostingEvent :execresult
INSERT INTO posting_events (company_id, event_type, source_type, source_id, payload)
VALUES (?, ?, ?, ?, ?);

-- name: GetPostingEvent :one
SELECT * FROM posting_events WHERE company_id = ? AND event_type = ? AND source_type = ? AND source_id = ?;

-- name: ListPendingPostingEvents :many
SELECT * FROM posting_events WHERE status = 'pending' ORDER BY id LIMIT ?;

-- name: ListRunnablePostingEvents :many
SELECT pe.*
FROM posting_events pe
WHERE pe.status = 'pending'
  AND EXISTS (
    SELECT 1 FROM posting_rules pr
    WHERE pr.company_id = pe.company_id
      AND pr.event_type = pe.event_type
      AND pr.is_active = 1
  )
ORDER BY pe.id
LIMIT ?
FOR UPDATE SKIP LOCKED;

-- name: SetPostingEventStatus :exec
UPDATE posting_events SET status = ?, journal_entry_id = ?, error = ?, attempts = attempts + 1,
    processed_at = IF(? = 'pending', NULL, CURRENT_TIMESTAMP(6))
WHERE id = ?;

-- name: RetryFailedPostingEventsForRule :exec
UPDATE posting_events
SET status = 'pending', journal_entry_id = NULL, error = NULL, processed_at = NULL
WHERE company_id = ? AND event_type = ? AND status = 'failed';

-- name: ListPostingRules :many
SELECT id, company_id, event_type, COALESCE(condition_json, 'null') AS condition_json,
       debit_account_id, credit_account_id, amount_source, is_active, created_at, updated_at
FROM posting_rules
WHERE company_id = sqlc.arg('company_id')
  AND (sqlc.arg('event_type') = '' OR event_type = sqlc.arg('event_type'))
  AND is_active = 1;

-- name: UpsertPostingRule :exec
INSERT INTO posting_rules (company_id, event_type, condition_json, debit_account_id, credit_account_id, amount_source, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE condition_json = VALUES(condition_json),
    debit_account_id = VALUES(debit_account_id), credit_account_id = VALUES(credit_account_id),
    amount_source = VALUES(amount_source), is_active = VALUES(is_active);

-- Bank accounts ---------------------------------------------------------------

-- name: ListBankAccounts :many
SELECT * FROM bank_accounts WHERE company_id = sqlc.arg('company_id') AND (sqlc.arg('status') = '' OR status = sqlc.arg('status')) ORDER BY name;

-- name: GetBankAccountByPublicID :one
SELECT * FROM bank_accounts WHERE company_id = ? AND public_id = ?;

-- name: GetBankAccountByID :one
SELECT * FROM bank_accounts WHERE company_id = ? AND id = ?;

-- name: CreateBankAccount :execresult
INSERT INTO bank_accounts (public_id, company_id, account_kind, name, bank_name,
    account_number_enc, account_last4, currency, gl_account_id, opening_balance, status)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateBankAccountStatus :exec
UPDATE bank_accounts SET status = ? WHERE company_id = ? AND id = ?;

-- Payment batches ---------------------------------------------------------------

-- name: ListPaymentBatches :many
SELECT pb.*, ba.name AS bank_account_name, CONCAT(u.first_name, ' ', u.last_name) AS prepared_by_name
FROM finance_payment_batches pb
JOIN bank_accounts ba ON ba.company_id = pb.company_id AND ba.id = pb.bank_account_id
LEFT JOIN users u ON u.id = pb.prepared_by_user_id
WHERE pb.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR pb.status = sqlc.arg('status'))
ORDER BY pb.created_at DESC
LIMIT ? OFFSET ?;

-- name: GetPaymentBatchByPublicID :one
SELECT * FROM finance_payment_batches WHERE company_id = ? AND public_id = ?;

-- name: GetPaymentBatchByID :one
SELECT * FROM finance_payment_batches WHERE company_id = ? AND id = ?;

-- name: CreatePaymentBatch :execresult
INSERT INTO finance_payment_batches (public_id, company_id, batch_number, bank_account_id, method,
    currency, total_amount, total_wht, total_charges, status, prepared_by_user_id,
    approval_request_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdatePaymentBatchTotals :exec
UPDATE finance_payment_batches SET total_amount = ?, total_wht = ?, total_charges = ?, status = ?
WHERE company_id = ? AND id = ?;

-- name: SetPaymentBatchStatus :exec
UPDATE finance_payment_batches SET status = ?, approved_by_user_id = ?, released_by_user_id = ?,
    released_at = ?, confirmed_at = ?
WHERE company_id = ? AND id = ?;

-- name: ApprovePaymentBatch :execresult
UPDATE finance_payment_batches
SET status = 'approved', approved_by_user_id = ?
WHERE company_id = ? AND id = ? AND status = 'draft'
  AND prepared_by_user_id <> ?;

-- name: ReleaseApprovedPaymentBatch :execresult
UPDATE finance_payment_batches
SET status = 'released', released_by_user_id = ?, released_at = ?, confirmed_at = NULL
WHERE company_id = ? AND id = ? AND status = 'approved'
  AND approved_by_user_id IS NOT NULL;

-- name: ListPaymentsInBatch :many
SELECT p.*, s.name AS supplier_name
FROM finance_payments p
JOIN suppliers s ON s.company_id = p.company_id AND s.id = p.supplier_id
WHERE p.company_id = ? AND p.batch_id = ?
ORDER BY p.id;

-- name: CreatePayment :execresult
INSERT INTO finance_payments (public_id, company_id, batch_id, supplier_id, payee_account_id,
    amount_gross, wht_amount, levy_amount, bank_charges, amount_net, reference,
    status, idempotency_key)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: AddPaymentAllocation :execresult
INSERT INTO finance_payment_allocations (company_id, payment_id, supplier_invoice_id,
    supplier_credit_note_id, amount, wht_amount)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListPaymentAllocations :many
SELECT pa.*, si.supplier_invoice_number AS invoice_number
FROM finance_payment_allocations pa
LEFT JOIN supplier_invoices si ON si.company_id = pa.company_id AND si.id = pa.supplier_invoice_id
WHERE pa.company_id = ? AND pa.payment_id = ?;

-- Supplier invoices payable -----------------------------------------------------
-- Outstanding = amount_payable minus allocations on payments already sent or
-- confirmed. Draft/queued payments do not reduce the balance.

-- name: ListPayableInvoices :many
SELECT si.id, si.public_id, si.company_id, si.supplier_invoice_number AS invoice_number,
       si.supplier_id, s.name AS supplier_name, si.invoice_date, si.due_date,
       si.subtotal, si.vat_amount, si.wht_amount, si.amount_payable AS total,
       si.currency, si.status,
       CAST(si.amount_payable - COALESCE((
         SELECT SUM(pa.amount) FROM finance_payment_allocations pa
         JOIN finance_payments fp ON fp.company_id = pa.company_id AND fp.id = pa.payment_id
         WHERE pa.company_id = si.company_id AND pa.supplier_invoice_id = si.id
           AND fp.status IN ('sent','confirmed')), 0) AS DECIMAL(18,2)) AS outstanding
FROM supplier_invoices si
JOIN suppliers s ON s.company_id = si.company_id AND s.id = si.supplier_id
WHERE si.company_id = ?
  AND si.status = 'approved'
  AND si.amount_payable - COALESCE((
        SELECT SUM(pa.amount) FROM finance_payment_allocations pa
        JOIN finance_payments fp ON fp.company_id = pa.company_id AND fp.id = pa.payment_id
        WHERE pa.company_id = si.company_id AND pa.supplier_invoice_id = si.id
          AND fp.status IN ('sent','confirmed')), 0) > 0
ORDER BY si.due_date, si.invoice_date;

-- name: GetSupplierInvoiceOutstanding :one
SELECT CAST(si.amount_payable - COALESCE((
         SELECT SUM(pa.amount) FROM finance_payment_allocations pa
         JOIN finance_payments fp ON fp.company_id = pa.company_id AND fp.id = pa.payment_id
         WHERE pa.company_id = si.company_id AND pa.supplier_invoice_id = si.id
           AND fp.status IN ('sent','confirmed')), 0) AS DECIMAL(18,2))
FROM supplier_invoices si
WHERE si.company_id = ? AND si.id = ?;

-- name: MarkSupplierInvoicePaidIfSettled :exec
UPDATE supplier_invoices si
SET status = 'paid'
WHERE si.company_id = ? AND si.id = ? AND si.status = 'approved'
  AND si.amount_payable <= COALESCE((
        SELECT SUM(pa.amount) FROM finance_payment_allocations pa
        JOIN finance_payments fp ON fp.company_id = pa.company_id AND fp.id = pa.payment_id
        WHERE pa.company_id = si.company_id AND pa.supplier_invoice_id = si.id
          AND fp.status IN ('sent','confirmed')), 0);

-- Valuations (receivables) -----------------------------------------------------

-- name: ListValuations :many
SELECT v.*, p.name AS project_name
FROM valuations v
JOIN projects p ON p.company_id = v.company_id AND p.id = v.project_id
WHERE v.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('project_id') = 0 OR v.project_id = sqlc.arg('project_id'))
  AND (sqlc.arg('status') = '' OR v.status = sqlc.arg('status'))
ORDER BY v.period_end DESC
LIMIT ? OFFSET ?;

-- name: GetValuationByPublicID :one
SELECT * FROM valuations WHERE company_id = ? AND public_id = ?;

-- name: CreateValuation :execresult
INSERT INTO valuations (public_id, company_id, project_id, valuation_number,
    period_start, period_end, status, gross_work_done, variations_approved,
    materials_on_site, previous_certified, this_period_gross, retention_deducted,
    advance_recovered, other_deductions, net_before_vat, vat_amount,
    wht_withheld_by_client, net_payable, created_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetValuationStatus :exec
UPDATE valuations SET status = ?, client_certified_amount = ?, certified_date = ?
WHERE company_id = ? AND id = ?;

-- Client invoices ---------------------------------------------------------------

-- name: ListClientInvoices :many
SELECT ci.*, c.name AS client_name, p.name AS project_name
FROM client_invoices ci
JOIN clients c ON c.company_id = ci.company_id AND c.id = ci.client_id
JOIN projects p ON p.company_id = ci.company_id AND p.id = ci.project_id
WHERE ci.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('project_id') = 0 OR ci.project_id = sqlc.arg('project_id'))
  AND (sqlc.arg('status') = '' OR ci.status = sqlc.arg('status'))
ORDER BY ci.invoice_date DESC
LIMIT ? OFFSET ?;

-- name: GetClientInvoiceByPublicID :one
SELECT * FROM client_invoices WHERE company_id = ? AND public_id = ?;

-- name: CreateClientInvoice :execresult
INSERT INTO client_invoices (public_id, company_id, invoice_number, project_id, client_id,
    valuation_id, invoice_date, due_date, subtotal, vat_amount, total, currency, status,
    created_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetClientInvoiceStatus :exec
UPDATE client_invoices SET status = ?, eis_reference = ?, eis_qr_data = ?,
    eis_submitted_at = ?, eis_status = ?
WHERE company_id = ? AND id = ?;

-- name: IssueClientInvoice :execresult
UPDATE client_invoices SET status = 'issued'
WHERE company_id = ? AND id = ? AND status = 'draft';

-- Client receipts ---------------------------------------------------------------

-- name: ListClientReceipts :many
SELECT cr.*, c.name AS client_name, ba.name AS bank_account_name,
       CONCAT(u.first_name, ' ', u.last_name) AS created_by_name
FROM client_receipts cr
JOIN clients c ON c.company_id = cr.company_id AND c.id = cr.client_id
LEFT JOIN bank_accounts ba ON ba.company_id = cr.company_id AND ba.id = cr.bank_account_id
LEFT JOIN users u ON u.id = cr.created_by_user_id
WHERE cr.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('client_id') = 0 OR cr.client_id = sqlc.arg('client_id'))
ORDER BY cr.receipt_date DESC
LIMIT ? OFFSET ?;

-- name: CreateClientReceipt :execresult
INSERT INTO client_receipts (public_id, company_id, client_id, project_id, receipt_number,
    receipt_date, method, reference, amount, wht_withheld, bank_account_id, status,
    created_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: AddReceiptAllocation :execresult
INSERT INTO receipt_allocations (company_id, receipt_id, client_invoice_id, client_credit_note_id, amount)
VALUES (?, ?, ?, ?, ?);

-- name: ListStockLedgerForProject :many
SELECT sl.*, s.store_code, ci.item_code, ci.name AS item_name
FROM stock_ledger sl
JOIN stores s ON s.company_id = sl.company_id AND s.id = sl.store_id
JOIN catalog_items ci ON ci.company_id = sl.company_id AND ci.id = sl.catalog_item_id
WHERE sl.company_id = sqlc.arg('company_id') AND sl.project_id = sqlc.arg('project_id')
ORDER BY sl.posted_at DESC
LIMIT ? OFFSET ?;

-- name: ListStockLedgerCostsBySource :many
SELECT total_cost
FROM stock_ledger
WHERE company_id = ? AND source_type = ? AND source_id = ?
ORDER BY id;

-- name: NextPaymentBatchSeq :one
SELECT COALESCE(MAX(CAST(SUBSTRING_INDEX(batch_number, '-', -1) AS UNSIGNED)), 0) + 1 AS next_no
FROM finance_payment_batches
WHERE company_id = sqlc.arg('company_id') AND batch_number LIKE sqlc.arg('batch_number');

-- name: UpdatePaymentStatus :exec
UPDATE finance_payments SET status = ? WHERE company_id = ? AND id = ?;

-- name: UpdatePaymentReference :exec
UPDATE finance_payments SET reference = ? WHERE company_id = ? AND id = ?;

-- name: GetPaymentByPublicID :one
SELECT * FROM finance_payments WHERE company_id = ? AND public_id = ?;

-- name: ListPostingEvents :many
SELECT pe.id, pe.event_type, pe.source_type, pe.source_id, pe.status,
       pe.error, pe.attempts, pe.created_at, pe.processed_at,
       je.public_id AS journal_public_id, je.entry_number AS journal_entry_number
FROM posting_events pe
LEFT JOIN journal_entries je ON je.company_id = pe.company_id AND je.id = pe.journal_entry_id
WHERE pe.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR pe.status = sqlc.arg('status'))
ORDER BY pe.id DESC
LIMIT ? OFFSET ?;

-- name: CountPostingEvents :one
SELECT COUNT(*) FROM posting_events pe
WHERE pe.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR pe.status = sqlc.arg('status'));

-- name: RetryAllFailedPostingEventsForCompany :exec
UPDATE posting_events
SET status = 'pending', journal_entry_id = NULL, error = NULL, processed_at = NULL
WHERE company_id = ? AND status = 'failed';
