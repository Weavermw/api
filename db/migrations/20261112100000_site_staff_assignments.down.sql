DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id=rp.permission_id
WHERE p.code = 'sites.staff.manage';
DELETE FROM permissions WHERE code = 'sites.staff.manage';
DROP TABLE IF EXISTS site_staff_assignments;
