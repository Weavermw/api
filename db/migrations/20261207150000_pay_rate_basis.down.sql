ALTER TABLE employee_pay_setups
  DROP CHECK chk_ps_rate_basis,
  DROP COLUMN rate_basis;
