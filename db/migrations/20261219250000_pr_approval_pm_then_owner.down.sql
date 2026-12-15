DELETE r2 FROM approval_rules r2
JOIN approval_rules r1
  ON r1.company_id = r2.company_id
 AND r1.entity_type = r2.entity_type
 AND r1.amount_from = r2.amount_from
 AND r1.amount_to <=> r2.amount_to
 AND r1.step_order = 1
JOIN roles owner_role ON owner_role.id = r2.approver_role_id AND owner_role.code = 'owner'
WHERE r2.entity_type = 'purchase_requisition'
  AND r2.step_order = 2;
