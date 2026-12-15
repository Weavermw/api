-- RBAC review: construction-site roles.
--
-- site_clerk is a new system role for the person who raises and follows up
-- site requests and keeps the site attendance register - the daily site
-- administrator. Site staff assignments (site_supervisor/site_clerk/
-- site_engineer on a site) are descriptive only; access always comes from
-- company roles, which is why a clerk could not be given request rights
-- without also getting report rights.
--
-- storekeeper becomes a full store administrator: it can already receive,
-- issue, transfer, stocktake and adjust stock but could not create stores,
-- locations or stock settings (inventory.manage_stores) - the "cannot add
-- anything" gap. It also gains cost visibility and approval of its own
-- store adjustments/transfers, matching a head storekeeper's job.
--
-- site_engineer intentionally keeps sites.requests.create: companies without
-- a dedicated clerk still need engineers able to raise requests.

-- 1. System role -------------------------------------------------------------

INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), NULL, NULL, 'site_clerk', 'Site Clerk',
       'Raise and track site requests and keep site attendance', 1, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM roles WHERE company_id IS NULL AND code = 'site_clerk');

-- 2. Permissions for the system role ------------------------------------------

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'sites.view',
  'sites.requests.create',
  'sites.attendance.view',
  'sites.attendance.self',
  'projects.view',
  'catalog.view',
  'inventory.view',
  'documents.view',
  'documents.download',
  'documents.create',
  'self.leave.request',
  'self.payslips.view',
  'self.profile.view'
)
WHERE r.code = 'site_clerk' AND r.company_id IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

-- 3. Clone site_clerk into companies that lack it ------------------------------

INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, s.id, s.code, s.name, s.description, 1, NOW(6), NOW(6)
FROM companies c
JOIN roles s ON s.company_id IS NULL AND s.code = 'site_clerk'
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1 FROM roles held
    WHERE held.company_id = c.id AND held.code = 'site_clerk'
  );

-- 4. Give every site_clerk clone (and the system row) the same grants ----------

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'sites.view',
  'sites.requests.create',
  'sites.attendance.view',
  'sites.attendance.self',
  'projects.view',
  'catalog.view',
  'inventory.view',
  'documents.view',
  'documents.download',
  'documents.create',
  'self.leave.request',
  'self.payslips.view',
  'self.profile.view'
)
WHERE r.code = 'site_clerk'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );

-- 5. Storekeeper: full store administration ------------------------------------
-- Applies to the system role and every company clone. Grants are add-only so
-- permissions an admin granted manually are never removed.

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'inventory.manage_stores',
  'inventory.view_cost',
  'inventory.adjust_approve',
  'inventory.transfer_approve'
)
WHERE r.code = 'storekeeper'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp
    WHERE rp.role_id = r.id AND rp.permission_id = p.id
  );
