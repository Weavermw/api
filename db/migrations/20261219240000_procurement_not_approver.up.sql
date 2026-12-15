-- Segregation of duties: the procurement role raises requisitions and
-- onboards suppliers, so it must not also be the approver. Re-route the
-- frozen approval rules: purchase_requisition approvals go to the company's
-- project_manager role, supplier approvals to owner. Applies per company -
-- each company's own role clones are matched, falling back to the system
-- role when a company has no clone.
UPDATE approval_rules ar
JOIN roles old_role ON old_role.id = ar.approver_role_id AND old_role.code = 'procurement'
JOIN roles new_role ON new_role.code = 'project_manager'
  AND (new_role.company_id = ar.company_id
       OR (new_role.company_id IS NULL AND NOT EXISTS (
            SELECT 1 FROM roles pm
            WHERE pm.code = 'project_manager' AND pm.company_id = ar.company_id)))
SET ar.approver_role_id = new_role.id
WHERE ar.entity_type = 'purchase_requisition';

UPDATE approval_rules ar
JOIN roles old_role ON old_role.id = ar.approver_role_id AND old_role.code = 'procurement'
JOIN roles new_role ON new_role.code = 'owner'
  AND (new_role.company_id = ar.company_id
       OR (new_role.company_id IS NULL AND NOT EXISTS (
            SELECT 1 FROM roles ow
            WHERE ow.code = 'owner' AND ow.company_id = ar.company_id)))
SET ar.approver_role_id = new_role.id
WHERE ar.entity_type = 'supplier';
