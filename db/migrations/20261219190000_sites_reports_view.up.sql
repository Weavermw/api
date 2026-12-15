-- Viewing the company-wide site reports register is a reviewer privilege, not
-- a site-operations one: the site clerk files reports but does not need the
-- Reports module. Grant sites.reports.view to oversight roles only.
INSERT INTO permissions (code, module, description)
SELECT 'sites.reports.view', 'sites', 'View submitted site reports across projects'
WHERE NOT EXISTS (SELECT 1 FROM permissions WHERE code = 'sites.reports.view');

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'sites.reports.view'
WHERE r.code IN ('owner', 'admin', 'project_manager', 'site_engineer', 'quantity_surveyor', 'viewer')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);
