DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.code = 'sites.reports.view';
DELETE FROM permissions WHERE code = 'sites.reports.view';
