-- +goose Up
-- Split site attendance and site-store operations from site report creation.
-- Workers may record only their own attendance; attendance managers can
-- maintain assignments and the register; storekeepers manage stock movements.
INSERT INTO permissions (code, module, description) VALUES
  ('sites.attendance.view',   'sites', 'View site attendance registers and assignments'),
  ('sites.attendance.manage', 'sites', 'Manage site attendance assignments and record punches'),
  ('sites.attendance.self',   'sites', 'Record attendance punches for the caller only'),
  ('sites.store.manage',      'sites', 'Receive and record site-store stock movements');

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'sites.attendance.view', 'sites.attendance.manage', 'sites.store.manage')
WHERE r.is_system = 1 AND r.code IN ('owner', 'admin')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'sites.attendance.view', 'sites.attendance.manage', 'sites.store.manage')
WHERE r.is_system = 1 AND r.code IN ('project_manager', 'site_engineer')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'sites.store.manage'
WHERE r.is_system = 1 AND r.code = 'storekeeper'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'sites.attendance.self'
WHERE r.is_system = 1 AND r.code = 'employee'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Keep the role templates aligned with their responsibilities. The accountant
-- is the payroll approver/payer; the payroll officer prepares runs but does
-- not need national ID, medical or disciplinary records.
DELETE rp
FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE r.is_system = 1 AND (
  (r.code = 'employee' AND p.code = 'sites.reports.create')
  OR (r.code = 'storekeeper' AND p.code = 'sites.reports.create')
  OR (r.code = 'payroll_officer' AND p.code = 'hr.employees.view_sensitive')
  OR (r.code = 'hr_manager' AND p.code IN ('hr.payroll.approve', 'hr.payroll.pay'))
);

-- +goose Down
DELETE rp
FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.code IN (
  'sites.attendance.view', 'sites.attendance.manage',
  'sites.attendance.self', 'sites.store.manage');

DELETE FROM permissions
WHERE code IN (
  'sites.attendance.view', 'sites.attendance.manage',
  'sites.attendance.self', 'sites.store.manage');

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'sites.reports.create'
WHERE r.is_system = 1 AND r.code IN ('employee', 'storekeeper')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'hr.employees.view_sensitive'
WHERE r.is_system = 1 AND r.code = 'payroll_officer'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('hr.payroll.approve', 'hr.payroll.pay')
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);
