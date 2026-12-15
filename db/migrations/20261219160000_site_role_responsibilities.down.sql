DELETE rp
FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE (r.code = 'site_clerk' AND p.code IN (
    'sites.attendance.view', 'sites.attendance.manage', 'sites.store.manage'))
   OR (r.code = 'storekeeper' AND p.code = 'catalog.view');
