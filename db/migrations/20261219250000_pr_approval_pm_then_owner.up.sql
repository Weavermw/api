-- Purchase requisitions now need two signatures: the project manager checks
-- the site need (step 1, set by 20261219240000) and the owner gives final
-- approval (step 2, added here). One owner step is added per existing
-- step-1 rule so amount-tiered chains keep working: each tier gets its own
-- step-2 row carrying the same amount range.
INSERT INTO approval_rules
  (public_id, company_id, entity_type, amount_from, amount_to, step_order,
   approver_kind, approver_role_id, approver_user_id, approver_project_role,
   step_kind, min_approvals, chain_mode, is_active)
SELECT
  UUID_TO_BIN(UUID()),
  r1.company_id,
  'purchase_requisition',
  r1.amount_from,
  r1.amount_to,
  2,
  'role',
  owner_role.id,
  NULL,
  NULL,
  COALESCE(r1.step_kind, 'single'),
  COALESCE(NULLIF(r1.min_approvals, 0), 1),
  COALESCE(r1.chain_mode, 'cumulative'),
  1
FROM approval_rules r1
JOIN roles owner_role
  ON owner_role.code = 'owner'
 AND (owner_role.company_id = r1.company_id
      OR (owner_role.company_id IS NULL AND NOT EXISTS (
           SELECT 1 FROM roles ow
           WHERE ow.code = 'owner' AND ow.company_id = r1.company_id)))
WHERE r1.entity_type = 'purchase_requisition'
  AND r1.step_order = 1
  AND r1.is_active = 1
  AND NOT EXISTS (
      SELECT 1 FROM approval_rules existing
      WHERE existing.company_id = r1.company_id
        AND existing.entity_type = 'purchase_requisition'
        AND existing.step_order = 2
        AND existing.amount_from = r1.amount_from
        AND existing.amount_to <=> r1.amount_to
  );
