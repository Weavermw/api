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
