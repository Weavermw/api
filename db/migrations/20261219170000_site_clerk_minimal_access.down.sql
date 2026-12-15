INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'catalog.view', 'documents.view', 'inventory.view', 'projects.view',
  'self.leave.request', 'self.payslips.view', 'self.profile.view')
WHERE r.code = 'site_clerk'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);
