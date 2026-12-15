-- The site clerk runs the site office day to day, so it also files the site's
-- weekly/monthly reports and tracks milestones - not just requests, attendance
-- and store. site_engineer keeps the same grants as backup.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('sites.reports.create', 'sites.milestones.manage')
WHERE r.code = 'site_clerk'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);
