-- sites.attendance.self was originally granted only to the employee role, so
-- owner/admin could not invite or assign the site_clerk role (which includes
-- self-punch) under the "cannot grant more than the inviter holds" rule.
-- Owners and admins are superusers for their company; give them the code too.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'sites.attendance.self'
WHERE r.code IN ('owner', 'admin')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);
