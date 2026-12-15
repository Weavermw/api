-- Requisition step 1 should be decided by the project manager assigned to
-- the request's own project (project_members.project_role), not by whoever
-- holds the company-wide project_manager role - site requests come from
-- different projects, each with its own manager. Step 2 stays the owner.
UPDATE approval_rules
SET approver_kind = 'project_role',
    approver_project_role = 'project_manager',
    approver_role_id = NULL
WHERE entity_type = 'purchase_requisition'
  AND step_order = 1
  AND approver_kind = 'role';
