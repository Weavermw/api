DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE (r.code = 'employee' AND p.code IN ('documents.view', 'documents.download'))
   OR (r.code = 'viewer' AND p.code IN ('catalog.view', 'clients.view', 'suppliers.view', 'tenders.view', 'procurement.view'))
   OR (r.code = 'storekeeper' AND p.code IN ('suppliers.view', 'documents.view', 'documents.download', 'inventory.reports', 'sites.reports.create'))
   OR (r.code = 'quantity_surveyor' AND p.code IN ('projects.view_all', 'tenders.view', 'suppliers.view'))
   OR (r.code = 'payroll_officer' AND p.code = 'hr.employees.view_sensitive');
