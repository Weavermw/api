DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module = 'tenders';
DELETE FROM permissions WHERE module = 'tenders';
DROP TABLE IF EXISTS tenders;
