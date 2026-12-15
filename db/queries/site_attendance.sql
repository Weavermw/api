-- Site attendance: employee-to-site assignments and the daily clock register.
-- Rows land in attendance_records (the Phase 3 payroll table) with
-- source='register'; the employee/site joins only decorate the read side.

-- name: ListSiteAssignableEmployees :many
SELECT e.id, e.public_id, e.employee_number,
       TRIM(CONCAT(COALESCE(e.first_name, ''), ' ', COALESCE(e.last_name, ''))) AS full_name,
       e.worker_type, e.status
FROM employees e
WHERE e.company_id = sqlc.arg('company_id')
  AND e.deleted_at IS NULL
  AND e.status = 'active'
ORDER BY full_name
LIMIT ? OFFSET ?;

-- name: GetEmployeeForSite :one
SELECT e.id, e.public_id, e.employee_number,
       TRIM(CONCAT(COALESCE(e.first_name, ''), ' ', COALESCE(e.last_name, ''))) AS full_name,
       e.worker_type, e.status
FROM employees e
WHERE e.company_id = sqlc.arg('company_id')
  AND e.public_id = sqlc.arg('public_id')
  AND e.deleted_at IS NULL;

-- name: ListEmployeeSiteAssignments :many
SELECT esa.*, BIN_TO_UUID(e.public_id) AS employee_public_id,
       e.employee_number,
       TRIM(CONCAT(COALESCE(e.first_name, ''), ' ', COALESCE(e.last_name, ''))) AS employee_name,
       BIN_TO_UUID(s.public_id) AS site_public_id, s.name AS site_name
FROM employee_site_assignments esa
JOIN employees e ON e.company_id = esa.company_id AND e.id = esa.employee_id
JOIN project_sites s ON s.company_id = esa.company_id AND s.id = esa.site_id
WHERE esa.company_id = sqlc.arg('company_id')
  AND esa.project_id = sqlc.arg('project_id')
  AND (sqlc.narg('site_id') IS NULL OR esa.site_id = sqlc.narg('site_id'))
  AND (sqlc.arg('scope_user_id') = 0 OR esa.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY employee_name;

-- name: GetEmployeeSiteAssignment :one
SELECT * FROM employee_site_assignments
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateEmployeeSiteAssignment :execresult
INSERT INTO employee_site_assignments (
  public_id, company_id, employee_id, project_id, site_id, role_on_site, assigned_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: DeleteEmployeeSiteAssignment :exec
DELETE FROM employee_site_assignments
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Clock in: one attendance row per employee per day (uq_att_employee_day), so
-- this is an upsert. A repeat clock-in only fills a still-empty clock_in.
-- name: ClockInSiteAttendance :exec
INSERT INTO attendance_records (
  public_id, company_id, employee_id, work_date, status, clock_in,
  project_id, site_id, site_name, source, recorded_by_user_id
) VALUES (?, ?, ?, CURDATE(), 'present', CURTIME(), ?, ?, ?, 'register', ?)
ON DUPLICATE KEY UPDATE
  clock_in = COALESCE(attendance_records.clock_in, VALUES(clock_in)),
  project_id = VALUES(project_id),
  site_id = VALUES(site_id),
  site_name = VALUES(site_name),
  status = IF(attendance_records.status IN ('absent','rest_day'), 'present', attendance_records.status),
  updated_at = NOW(6);

-- name: ClockOutSiteAttendance :exec
UPDATE attendance_records
SET clock_out = CURTIME(),
    hours_worked = CASE
      WHEN clock_in IS NOT NULL AND TIMESTAMPDIFF(SECOND, clock_in, CURTIME()) > 0
      THEN GREATEST(ROUND(TIMESTAMPDIFF(SECOND, clock_in, CURTIME()) / 3600, 2), 0.01)
      ELSE hours_worked END,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id')
  AND employee_id = sqlc.arg('employee_id')
  AND work_date = CURDATE()
  AND clock_out IS NULL;

-- name: GetTodaySiteAttendance :one
SELECT ar.id,
       COALESCE(TIME_FORMAT(ar.clock_in, '%H:%i:%s'), '') AS clock_in,
       COALESCE(TIME_FORMAT(ar.clock_out, '%H:%i:%s'), '') AS clock_out,
       ar.hours_worked, ar.status, ar.site_id
FROM attendance_records ar
WHERE ar.company_id = sqlc.arg('company_id')
  AND ar.employee_id = sqlc.arg('employee_id')
  AND ar.work_date = CURDATE();

-- The register view: one row per employee for a given day, optionally one site.
-- name: ListSiteAttendanceDay :many
SELECT ar.id, ar.work_date, ar.status,
       COALESCE(TIME_FORMAT(ar.clock_in, '%H:%i:%s'), '') AS clock_in,
       COALESCE(TIME_FORMAT(ar.clock_out, '%H:%i:%s'), '') AS clock_out,
       ar.hours_worked, ar.overtime_hours, ar.record_status,
       ar.project_id, ar.site_id, ar.site_name,
       BIN_TO_UUID(e.public_id) AS employee_public_id,
       e.employee_number,
       TRIM(CONCAT(COALESCE(e.first_name, ''), ' ', COALESCE(e.last_name, ''))) AS employee_name,
       BIN_TO_UUID(s.public_id) AS site_public_id, s.name AS site_display_name
FROM attendance_records ar
JOIN employees e ON e.company_id = ar.company_id AND e.id = ar.employee_id
LEFT JOIN project_sites s ON s.company_id = ar.company_id AND s.id = ar.site_id
WHERE ar.company_id = sqlc.arg('company_id')
  AND ar.project_id = sqlc.arg('project_id')
  AND ar.work_date = sqlc.arg('work_date')
  AND (sqlc.narg('site_id') IS NULL OR ar.site_id = sqlc.narg('site_id'))
  AND (ar.site_id IS NULL OR sqlc.arg('scope_user_id') = 0 OR ar.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
  AND ar.source = 'register'
ORDER BY employee_name;

-- HR view: the same register across every project in the company for one day,
-- optionally narrowed to a project or site. Powers the HR site-attendance tab.
-- name: ListHRSiteAttendanceDay :many
SELECT ar.id, ar.work_date, ar.status,
       COALESCE(TIME_FORMAT(ar.clock_in, '%H:%i:%s'), '') AS clock_in,
       COALESCE(TIME_FORMAT(ar.clock_out, '%H:%i:%s'), '') AS clock_out,
       ar.hours_worked, ar.record_status,
       ar.project_id, ar.site_id, ar.site_name,
       BIN_TO_UUID(e.public_id) AS employee_public_id,
       e.employee_number,
       TRIM(CONCAT(COALESCE(e.first_name, ''), ' ', COALESCE(e.last_name, ''))) AS employee_name,
       BIN_TO_UUID(s.public_id) AS site_public_id, s.name AS site_display_name,
       BIN_TO_UUID(p.public_id) AS project_public_id, p.name AS project_name
FROM attendance_records ar
JOIN employees e ON e.company_id = ar.company_id AND e.id = ar.employee_id
LEFT JOIN project_sites s ON s.company_id = ar.company_id AND s.id = ar.site_id
LEFT JOIN projects p ON p.company_id = ar.company_id AND p.id = ar.project_id
WHERE ar.company_id = sqlc.arg('company_id')
  AND ar.work_date = sqlc.arg('work_date')
  AND ar.source = 'register'
  AND (sqlc.narg('project_id') IS NULL OR ar.project_id = sqlc.narg('project_id'))
  AND (sqlc.narg('site_id') IS NULL OR ar.site_id = sqlc.narg('site_id'))
ORDER BY p.name, s.name, employee_name;

-- name: UpdateEmployeeSiteAssignmentRole :exec
UPDATE employee_site_assignments
SET role_on_site = ?
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');
