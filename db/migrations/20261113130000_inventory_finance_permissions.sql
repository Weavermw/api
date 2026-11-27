-- +goose Up
-- Phase 6 (inventory) and Phase 7 (finance) permission catalogues
-- (phase-6-7 doc sections 4.7 and 5.11). Codes are module.action and are
-- seeded by migrations only, exactly like the Phase 3/4 catalogues.

INSERT INTO permissions (code, module, description) VALUES
  ('inventory.view', 'inventory', 'See stores and stock quantities'),
  ('inventory.view_cost', 'inventory', 'See unit costs and stock values'),
  ('inventory.manage_stores', 'inventory', 'Create and edit stores, locations and item stock settings'),
  ('inventory.receive', 'inventory', 'Confirm receipt of goods into stores'),
  ('inventory.issue', 'inventory', 'Create and post stock issues and returns'),
  ('inventory.issue_approve', 'inventory', 'Approve controlled or high-value issues'),
  ('inventory.transfer', 'inventory', 'Create, send and receive stock transfers'),
  ('inventory.transfer_approve', 'inventory', 'Approve stock transfers'),
  ('inventory.stocktake', 'inventory', 'Plan and record stocktakes'),
  ('inventory.adjust', 'inventory', 'Create stock adjustments'),
  ('inventory.adjust_approve', 'inventory', 'Approve adjustments and stocktake variances'),
  ('inventory.reports', 'inventory', 'Inventory reports'),
  ('equipment.view', 'equipment', 'See the equipment register'),
  ('equipment.manage', 'equipment', 'Manage equipment, assignments and maintenance'),
  ('equipment.log_usage', 'equipment', 'Record equipment usage and fuel'),
  ('tools.checkout', 'tools', 'Check tools out and in'),
  ('finance.view', 'finance', 'See finance dashboards and summaries'),
  ('finance.accounts_manage', 'finance', 'Manage chart of accounts, cost codes, tax codes and posting rules'),
  ('finance.journal_create', 'finance', 'Prepare manual journals'),
  ('finance.journal_approve', 'finance', 'Approve and post journals'),
  ('finance.ap_view', 'finance', 'See payables and supplier ledgers'),
  ('finance.payment_prepare', 'finance', 'Create payment proposals and batches'),
  ('finance.payment_approve', 'finance', 'Approve payment batches'),
  ('finance.payment_release', 'finance', 'Release and confirm payments'),
  ('finance.view_bank', 'finance', 'See bank and account details'),
  ('finance.bank_reconcile', 'finance', 'Reconcile bank and mobile-money accounts'),
  ('finance.ar_view', 'finance', 'See receivables, valuations and client invoices'),
  ('finance.valuation_prepare', 'finance', 'Prepare client valuations'),
  ('finance.valuation_approve', 'finance', 'Approve valuations (finance step)'),
  ('finance.invoice_issue', 'finance', 'Issue client invoices and credit notes, record EIS reference'),
  ('finance.receipt_record', 'finance', 'Record client receipts'),
  ('finance.retention_manage', 'finance', 'Manage retention held and receivable'),
  ('finance.expense_claim', 'finance', 'Submit own expenses and advances'),
  ('finance.expense_approve', 'finance', 'Approve expenses and advances'),
  ('finance.assets_manage', 'finance', 'Manage fixed assets and depreciation'),
  ('finance.tax_view', 'finance', 'See tax workings and the tax calendar'),
  ('finance.tax_manage', 'finance', 'Manage tax codes and remittances'),
  ('finance.period_close', 'finance', 'Close and reopen accounting periods'),
  ('finance.reports', 'finance', 'Financial statements and finance reports'),
  ('finance.project_cost_view', 'finance', 'See project cost control and forecasts'),
  ('finance.settings', 'finance', 'Manage finance settings, currencies and rates'),
  ('finance.payroll_payment_prepare', 'finance', 'Prepare payroll payment batches')
ON DUPLICATE KEY UPDATE description = VALUES(description);

-- Role grants per the tables in doc sections 4.7 and 5.11. Written as
-- NOT EXISTS inserts so re-running is safe and custom roles are untouched.
-- Owner: everything.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.module IN ('inventory','equipment','tools','finance')
WHERE r.is_system = 1 AND r.code = 'owner'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Admin: everything except approval, release and close decisions.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.module IN ('inventory','equipment','tools','finance')
WHERE r.is_system = 1 AND r.code = 'admin'
  AND p.code NOT IN (
    'inventory.issue_approve','inventory.transfer_approve','inventory.adjust_approve',
    'finance.journal_approve','finance.payment_approve','finance.payment_release',
    'finance.valuation_approve','finance.expense_approve','finance.period_close')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Project manager.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN (
  'inventory.view','inventory.view_cost','inventory.issue_approve','inventory.transfer_approve',
  'inventory.adjust_approve','inventory.reports','equipment.view','equipment.manage',
  'finance.view','finance.project_cost_view','finance.expense_approve','finance.valuation_approve')
WHERE r.is_system = 1 AND r.code = 'project_manager'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Storekeeper.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN (
  'inventory.view','inventory.receive','inventory.issue','inventory.transfer',
  'inventory.stocktake','inventory.adjust','tools.checkout','equipment.log_usage')
WHERE r.is_system = 1 AND r.code = 'storekeeper'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Site engineer.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN (
  'inventory.view','inventory.issue','equipment.view','equipment.log_usage','finance.expense_claim')
WHERE r.is_system = 1 AND r.code = 'site_engineer'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Procurement.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN (
  'inventory.view','inventory.view_cost','inventory.manage_stores','inventory.reports',
  'finance.ap_view')
WHERE r.is_system = 1 AND r.code = 'procurement'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Quantity surveyor.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN (
  'inventory.view','inventory.reports','finance.valuation_prepare','finance.ar_view','finance.project_cost_view')
WHERE r.is_system = 1 AND r.code = 'quantity_surveyor'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Accountant.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN (
  'inventory.view','inventory.view_cost','inventory.adjust_approve','inventory.reports',
  'finance.view','finance.ap_view','finance.payment_prepare','finance.bank_reconcile',
  'finance.ar_view','finance.valuation_prepare','finance.invoice_issue','finance.receipt_record',
  'finance.journal_create','finance.assets_manage','finance.tax_view','finance.reports',
  'finance.project_cost_view','finance.retention_manage')
WHERE r.is_system = 1 AND r.code = 'accountant'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Viewer.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN ('inventory.view')
WHERE r.is_system = 1 AND r.code = 'viewer'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.code IN (
  'inventory.view','inventory.view_cost','inventory.manage_stores','inventory.receive',
  'inventory.issue','inventory.issue_approve','inventory.transfer','inventory.transfer_approve',
  'inventory.stocktake','inventory.adjust','inventory.adjust_approve','inventory.reports',
  'equipment.view','equipment.manage','equipment.log_usage','tools.checkout',
  'finance.view','finance.accounts_manage','finance.journal_create','finance.journal_approve',
  'finance.ap_view','finance.payment_prepare','finance.payment_approve','finance.payment_release',
  'finance.view_bank','finance.bank_reconcile','finance.ar_view','finance.valuation_prepare',
  'finance.valuation_approve','finance.invoice_issue','finance.receipt_record',
  'finance.retention_manage','finance.expense_claim','finance.expense_approve',
  'finance.assets_manage','finance.tax_view','finance.tax_manage','finance.period_close',
  'finance.reports','finance.project_cost_view','finance.settings','finance.payroll_payment_prepare'
);
DELETE FROM permissions WHERE code IN (
  'inventory.view','inventory.view_cost','inventory.manage_stores','inventory.receive',
  'inventory.issue','inventory.issue_approve','inventory.transfer','inventory.transfer_approve',
  'inventory.stocktake','inventory.adjust','inventory.adjust_approve','inventory.reports',
  'equipment.view','equipment.manage','equipment.log_usage','tools.checkout',
  'finance.view','finance.accounts_manage','finance.journal_create','finance.journal_approve',
  'finance.ap_view','finance.payment_prepare','finance.payment_approve','finance.payment_release',
  'finance.view_bank','finance.bank_reconcile','finance.ar_view','finance.valuation_prepare',
  'finance.valuation_approve','finance.invoice_issue','finance.receipt_record',
  'finance.retention_manage','finance.expense_claim','finance.expense_approve',
  'finance.assets_manage','finance.tax_view','finance.tax_manage','finance.period_close',
  'finance.reports','finance.project_cost_view','finance.settings','finance.payroll_payment_prepare'
);
