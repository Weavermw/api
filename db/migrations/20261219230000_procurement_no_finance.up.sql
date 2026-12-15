-- Procurement staff work inside the Procurement module; the Finance module
-- (payables, payments, payroll funding) is not theirs. Drop the stray
-- finance.ap_view grant so the Finance sidebar entry stays hidden.
DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id AND p.code = 'finance.ap_view'
WHERE r.code = 'procurement';
