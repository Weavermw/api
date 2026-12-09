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
