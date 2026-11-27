-- Phase 3 employment contracts (doc 5.4, 11).
--
-- A contract is the working-hours and dates half of an employee's record: who they
-- report to, whether the week is five or six days, when the engagement ends and when
-- probation does. The money half lives in employee_pay_setups, and the two are joined
-- rather than merged because a pay change repeats the contract's dates far more often
-- than the contract itself changes.
--
-- Statuses move one way - draft, active, then ended or terminated - and the two
-- statements that end a contract refuse to touch one that is still a draft, because
-- ending something that was never issued is a correction, which is what PATCH is for.

-- name: ListContracts :many
SELECT c.id, c.public_id, c.contract_number, c.contract_type, c.status,
       c.start_date, c.end_date, c.probation_end_date,
       c.work_week_days, c.standard_weekly_hours, c.standard_daily_hours,
       c.notice_period_value, c.notice_period_unit,
       c.termination_date, c.termination_reason, c.document_id,
       c.employee_id, emp.public_id AS employee_public_id, emp.employee_number,
       CONCAT_WS(' ', emp.first_name, emp.last_name) AS employee_name,
       dept.public_id AS department_public_id, dept.name AS department_name,
       pos.public_id AS position_public_id, pos.title AS position_title,
       c.created_at, c.updated_at
FROM employment_contracts c
JOIN employees emp ON emp.company_id = c.company_id AND emp.id = c.employee_id
LEFT JOIN departments dept ON dept.company_id = c.company_id AND dept.id = c.department_id
LEFT JOIN job_positions pos ON pos.company_id = c.company_id AND pos.id = c.position_id
WHERE c.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('employee_id') IS NULL OR c.employee_id = sqlc.narg('employee_id'))
  AND (sqlc.narg('status') IS NULL OR c.status = sqlc.narg('status'))
  AND (sqlc.narg('contract_type') IS NULL OR c.contract_type = sqlc.narg('contract_type'))
  AND (sqlc.narg('department_id') IS NULL OR c.department_id = sqlc.narg('department_id'))
ORDER BY c.start_date DESC, c.id DESC
LIMIT ? OFFSET ?;

-- name: CountContracts :one
SELECT COUNT(*) AS total
FROM employment_contracts c
WHERE c.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('employee_id') IS NULL OR c.employee_id = sqlc.narg('employee_id'))
  AND (sqlc.narg('status') IS NULL OR c.status = sqlc.narg('status'))
  AND (sqlc.narg('contract_type') IS NULL OR c.contract_type = sqlc.narg('contract_type'))
  AND (sqlc.narg('department_id') IS NULL OR c.department_id = sqlc.narg('department_id'));

-- name: GetContract :one
SELECT c.*, emp.public_id AS employee_public_id, emp.employee_number,
       emp.first_name, emp.last_name,
       -- The same three reads the list carries, so opening one contract from the
       -- employee profile and opening it from the contracts screen produce the same
       -- shape of answer.
       dept.public_id AS department_public_id, dept.name AS department_name,
       pos.public_id AS position_public_id, pos.title AS position_title,
       -- The renewal chain reads forwards: a screen showing a renewed contract has to
       -- name the number it replaced, and the internal key on the column is useless to
       -- a client that can only call this API by UUID.
       sup.public_id AS supersedes_public_id, sup.contract_number AS supersedes_number
FROM employment_contracts c
JOIN employees emp ON emp.company_id = c.company_id AND emp.id = c.employee_id
LEFT JOIN departments dept ON dept.company_id = c.company_id AND dept.id = c.department_id
LEFT JOIN job_positions pos ON pos.company_id = c.company_id AND pos.id = c.position_id
LEFT JOIN employment_contracts sup ON sup.company_id = c.company_id AND sup.id = c.supersedes_contract_id
WHERE c.company_id = sqlc.arg('company_id') AND c.public_id = sqlc.arg('public_id');

-- name: GetContractByID :one
SELECT * FROM employment_contracts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: InsertContract :execresult
INSERT INTO employment_contracts (
  public_id, company_id, employee_id, contract_number, contract_type,
  position_id, department_id, start_date, end_date, probation_end_date,
  work_week_days, standard_weekly_hours, standard_daily_hours,
  notice_period_value, notice_period_unit, status, document_id,
  supersedes_contract_id, created_by_user_id)
VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('employee_id'),
  sqlc.arg('contract_number'), sqlc.arg('contract_type'),
  sqlc.narg('position_id'), sqlc.narg('department_id'),
  sqlc.arg('start_date'), sqlc.narg('end_date'), sqlc.narg('probation_end_date'),
  sqlc.arg('work_week_days'), sqlc.arg('standard_weekly_hours'), sqlc.arg('standard_daily_hours'),
  sqlc.narg('notice_period_value'), sqlc.narg('notice_period_unit'),
  sqlc.arg('status'), sqlc.narg('document_id'),
  sqlc.narg('supersedes_contract_id'), sqlc.narg('created_by_user_id'));

-- name: UpdateContract :exec
UPDATE employment_contracts
SET contract_type = sqlc.arg('contract_type'),
    position_id = sqlc.narg('position_id'),
    department_id = sqlc.narg('department_id'),
    start_date = sqlc.arg('start_date'),
    end_date = sqlc.narg('end_date'),
    probation_end_date = sqlc.narg('probation_end_date'),
    work_week_days = sqlc.arg('work_week_days'),
    standard_weekly_hours = sqlc.arg('standard_weekly_hours'),
    standard_daily_hours = sqlc.arg('standard_daily_hours'),
    notice_period_value = sqlc.narg('notice_period_value'),
    notice_period_unit = sqlc.narg('notice_period_unit'),
    document_id = sqlc.narg('document_id'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status = 'draft';

-- Activating a contract is the one place a date has to be checked in the service
-- rather than the statement: doc 5.4 requires that a company cannot hold two live
-- contracts for one employee at the same time.
-- name: ActivateContract :exec
UPDATE employment_contracts
SET status = 'active', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- 'ended' is a contract reaching its date or being renewed; 'terminated' follows the
-- employee leaving and is written by the termination endpoint with the same reason,
-- so the two statements stay apart instead of one branchy query.
-- name: EndContract :exec
UPDATE employment_contracts
SET status = 'ended',
    termination_date = sqlc.narg('termination_date'),
    termination_reason = sqlc.narg('termination_reason'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status IN ('draft','active');

-- The live contract an employee is paid under, used by the pay setup and payroll
-- paths. A fixed-term contract whose end date has passed is not current even though
-- nobody has flipped its status yet, so the date is part of the test rather than
-- left to the daily expiry job to notice.
-- name: GetCurrentContract :one
SELECT * FROM employment_contracts
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND status = 'active' AND (end_date IS NULL OR end_date >= sqlc.arg('as_of'))
ORDER BY start_date DESC
LIMIT 1;

-- Renewal chains (doc 5.4): the contract a new one replaces keeps its own row, and
-- supersedes_contract_id is how the history reads forwards.
-- name: CountActiveEmployeeContracts :one
SELECT COUNT(*) AS total FROM employment_contracts
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND status = 'active';

-- The expiry notice list (doc 11, 13). Both the contract-expiry job and the HR
-- screen ask for this, and neither wants a contract that has already been renewed
-- underneath it, hence the status filter.
-- name: ListContractsEndingBefore :many
SELECT c.id, c.public_id, c.contract_number, c.start_date, c.end_date,
       c.employee_id, emp.public_id AS employee_public_id, emp.employee_number,
       CONCAT_WS(' ', emp.first_name, emp.last_name) AS employee_name
FROM employment_contracts c
JOIN employees emp ON emp.company_id = c.company_id AND emp.id = c.employee_id
WHERE c.company_id = sqlc.arg('company_id')
  AND c.status = 'active'
  AND c.end_date IS NOT NULL
  AND c.end_date <= sqlc.arg('horizon')
ORDER BY c.end_date;

-- Probation ending is the same question asked of a different date column.
-- name: ListProbationsEndingBefore :many
SELECT c.id, c.public_id, c.contract_number, c.probation_end_date,
       c.employee_id, emp.public_id AS employee_public_id, emp.employee_number,
       CONCAT_WS(' ', emp.first_name, emp.last_name) AS employee_name
FROM employment_contracts c
JOIN employees emp ON emp.company_id = c.company_id AND emp.id = c.employee_id
WHERE c.company_id = sqlc.arg('company_id')
  AND c.status = 'active'
  AND c.probation_end_date IS NOT NULL
  AND c.probation_end_date <= sqlc.arg('horizon')
ORDER BY c.probation_end_date;

-- An employee cannot be deleted, but a draft contract can be removed before it is
-- issued. The status guard is what makes this safe without a service round trip.
-- name: DeleteDraftContract :exec
DELETE FROM employment_contracts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- Contract numbers are unique per company through an index; this is the pre-check
-- that turns a duplicate into a sentence rather than an error code.
-- name: CountContractsNamedNumber :one
SELECT COUNT(*) AS total FROM employment_contracts
WHERE company_id = sqlc.arg('company_id') AND contract_number = sqlc.arg('contract_number');

-- A Phase 2 document is attached to a contract by its public_id and nothing else,
-- because Phase 2 deliberately made document identity a UUID rather than a row the
-- HR tables can hold a foreign key to. This proves the document is in this company
-- and not soft-deleted; reading it still goes through the document endpoints, which
-- are what enforce doc 9's confidentiality rules. A certification or a training
-- certificate attaches the same way, so this one statement serves them all.
-- name: GetHRDocumentRef :one
SELECT d.id, d.public_id, d.title, d.confidentiality
FROM documents d
WHERE d.company_id = sqlc.arg('company_id') AND d.public_id = sqlc.arg('public_id')
  AND d.deleted_at IS NULL;

-- When an employee leaves, the contracts that were still open have to stop being
-- open: the pay roster is built from active setups and an active setup belongs to a
-- contract, so a contract left 'active' under a terminated person is a row nobody
-- will ever correct. The status and the reason are the ones section 5.4 names, and
-- the date is the employee's termination date rather than today, so a back-dated
-- exit does not leave a contract apparently running for a week afterwards.
-- name: TerminateEmployeeContracts :exec
UPDATE employment_contracts
SET status = 'terminated',
    termination_date = sqlc.arg('termination_date'),
    termination_reason = sqlc.arg('termination_reason'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND status IN ('draft','active');
