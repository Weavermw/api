-- Seed the fleet_fuel_log and fleet_maintenance_log approval rules for
-- companies that registered before fleet management arrived. RegisterCompany
-- writes the same rules for new companies inside seedProjectCatalogue
-- (starterApprovalRules in projects_seed.go) - keep the two in step.
--
-- The accountant role is the seeded approver: fuel and maintenance are
-- purchases, and the RBAC templates already route supplier invoices to the
-- accountant. A company that wants a different chain edits the rules in
-- Settings -> Approvals.

INSERT INTO approval_rules
  (public_id, company_id, entity_type, amount_from, amount_to, step_order,
   approver_kind, approver_role_id, approver_user_id, approver_project_role, is_active)
SELECT
  UUID_TO_BIN(UUID()),
  c.id,
  seed.entity_type,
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
JOIN (
  SELECT 'fleet_fuel_log' AS entity_type
  UNION ALL SELECT 'fleet_maintenance_log'
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM approval_rules existing
      WHERE existing.company_id = c.id
        AND existing.entity_type = seed.entity_type
        AND existing.step_order = 1
        AND existing.amount_from = 0
        AND existing.amount_to IS NULL
    );
