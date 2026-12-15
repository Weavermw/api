-- Seed the finance catalogue for companies that registered before the finance
-- seed existed: the standard construction chart of accounts, the default
-- posting rules (doc phase-6-7 section 6.1) and the fiscal year covering
-- today with monthly periods. RegisterCompany writes the same defaults for
-- new companies via seedFinanceCatalogue (finance_seed.go) - keep the two
-- in step. Companies that already have accounts are left untouched.

-- 1. Chart of accounts -------------------------------------------------------

INSERT INTO accounts
  (public_id, company_id, code, name, account_type, account_subtype, parent_id,
   normal_balance, report_group, is_control_account, control_type,
   allow_manual_posting, requires_project, is_active, currency)
SELECT UUID_TO_BIN(UUID()), c.id, s.code, s.name, s.account_type, s.subtype, NULL,
       s.normal_balance, s.report_group,
       IF(s.control_type IS NULL OR s.control_type = '', 0, 1), s.control_type,
       s.allow_manual, 0, 1, 'MWK'
FROM companies c
JOIN (
  SELECT '1000' code, 'Current assets' name, 'asset' account_type, NULL subtype, NULL parent, 'debit' normal_balance, 'current_assets' report_group, NULL control_type, 0 allow_manual
  UNION ALL SELECT '1010','Cash on hand','asset','cash','1000','debit','cash',NULL,1
  UNION ALL SELECT '1020','Bank - operating account','asset','bank','1000','debit','cash',NULL,1
  UNION ALL SELECT '1030','Mobile money float','asset','mobile_money','1000','debit','cash',NULL,1
  UNION ALL SELECT '1040','Petty cash','asset','petty_cash','1000','debit','cash',NULL,1
  UNION ALL SELECT '1100','Accounts receivable','asset','receivable','1000','debit','receivables','receivable',0
  UNION ALL SELECT '1110','Retention receivable','asset','receivable','1000','debit','receivables',NULL,1
  UNION ALL SELECT '1200','Inventory - stores','asset','inventory','1000','debit','inventory','inventory',0
  UNION ALL SELECT '1300','Input VAT','asset','tax','1000','debit','tax',NULL,1
  UNION ALL SELECT '1310','Prepayments and deposits','asset',NULL,'1000','debit','current_assets',NULL,1
  UNION ALL SELECT '1320','WHT receivable','asset','tax','1000','debit','tax',NULL,1
  UNION ALL SELECT '1400','Non-current assets','asset',NULL,NULL,'debit','non_current_assets',NULL,0
  UNION ALL SELECT '1410','Motor vehicles','asset','fixed_asset','1400','debit','non_current_assets',NULL,1
  UNION ALL SELECT '1420','Plant and machinery','asset','fixed_asset','1400','debit','non_current_assets',NULL,1
  UNION ALL SELECT '1430','Office equipment','asset','fixed_asset','1400','debit','non_current_assets',NULL,1
  UNION ALL SELECT '1500','Accumulated depreciation','asset','fixed_asset','1400','credit','non_current_assets',NULL,1
  UNION ALL SELECT '2000','Liabilities','liability',NULL,NULL,'credit','liabilities',NULL,0
  UNION ALL SELECT '2100','Current liabilities','liability',NULL,'2000','credit','current_liabilities',NULL,1
  UNION ALL SELECT '2110','Accounts payable','liability','payable','2100','credit','payables','payable',0
  UNION ALL SELECT '2120','Accrued expenses','liability',NULL,'2100','credit','current_liabilities',NULL,1
  UNION ALL SELECT '2130','Output VAT','liability','tax','2100','credit','tax',NULL,1
  UNION ALL SELECT '2140','PAYE payable','liability','tax','2100','credit','tax',NULL,1
  UNION ALL SELECT '2150','Pension contributions payable','liability','tax','2100','credit','tax',NULL,1
  UNION ALL SELECT '2160','Withholding tax payable','liability','tax','2100','credit','tax',NULL,1
  UNION ALL SELECT '2170','Other payroll deductions payable','liability',NULL,'2100','credit','current_liabilities',NULL,1
  UNION ALL SELECT '2180','Employer payroll liabilities','liability',NULL,'2100','credit','current_liabilities',NULL,1
  UNION ALL SELECT '2190','Goods received not invoiced','liability',NULL,'2100','credit','current_liabilities',NULL,1
  UNION ALL SELECT '2200','Loans payable','liability',NULL,'2100','credit','current_liabilities',NULL,1
  UNION ALL SELECT '2210','Retention payable','liability',NULL,'2100','credit','current_liabilities',NULL,1
  UNION ALL SELECT '2220','Accrued payroll','liability',NULL,'2100','credit','current_liabilities',NULL,1
  UNION ALL SELECT '3000','Equity','equity',NULL,NULL,'credit','equity',NULL,0
  UNION ALL SELECT '3100','Share capital','equity',NULL,'3000','credit','equity',NULL,1
  UNION ALL SELECT '3200','Retained earnings','equity',NULL,'3000','credit','equity',NULL,1
  UNION ALL SELECT '4000','Revenue','income',NULL,NULL,'credit','revenue',NULL,0
  UNION ALL SELECT '4100','Contract revenue','income','contract','4000','credit','revenue',NULL,1
  UNION ALL SELECT '4200','Other income','income',NULL,'4000','credit','revenue',NULL,1
  UNION ALL SELECT '5000','Cost of sales','cost_of_sales',NULL,NULL,'debit','cost_of_sales',NULL,0
  UNION ALL SELECT '5100','Cost of materials used','cost_of_sales',NULL,'5000','debit','cost_of_sales',NULL,1
  UNION ALL SELECT '5110','Cost of purchases and services','cost_of_sales',NULL,'5000','debit','cost_of_sales',NULL,1
  UNION ALL SELECT '5120','Subcontract costs','cost_of_sales',NULL,'5000','debit','cost_of_sales',NULL,1
  UNION ALL SELECT '5130','Direct labour','cost_of_sales',NULL,'5000','debit','cost_of_sales',NULL,1
  UNION ALL SELECT '5140','Plant and equipment costs','cost_of_sales',NULL,'5000','debit','cost_of_sales',NULL,1
  UNION ALL SELECT '6000','Operating expenses','expense',NULL,NULL,'debit','operating_expenses',NULL,0
  UNION ALL SELECT '6100','Staff costs','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6110','Employer payroll costs','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6200','Fuel and vehicle expenses','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6300','Repairs and maintenance','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6400','Office and administration','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6500','Bank charges','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6600','Professional fees','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6700','Insurance','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6800','Depreciation','expense',NULL,'6000','debit','operating_expenses',NULL,1
  UNION ALL SELECT '6900','Losses and write-offs','expense',NULL,'6000','debit','operating_expenses',NULL,1
) s ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM accounts x WHERE x.company_id = c.id);

-- Parent links (self-join on the seeded codes).
UPDATE accounts a
JOIN (
  SELECT '1010' child, '1000' parent UNION ALL SELECT '1020','1000' UNION ALL SELECT '1030','1000'
  UNION ALL SELECT '1040','1000' UNION ALL SELECT '1100','1000' UNION ALL SELECT '1110','1000'
  UNION ALL SELECT '1200','1000' UNION ALL SELECT '1300','1000' UNION ALL SELECT '1310','1000'
  UNION ALL SELECT '1320','1000' UNION ALL SELECT '1410','1400' UNION ALL SELECT '1420','1400'
  UNION ALL SELECT '1430','1400' UNION ALL SELECT '1500','1400' UNION ALL SELECT '2100','2000'
  UNION ALL SELECT '2110','2100' UNION ALL SELECT '2120','2100' UNION ALL SELECT '2130','2100'
  UNION ALL SELECT '2140','2100' UNION ALL SELECT '2150','2100' UNION ALL SELECT '2160','2100'
  UNION ALL SELECT '2170','2100' UNION ALL SELECT '2180','2100' UNION ALL SELECT '2190','2100'
  UNION ALL SELECT '2200','2100' UNION ALL SELECT '2210','2100' UNION ALL SELECT '2220','2100'
  UNION ALL SELECT '3100','3000' UNION ALL SELECT '3200','3000' UNION ALL SELECT '4100','4000'
  UNION ALL SELECT '4200','4000' UNION ALL SELECT '5100','5000' UNION ALL SELECT '5110','5000'
  UNION ALL SELECT '5120','5000' UNION ALL SELECT '5130','5000' UNION ALL SELECT '5140','5000'
  UNION ALL SELECT '6100','6000' UNION ALL SELECT '6110','6000' UNION ALL SELECT '6200','6000'
  UNION ALL SELECT '6300','6000' UNION ALL SELECT '6400','6000' UNION ALL SELECT '6500','6000'
  UNION ALL SELECT '6600','6000' UNION ALL SELECT '6700','6000' UNION ALL SELECT '6800','6000'
  UNION ALL SELECT '6900','6000'
) m ON a.code = m.child
JOIN accounts p ON p.company_id = a.company_id AND p.code = m.parent
SET a.parent_id = p.id
WHERE a.parent_id IS NULL;

-- 2. Default posting rules ----------------------------------------------------
-- debit_code / credit_code '' means the side is resolved from the posting
-- payload (the bank/mobile-money GL account on the business document).

INSERT INTO posting_rules
  (company_id, event_type, debit_account_id, credit_account_id, amount_source, is_active)
SELECT c.id, m.event_type, da.id, ca.id, 'amount', 1
FROM companies c
JOIN (
  SELECT 'supplier_invoice_subtotal' event_type, '2190' d, '2110' cr UNION ALL
  SELECT 'supplier_invoice_service_subtotal', '5110', '2110' UNION ALL
  SELECT 'supplier_invoice_vat_claimable', '1300', '2110' UNION ALL
  SELECT 'supplier_invoice_vat_expense', '5110', '2110' UNION ALL
  SELECT 'supplier_invoice_wht', '2110', '2160' UNION ALL
  SELECT 'supplier_payment_net', '2110', '' UNION ALL
  SELECT 'supplier_payment_wht', '2110', '2160' UNION ALL
  SELECT 'supplier_payment_bank_charge', '6500', '' UNION ALL
  SELECT 'inventory_receipt', '1200', '2190' UNION ALL
  SELECT 'inventory_issue', '5100', '1200' UNION ALL
  SELECT 'inventory_return', '1200', '5100' UNION ALL
  SELECT 'client_invoice_revenue', '1100', '4100' UNION ALL
  SELECT 'client_invoice_output_vat', '1100', '2130' UNION ALL
  SELECT 'client_receipt_apply', '', '1100' UNION ALL
  SELECT 'client_receipt_wht', '1320', '1100' UNION ALL
  SELECT 'payroll_earnings', '6100', '2220' UNION ALL
  SELECT 'payroll_paye', '2220', '2140' UNION ALL
  SELECT 'payroll_employee_pension', '2220', '2150' UNION ALL
  SELECT 'payroll_other_deductions', '2220', '2170' UNION ALL
  SELECT 'payroll_employer_cost', '6110', '2180' UNION ALL
  SELECT 'payroll_payment', '2220', '' UNION ALL
  SELECT 'fleet_fuel_expense', '6200', '2120' UNION ALL
  SELECT 'fleet_maintenance_expense', '6300', '2120'
) m ON 1 = 1
LEFT JOIN accounts da ON da.company_id = c.id AND da.code = NULLIF(m.d, '')
LEFT JOIN accounts ca ON ca.company_id = c.id AND ca.code = NULLIF(m.cr, '')
WHERE c.deleted_at IS NULL
  AND (m.d = '' OR da.id IS NOT NULL)
  AND (m.cr = '' OR ca.id IS NOT NULL)
  AND NOT EXISTS (
      SELECT 1 FROM posting_rules existing
      WHERE existing.company_id = c.id AND existing.event_type = m.event_type
    );

-- 3. Fiscal year covering today + monthly periods ------------------------------
-- Uses each company's fiscal_year_start_month (company_settings, Malawi
-- default July). Only companies with no fiscal year covering today get one.

INSERT INTO fiscal_years (company_id, name, start_date, end_date, status)
SELECT x.company_id,
       CONCAT('FY ', YEAR(x.fs), '/', DATE_FORMAT(x.fs + INTERVAL 1 YEAR - INTERVAL 1 DAY, '%y')),
       x.fs, x.fs + INTERVAL 1 YEAR - INTERVAL 1 DAY, 'open'
FROM (
  SELECT c.id AS company_id,
         STR_TO_DATE(CONCAT(
           IF(MONTH(CURDATE()) >= COALESCE(cs.fiscal_year_start_month, 7),
              YEAR(CURDATE()), YEAR(CURDATE()) - 1), '-',
           LPAD(COALESCE(cs.fiscal_year_start_month, 7), 2, '0'), '-01'
         ), '%Y-%m-%d') AS fs
  FROM companies c
  LEFT JOIN company_settings cs ON cs.company_id = c.id
  WHERE c.deleted_at IS NULL
) x
WHERE NOT EXISTS (
  SELECT 1 FROM fiscal_years fy
  WHERE fy.company_id = x.company_id
    AND fy.start_date <= CURDATE() AND fy.end_date >= CURDATE()
);

-- Monthly periods for every fiscal year that has none (the seeded years, and
-- any year created without its periods). Periods tile from start_date and
-- never run past end_date.
INSERT INTO accounting_periods (company_id, fiscal_year_id, period_no, start_date, end_date, status)
WITH RECURSIVE seq AS (
  SELECT 1 AS n
  UNION ALL SELECT n + 1 FROM seq WHERE n < 36
)
SELECT fy.company_id, fy.id, seq.n,
       DATE_ADD(fy.start_date, INTERVAL seq.n - 1 MONTH),
       LEAST(LAST_DAY(DATE_ADD(fy.start_date, INTERVAL seq.n - 1 MONTH)), fy.end_date),
       'open'
FROM fiscal_years fy
JOIN seq ON DATE_ADD(fy.start_date, INTERVAL seq.n - 1 MONTH) <= fy.end_date
WHERE NOT EXISTS (
  SELECT 1 FROM accounting_periods ap WHERE ap.fiscal_year_id = fy.id
);
