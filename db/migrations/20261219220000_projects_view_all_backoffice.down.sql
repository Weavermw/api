DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id AND p.code = 'projects.view_all'
WHERE r.code IN ('hr_manager', 'payroll_officer', 'procurement', 'site_engineer', 'storekeeper', 'viewer')
  AND EXISTS (
    SELECT 1 FROM role_permissions rp2
    JOIN permissions pv ON pv.id = rp2.permission_id AND pv.code = 'projects.view'
    WHERE rp2.role_id = r.id);
