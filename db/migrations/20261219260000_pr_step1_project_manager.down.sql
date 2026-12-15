UPDATE approval_rules r1
JOIN roles pm
  ON pm.code = 'project_manager'
 AND (pm.company_id = r1.company_id
      OR (pm.company_id IS NULL AND NOT EXISTS (
           SELECT 1 FROM roles c WHERE c.code = 'project_manager' AND c.company_id = r1.company_id)))
SET r1.approver_kind = 'role',
    r1.approver_project_role = NULL,
    r1.approver_role_id = pm.id
WHERE r1.entity_type = 'purchase_requisition'
  AND r1.step_order = 1
  AND r1.approver_kind = 'project_role'
  AND r1.approver_project_role = 'project_manager';
