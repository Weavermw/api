-- Reverses 20261219120000_finance_seed_defaults.up.sql. Best-effort rollback:
-- rows that have been used by journals are left in place.

DELETE pr FROM posting_rules pr
WHERE pr.event_type IN (
  'supplier_invoice_subtotal','supplier_invoice_service_subtotal',
  'supplier_invoice_vat_claimable','supplier_invoice_vat_expense',
  'supplier_invoice_wht','supplier_payment_net','supplier_payment_wht',
  'supplier_payment_bank_charge','inventory_receipt','inventory_issue',
  'inventory_return','client_invoice_revenue','client_invoice_output_vat',
  'client_receipt_apply','client_receipt_wht','payroll_earnings','payroll_paye',
  'payroll_employee_pension','payroll_other_deductions','payroll_employer_cost',
  'payroll_payment','fleet_fuel_expense','fleet_maintenance_expense'
);

DELETE ap FROM accounting_periods ap
WHERE NOT EXISTS (
  SELECT 1 FROM journal_entries je
  WHERE je.company_id = ap.company_id AND je.period_id = ap.id
);

DELETE fy FROM fiscal_years fy
WHERE NOT EXISTS (
  SELECT 1 FROM accounting_periods ap WHERE ap.fiscal_year_id = fy.id
)
AND NOT EXISTS (
  SELECT 1 FROM journal_entries je
  WHERE je.company_id = fy.company_id
    AND je.entry_date BETWEEN fy.start_date AND fy.end_date
);

-- Remove seeded accounts that were never posted to (children first so the
-- parent self-FK clears).
DELETE a FROM accounts a
WHERE a.code IN (
  '1010','1020','1030','1040','1100','1110','1200','1300','1310','1320',
  '1410','1420','1430','1500','2100','2110','2120','2130','2140','2150',
  '2160','2170','2180','2190','2200','2210','2220','3100','3200','4100',
  '4200','5100','5110','5120','5130','5140','6100','6110','6200','6300',
  '6400','6500','6600','6700','6800','6900'
)
AND NOT EXISTS (
  SELECT 1 FROM journal_lines jl WHERE jl.company_id = a.company_id AND jl.account_id = a.id
)
AND NOT EXISTS (
  SELECT 1 FROM accounts child WHERE child.parent_id = a.id
);

DELETE a FROM accounts a
WHERE a.code IN ('1000','1400','2000','3000','4000','5000','6000')
AND NOT EXISTS (
  SELECT 1 FROM journal_lines jl WHERE jl.company_id = a.company_id AND jl.account_id = a.id
)
AND NOT EXISTS (
  SELECT 1 FROM accounts child WHERE child.parent_id = a.id
);
