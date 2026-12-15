ALTER TABLE payroll_runs
  DROP FOREIGN KEY fk_pr_payment_account,
  DROP COLUMN payment_bank_account_id;
