DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE (r.code = 'employee' AND p.code IN ('projects.view', 'sites.view', 'sites.reports.create'))
   OR (r.code = 'storekeeper' AND p.code IN ('self.profile.view', 'self.leave.request', 'self.payslips.view'))
   OR (r.code = 'project_manager' AND p.code = 'projects.view_all');
