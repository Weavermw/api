-- Payroll payment funding account (doc 16): finance picks which bank or
-- mobile-money account pays the approved run before confirming the payment.
-- The approval outcome posts the payroll_payment journal against that
-- account's GL account, which is what reduces its balance. Nullable so runs
-- approved before this column existed still read cleanly.

ALTER TABLE payroll_runs
  ADD COLUMN payment_bank_account_id BIGINT UNSIGNED NULL AFTER paid_at,
  ADD CONSTRAINT fk_pr_payment_account FOREIGN KEY (company_id, payment_bank_account_id)
    REFERENCES bank_accounts (company_id, id) ON DELETE RESTRICT;
