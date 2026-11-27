-- +goose Up
-- Phase 3 (doc 10, 15 / 0020): the HR permission catalogue, the three new system
-- roles, and the role matrix.
--
-- The Phase 1 draft in init.sql seeded fourteen hr.* codes with a shape this module
-- does not use (hr.salaries.view, hr.departments.manage, hr.employees.delete,
-- hr.attendance.manage). The abandoned migration then inserted a partial copy of the
-- Phase 3 list on top of them, which collided with the codes init.sql had already
-- created and left grants pointing at a mix of both. The schema-reset migration wipes
-- module hr and module self, grants included, so this file is the only authority for
-- what an HR permission means. Codes are seeded, never created by a tenant, exactly
-- like the Phase 1 and Phase 2 catalogues.

INSERT INTO permissions (code, module, description) VALUES
  ('hr.employees.view',          'hr',   'See employee directory (name, position, department, phone, status)'),
  ('hr.employees.create',        'hr',   'Add employees'),
  ('hr.employees.update',        'hr',   'Edit employee details'),
  ('hr.employees.terminate',     'hr',   'Terminate or reactivate employees'),
  ('hr.employees.view_sensitive','hr',   'See national ID, payment accounts, medical and disciplinary data'),
  ('hr.contracts.manage',        'hr',   'Create and edit contracts'),
  ('hr.pay.view',                'hr',   'See pay setups and rates'),
  ('hr.pay.manage',              'hr',   'Create pay setups and components'),
  ('hr.pay.approve',             'hr',   'Approve pay changes'),
  ('hr.attendance.view',         'hr',   'See attendance'),
  ('hr.attendance.record',       'hr',   'Record attendance and overtime'),
  ('hr.attendance.approve',      'hr',   'Approve attendance and overtime'),
  ('hr.piecework.record',        'hr',   'Record piecework and task output'),
  ('hr.piecework.approve',       'hr',   'Approve piecework and task payments'),
  ('hr.leave.view',              'hr',   'See leave requests and balances'),
  ('hr.leave.approve',           'hr',   'Approve leave of direct reports'),
  ('hr.leave.approve_any',       'hr',   'Approve leave of anyone'),
  ('hr.leave.adjust',            'hr',   'Make manual leave balance adjustments'),
  ('hr.loans.manage',            'hr',   'Create and approve loans and advances'),
  ('hr.payroll.view',            'hr',   'See payroll runs and payslips'),
  ('hr.payroll.run',             'hr',   'Create and calculate payroll runs'),
  ('hr.payroll.approve',         'hr',   'Approve payroll'),
  ('hr.payroll.pay',             'hr',   'Export payment files, mark paid, record remittances'),
  ('hr.disciplinary.manage',     'hr',   'Record and view disciplinary cases'),
  ('hr.reports.view',            'hr',   'HR and payroll reports'),
  ('hr.settings.manage',         'hr',   'Departments, positions, pay groups, leave types, HR settings'),
  ('self.profile.view',          'self', 'See own profile and attendance'),
  ('self.leave.request',         'self', 'Request own leave and see own balance'),
  ('self.payslips.view',         'self', 'See own payslips');

-- Two roles the Phase 1 catalogue never had. payroll_officer computes runs and cannot
-- approve or pay them; employee is the self-service role that every linked user gets,
-- holding nothing but the three self.* codes plus the Phase 1 baseline.
--
-- Global catalogue rows first (company_id IS NULL, is_system = 1). The clones for
-- existing tenants are made below, because company_members can only point at a role
-- that belongs to the company.
INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), NULL, NULL, seed.code, seed.name, seed.description, 1, NOW(6), NOW(6)
FROM (
                    SELECT 'payroll_officer' AS code, 'Payroll Officer' AS name, 'Calculates and reviews payroll runs; cannot approve or pay them' AS description
  UNION ALL SELECT 'employee'        , 'Employee'      , 'Self-service: own profile, own leave requests, own payslips'
) AS seed
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT id, code FROM roles WHERE company_id IS NULL) AS held
    WHERE held.code = seed.code
  );

-- 1. Clone the new roles for every live company, matching the pattern in
--    20261101100000. A clone is only inserted when the company does not already carry
--    the code, so running this twice is harmless.
INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, s.id, s.code, s.name, s.description, 1, NOW(6), NOW(6)
FROM companies c
JOIN (
    SELECT id, code, name, description
    FROM roles
    WHERE company_id IS NULL
      AND code IN ('hr_manager', 'payroll_officer', 'employee')
) AS s ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id, code FROM roles WHERE company_id IS NOT NULL) AS held
      WHERE held.company_id = c.id AND held.code = s.code
    );

-- The grants below are written against is_system = 1, which is both the catalogue rows
-- and every company's clones, so one statement serves new and existing tenants. Custom
-- roles are deliberately excluded: they start with no HR permission until an admin
-- ticks one (same rule as the Phase 2 documents module).

-- Owner takes the whole module, as it takes everything else.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.module IN ('hr', 'self')
WHERE r.is_system = 1 AND r.code = 'owner'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- The three self-service codes belong to every system role: an HR manager, a payroll
-- officer and a project manager are all employees with their own leave and payslips.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.module = 'self'
WHERE r.is_system = 1
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Admin: everything except the three money-decision permissions. Separation of duties
-- is the point - the role that can add an employee must not also be able to approve the
-- pays that leave the bank.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.module = 'hr'
  AND p.code NOT IN ('hr.pay.approve', 'hr.payroll.approve', 'hr.payroll.pay')
WHERE r.is_system = 1 AND r.code = 'admin'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- HR Manager: the people side of the module, including sensitive data and settings, but
-- no payroll execution and no pay approval.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'hr.employees.view', 'hr.employees.create', 'hr.employees.update',
  'hr.employees.terminate', 'hr.employees.view_sensitive',
  'hr.contracts.manage',
  'hr.pay.view', 'hr.pay.manage',
  'hr.attendance.view', 'hr.attendance.record', 'hr.attendance.approve',
  'hr.piecework.record', 'hr.piecework.approve',
  'hr.leave.view', 'hr.leave.approve', 'hr.leave.approve_any', 'hr.leave.adjust',
  'hr.disciplinary.manage',
  'hr.reports.view', 'hr.settings.manage')
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Payroll Officer: calculates and reviews, and handles loans. Cannot approve a pay
-- change, approve a run, or release a payment.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'hr.employees.view',
  'hr.pay.view',
  'hr.attendance.view',
  'hr.leave.view',
  'hr.loans.manage',
  'hr.payroll.view', 'hr.payroll.run',
  'hr.reports.view')
WHERE r.is_system = 1 AND r.code = 'payroll_officer'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Accountant: the money end only. Approves pay changes, approves and pays runs, and can
-- see pay and payroll - but cannot add a worker or open a medical file.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'hr.employees.view',
  'hr.pay.view', 'hr.pay.approve',
  'hr.loans.manage',
  'hr.payroll.view', 'hr.payroll.approve', 'hr.payroll.pay',
  'hr.reports.view')
WHERE r.is_system = 1 AND r.code = 'accountant'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Project Manager: attendance and leave of the team, approvals of site work.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'hr.employees.view',
  'hr.attendance.view', 'hr.attendance.approve',
  'hr.piecework.record', 'hr.piecework.approve',
  'hr.leave.view', 'hr.leave.approve')
WHERE r.is_system = 1 AND r.code = 'project_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Site Engineer: records who turned up and what they laid, and approves the leave of
-- their own crews. No approvals of anything that sets a rate.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN (
  'hr.employees.view',
  'hr.attendance.view', 'hr.attendance.record',
  'hr.piecework.record',
  'hr.leave.view', 'hr.leave.approve')
WHERE r.is_system = 1 AND r.code = 'site_engineer'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Employee: nothing but self-service, and it is the self.* grants above that give it.
-- The Phase 1 baseline is what lets a signed-in worker open the app at all (doc 10:
-- company.view must also be granted to the three new roles).
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'company.view'
WHERE r.is_system = 1 AND r.code IN ('hr_manager', 'payroll_officer', 'employee')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Doc 5.9: a scanned contract, a national ID copy and a disciplinary file are filed as
-- restricted documents, so the HR manager needs documents.view_restricted or the whole
-- staff folder is invisible to the role that owns it.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'documents.view_restricted'
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- +goose Down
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
