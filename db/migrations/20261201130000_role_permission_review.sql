-- +goose Up
-- Construction-management permission review. Add-only: existing grants,
-- including owner customisations made through the role editor, are preserved.
--
-- employee: site workers read site documents.
-- viewer: read-only catalogue across the modules a stakeholder reviews.
-- storekeeper: supplier visibility, documents, stock reports, and site-store
--   writes (site-store mutations require sites.reports.create).
-- quantity_surveyor: cross-project visibility for valuations, tender review.
-- payroll_officer: sensitive employee data needed to run payroll.

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('documents.view', 'documents.download')
WHERE r.code = 'employee'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('catalog.view', 'clients.view', 'suppliers.view', 'tenders.view', 'procurement.view')
WHERE r.code = 'viewer'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('suppliers.view', 'documents.view', 'documents.download', 'inventory.reports', 'sites.reports.create')
WHERE r.code = 'storekeeper'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('projects.view_all', 'tenders.view', 'suppliers.view')
WHERE r.code = 'quantity_surveyor'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'hr.employees.view_sensitive'
WHERE r.code = 'payroll_officer'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE (r.code = 'employee' AND p.code IN ('documents.view', 'documents.download'))
   OR (r.code = 'viewer' AND p.code IN ('catalog.view', 'clients.view', 'suppliers.view', 'tenders.view', 'procurement.view'))
   OR (r.code = 'storekeeper' AND p.code IN ('suppliers.view', 'documents.view', 'documents.download', 'inventory.reports', 'sites.reports.create'))
   OR (r.code = 'quantity_surveyor' AND p.code IN ('projects.view_all', 'tenders.view', 'suppliers.view'))
   OR (r.code = 'payroll_officer' AND p.code = 'hr.employees.view_sensitive');
