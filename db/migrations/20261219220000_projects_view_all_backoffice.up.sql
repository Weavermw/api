-- projects.view alone only lists projects the member belongs to, so
-- back-office roles (procurement, HR, site engineer, storekeeper, viewer)
-- saw an empty Projects module. Grant projects.view_all to every role that
-- holds projects.view, except employee - general staff stay member-scoped.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN role_permissions rp ON rp.role_id = r.id
JOIN permissions pv ON pv.id = rp.permission_id AND pv.code = 'projects.view'
JOIN permissions p ON p.code = 'projects.view_all'
WHERE r.code <> 'employee'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions existing
    WHERE existing.role_id = r.id AND existing.permission_id = p.id);
