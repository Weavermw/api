-- Link every bank/mobile-money/cash account that has no GL account to the
-- seeded default for its kind (same mapping as bankKindDefaultGLCode in
-- finance_posting.go). New accounts get this automatically at creation.

UPDATE bank_accounts ba
JOIN accounts a
  ON a.company_id = ba.company_id
 AND a.code = CASE ba.account_kind
   WHEN 'bank' THEN '1020'
   WHEN 'mobile_money' THEN '1030'
   WHEN 'cash' THEN '1010'
   WHEN 'petty_cash' THEN '1040'
 END
SET ba.gl_account_id = a.id
WHERE ba.gl_account_id IS NULL
  AND ba.account_kind IN ('bank', 'mobile_money', 'cash', 'petty_cash');
