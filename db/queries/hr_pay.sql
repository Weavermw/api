-- Phase 3 pay: the component catalogue and the effective-dated pay setups
-- (doc 5.4, 6, 11).
--
-- The rule these statements exist to serve is that an employee has exactly one
-- active pay setup on any date. MySQL cannot express that as a CHECK over other
-- rows, so it is enforced in the service inside one transaction: approve closes the
-- previous setup the day before the new one starts, then opens the new one. Reading
-- history therefore needs the as-of queries below rather than a "current" flag, and
-- a back-dated correction never destroys the figure that was actually paid.

-- name: ListPayComponents :many
SELECT pc.id, pc.public_id, pc.code, pc.name, pc.kind, pc.calc_method,
       pc.default_amount, pc.default_percent,
       pc.is_taxable, pc.is_pensionable, pc.is_fringe_benefit, pc.is_system, pc.is_active,
       pc.gl_code, pc.sort_order, pc.created_at, pc.updated_at,
       -- The two numbers that make a catalogue row safe to retire or rename: how many
       -- people are drawing it now, and how many payslips have already paid it out.
       (SELECT COUNT(DISTINCT epc.employee_id) FROM employee_pay_components epc
          WHERE epc.company_id = pc.company_id AND epc.pay_component_id = pc.id) AS employee_count,
       (SELECT COUNT(*) FROM payroll_item_lines pil
          WHERE pil.company_id = pc.company_id AND pil.pay_component_id = pc.id) AS paid_out_count
FROM pay_components pc
WHERE pc.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('kind') IS NULL OR pc.kind = sqlc.narg('kind'))
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND pc.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND pc.is_active = 0))
ORDER BY pc.sort_order, pc.name
LIMIT ? OFFSET ?;

-- name: CountPayComponents :one
SELECT COUNT(*) AS total
FROM pay_components
WHERE company_id = sqlc.arg('company_id')
  AND (sqlc.narg('kind') IS NULL OR kind = sqlc.narg('kind'))
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND is_active = 0));

-- name: GetPayComponent :one
SELECT * FROM pay_components
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetPayComponentByID :one
SELECT * FROM pay_components
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: InsertPayComponent :execresult
INSERT INTO pay_components (
  public_id, company_id, code, name, kind, calc_method,
  default_amount, default_percent, is_taxable, is_pensionable,
  is_fringe_benefit, is_system, is_active, gl_code, sort_order)
VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('code'), sqlc.arg('name'),
  sqlc.arg('kind'), sqlc.arg('calc_method'),
  sqlc.narg('default_amount'), sqlc.narg('default_percent'),
  sqlc.arg('is_taxable'), sqlc.arg('is_pensionable'),
  sqlc.arg('is_fringe_benefit'), sqlc.arg('is_system'), sqlc.arg('is_active'),
  sqlc.narg('gl_code'), sqlc.arg('sort_order'));

-- is_system is not a writable field: the six components the payroll writes itself
-- (BASIC, OVERTIME, PAYE, EE_PENSION, ER_PENSION, LOAN_REPAY) keep their flag
-- whatever anybody sends. Everything else on the row - including kind and
-- calc_method - is editable even on a system row, because a company may need to
-- re-label or re-flag a line the engine produces.
-- name: UpdatePayComponent :exec
UPDATE pay_components
SET code = sqlc.arg('code'),
    name = sqlc.arg('name'),
    kind = sqlc.arg('kind'),
    calc_method = sqlc.arg('calc_method'),
    default_amount = sqlc.narg('default_amount'),
    default_percent = sqlc.narg('default_percent'),
    is_taxable = sqlc.arg('is_taxable'),
    is_pensionable = sqlc.arg('is_pensionable'),
    is_fringe_benefit = sqlc.arg('is_fringe_benefit'),
    is_active = sqlc.arg('is_active'),
    gl_code = sqlc.narg('gl_code'),
    sort_order = sqlc.arg('sort_order'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- A seeded component cannot be deleted, only retired, and one that a payslip line
-- already refers to must keep its row for the run to stay readable (doc 12).
-- name: CountPayComponentUsage :one
SELECT COUNT(*) AS total FROM payroll_item_lines
WHERE company_id = sqlc.arg('company_id') AND pay_component_id = sqlc.arg('pay_component_id');

-- How many people this component is currently attached to. Retiring a row from the
-- catalogue is safe, so this is shown to the screen as context rather than used as a
-- block - but "37 people get a housing allowance" is the sentence that makes somebody
-- think before they rename it.
-- name: CountEmployeesOnComponent :one
SELECT COUNT(DISTINCT employee_id) AS total FROM employee_pay_components
WHERE company_id = sqlc.arg('company_id') AND pay_component_id = sqlc.arg('pay_component_id');

-- name: CountPayComponentsNamedCode :one
SELECT COUNT(*) AS total FROM pay_components
WHERE company_id = sqlc.arg('company_id') AND code = sqlc.arg('code');

-- The catalogue an employee is paid from: BASIC and the allowances and deductions
-- that person gets, each with its own effective range.
-- The whole history, newest first. An as-of filter is deliberately not here:
-- effective_from is NOT NULL while effective_to is nullable, so one parameter
-- cannot be typed against both, and the point of this query is that the screen
-- shows what was in force and when rather than making the database decide.
-- name: ListEmployeePayComponents :many
SELECT epc.id, epc.public_id, epc.employee_id, epc.pay_component_id, epc.amount, epc.percent,
       epc.effective_from, epc.effective_to, epc.is_recurring, epc.notes,
       epc.created_at, epc.updated_at,
       pc.public_id AS component_public_id,
       pc.code AS component_code, pc.name AS component_name, pc.kind,
       pc.calc_method, pc.is_taxable, pc.is_pensionable, pc.is_fringe_benefit
FROM employee_pay_components epc
JOIN pay_components pc ON pc.company_id = epc.company_id AND pc.id = epc.pay_component_id
WHERE epc.company_id = sqlc.arg('company_id') AND epc.employee_id = sqlc.arg('employee_id')
ORDER BY pc.sort_order, epc.effective_from DESC
LIMIT ? OFFSET ?;

-- name: CountEmployeePayComponents :one
SELECT COUNT(*) AS total
FROM employee_pay_components epc
JOIN pay_components pc ON pc.company_id = epc.company_id AND pc.id = epc.pay_component_id
WHERE epc.company_id = sqlc.arg('company_id') AND epc.employee_id = sqlc.arg('employee_id');

-- The row a DELETE is addressed by. The list hands out public_ids and the internal key
-- never leaves the server, so the entry has to be findable by the identifier the screen
-- is holding.
-- name: GetEmployeePayComponent :one
SELECT * FROM employee_pay_components
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- The row a PUT is about. The unique key is (employee_id, pay_component_id,
-- effective_from), so the endpoint has to find the existing entry by that key rather
-- than by a public_id the caller does not have: a screen editing next month's housing
-- allowance knows the person, the component and the date, and nothing else.
-- name: GetEmployeePayComponentByEntry :one
SELECT * FROM employee_pay_components
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND pay_component_id = sqlc.arg('pay_component_id') AND effective_from = sqlc.arg('effective_from');

-- name: UpsertEmployeePayComponent :execresult
INSERT INTO employee_pay_components (
  public_id, company_id, employee_id, pay_component_id,
  amount, percent, effective_from, effective_to, is_recurring, notes)
VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('employee_id'),
  sqlc.arg('pay_component_id'), sqlc.narg('amount'), sqlc.narg('percent'),
  sqlc.arg('effective_from'), sqlc.narg('effective_to'), sqlc.arg('is_recurring'),
  sqlc.narg('notes'));

-- The unique key is (employee_id, pay_component_id, effective_from), so changing a
-- standing amount for next month is a new row and changing this month's entry before
-- anything is calculated is an update of it.
-- name: UpdateEmployeePayComponent :exec
UPDATE employee_pay_components
SET amount = sqlc.narg('amount'),
    percent = sqlc.narg('percent'),
    effective_from = sqlc.arg('effective_from'),
    effective_to = sqlc.narg('effective_to'),
    is_recurring = sqlc.arg('is_recurring'),
    notes = sqlc.narg('notes'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Doc 12 forbids hard-deleting anything payroll has touched, so the guard sits in the
-- service rather than in the statement: the engine records a standing allowance it
-- paid as an 'allowance' line pointing back at this row, and CountPayComponentEntryLines
-- reports how many payslips already carry it. Anything with a count above zero is
-- closed with effective_to instead of deleted.
-- name: DeleteEmployeePayComponent :exec
DELETE FROM employee_pay_components
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CountPayComponentEntryLines :one
SELECT COUNT(*) AS total FROM payroll_item_lines
WHERE company_id = sqlc.arg('company_id') AND source = 'allowance'
  AND source_ref_id = sqlc.arg('source_ref_id');

-- name: GetEmployeePayComponentByID :one
SELECT * FROM employee_pay_components
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- ---------------------------------------------------------------------------
-- Pay setups
-- ---------------------------------------------------------------------------

-- name: ListPaySetups :many
SELECT s.id, s.public_id, s.employee_id, s.pay_basis, s.rate_basis, s.pay_frequency, s.base_rate,
       s.currency, s.overtime_eligible, s.paid_public_holidays, s.is_pensionable,
       s.effective_from, s.effective_to, s.status, s.reason,
       s.approved_at, s.created_at, s.updated_at,
       emp.public_id AS employee_public_id, emp.employee_number,
       CONCAT_WS(' ', emp.first_name, emp.last_name) AS employee_name,
       pg.public_id AS pay_group_public_id,
       pg.code AS pay_group_code, pg.name AS pay_group_name,
       pf.public_id AS pension_fund_public_id,
       pf.name AS pension_fund_name,
       ct.public_id AS contract_public_id,
       ct.contract_number,
       ru.email AS requested_by_email,
       au.email AS approved_by_email
FROM employee_pay_setups s
JOIN employees emp ON emp.company_id = s.company_id AND emp.id = s.employee_id
JOIN pay_groups pg ON pg.company_id = s.company_id AND pg.id = s.pay_group_id
LEFT JOIN pension_funds pf ON pf.company_id = s.company_id AND pf.id = s.pension_fund_id
LEFT JOIN employment_contracts ct ON ct.company_id = s.company_id AND ct.id = s.contract_id
LEFT JOIN users ru ON ru.id = s.requested_by_user_id
LEFT JOIN users au ON au.id = s.approved_by_user_id
WHERE s.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('employee_id') IS NULL OR s.employee_id = sqlc.narg('employee_id'))
  AND (sqlc.narg('pay_group_id') IS NULL OR s.pay_group_id = sqlc.narg('pay_group_id'))
  AND (sqlc.narg('status') IS NULL OR s.status = sqlc.narg('status'))
  AND (sqlc.narg('pay_basis') IS NULL OR s.pay_basis = sqlc.narg('pay_basis'))
ORDER BY s.effective_from DESC, s.id DESC
LIMIT ? OFFSET ?;

-- name: CountPaySetups :one
SELECT COUNT(*) AS total
FROM employee_pay_setups s
WHERE s.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('employee_id') IS NULL OR s.employee_id = sqlc.narg('employee_id'))
  AND (sqlc.narg('pay_group_id') IS NULL OR s.pay_group_id = sqlc.narg('pay_group_id'))
  AND (sqlc.narg('status') IS NULL OR s.status = sqlc.narg('status'))
  AND (sqlc.narg('pay_basis') IS NULL OR s.pay_basis = sqlc.narg('pay_basis'));

-- name: GetPaySetup :one
SELECT * FROM employee_pay_setups
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetPaySetupByID :one
SELECT * FROM employee_pay_setups
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- One setup with the rows behind its four foreign keys resolved to public_ids. The
-- screen that opens a pay change needs to link to the person, the contract, the group
-- and the fund, and the numeric keys the stored row carries cannot be printed.
-- name: GetPaySetupDetail :one
SELECT s.*,
       emp.public_id AS employee_public_id, emp.employee_number,
       emp.first_name, emp.last_name,
       pg.public_id AS pay_group_public_id,
       pg.code AS pay_group_code, pg.name AS pay_group_name, pg.frequency AS pay_group_frequency,
       pg.period_anchor AS pay_group_period_anchor,
       pf.public_id AS pension_fund_public_id, pf.name AS pension_fund_name,
       ct.public_id AS contract_public_id, ct.contract_number, ct.start_date AS contract_start_date,
       ct.work_week_days AS contract_work_week_days,
       ct.standard_weekly_hours AS contract_standard_weekly_hours,
       ru.email AS requested_by_email,
       au.email AS approved_by_email
FROM employee_pay_setups s
JOIN employees emp ON emp.company_id = s.company_id AND emp.id = s.employee_id
JOIN pay_groups pg ON pg.company_id = s.company_id AND pg.id = s.pay_group_id
LEFT JOIN pension_funds pf ON pf.company_id = s.company_id AND pf.id = s.pension_fund_id
LEFT JOIN employment_contracts ct ON ct.company_id = s.company_id AND ct.id = s.contract_id
LEFT JOIN users ru ON ru.id = s.requested_by_user_id
LEFT JOIN users au ON au.id = s.approved_by_user_id
WHERE s.company_id = sqlc.arg('company_id') AND s.public_id = sqlc.arg('public_id');

-- The rate the payroll engine is paid from (doc 8.2 step 1). Only an approved
-- setup counts: a pending raise is not a raise until somebody with hr.pay.approve
-- says so, and a run must never silently pick up an unapproved number.
--
-- The date appears twice under two names because the two columns it is compared
-- against have different nullability: effective_from is NOT NULL, effective_to is
-- nullable. One sqlc parameter cannot be typed as both, and splitting it is honest
-- about what the statement does - "started by then" and "had not finished by then".
-- name: GetActivePaySetup :one
SELECT * FROM employee_pay_setups
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND status = 'active'
  AND effective_from <= sqlc.arg('as_of')
  AND (effective_to IS NULL OR effective_to >= sqlc.arg('as_of_end'))
ORDER BY effective_from DESC
LIMIT 1;

-- Every active setup in a pay group for a period. This is the roster a payroll run
-- is built from, and it is deliberately not "every employee": somebody on a setup
-- that has been superseded or cancelled drops out of the run by itself.
-- name: ListPaySetupRoster :many
SELECT s.id, s.public_id, s.employee_id, s.contract_id, s.pay_basis, s.rate_basis, s.pay_frequency,
       s.base_rate, s.currency, s.overtime_eligible, s.paid_public_holidays,
       s.is_pensionable, s.pension_fund_id, s.effective_from, s.effective_to
FROM employee_pay_setups s
WHERE s.company_id = sqlc.arg('company_id') AND s.pay_group_id = sqlc.arg('pay_group_id')
  AND s.status = 'active'
  AND s.effective_from <= sqlc.arg('period_end')
  AND (s.effective_to IS NULL OR s.effective_to >= sqlc.arg('period_start'))
ORDER BY s.employee_id;

-- name: InsertPaySetup :execresult
INSERT INTO employee_pay_setups (
  public_id, company_id, employee_id, contract_id, pay_group_id,
  pay_basis, rate_basis, pay_frequency, base_rate, currency,
  overtime_eligible, paid_public_holidays, is_pensionable, pension_fund_id,
  effective_from, effective_to, status, reason, requested_by_user_id, approved_by_user_id)
VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('employee_id'),
  sqlc.arg('contract_id'), sqlc.arg('pay_group_id'),
  sqlc.arg('pay_basis'), sqlc.arg('rate_basis'), sqlc.arg('pay_frequency'), sqlc.narg('base_rate'), sqlc.arg('currency'),
  sqlc.arg('overtime_eligible'), sqlc.arg('paid_public_holidays'), sqlc.arg('is_pensionable'),
  sqlc.narg('pension_fund_id'),
  sqlc.arg('effective_from'), sqlc.narg('effective_to'), sqlc.arg('status'),
  sqlc.narg('reason'), sqlc.arg('requested_by_user_id'), sqlc.narg('approved_by_user_id'));

-- Closing the setup a new one replaces. The day before is computed in Go rather
-- than with DATE_SUB inside the statement, because the engine and the API must
-- agree on one arithmetic and it is written down once there.
-- name: SupersedePaySetupsBefore :exec
UPDATE employee_pay_setups
SET status = 'superseded',
    effective_to = sqlc.arg('effective_to'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND status = 'active' AND effective_from < sqlc.arg('new_effective_from');

-- The guard is what makes a double-approve impossible to race: the row is only
-- written if it is still pending when this runs.
-- name: ApprovePaySetup :exec
UPDATE employee_pay_setups
SET status = 'active',
    approved_by_user_id = sqlc.arg('approved_by_user_id'),
    approved_at = NOW(6),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'pending';

-- name: CancelPaySetup :exec
UPDATE employee_pay_setups
SET status = 'cancelled',
    effective_to = NULL,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status IN ('pending','active');

-- The queue behind the approval badge on the HR home screen.
-- name: CountPendingPaySetups :one
SELECT COUNT(*) AS total FROM employee_pay_setups
WHERE company_id = sqlc.arg('company_id') AND status = 'pending';

-- Doc 6: a second setup starting on the same day for the same employee is the one
-- shape that would break "exactly one active at a time" without either row being
-- wrong on its own, so the service checks the overlap before inserting.
--
-- No status filter, because that is what uq_ps_emp_from actually enforces: an employee
-- gets one setup per start date, and a cancelled attempt on the same day is still a
-- taken date. Asking the caller to move the date is the honest answer, and this
-- statement is what turns the duplicate-key error into that sentence.
-- name: CountOverlappingPaySetups :one
SELECT COUNT(*) AS total FROM employee_pay_setups s
WHERE s.company_id = sqlc.arg('company_id') AND s.employee_id = sqlc.arg('employee_id')
  AND s.effective_from = sqlc.arg('effective_from');

-- The gazetted floor a pay setup is measured against (doc 1 line 74). The table is
-- keyed by sector, area and period rather than by company: the minimum wage is a fact
-- about the law, and the company's HR settings only decide what happens when a rate
-- falls under it.
--
-- The date is split in two the same way GetActivePaySetup splits it, because
-- effective_to is nullable and one sqlc parameter cannot be typed against both a NOT
-- NULL and a nullable column.
-- name: GetEffectiveMinimumWage :one
SELECT id, sector, area, period, amount, effective_from, effective_to, gazette_ref
FROM minimum_wage_rates
WHERE sector = sqlc.arg('sector') AND area = sqlc.arg('area') AND period = sqlc.arg('period')
  AND effective_from <= sqlc.arg('as_of')
  AND (effective_to IS NULL OR effective_to >= sqlc.arg('as_of_end'))
ORDER BY effective_from DESC
LIMIT 1;

-- Whether a setup has already fed a payslip. This is the question that decides if a
-- wrong active rate can still be withdrawn (doc 12: nothing payroll has touched is
-- destroyed, so once a run item points at a setup the row is a record of what was
-- paid and the answer is a newer setup, not a cancel).
-- name: CountPaySetupRunItems :one
SELECT COUNT(*) AS total FROM payroll_run_items
WHERE company_id = sqlc.arg('company_id') AND pay_setup_id = sqlc.arg('pay_setup_id');

-- The setup an approval replaced. Cancelling an active rate that has never been paid
-- has to hand the payroll back to the figure it was on before, and that is this row:
-- the newest superseded setup for the same person.
-- name: GetPrecedingSupersededPaySetup :one
SELECT * FROM employee_pay_setups
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND status = 'superseded'
ORDER BY effective_from DESC, id DESC
LIMIT 1;

-- Reopening it. The guard is the current status, so a second cancel cannot reopen the
-- same row twice.
-- name: ReinstatePaySetup :exec
UPDATE employee_pay_setups
SET status = 'active',
    effective_to = NULL,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'superseded';
