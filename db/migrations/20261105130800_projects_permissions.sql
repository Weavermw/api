-- +goose Up
-- (doc 12 / 0036): the permission catalogue for clients, suppliers,
-- projects, catalog, BOQ and procurement, plus the default role matrix.
--
-- Like every earlier catalogue: codes are seeded, never created by tenants.
-- Grants are written against is_system = 1 so one statement serves the global
-- catalogue rows and every company's clones; custom roles start with none of
-- the new permissions until an admin ticks them.

INSERT INTO permissions (code, module, description) VALUES
  ('clients.view',            'clients',     'See clients'),
  ('clients.manage',          'clients',     'Create and edit clients'),
  ('suppliers.view',          'suppliers',   'See suppliers'),
  ('suppliers.manage',        'suppliers',   'Create and edit suppliers'),
  ('suppliers.approve',       'suppliers',   'Approve, suspend or blacklist suppliers'),
  ('suppliers.view_bank',     'suppliers',   'See supplier payment account details'),
  ('projects.view',           'projects',    'See projects the user is a member of'),
  ('projects.view_all',       'projects',    'See every project in the company'),
  ('projects.create',         'projects',    'Create projects'),
  ('projects.update',         'projects',    'Edit projects, sites and phases'),
  ('projects.manage_members', 'projects',    'Assign people to projects'),
  ('catalog.view',            'catalog',     'See catalog items, categories and units'),
  ('catalog.manage',          'catalog',     'Edit catalog items, categories and units'),
  ('boq.view',                'boq',         'See BOQ structure and quantities'),
  ('boq.view_rates',          'boq',         'See rates, amounts and cost build-ups'),
  ('boq.edit',                'boq',         'Create BOQs, edit drafts, import, create revisions'),
  ('boq.approve',             'boq',         'Approve BOQ revisions'),
  ('mr.create',               'mr',          'Raise material requests'),
  ('mr.approve',              'mr',          'Approve material requests'),
  ('pr.create',               'pr',          'Raise purchase requisitions'),
  ('pr.approve',              'pr',          'Approve purchase requisitions'),
  ('rfq.manage',              'rfq',         'Create RFQs, record and compare quotations'),
  ('rfq.award',               'rfq',         'Award RFQs'),
  ('po.create',               'po',          'Draft and amend purchase orders'),
  ('po.approve',              'po',          'Approve purchase orders'),
  ('po.issue',                'po',          'Issue, close or cancel purchase orders'),
  ('grn.manage',              'grn',         'Receive and post goods, create returns'),
  ('invoice.capture',         'invoice',     'Capture supplier invoices'),
  ('invoice.approve',         'invoice',     'Approve supplier invoices'),
  ('procurement.view',        'procurement', 'See procurement documents of accessible projects'),
  ('procurement.reports',     'procurement', 'Procurement and BOQ-versus-actual reports'),
  ('procurement.settings',    'procurement', 'Policy rules, approval rules, numbering, tolerances');

-- Owner: everything has to offer.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.module IN
  ('clients','suppliers','projects','catalog','boq','mr','pr','rfq','po','grn','invoice','procurement')
WHERE r.is_system = 1 AND r.code = 'owner'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Admin: everything except the four money-decision permissions, so approval of
-- spend stays with Owner, Project Manager or Accountant (doc 12).
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.module IN
  ('clients','suppliers','projects','catalog','boq','mr','pr','rfq','po','grn','invoice','procurement')
  AND p.code NOT IN ('boq.approve', 'po.approve', 'invoice.approve', 'suppliers.approve')
WHERE r.is_system = 1 AND r.code = 'admin'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Project Manager.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'clients.view', 'suppliers.view',
  'projects.view', 'projects.create', 'projects.update', 'projects.manage_members',
  'catalog.view',
  'boq.view', 'boq.view_rates', 'boq.edit', 'boq.approve',
  'mr.create', 'mr.approve', 'pr.approve', 'po.approve',
  'procurement.view', 'procurement.reports')
WHERE r.is_system = 1 AND r.code = 'project_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Site Engineer: raises requests, sees quantities but never rates.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'projects.view', 'catalog.view', 'boq.view', 'mr.create', 'procurement.view')
WHERE r.is_system = 1 AND r.code = 'site_engineer'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Quantity Surveyor.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'clients.view', 'projects.view',
  'catalog.view', 'catalog.manage',
  'boq.view', 'boq.view_rates', 'boq.edit',
  'mr.create', 'procurement.view', 'procurement.reports')
WHERE r.is_system = 1 AND r.code = 'quantity_surveyor'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Procurement.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'suppliers.view', 'suppliers.manage', 'projects.view',
  'catalog.view', 'catalog.manage', 'boq.view',
  'pr.create', 'rfq.manage', 'rfq.award',
  'po.create', 'po.issue',
  'procurement.view', 'procurement.reports')
WHERE r.is_system = 1 AND r.code = 'procurement'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Storekeeper (new role): receives goods, no rates, no buying decisions.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'projects.view', 'catalog.view', 'boq.view', 'grn.manage', 'procurement.view')
WHERE r.is_system = 1 AND r.code = 'storekeeper'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Accountant: the only role besides owner and project manager that approves
-- money; sees every project but creates none.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'suppliers.view', 'suppliers.view_bank',
  'projects.view_all',
  'boq.view', 'boq.view_rates',
  'po.approve', 'invoice.capture', 'invoice.approve',
  'procurement.view', 'procurement.reports')
WHERE r.is_system = 1 AND r.code = 'accountant'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- HR roles need the plain project list to hang assignments on.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'projects.view'
WHERE r.is_system = 1 AND r.code IN ('hr_manager', 'payroll_officer')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Viewer: structure and quantities, never rates.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('projects.view', 'boq.view')
WHERE r.is_system = 1 AND r.code = 'viewer'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module IN ('clients','suppliers','projects','catalog','boq','mr','pr','rfq','po','grn','invoice','procurement');

DELETE FROM permissions WHERE module IN
  ('clients','suppliers','projects','catalog','boq','mr','pr','rfq','po','grn','invoice','procurement');
