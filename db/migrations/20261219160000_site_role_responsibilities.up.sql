-- Align default role responsibilities with how sites actually run:
--  * site_clerk runs the site office: it raises requests AND keeps the site's
--    attendance register and store, so it needs the manage grants, not just
--    self-service punches.
--  * storekeeper picks items from the catalog in the site store, so it needs
--    catalog.view to populate the item dropdown.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'sites.attendance.view', 'sites.attendance.manage', 'sites.store.manage')
WHERE r.code = 'site_clerk'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'catalog.view'
WHERE r.code = 'storekeeper'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id);
