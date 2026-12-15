-- Clients live inside the Projects module, so anyone who can see projects
-- should see the client list too. Grant clients.view to every role holding
-- projects.view or projects.view_all (procurement, accountant, HR roles,
-- site_engineer, storekeeper, employee, ...) across system roles and company
-- clones. Site clerk is unaffected - it holds neither projects permission.
INSERT INTO role_permissions (role_id, permission_id)
SELECT DISTINCT r.id, p.id
FROM roles r
JOIN role_permissions rp ON rp.role_id = r.id
JOIN permissions pp ON pp.id = rp.permission_id
  AND pp.code IN ('projects.view', 'projects.view_all')
JOIN permissions p ON p.code = 'clients.view'
WHERE NOT EXISTS (
  SELECT 1 FROM role_permissions existing
  WHERE existing.role_id = r.id AND existing.permission_id = p.id);
