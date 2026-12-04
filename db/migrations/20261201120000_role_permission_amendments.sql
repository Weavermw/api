-- +goose Up
-- Role permission amendments.
--
-- employee: site workers need to see their project/sites and clock in/out
--   (site-attendance writes require sites.reports.create).
-- storekeeper: self-service perms every staff role should hold.
-- project_manager: view_all so PMs see every company project, not only the
--   ones they were explicitly added to.

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('projects.view', 'sites.view', 'sites.reports.create')
WHERE r.code = 'employee'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('self.profile.view', 'self.leave.request', 'self.payslips.view')
WHERE r.code = 'storekeeper'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'projects.view_all'
WHERE r.code = 'project_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE (r.code = 'employee' AND p.code IN ('projects.view', 'sites.view', 'sites.reports.create'))
   OR (r.code = 'storekeeper' AND p.code IN ('self.profile.view', 'self.leave.request', 'self.payslips.view'))
   OR (r.code = 'project_manager' AND p.code = 'projects.view_all');
