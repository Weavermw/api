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
       g.public_id AS pay_group_public_id
FROM payroll_runs r
JOIN pay_groups g ON g.company_id = r.company_id AND g.id = r.pay_group_id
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
       g.public_id AS pay_group_public_id
FROM payroll_runs r
JOIN pay_groups g ON g.company_id = r.company_id AND g.id = r.pay_group_id
WHERE r.company_id = ?
  AND (? = '' OR r.status = ?)
ORDER BY r.pay_date DESC, r.id DESC
LIMIT ? OFFSET ?;

-- name: CountPayrollRuns :one
SELECT COUNT(*) FROM payroll_runs r
WHERE r.company_id = ? AND (? = '' OR r.status = ?);

-- name: NextPayrollRunNumber :one
SELECT COALESCE(MAX(id), 0) + 1 FROM payroll_runs WHERE company_id = ?;

-- name: ListActivePaySetupsForGroup :many
SELECT ps.*, e.first_name, e.last_name, e.employee_number,
       BIN_TO_UUID(e.public_id) AS employee_public_id,
       c.id AS contract_row_id, c.contract_number,
       c.work_week_days AS contract_work_week_days,
       c.standard_daily_hours AS contract_standard_daily_hours
FROM employee_pay_setups ps
JOIN employees e ON e.company_id = ps.company_id AND e.id = ps.employee_id
LEFT JOIN employment_contracts c ON c.company_id = ps.company_id AND c.id = ps.contract_id
WHERE ps.company_id = ? AND ps.pay_group_id = ? AND ps.status = 'active'
  AND ps.effective_from <= ?
  AND (ps.effective_to IS NULL OR ps.effective_to >= ?)
  AND e.status = 'active';

-- name: ListRecurringPayComponents :many
SELECT epc.id, epc.employee_id, epc.amount, epc.percent,
       pc.kind, pc.calc_method, pc.is_taxable, pc.is_pensionable,
       pc.name, pc.code, pc.sort_order
FROM employee_pay_components epc
JOIN pay_components pc ON pc.company_id = epc.company_id AND pc.id = epc.pay_component_id
WHERE epc.company_id = ? AND epc.employee_id = ? AND epc.is_recurring = 1
  AND epc.effective_from <= ?
  AND (epc.effective_to IS NULL OR epc.effective_to >= ?)
  AND pc.is_active = 1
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
  hours_worked, hours_paid, gross_pay, taxable_pay, pensionable_pay, paye,
  employee_pension, other_deductions, net_pay, employer_pension, employer_other_cost,
  total_employer_cost, calc_details)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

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

-- name: MarkPayrollItemsPaid :exec
UPDATE payroll_run_items
SET payment_status = 'paid', payment_reference = sqlc.narg('payment_reference'),
    paid_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND run_id = ? AND payment_status = 'pending';

-- name: CancelPayrollRun :execresult
UPDATE payroll_runs
SET status = 'cancelled', cancelled_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status IN ('draft', 'calculated');
