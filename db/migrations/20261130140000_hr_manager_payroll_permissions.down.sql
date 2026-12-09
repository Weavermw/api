DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND p.code IN ('hr.payroll.view', 'hr.payroll.run', 'hr.payroll.approve', 'hr.payroll.pay');
