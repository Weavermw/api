-- +goose Up
-- Grant the HR manager role the payroll run permissions so the Payroll tab is
-- visible and usable for that role. Approve/pay segregation is still enforced
-- at runtime: the calculator cannot approve or pay their own run.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'hr.payroll.view', 'hr.payroll.run', 'hr.payroll.approve', 'hr.payroll.pay')
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND p.code IN ('hr.payroll.view', 'hr.payroll.run', 'hr.payroll.approve', 'hr.payroll.pay');
