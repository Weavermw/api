DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module IN ('hr', 'self');

DELETE FROM permissions WHERE module IN ('hr', 'self');

-- Only the two roles this file created, and only while no member holds them.
DELETE FROM roles
WHERE code IN ('payroll_officer', 'employee')
  AND is_system = 1
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT role_id, company_id FROM company_members WHERE status <> 'removed') AS m
      WHERE m.company_id = roles.company_id AND m.role_id = roles.id
    );
