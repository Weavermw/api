UPDATE approval_rules ar
JOIN roles old_role ON old_role.id = ar.approver_role_id AND old_role.code IN ('project_manager', 'owner')
JOIN roles new_role ON new_role.code = 'procurement'
  AND (new_role.company_id = ar.company_id
       OR (new_role.company_id IS NULL AND NOT EXISTS (
            SELECT 1 FROM roles pr
            WHERE pr.code = 'procurement' AND pr.company_id = ar.company_id)))
SET ar.approver_role_id = new_role.id
WHERE (ar.entity_type = 'purchase_requisition' AND old_role.code = 'project_manager')
   OR (ar.entity_type = 'supplier' AND old_role.code = 'owner');
