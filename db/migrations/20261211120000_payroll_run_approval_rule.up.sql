-- Seed the payroll_run approval rule for companies that registered before
-- payroll runs joined the shared approval engine. RegisterCompany writes the
-- same rule for new companies inside seedProjectCatalogue
-- (starterApprovalRules in projects_seed.go) - keep the two in step.
--
-- The accountant role is the seeded approver: the RBAC templates make the
-- accountant the payroll approver/payer while the payroll officer only
-- prepares runs. A company that wants a different chain edits the rule in
-- Settings -> Approvals.

INSERT INTO approval_rules
  (public_id, company_id, entity_type, amount_from, amount_to, step_order,
   approver_kind, approver_role_id, approver_user_id, approver_project_role, is_active)
SELECT
  UUID_TO_BIN(UUID()),
  c.id,
  'payroll_run',
  0,
  NULL,
  1,
  'role',
  r.id,
  NULL,
  NULL,
  1
FROM companies c
JOIN roles r ON r.company_id = c.id AND r.code = 'accountant'
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM approval_rules existing
      WHERE existing.company_id = c.id
        AND existing.entity_type = 'payroll_run'
        AND existing.step_order = 1
        AND existing.amount_from = 0
        AND existing.amount_to IS NULL
    );
