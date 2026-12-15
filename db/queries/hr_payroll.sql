-- Payroll runs (doc 16). The run is calculated once into items; approval and
-- payment move the header status. Payslips are the run items plus their lines.

-- name: CreatePayrollRun :execresult
INSERT INTO payroll_runs (public_id, company_id, run_number, pay_group_id, run_type,
  period_start, period_end, pay_date, tax_month, status, notes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'draft', ?);

-- name: GetPayrollRun :one
SELECT r.*, g.name AS pay_group_name, g.frequency AS pay_group_frequency,
       g.public_id AS pay_group_public_id
FROM payroll_runs r
JOIN pay_groups g ON g.company_id = r.company_id AND g.id = r.pay_group_id
WHERE r.company_id = ? AND r.id = ?;

-- name: GetPayrollRunByPublicID :one
SELECT r.*, g.name AS pay_group_name, g.frequency AS pay_group_frequency,
       g.public_id AS pay_group_public_id,
       pba.public_id AS payment_bank_account_public_id,
       pba.name AS payment_bank_account_name
FROM payroll_runs r
JOIN pay_groups g ON g.company_id = r.company_id AND g.id = r.pay_group_id
LEFT JOIN bank_accounts pba ON pba.company_id = r.company_id
  AND pba.id = r.payment_bank_account_id
WHERE r.company_id = ? AND r.public_id = ?;

-- name: LockPayrollRunForUpdate :one
SELECT r.*, g.name AS pay_group_name, g.frequency AS pay_group_frequency,
       g.public_id AS pay_group_public_id
FROM payroll_runs r
JOIN pay_groups g ON g.company_id = r.company_id AND g.id = r.pay_group_id
WHERE r.company_id = ? AND r.id = ?
FOR UPDATE;

-- name: ListPayrollRuns :many
SELECT r.*, g.name AS pay_group_name, g.frequency AS pay_group_frequency,
       g.public_id AS pay_group_public_id,
       pba.public_id AS payment_bank_account_public_id,
       pba.name AS payment_bank_account_name,
       (SELECT COUNT(*) FROM payroll_run_employees pre
        WHERE pre.company_id = r.company_id AND pre.run_id = r.id) AS scope_employee_count
FROM payroll_runs r
JOIN pay_groups g ON g.company_id = r.company_id AND g.id = r.pay_group_id
LEFT JOIN bank_accounts pba ON pba.company_id = r.company_id
  AND pba.id = r.payment_bank_account_id
WHERE r.company_id = ?
  AND (? = '' OR FIND_IN_SET(r.status, ?) > 0)
ORDER BY r.pay_date DESC, r.id DESC
LIMIT ? OFFSET ?;

-- name: CountPayrollRuns :one
SELECT COUNT(*) FROM payroll_runs r
WHERE r.company_id = ? AND (? = '' OR FIND_IN_SET(r.status, ?) > 0);

-- name: NextPayrollRunNumber :one
SELECT COALESCE(MAX(id), 0) + 1 FROM payroll_runs WHERE company_id = ?;

-- Drafts are the only runs that may be deleted: they were created but never
-- calculated, so nothing was frozen and no approval was ever opened. Anything
-- past draft is a record - calculated runs may sit in the approval engine and
-- cancelled runs are kept for audit.
-- name: DeletePayrollRunDraft :execresult
DELETE FROM payroll_runs
WHERE company_id = ? AND public_id = ? AND status = 'draft';

-- name: ListActivePaySetupsForGroup :many
SELECT ps.*, e.first_name, e.last_name, e.employee_number,
       BIN_TO_UUID(e.public_id) AS employee_public_id,
       e.payment_method, e.mobile_operator, e.mobile_account_name, e.mobile_phone,
       e.bank_name AS emp_bank_name, e.bank_account_name, e.bank_account_number,
       c.id AS contract_row_id, c.contract_number,
       c.work_week_days AS contract_work_week_days,
       c.standard_daily_hours AS contract_standard_daily_hours,
       c.standard_weekly_hours AS contract_standard_weekly_hours
FROM employee_pay_setups ps
JOIN employees e ON e.company_id = ps.company_id AND e.id = ps.employee_id
LEFT JOIN employment_contracts c ON c.company_id = ps.company_id AND c.id = ps.contract_id
WHERE ps.company_id = ? AND ps.pay_group_id = ? AND ps.status = 'active'
  AND ps.effective_from <= ?
  AND (ps.effective_to IS NULL OR ps.effective_to >= ?)
  AND e.status = 'active';

-- Scoped runs (off_cycle, bonus, final_settlement) name their employees up
-- front. A final settlement legitimately pays somebody whose status is already
-- 'terminated', so the employee filter here is wider than the group-wide one -
-- suspended and inactive staff still cannot be picked up by accident.
-- name: ListPaySetupsForScopedEmployees :many
SELECT ps.*, e.first_name, e.last_name, e.employee_number,
       BIN_TO_UUID(e.public_id) AS employee_public_id,
       e.payment_method, e.mobile_operator, e.mobile_account_name, e.mobile_phone,
       e.bank_name AS emp_bank_name, e.bank_account_name, e.bank_account_number,
       c.id AS contract_row_id, c.contract_number,
       c.work_week_days AS contract_work_week_days,
       c.standard_daily_hours AS contract_standard_daily_hours,
       c.standard_weekly_hours AS contract_standard_weekly_hours
FROM employee_pay_setups ps
JOIN employees e ON e.company_id = ps.company_id AND e.id = ps.employee_id
LEFT JOIN employment_contracts c ON c.company_id = ps.company_id AND c.id = ps.contract_id
WHERE ps.company_id = ? AND ps.pay_group_id = ? AND ps.status = 'active'
  AND ps.effective_from <= ?
  AND (ps.effective_to IS NULL OR ps.effective_to >= ?)
  AND ps.employee_id IN (sqlc.slice('employee_ids'))
  AND e.status IN ('active', 'on_leave', 'terminated');

-- name: ListPeriodPayComponents :many
SELECT epc.id, epc.employee_id, epc.amount, epc.percent, epc.is_recurring,
       pc.kind, pc.calc_method, pc.is_taxable, pc.is_pensionable,
       pc.name, pc.code, pc.sort_order
FROM employee_pay_components epc
JOIN pay_components pc ON pc.company_id = epc.company_id AND pc.id = epc.pay_component_id
WHERE epc.company_id = ? AND epc.employee_id = ? AND pc.is_active = 1
  AND (epc.is_recurring = 1 OR epc.effective_to IS NOT NULL)
  AND epc.effective_from <= ?
  AND (epc.effective_to IS NULL OR epc.effective_to >= ?)
ORDER BY pc.sort_order, pc.id;

-- name: GetActiveTaxTable :one
SELECT id, code, name FROM tax_tables
WHERE status = 'active' AND effective_from <= ?
  AND (effective_to IS NULL OR effective_to >= ?)
ORDER BY effective_from DESC LIMIT 1;

-- name: ListTaxTableBands :many
SELECT band_order, from_amount, to_amount, rate
FROM tax_table_bands
WHERE tax_table_id = ?
ORDER BY band_order;

-- name: ListTaxTables :many
SELECT id, code, name, effective_from, effective_to, source_note, status, created_at
FROM tax_tables
ORDER BY effective_from DESC, id DESC;

-- name: ListAllTaxTableBands :many
SELECT ttb.tax_table_id, ttb.band_order, ttb.from_amount, ttb.to_amount, ttb.rate
FROM tax_table_bands ttb
JOIN tax_tables tt ON tt.id = ttb.tax_table_id
ORDER BY tt.effective_from DESC, tt.id DESC, ttb.band_order;

-- name: GetTaxTableByID :one
SELECT id, code, name, effective_from, effective_to, source_note, status, created_at
FROM tax_tables
WHERE id = ?;

-- name: InsertTaxTable :execresult
INSERT INTO tax_tables (code, name, effective_from, effective_to, source_note, status)
VALUES (?, ?, ?, ?, ?, ?);

-- name: InsertTaxTableBand :exec
INSERT INTO tax_table_bands (tax_table_id, band_order, from_amount, to_amount, rate)
VALUES (?, ?, ?, ?, ?);

-- name: CloseTaxTable :exec
-- A newer version closes the window of the schedule it supersedes. The row
-- itself stays: payroll runs already calculated keep pointing at it.
UPDATE tax_tables
SET effective_to = sqlc.arg('new_effective_to')
WHERE id = sqlc.arg('id')
  AND (effective_to IS NULL OR effective_to > sqlc.arg('compare_effective_to'));

-- name: GetStatutoryRate :one
SELECT value FROM statutory_rates
WHERE code = ? AND effective_from <= ?
  AND (effective_to IS NULL OR effective_to >= ?)
ORDER BY effective_from DESC LIMIT 1;

-- name: InsertPayrollRunItem :execresult
INSERT INTO payroll_run_items (public_id, company_id, run_id, employee_id, pay_setup_id,
  contract_id, pay_basis, pay_frequency, base_rate, days_worked, days_paid,
  hours_worked, hours_paid, overtime_hours, gross_pay, taxable_pay, pensionable_pay, paye,
  employee_pension, other_deductions, net_pay, employer_pension, employer_other_cost,
  total_employer_cost, calc_details,
  payment_method, mobile_operator, mobile_account_name, mobile_phone,
  bank_name, bank_account_name, bank_account_number)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: InsertPayrollItemLine :exec
INSERT INTO payroll_item_lines (public_id, company_id, run_item_id, pay_component_id,
  line_type, code, description, amount, is_taxable, is_pensionable, source, sort_order)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListPayrollRunItems :many
SELECT i.*, CONCAT(e.first_name, ' ', e.last_name) AS employee_name,
       e.employee_number, BIN_TO_UUID(e.public_id) AS employee_public_id
FROM payroll_run_items i
JOIN employees e ON e.company_id = i.company_id AND e.id = i.employee_id
WHERE i.company_id = ? AND i.run_id = ?
ORDER BY e.last_name, e.first_name;

-- name: ListPayrollItemLines :many
SELECT l.id, l.line_type, l.code, l.description, l.amount, l.is_taxable, l.is_pensionable, l.source
FROM payroll_item_lines l
WHERE l.company_id = ? AND l.run_item_id = ?
ORDER BY l.sort_order, l.id;

-- name: SetPayrollRunCalculated :execresult
UPDATE payroll_runs
SET status = 'calculated', employee_count = ?, total_gross = ?, total_taxable = ?,
    total_pensionable = ?, total_deductions = ?, total_net = ?, total_paye = ?,
    total_pension = ?, total_employer_cost = ?, tax_table_id = ?, warnings = ?,
    calculated_at = NOW(6), calculated_by_user_id = ?, updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'draft';

-- name: ApprovePayrollRun :execresult
UPDATE payroll_runs
SET status = 'approved', approved_at = NOW(6), approved_by_user_id = ?, updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'calculated';

-- name: MarkPayrollRunPaid :execresult
UPDATE payroll_runs
SET status = 'paid', paid_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'approved';

-- name: SetPayrollRunPaymentBankAccount :exec
UPDATE payroll_runs
SET payment_bank_account_id = ?, updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'approved';

-- name: MarkPayrollItemsPaid :exec
UPDATE payroll_run_items
SET payment_status = 'paid', payment_reference = sqlc.narg('payment_reference'),
    paid_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND run_id = ? AND payment_status = 'pending';

-- name: CancelPayrollRun :execresult
UPDATE payroll_runs
SET status = 'cancelled', cancelled_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status IN ('draft', 'calculated');

-- ---------------------------------------------------------------------------
-- Run employee scope
-- ---------------------------------------------------------------------------

-- name: InsertPayrollRunEmployee :exec
INSERT INTO payroll_run_employees (company_id, run_id, employee_id)
VALUES (?, ?, ?);

-- name: CountPayrollRunEmployees :one
SELECT COUNT(*) FROM payroll_run_employees
WHERE company_id = ? AND run_id = ?;

-- name: ListPayrollRunEmployees :many
SELECT re.employee_id, e.employee_number,
       CONCAT(e.first_name, ' ', e.last_name) AS employee_name,
       BIN_TO_UUID(e.public_id) AS employee_public_id
FROM payroll_run_employees re
JOIN employees e ON e.company_id = re.company_id AND e.id = re.employee_id
WHERE re.company_id = ? AND re.run_id = ?
ORDER BY e.last_name, e.first_name;

-- name: ListPayrollRunEmployeeIDs :many
SELECT employee_id FROM payroll_run_employees
WHERE company_id = ? AND run_id = ?;

-- ---------------------------------------------------------------------------
-- Calculation sources: attendance, loans, work payments, adjustments, leave
-- ---------------------------------------------------------------------------

-- Approved and locked attendance only: a draft row is a claim nobody has
-- signed off, and payroll must never price it. Days are counted per status so
-- the engine can apply paid-leave and holiday rules per pay setup.
-- name: SumAttendanceForPeriod :many
SELECT status, COUNT(*) AS days,
       CAST(COALESCE(SUM(hours_worked), 0) AS DOUBLE) AS hours,
       CAST(COALESCE(SUM(CASE WHEN overtime_type = 'normal' THEN overtime_approved_hours ELSE 0 END), 0) AS DOUBLE) AS ot_normal,
       CAST(COALESCE(SUM(CASE WHEN overtime_type = 'rest_day' THEN overtime_approved_hours ELSE 0 END), 0) AS DOUBLE) AS ot_rest,
       CAST(COALESCE(SUM(CASE WHEN overtime_type = 'holiday' THEN overtime_approved_hours ELSE 0 END), 0) AS DOUBLE) AS ot_holiday
FROM attendance_records
WHERE company_id = ? AND employee_id = ? AND work_date BETWEEN ? AND ?
  AND record_status IN ('approved', 'locked')
GROUP BY status;

-- name: CountDraftAttendanceInPeriod :one
SELECT COUNT(*) FROM attendance_records
WHERE company_id = ? AND employee_id = ? AND work_date BETWEEN ? AND ?
  AND record_status = 'draft';

-- Active loans whose first deduction period has arrived. installment_amount is
-- the scheduled deduction; balance is the ceiling the engine must respect.
-- name: ListActiveEmployeeLoans :many
SELECT id, installment_amount, balance
FROM employee_loans
WHERE company_id = ? AND employee_id = ? AND status = 'active'
  AND (first_deduction_period IS NULL OR first_deduction_period <= ?)
ORDER BY id;

-- Approved piecework not yet consumed by a paid run item. The amount column is
-- quantity * rate snapshot, so summing it is the whole earning.
-- name: ListPayrollPiecework :many
SELECT id, amount
FROM piecework_entries
WHERE company_id = ? AND employee_id = ? AND status = 'approved'
  AND payroll_run_item_id IS NULL
  AND work_date BETWEEN ? AND ?
ORDER BY id;

-- Approved task-agreement payments due on or before the period end. A NULL
-- due date means "payable whenever approved", so it is always eligible; once a
-- run pays it the payroll_run_item_id stops it being picked up twice.
-- name: ListPayrollTaskPayments :many
SELECT tp.id, tp.amount
FROM task_payments tp
JOIN task_agreements ta ON ta.company_id = tp.company_id AND ta.id = tp.task_agreement_id
WHERE tp.company_id = ? AND ta.employee_id = ? AND tp.status = 'approved'
  AND tp.payroll_run_item_id IS NULL
  AND (tp.due_date IS NULL OR tp.due_date <= ?)
ORDER BY tp.id;

-- Approved adjustments not yet applied. applies_to_run_id NULL means "next
-- run"; a set value pins it to that run only.
-- name: ListApprovedPayrollAdjustments :many
SELECT pa.id, pa.amount,
       pc.kind, pc.is_taxable, pc.is_pensionable, pc.name, pc.code, pc.sort_order
FROM payroll_adjustments pa
JOIN pay_components pc ON pc.company_id = pa.company_id AND pc.id = pa.pay_component_id
WHERE pa.company_id = ? AND pa.employee_id = ? AND pa.status = 'approved' AND pc.is_active = 1
  AND (pa.applies_to_run_id IS NULL OR pa.applies_to_run_id = ?)
ORDER BY pc.sort_order, pa.id;

-- Unused-leave balances for a final settlement. Only the annual-style
-- entitlement (by_work_week, paid) is cashed out - sick, maternity and
-- compassionate balances expire rather than pay. The ledger is summed across
-- all leave years because termination pays out everything still owed.
-- name: ListLeavePayoutBalances :many
SELECT lt.id, lt.code, lt.name, lt.pay_percent,
       CAST(COALESCE(SUM(lldg.days), 0) AS DOUBLE) AS balance_days
FROM leave_types lt
LEFT JOIN leave_ledger lldg ON lldg.company_id = lt.company_id
  AND lldg.leave_type_id = lt.id AND lldg.employee_id = ?
WHERE lt.company_id = ? AND lt.is_active = 1 AND lt.is_paid = 1
  AND lt.entitlement_rule = 'by_work_week'
GROUP BY lt.id, lt.code, lt.name, lt.pay_percent
HAVING balance_days > 0;

-- ---------------------------------------------------------------------------
-- Payment-time source finalization: what the run consumed gets marked so it
-- can never be paid twice.
-- ---------------------------------------------------------------------------

-- name: ListPayrollRunItemSources :many
SELECT i.id, i.employee_id, i.contract_id, i.pay_basis, i.calc_details
FROM payroll_run_items i
WHERE i.company_id = ? AND i.run_id = ?;

-- name: MarkPieceworkEntryPaid :exec
UPDATE piecework_entries
SET status = 'paid', payroll_run_item_id = ?, updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'approved';

-- name: MarkTaskPaymentPaid :exec
UPDATE task_payments
SET status = 'paid', payroll_run_item_id = ?, updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'approved';

-- name: ApplyLoanRepayment :execresult
UPDATE employee_loans
SET balance = balance - ?,
    status = CASE WHEN balance - ? <= 0 THEN 'settled' ELSE status END,
    settled_on = CASE WHEN balance - ? <= 0 THEN CURDATE() ELSE settled_on END,
    updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'active';

-- name: InsertLoanRepayment :exec
INSERT INTO loan_repayments (public_id, company_id, loan_id, payroll_run_item_id,
  period, amount, paid_on, method, recorded_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, 'payroll', ?);

-- name: MarkPayrollAdjustmentApplied :exec
UPDATE payroll_adjustments
SET status = 'applied', applied_run_item_id = ?, applied_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'approved';

-- name: InsertLeavePayoutLedger :exec
INSERT INTO leave_ledger (public_id, company_id, employee_id, leave_type_id,
  leave_year, entry_date, entry_type, days, note, created_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, 'payout', ?, ?, ?);

-- ---------------------------------------------------------------------------
-- Final settlement: the contract and the employee leave active service when
-- the settlement run is approved.
-- ---------------------------------------------------------------------------

-- name: TerminateContractForSettlement :execresult
UPDATE employment_contracts
SET status = 'terminated', termination_date = ?, final_pay_run_id = ?, updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status = 'active';

-- name: CountOtherActiveContracts :one
SELECT COUNT(*) FROM employment_contracts
WHERE company_id = ? AND employee_id = ? AND status = 'active' AND id <> ?;

-- name: TerminateEmployeeRecord :exec
UPDATE employees
SET status = 'terminated', updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status <> 'terminated';
