-- Employee biometric templates enrolled via the Site Weaver mobile app.

-- name: ListEmployeeBiometrics :many
SELECT bt.id, bt.public_id, bt.finger_index, bt.biometric_type,
       bt.template_format, bt.key_version, bt.quality_score,
       bt.created_at, bt.updated_at
FROM employee_biometric_templates bt
JOIN employees e ON e.company_id = bt.company_id AND e.id = bt.employee_id
WHERE bt.company_id = sqlc.arg('company_id')
  AND e.public_id = sqlc.arg('employee_public_id')
  AND bt.deleted_at IS NULL
ORDER BY bt.biometric_type, bt.finger_index;

-- name: CreateEmployeeBiometric :execresult
INSERT INTO employee_biometric_templates (
  public_id, company_id, employee_id, finger_index, biometric_type,
  template_encrypted, template_format, key_version, quality_score
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: DeleteEmployeeBiometric :exec
UPDATE employee_biometric_templates
SET deleted_at = NOW(6)
WHERE company_id = sqlc.arg('company_id')
  AND public_id = sqlc.arg('public_id')
  AND deleted_at IS NULL;

-- name: CountEmployeeBiometrics :one
SELECT COUNT(*) FROM employee_biometric_templates
WHERE company_id = sqlc.arg('company_id')
  AND employee_id = sqlc.arg('employee_id')
  AND deleted_at IS NULL
  AND (sqlc.narg('biometric_type') IS NULL OR biometric_type = sqlc.narg('biometric_type'));

-- Mobile clock-in picker: employees assigned to a site who have at least one
-- enrolled biometric template.
-- name: ListSiteBiometricEmployees :many
SELECT DISTINCT e.id, BIN_TO_UUID(e.public_id) AS employee_public_id,
       e.employee_number,
       TRIM(CONCAT(COALESCE(e.first_name, ''), ' ', COALESCE(e.last_name, ''))) AS employee_name,
       bt.biometric_type
FROM employee_site_assignments esa
JOIN employees e ON e.company_id = esa.company_id AND e.id = esa.employee_id
JOIN employee_biometric_templates bt
  ON bt.company_id = esa.company_id AND bt.employee_id = esa.employee_id
  AND bt.deleted_at IS NULL
WHERE esa.company_id = sqlc.arg('company_id')
  AND esa.project_id = sqlc.arg('project_id')
  AND esa.site_id = sqlc.arg('site_id')
ORDER BY employee_name;
