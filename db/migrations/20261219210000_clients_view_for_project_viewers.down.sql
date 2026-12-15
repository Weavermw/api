DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id AND p.code = 'clients.view'
JOIN role_permissions projects_rp ON projects_rp.role_id = r.id
JOIN permissions projects_p ON projects_p.id = projects_rp.permission_id
  AND projects_p.code IN ('projects.view', 'projects.view_all')
WHERE r.code NOT IN ('owner', 'admin', 'project_manager', 'quantity_surveyor', 'viewer');
