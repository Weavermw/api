DELETE FROM approval_rules
WHERE entity_type = 'payroll_payment'
  AND amount_from = 0
  AND amount_to IS NULL
  AND step_order = 1
  AND approver_kind = 'role';
