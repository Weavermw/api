-- Phase 3 employee records (doc 5.3, 11, 12).
--
-- Two rules shape these queries. The first is section 12: a directory must never
-- carry pay fields, and the national ID only leaves the database through
-- GetEmployeeSensitive, which the handler reaches for only when the caller holds
-- hr.employees.view_sensitive. The second is retention: an employee is never
-- deleted, only terminated, so the queries below have no DELETE at all and every
-- read tolerates a terminated row because payroll history has to keep resolving to
-- the person it was calculated for.

-- name: ListEmployees :many
SELECT e.id, e.public_id, e.employee_number,
       e.first_name, e.middle_name, e.last_name, e.preferred_name,
       e.gender, e.phone, e.email, e.worker_type, e.status,
       e.hire_date, e.termination_date,
       e.national_id_last4,
       -- Public ids and not the numeric keys the columns hold: a response that
       -- leaks a company-internal id invites a client to send it back as if it were
       -- an identity, and every other endpoint in this API speaks UUIDs.
       dept.public_id AS department_public_id, dept.code AS department_code, dept.name AS department_name,
       pos.public_id AS position_public_id, pos.code AS position_code, pos.title AS position_title,
       lm.public_id AS manager_public_id,
       CONCAT_WS(' ', lm.first_name, lm.last_name) AS manager_name
FROM employees e
LEFT JOIN departments dept ON dept.company_id = e.company_id AND dept.id = e.department_id
LEFT JOIN job_positions pos ON pos.company_id = e.company_id AND pos.id = e.position_id
LEFT JOIN employees lm ON lm.company_id = e.company_id AND lm.id = e.line_manager_id
WHERE e.company_id = sqlc.arg('company_id')
  AND e.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR e.status = sqlc.narg('status'))
  AND (sqlc.narg('worker_type') IS NULL OR e.worker_type = sqlc.narg('worker_type'))
  AND (sqlc.narg('department_id') IS NULL OR e.department_id = sqlc.narg('department_id'))
  AND (sqlc.narg('position_id') IS NULL OR e.position_id = sqlc.narg('position_id'))
  AND (sqlc.narg('line_manager_id') IS NULL OR e.line_manager_id = sqlc.narg('line_manager_id'))
  AND (sqlc.narg('search') IS NULL
       OR e.first_name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR e.last_name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR e.employee_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR e.phone LIKE CONCAT('%', sqlc.narg('search'), '%'))
ORDER BY e.last_name, e.first_name
LIMIT ? OFFSET ?;

-- name: CountEmployees :one
SELECT COUNT(*) AS total
FROM employees e
WHERE e.company_id = sqlc.arg('company_id')
  AND e.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR e.status = sqlc.narg('status'))
  AND (sqlc.narg('worker_type') IS NULL OR e.worker_type = sqlc.narg('worker_type'))
  AND (sqlc.narg('department_id') IS NULL OR e.department_id = sqlc.narg('department_id'))
  AND (sqlc.narg('position_id') IS NULL OR e.position_id = sqlc.narg('position_id'))
  AND (sqlc.narg('line_manager_id') IS NULL OR e.line_manager_id = sqlc.narg('line_manager_id'))
  AND (sqlc.narg('search') IS NULL
       OR e.first_name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR e.last_name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR e.employee_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR e.phone LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- The profile, minus the encrypted identity fields. Everything a person needs to
-- do the job, and nothing that would matter to somebody browsing a list.
-- name: GetEmployee :one
SELECT e.id, e.public_id, e.employee_number,
       e.first_name, e.middle_name, e.last_name, e.preferred_name,
       e.gender, e.date_of_birth, e.marital_status, e.nationality,
       e.national_id_last4, e.passport_number, e.tpin,
       e.phone, e.alt_phone, e.email,
       e.address_line, e.city, e.district, e.region,
       e.photo_file_id, e.user_id,
       -- Public ids again, as in ListEmployees: the numeric keys stay inside the
       -- database and the API only ever speaks UUIDs.
       dept.public_id AS department_public_id, dept.code AS department_code, dept.name AS department_name,
       pos.public_id AS position_public_id, pos.code AS position_code, pos.title AS position_title,
       lm.public_id AS manager_public_id,
       CONCAT_WS(' ', lm.first_name, lm.last_name) AS manager_name,
       e.worker_type, e.status, e.hire_date, e.termination_date, e.termination_reason,
       e.payment_method, e.mobile_operator, e.mobile_account_name, e.mobile_phone,
       e.bank_name, e.bank_account_name, e.bank_account_number,
       e.notes, e.created_at, e.updated_at,
       uu.email AS linked_user_email, uu.public_id AS user_public_id
FROM employees e
LEFT JOIN departments dept ON dept.company_id = e.company_id AND dept.id = e.department_id
LEFT JOIN job_positions pos ON pos.company_id = e.company_id AND pos.id = e.position_id
LEFT JOIN employees lm ON lm.company_id = e.company_id AND lm.id = e.line_manager_id
LEFT JOIN users uu ON uu.id = e.user_id
WHERE e.company_id = sqlc.arg('company_id') AND e.public_id = sqlc.arg('public_id')
  AND e.deleted_at IS NULL;

-- name: GetEmployeeByID :one
SELECT * FROM employees
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- The stored row addressed the way the rest of the API addresses an employee, which
-- is what a PATCH needs: merge onto what is on file, then write the whole record.
-- GetEmployeeByID is the same row by the internal key, and the two exist side by side
-- because the handler resolves the public id once and then works numerically.
-- name: GetEmployeeRecordByPublicID :one
SELECT * FROM employees
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id')
  AND deleted_at IS NULL;

-- The sensitive half (doc 12). Kept in its own statement so that "somebody read a
-- national ID" is a single call in the code, which is what makes the audit entry in
-- section 12 impossible to forget and easy to find later.
-- name: GetEmployeeSensitive :one
SELECT id, employee_number, first_name, last_name, national_id_enc, national_id_hash
FROM employees
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- An employee who is not deleted but has no row here is a bug, not a 404, so the
-- lookup is by internal id and the caller is expected to have resolved the scope
-- first. Self-service uses it: users.id is on the row, and the query below is the
-- only way a signed-in worker is mapped to their own record.
-- name: GetEmployeeByUserID :one
SELECT * FROM employees
WHERE company_id = sqlc.arg('company_id') AND user_id = sqlc.arg('user_id')
  AND deleted_at IS NULL
ORDER BY hire_date DESC
LIMIT 1;

-- name: InsertEmployee :execresult
INSERT INTO employees (
  public_id, company_id, employee_number,
  first_name, middle_name, last_name, preferred_name,
  gender, date_of_birth, marital_status, nationality,
  national_id_enc, national_id_hash, national_id_last4,
  passport_number, tpin, phone, alt_phone, email,
  address_line, city, district, region, photo_file_id,
  user_id, line_manager_id, department_id, position_id,
  worker_type, status, hire_date, notes,
  payment_method, mobile_operator, mobile_account_name, mobile_phone,
  bank_name, bank_account_name, bank_account_number,
  created_by_user_id)
VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('employee_number'),
  sqlc.arg('first_name'), sqlc.narg('middle_name'), sqlc.arg('last_name'), sqlc.narg('preferred_name'),
  sqlc.narg('gender'), sqlc.narg('date_of_birth'), sqlc.narg('marital_status'), sqlc.narg('nationality'),
  sqlc.narg('national_id_enc'), sqlc.narg('national_id_hash'), sqlc.narg('national_id_last4'),
  sqlc.narg('passport_number'), sqlc.narg('tpin'), sqlc.narg('phone'), sqlc.narg('alt_phone'), sqlc.narg('email'),
  sqlc.narg('address_line'), sqlc.narg('city'), sqlc.narg('district'), sqlc.narg('region'), sqlc.narg('photo_file_id'),
  sqlc.narg('user_id'), sqlc.narg('line_manager_id'), sqlc.narg('department_id'), sqlc.narg('position_id'),
  sqlc.arg('worker_type'), sqlc.arg('status'), sqlc.arg('hire_date'), sqlc.narg('notes'),
  sqlc.narg('payment_method'), sqlc.narg('mobile_operator'), sqlc.narg('mobile_account_name'),
  sqlc.narg('mobile_phone'), sqlc.narg('bank_name'), sqlc.narg('bank_account_name'),
  sqlc.narg('bank_account_number'), sqlc.narg('created_by_user_id'));

-- A whole-row write, merged in Go from the loaded record and the PATCH body. This
-- is deliberate rather than a set of per-column UPDATEs: an employee edit touches
-- identity fields whose ciphertext, hash and last-4 forms must change together, and
-- three separate half-updates is how a record ends up showing one person's last
-- four digits against another person's ciphertext.
-- name: UpdateEmployee :exec
UPDATE employees
SET first_name = sqlc.arg('first_name'),
    middle_name = sqlc.narg('middle_name'),
    last_name = sqlc.arg('last_name'),
    preferred_name = sqlc.narg('preferred_name'),
    gender = sqlc.narg('gender'),
    date_of_birth = sqlc.narg('date_of_birth'),
    marital_status = sqlc.narg('marital_status'),
    nationality = sqlc.narg('nationality'),
    national_id_enc = sqlc.narg('national_id_enc'),
    national_id_hash = sqlc.narg('national_id_hash'),
    national_id_last4 = sqlc.narg('national_id_last4'),
    passport_number = sqlc.narg('passport_number'),
    tpin = sqlc.narg('tpin'),
    phone = sqlc.narg('phone'),
    alt_phone = sqlc.narg('alt_phone'),
    email = sqlc.narg('email'),
    address_line = sqlc.narg('address_line'),
    city = sqlc.narg('city'),
    district = sqlc.narg('district'),
    region = sqlc.narg('region'),
    photo_file_id = sqlc.narg('photo_file_id'),
    user_id = sqlc.narg('user_id'),
    line_manager_id = sqlc.narg('line_manager_id'),
    department_id = sqlc.narg('department_id'),
    position_id = sqlc.narg('position_id'),
    worker_type = sqlc.arg('worker_type'),
    payment_method = sqlc.narg('payment_method'),
    mobile_operator = sqlc.narg('mobile_operator'),
    mobile_account_name = sqlc.narg('mobile_account_name'),
    mobile_phone = sqlc.narg('mobile_phone'),
    bank_name = sqlc.narg('bank_name'),
    bank_account_name = sqlc.narg('bank_account_name'),
    bank_account_number = sqlc.narg('bank_account_number'),
    notes = sqlc.narg('notes'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Termination writes the date and reason and moves the status in the same
-- statement. The columns are separate from the UPDATE above on purpose: a PATCH
-- body must never be able to set a termination date without ending the employment,
-- and section 12 requires an audit entry for the transition, which a dedicated
-- statement makes easy to attach.
-- name: TerminateEmployee :exec
UPDATE employees
SET status = 'terminated',
    termination_date = sqlc.arg('termination_date'),
    termination_reason = sqlc.arg('termination_reason'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- Rehiring the same person is a reactivate, not a new employee: the employee
-- number and the pay history have to stay attached to the same record.
-- name: ReactivateEmployee :exec
UPDATE employees
SET status = 'active',
    termination_date = NULL,
    termination_reason = NULL,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- Duplicate detection (doc 5.3). The unique index on (company_id, national_id_hash)
-- is the authority; this pre-check exists to name the employee that is already on
-- the system, which a duplicate-key error cannot do.
-- name: GetEmployeeByNationalIDHash :one
SELECT id, public_id, employee_number, first_name, last_name, status
FROM employees
WHERE company_id = sqlc.arg('company_id') AND national_id_hash = sqlc.arg('national_id_hash')
  AND deleted_at IS NULL;

-- name: CountEmployeesByDepartment :one
SELECT COUNT(*) AS total FROM employees
WHERE company_id = sqlc.arg('company_id') AND department_id = sqlc.narg('department_id')
  AND deleted_at IS NULL;

-- name: CountEmployeesByPosition :one
SELECT COUNT(*) AS total FROM employees
WHERE company_id = sqlc.arg('company_id') AND position_id = sqlc.narg('position_id')
  AND deleted_at IS NULL;

-- name: CountEmployeesUnderManager :one
SELECT COUNT(*) AS total FROM employees
WHERE company_id = sqlc.arg('company_id') AND line_manager_id = sqlc.narg('line_manager_id')
  AND deleted_at IS NULL;

-- The plan ceiling (doc 5.7 / plans.max_employees). Terminated staff still count:
-- the limit is about how many records a company holds, and a terminated employee
-- stays on file for the three years section 12 requires.
-- name: CountActiveCompanyEmployees :one
SELECT COUNT(*) AS total FROM employees
WHERE company_id = sqlc.arg('company_id') AND deleted_at IS NULL;

-- A user may be linked to at most one employee record per company, or self-service
-- would have no single answer for "who am I". MySQL cannot express that as a unique
-- index over a nullable column, so the service checks it before linking.
-- name: CountEmployeesByUser :one
SELECT COUNT(*) AS total FROM employees
WHERE company_id = sqlc.arg('company_id') AND user_id = sqlc.narg('user_id');

-- Headcount grouped for the directory's filter bar and the reports in doc 11. The
-- status column is indexed first because a company's terminated population grows
-- forever and an active-only count is the common question.
-- name: CountEmployeesByStatus :many
SELECT status, COUNT(*) AS total
FROM employees
WHERE company_id = sqlc.arg('company_id') AND deleted_at IS NULL
GROUP BY status;
