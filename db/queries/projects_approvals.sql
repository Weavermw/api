-- Phase 4A: the shared approval engine (doc 4.3).

-- name: ListApprovalRulesForAmount :many
SELECT id, public_id, company_id, entity_type, amount_from, amount_to, step_order,
  approver_kind, approver_role_id, approver_user_id, approver_project_role,
  is_active, created_at, updated_at,
  COALESCE(condition_json, 'null') AS condition_json,
  step_kind, min_approvals, sla_hours, escalate_after_hours, escalate_to_role_id,
  chain_mode, is_generated FROM approval_rules
WHERE company_id = sqlc.arg('company_id')
  AND entity_type = sqlc.narg('entity_type')
  AND is_active = 1
  AND amount_from <= sqlc.narg('amount')
  AND (amount_to IS NULL OR amount_to > sqlc.narg('amount'))
ORDER BY step_order;

-- name: ListApprovalRules :many
SELECT ar.id, ar.public_id, ar.company_id, ar.entity_type, ar.amount_from, ar.amount_to, ar.step_order,
  ar.approver_kind, ar.approver_role_id, ar.approver_user_id, ar.approver_project_role,
  ar.is_active, ar.created_at, ar.updated_at,
  COALESCE(ar.condition_json, 'null') AS condition_json,
  ar.step_kind, ar.min_approvals, ar.sla_hours, ar.escalate_after_hours, ar.escalate_to_role_id,
  ar.chain_mode, ar.is_generated,
  COALESCE(r.name, '') AS approver_role_name
FROM approval_rules ar
LEFT JOIN roles r ON r.id = ar.approver_role_id
WHERE ar.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('entity_type') IS NULL OR ar.entity_type = sqlc.narg('entity_type'))
ORDER BY ar.entity_type, ar.amount_from, ar.step_order;

-- name: GetApprovalRule :one
SELECT id, public_id, company_id, entity_type, amount_from, amount_to, step_order,
  approver_kind, approver_role_id, approver_user_id, approver_project_role,
  is_active, created_at, updated_at,
  COALESCE(condition_json, 'null') AS condition_json,
  step_kind, min_approvals, sla_hours, escalate_after_hours, escalate_to_role_id,
  chain_mode, is_generated FROM approval_rules
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetApprovalRuleByPublicID :one
SELECT id, public_id, company_id, entity_type, amount_from, amount_to, step_order,
  approver_kind, approver_role_id, approver_user_id, approver_project_role,
  is_active, created_at, updated_at,
  COALESCE(condition_json, 'null') AS condition_json,
  step_kind, min_approvals, sla_hours, escalate_after_hours, escalate_to_role_id,
  chain_mode, is_generated FROM approval_rules
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateApprovalRule :execresult
INSERT INTO approval_rules (
  public_id, company_id, entity_type, amount_from, amount_to, step_order,
  approver_kind, approver_role_id, approver_user_id, approver_project_role,
  condition_json, step_kind, min_approvals, sla_hours, escalate_after_hours,
  escalate_to_role_id, chain_mode, is_generated, is_active
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateApprovalRule :exec
UPDATE approval_rules
SET entity_type = sqlc.narg('entity_type'), amount_from = sqlc.arg('amount_from'),
    amount_to = sqlc.narg('amount_to'), step_order = sqlc.arg('step_order'),
    approver_kind = sqlc.arg('approver_kind'), approver_role_id = sqlc.narg('approver_role_id'),
    approver_user_id = sqlc.narg('approver_user_id'), approver_project_role = sqlc.narg('approver_project_role'),
    condition_json = sqlc.narg('condition_json'), step_kind = sqlc.narg('step_kind'),
    min_approvals = sqlc.narg('min_approvals'), sla_hours = sqlc.narg('sla_hours'),
    escalate_after_hours = sqlc.narg('escalate_after_hours'),
    escalate_to_role_id = sqlc.narg('escalate_to_role_id'),
    chain_mode = sqlc.narg('chain_mode'), is_generated = sqlc.arg('is_generated'),
    is_active = sqlc.arg('is_active'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteApprovalRule :exec
DELETE FROM approval_rules
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Requests

-- name: CreateApprovalRequest :execresult
INSERT INTO approval_requests (
  public_id, company_id, entity_type, entity_id, project_id, amount,
  status, current_step, requested_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, 'pending', 1, ?);

-- name: GetApprovalRequest :one
SELECT * FROM approval_requests
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetApprovalRequestForUpdate :one
SELECT * FROM approval_requests
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
FOR UPDATE;

-- name: GetApprovalRequestByPublicID :one
SELECT * FROM approval_requests
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetLatestApprovalRequestForEntity :one
SELECT * FROM approval_requests
WHERE company_id = sqlc.arg('company_id')
  AND entity_type = sqlc.narg('entity_type')
  AND entity_id = sqlc.arg('entity_id')
ORDER BY id DESC
LIMIT 1;

-- name: UpdateApprovalRequestStep :exec
UPDATE approval_requests
SET current_step = sqlc.arg('current_step'), status = sqlc.arg('status'), completed_at = sqlc.narg('completed_at')
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CancelApprovalRequest :exec
UPDATE approval_requests
SET status = 'cancelled', completed_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'pending';

-- Steps

-- name: InsertApprovalStep :execresult
INSERT INTO approval_request_steps (
  company_id, request_id, step_order, approver_kind, approver_role_id,
  approver_user_id, approver_project_role, step_kind, min_approvals, sla_due_at, status
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending');

-- name: ListApprovalSteps :many
SELECT * FROM approval_request_steps
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id')
ORDER BY step_order;

-- name: GetApprovalStep :one
SELECT * FROM approval_request_steps
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id')
  AND step_order = sqlc.arg('step_order');

-- name: DecideApprovalStep :exec
UPDATE approval_request_steps
SET status = sqlc.arg('status'), acted_by_user_id = sqlc.arg('acted_by_user_id'),
    acted_at = NOW(6), comment = sqlc.arg('comment'),
    acted_on_behalf_of_user_id = sqlc.narg('acted_on_behalf_of_user_id')
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- The inbox: requests still pending whose CURRENT step names me. The three
-- approver kinds are matched exactly the way the decision check matches them,
-- so an item listed is an item the caller may actually act on.
-- name: ListApprovalInbox :many
SELECT ar.public_id AS request_public_id, ar.entity_type, ar.entity_id, ar.amount,
       ar.project_id, ar.created_at, ar.current_step,
       st.step_order, st.approver_kind, st.approver_project_role,
       u.public_id AS requester_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS requester_name
FROM approval_requests ar
JOIN approval_request_steps st
  ON st.request_id = ar.id AND st.company_id = ar.company_id AND st.step_order = ar.current_step
JOIN users u ON u.id = ar.requested_by_user_id
WHERE ar.company_id = sqlc.arg('company_id')
  AND ar.status = 'pending'
  AND st.status = 'pending'
  AND (sqlc.narg('entity_types') IS NULL OR FIND_IN_SET(ar.entity_type, sqlc.narg('entity_types')))
  AND (
       ar.entity_type NOT IN ('site_request', 'site_report', 'tender')
    OR CAST(sqlc.arg('view_all_projects') AS SIGNED) = 1
    OR EXISTS (
         SELECT 1 FROM project_members pm
         WHERE pm.company_id = ar.company_id AND pm.project_id = ar.project_id
           AND pm.user_id = sqlc.narg('user_id')
           AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())
       )
    OR EXISTS (
         SELECT 1 FROM projects p
         WHERE p.company_id = ar.company_id AND p.id = ar.project_id
           AND p.project_manager_user_id = sqlc.narg('user_id')
       )
  )
  AND (
       (st.approver_kind = 'user' AND st.approver_user_id = sqlc.narg('user_id'))
    OR (st.approver_kind = 'role' AND st.approver_role_id = sqlc.arg('role_id'))
    OR (st.approver_kind = 'project_role' AND ar.project_id IS NOT NULL AND EXISTS (
         SELECT 1 FROM project_members pm
         WHERE pm.company_id = ar.company_id AND pm.project_id = ar.project_id
           AND pm.user_id = sqlc.narg('user_id') AND pm.project_role = st.approver_project_role
           AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
    OR (st.approver_kind = 'project_role' AND st.approver_project_role = 'project_manager'
        AND ar.project_id IS NOT NULL AND EXISTS (
         SELECT 1 FROM projects p
         WHERE p.company_id = ar.company_id AND p.id = ar.project_id
           AND p.project_manager_user_id = sqlc.narg('user_id')))
    -- Delegation (doc 3.4): an active, in-date delegation lets the delegate
    -- see the item. Whether the delegator really covers this step's approver
    -- is re-checked in Go before the decision is accepted, so listing is a
    -- superset, never a grant.
    OR EXISTS (
         SELECT 1 FROM approval_delegations d
         WHERE d.company_id = ar.company_id
           AND d.delegate_user_id = sqlc.narg('user_id')
           AND d.is_active = 1
           AND (d.valid_from IS NULL OR d.valid_from <= CURDATE())
           AND (d.valid_to IS NULL OR d.valid_to >= CURDATE())
           AND (d.entity_types IS NULL OR JSON_CONTAINS(d.entity_types, JSON_QUOTE(ar.entity_type)))
           AND (d.max_amount IS NULL OR CAST(ar.amount AS DECIMAL(18,2)) <= d.max_amount)
           AND (
                (st.approver_kind = 'user' AND d.delegator_user_id = st.approver_user_id)
             OR (st.approver_kind = 'role' AND EXISTS (
                  SELECT 1 FROM company_members dm
                  WHERE dm.company_id = ar.company_id AND dm.user_id = d.delegator_user_id
                    AND dm.role_id = st.approver_role_id AND dm.status = 'active'))
             OR (st.approver_kind = 'project_role' AND ar.project_id IS NOT NULL AND EXISTS (
                  SELECT 1 FROM project_members pm2
                  WHERE pm2.company_id = ar.company_id AND pm2.project_id = ar.project_id
                    AND pm2.user_id = d.delegator_user_id AND pm2.project_role = st.approver_project_role
                    AND (pm2.end_date IS NULL OR pm2.end_date >= CURDATE())))
             OR (st.approver_kind = 'project_role' AND st.approver_project_role = 'project_manager'
                 AND ar.project_id IS NOT NULL AND EXISTS (
                  SELECT 1 FROM projects p2
                  WHERE p2.company_id = ar.company_id AND p2.id = ar.project_id
                    AND p2.project_manager_user_id = d.delegator_user_id))
           )
         )
  )
ORDER BY ar.created_at
LIMIT ? OFFSET ?;
