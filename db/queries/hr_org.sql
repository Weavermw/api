-- Phase 3 organisation setup (doc 5.2, 11). Departments, positions, pay groups,
-- pension funds and the company's HR rules.
--
-- Nothing here is ever hard-deleted once a company has used it: the composite
-- foreign keys from employees and contracts are RESTRICT, so the API retires an
-- org row by setting is_active = 0 and the list queries keep showing inactive
-- rows so a historical employee still resolves to the department that employed
-- them. A status filter is how a caller asks for the live rows only.

-- name: ListDepartments :many
SELECT d.id, d.public_id, d.code, d.name, d.is_active,
       -- Raw BINARY(16) rather than BIN_TO_UUID: sqlc cannot see through the
       -- function, so a nullable join would be typed NOT NULL and fail to scan.
       hm.public_id AS head_public_id,
       CONCAT_WS(' ', hm.first_name, hm.last_name) AS head_name,
       d.created_at, d.updated_at,
       (SELECT COUNT(*) FROM employees e
          WHERE e.company_id = d.company_id AND e.department_id = d.id
            AND e.deleted_at IS NULL AND e.status <> 'terminated') AS employee_count
FROM departments d
LEFT JOIN employees hm ON hm.company_id = d.company_id AND hm.id = d.head_employee_id
WHERE d.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND d.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND d.is_active = 0))
ORDER BY d.is_active DESC, d.name
LIMIT ? OFFSET ?;

-- name: CountDepartments :one
SELECT COUNT(*) AS total
FROM departments d
WHERE d.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND d.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND d.is_active = 0));

-- name: GetDepartmentByPublicID :one
SELECT * FROM departments
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetDepartmentByID :one
SELECT * FROM departments
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: InsertDepartment :execresult
INSERT INTO departments (public_id, company_id, code, name, head_employee_id, is_active)
VALUES (?, ?, ?, ?, ?, ?);

-- A PATCH loads the row, merges the body onto it and writes the whole record back.
-- Doing the merge in Go rather than with COALESCE in SQL is what makes it possible
-- to clear an optional field: COALESCE can supply a missing value, but it can never
-- tell "not sent" apart from "sent as null".
-- name: UpdateDepartment :exec
UPDATE departments
SET code = sqlc.arg('code'),
    name = sqlc.arg('name'),
    head_employee_id = sqlc.narg('head_employee_id'),
    is_active = sqlc.arg('is_active'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Two departments cannot share a code, and the unique index will say so with a
-- duplicate-key error. This pre-check turns that into a message a person can act
-- on, and is only a courtesy - the index is still the authority.
-- name: CountDepartmentsNamedCode :one
SELECT COUNT(*) AS total FROM departments
WHERE company_id = sqlc.arg('company_id') AND code = sqlc.arg('code');

-- name: ListPositions :many
SELECT p.id, p.public_id, p.code, p.title, p.grade, p.default_pay_basis,
       p.min_rate, p.max_rate, p.is_active,
       -- The department's public id and not the key p.department_id holds, for the
       -- reason every other HR list gives: the response is what a screen sends back
       -- when it filters or assigns, and a numeric key cannot be sent to any
       -- endpoint in this API.
       dp.public_id AS department_public_id, dp.code AS department_code, dp.name AS department_name,
       p.created_at, p.updated_at,
       (SELECT COUNT(*) FROM employees e
          WHERE e.company_id = p.company_id AND e.position_id = p.id
            AND e.deleted_at IS NULL AND e.status <> 'terminated') AS employee_count
FROM job_positions p
LEFT JOIN departments dp ON dp.company_id = p.company_id AND dp.id = p.department_id
WHERE p.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND p.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND p.is_active = 0))
  AND (sqlc.narg('department_id') IS NULL OR p.department_id = sqlc.narg('department_id'))
ORDER BY p.is_active DESC, p.title
LIMIT ? OFFSET ?;

-- name: CountPositions :one
SELECT COUNT(*) AS total
FROM job_positions p
WHERE p.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND p.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND p.is_active = 0))
  AND (sqlc.narg('department_id') IS NULL OR p.department_id = sqlc.narg('department_id'));

-- name: GetPositionByPublicID :one
SELECT * FROM job_positions
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetPositionByID :one
SELECT * FROM job_positions
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: InsertPosition :execresult
INSERT INTO job_positions (
  public_id, company_id, department_id, code, title, grade,
  default_pay_basis, min_rate, max_rate, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdatePosition :exec
UPDATE job_positions
SET department_id = sqlc.narg('department_id'),
    code = sqlc.arg('code'),
    title = sqlc.arg('title'),
    grade = sqlc.narg('grade'),
    default_pay_basis = sqlc.narg('default_pay_basis'),
    min_rate = sqlc.narg('min_rate'),
    max_rate = sqlc.narg('max_rate'),
    is_active = sqlc.arg('is_active'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CountPositionsNamedCode :one
SELECT COUNT(*) AS total FROM job_positions
WHERE company_id = sqlc.arg('company_id') AND code = sqlc.arg('code');

-- name: ListPayGroups :many
SELECT pg.id, pg.public_id, pg.code, pg.name, pg.frequency, pg.period_anchor,
       pg.pay_day_offset, pg.is_active, pg.created_at, pg.updated_at,
       (SELECT COUNT(*) FROM employee_pay_setups s
          WHERE s.company_id = pg.company_id AND s.pay_group_id = pg.id
            AND s.status IN ('pending','active')) AS employee_count
FROM pay_groups pg
WHERE pg.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND pg.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND pg.is_active = 0))
ORDER BY pg.is_active DESC, pg.name
LIMIT ? OFFSET ?;

-- name: CountPayGroups :one
SELECT COUNT(*) AS total
FROM pay_groups pg
WHERE pg.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND pg.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND pg.is_active = 0));

-- name: GetPayGroupByPublicID :one
SELECT * FROM pay_groups
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetPayGroupByID :one
SELECT * FROM pay_groups
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: InsertPayGroup :execresult
INSERT INTO pay_groups (
  public_id, company_id, code, name, frequency, period_anchor, pay_day_offset, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdatePayGroup :exec
UPDATE pay_groups
SET code = sqlc.arg('code'),
    name = sqlc.arg('name'),
    frequency = sqlc.arg('frequency'),
    period_anchor = sqlc.narg('period_anchor'),
    pay_day_offset = sqlc.arg('pay_day_offset'),
    is_active = sqlc.arg('is_active'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CountPayGroupsNamedCode :one
SELECT COUNT(*) AS total FROM pay_groups
WHERE company_id = sqlc.arg('company_id') AND code = sqlc.arg('code');

-- How many people this pay group is currently paying. The list row carries the same
-- figure, and the write endpoints need it for the reason doc 5.2 gives: a pay group
-- that is in use is retired with is_active = 0 rather than deleted, so the response
-- after a PATCH has to be able to say whether the change was safe.
-- name: CountPaySetupsByGroup :one
SELECT COUNT(*) AS total FROM employee_pay_setups
WHERE company_id = sqlc.arg('company_id') AND pay_group_id = sqlc.arg('pay_group_id')
  AND status IN ('pending','active');

-- Pension funds are the payees of the employer and employee deduction. There is
-- no unique code column here, so the natural key the API offers is the name.
-- name: ListPensionFunds :many
SELECT pf.id, pf.public_id, pf.name, pf.registration_number, pf.contact,
       pf.is_default, pf.is_active, pf.created_at, pf.updated_at,
       (SELECT COUNT(*) FROM employee_pay_setups s
          WHERE s.company_id = pf.company_id AND s.pension_fund_id = pf.id
            AND s.status IN ('pending','active')) AS member_count
FROM pension_funds pf
WHERE pf.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND pf.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND pf.is_active = 0))
ORDER BY pf.is_default DESC, pf.name
LIMIT ? OFFSET ?;

-- name: CountPensionFunds :one
SELECT COUNT(*) AS total
FROM pension_funds pf
WHERE pf.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND pf.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND pf.is_active = 0));

-- A pension fund is pointed at by a remittance schedule and by every pay setup that
-- deduces to it, so two rows whose names differ only in case or spacing are one fund
-- entered twice and a schedule that will not add up. There is no unique index on the
-- name (a company may genuinely rename a fund and keep the old row retired), so this
-- is the create-time check instead.
-- name: CountPensionFundsNamed :one
SELECT COUNT(*) AS total FROM pension_funds
WHERE company_id = sqlc.arg('company_id')
  AND LOWER(TRIM(name)) = LOWER(TRIM(sqlc.arg('name')));

-- name: GetPensionFundByPublicID :one
SELECT * FROM pension_funds
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetPensionFundByID :one
SELECT * FROM pension_funds
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: InsertPensionFund :execresult
INSERT INTO pension_funds (
  public_id, company_id, name, registration_number, contact, is_default, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: UpdatePensionFund :exec
UPDATE pension_funds
SET name = sqlc.arg('name'),
    registration_number = sqlc.narg('registration_number'),
    contact = sqlc.narg('contact'),
    is_default = sqlc.arg('is_default'),
    is_active = sqlc.arg('is_active'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Making one fund the default un-makes every other one. There is no unique index
-- on (company_id, is_default) - a company may have no default at all - so the rule
-- is written here instead of hoping two defaults never appear.
-- name: ClearDefaultPensionFunds :exec
UPDATE pension_funds SET is_default = 0
WHERE company_id = sqlc.arg('company_id') AND id <> sqlc.arg('except_id');

-- As with pay groups: the write endpoints return the same member_count the list row
-- shows, so nothing in the UI changes depending on which call produced it.
-- name: CountPaySetupsByFund :one
SELECT COUNT(*) AS total FROM employee_pay_setups
WHERE company_id = sqlc.arg('company_id') AND pension_fund_id = sqlc.arg('pension_fund_id')
  AND status IN ('pending','active');

-- The company's HR rules. One row per company, created by the seed path rather
-- than by the API, because a company without it would have no number formats and
-- the first employee creation would fail on something nobody chose.
-- name: GetHRSettings :one
SELECT * FROM hr_settings WHERE company_id = sqlc.arg('company_id');

-- name: InsertHRSettings :exec
INSERT INTO hr_settings (company_id, employee_number_format, contract_number_format,
  payroll_run_number_format, employer_pension_rate, employee_pension_rate,
  overtime_normal_mult, overtime_rest_mult, overtime_holiday_mult)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateHRSettings :exec
UPDATE hr_settings
SET employee_number_format = sqlc.arg('employee_number_format'),
    contract_number_format = sqlc.arg('contract_number_format'),
    payroll_run_number_format = sqlc.arg('payroll_run_number_format'),
    proration_method = sqlc.arg('proration_method'),
    hourly_rate_divisor = sqlc.narg('hourly_rate_divisor'),
    employer_pension_rate = sqlc.arg('employer_pension_rate'),
    employee_pension_rate = sqlc.arg('employee_pension_rate'),
    employee_pension_reduces_paye = sqlc.arg('employee_pension_reduces_paye'),
    paye_rounding = sqlc.arg('paye_rounding'),
    overtime_normal_mult = sqlc.arg('overtime_normal_mult'),
    overtime_rest_mult = sqlc.arg('overtime_rest_mult'),
    overtime_holiday_mult = sqlc.arg('overtime_holiday_mult'),
    pay_changes_need_approval = sqlc.arg('pay_changes_need_approval'),
    enforce_minimum_wage = sqlc.arg('enforce_minimum_wage'),
    max_deduction_percent = sqlc.narg('max_deduction_percent'),
    leave_year_start_month = sqlc.arg('leave_year_start_month'),
    sick_leave_document_after_days = sqlc.narg('sick_leave_document_after_days'),
    tax_month_basis = sqlc.arg('tax_month_basis'),
    paid_public_holidays_for_casuals = sqlc.arg('paid_public_holidays_for_casuals'),
    negative_leave_allowed = sqlc.arg('negative_leave_allowed'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id');

-- The payroll floors a configured rate must clear (doc 5.7). These rows are
-- platform data with no company_id: the API reads the effective one and refuses a
-- company rate below it, so a budget change stays a data update.
-- name: GetEffectiveStatutoryRate :one
SELECT code, value, unit, effective_from, effective_to, notes
FROM statutory_rates
WHERE code = sqlc.arg('code') AND effective_from <= sqlc.arg('as_of')
ORDER BY effective_from DESC
LIMIT 1;

-- The fund a pensionable pay setup falls back to when the caller does not name one.
-- is_default is set on at most one row per company, which the org endpoints guard, so
-- this is a single read rather than a choice the API has to make on the user's behalf.
-- A retired fund is not a fallback: pointing new setups at it would send money
-- somewhere it can no longer be paid in.
-- name: GetDefaultPensionFund :one
SELECT * FROM pension_funds
WHERE company_id = sqlc.arg('company_id') AND is_default = 1 AND is_active = 1
LIMIT 1;

-- Pension contribution versions: effective-dated terms per fund, the same
-- pattern as tax tables. A version carries a percentage and/or a fixed monthly
-- amount per side; amount wins when both are set, and a side left empty falls
-- back to the statutory minimum rate.
-- name: ListPensionFundRates :many
SELECT r.id, r.public_id, r.pension_fund_id, BIN_TO_UUID(pf.public_id) AS pension_fund_public_id,
       r.effective_from, r.effective_to,
       r.employee_rate, r.employer_rate, r.employee_amount, r.employer_amount,
       r.source_note, r.status, r.created_at
FROM pension_fund_rates r
JOIN pension_funds pf ON pf.company_id = r.company_id AND pf.id = r.pension_fund_id
WHERE r.company_id = sqlc.arg('company_id') AND r.pension_fund_id = sqlc.arg('pension_fund_id')
ORDER BY r.effective_from DESC, r.id DESC;

-- name: GetPensionFundRateByPublicID :one
SELECT * FROM pension_fund_rates
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetEffectivePensionFundRate :one
SELECT * FROM pension_fund_rates
WHERE company_id = sqlc.arg('company_id') AND pension_fund_id = sqlc.arg('pension_fund_id')
  AND status = 'active' AND effective_from <= sqlc.arg('effective_from')
  AND (effective_to IS NULL OR effective_to >= sqlc.arg('effective_to'))
ORDER BY effective_from DESC LIMIT 1;

-- name: InsertPensionFundRate :execresult
INSERT INTO pension_fund_rates (
  public_id, company_id, pension_fund_id, effective_from, effective_to,
  employee_rate, employer_rate, employee_amount, employer_amount,
  source_note, status)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ClosePensionFundRate :exec
-- A newer version closes the window of the terms it supersedes; the row stays
-- so payroll history keeps resolving what was in force on its pay date.
UPDATE pension_fund_rates
SET effective_to = sqlc.arg('new_effective_to')
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND (effective_to IS NULL OR effective_to > sqlc.arg('compare_effective_to'));
