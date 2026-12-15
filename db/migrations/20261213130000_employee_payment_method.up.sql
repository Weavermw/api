-- Employee payment method (doc 16): how each employee is paid - cash,
-- mobile money (Malawi operators) or bank transfer. The details live on the
-- employee record; payroll_run_items snapshots them at calculation so a
-- payslip keeps the payout details that were true when the run was built,
-- even if the employee record changes later.

ALTER TABLE employees
  ADD COLUMN payment_method VARCHAR(20) NULL AFTER notes,
  ADD COLUMN mobile_operator VARCHAR(20) NULL AFTER payment_method,
  ADD COLUMN mobile_account_name VARCHAR(150) NULL AFTER mobile_operator,
  ADD COLUMN mobile_phone VARCHAR(30) NULL AFTER mobile_account_name,
  ADD COLUMN bank_name VARCHAR(100) NULL AFTER mobile_phone,
  ADD COLUMN bank_account_name VARCHAR(150) NULL AFTER bank_name,
  ADD COLUMN bank_account_number VARCHAR(50) NULL AFTER bank_account_name,
  ADD CONSTRAINT chk_emp_payment_method CHECK (payment_method IS NULL OR payment_method IN ('cash','mobile_money','bank')),
  ADD CONSTRAINT chk_emp_mobile_operator CHECK (mobile_operator IS NULL OR mobile_operator IN ('airtel','tnm'));

ALTER TABLE payroll_run_items
  ADD COLUMN payment_method VARCHAR(20) NULL AFTER hold_reason,
  ADD COLUMN mobile_operator VARCHAR(20) NULL AFTER payment_method,
  ADD COLUMN mobile_account_name VARCHAR(150) NULL AFTER mobile_operator,
  ADD COLUMN mobile_phone VARCHAR(30) NULL AFTER mobile_account_name,
  ADD COLUMN bank_name VARCHAR(100) NULL AFTER mobile_phone,
  ADD COLUMN bank_account_name VARCHAR(150) NULL AFTER bank_name,
  ADD COLUMN bank_account_number VARCHAR(50) NULL AFTER bank_account_name;
