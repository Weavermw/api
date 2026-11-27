-- Approval engine v2 (phase-6-7 doc section 3): settings, the authority
-- limits grid, delegations, comments, events and packet snapshots.

-- Settings -----------------------------------------------------------------

-- name: GetApprovalSettings :one
SELECT * FROM approval_settings WHERE company_id = sqlc.arg('company_id');

-- name: UpsertApprovalSettings :exec
INSERT INTO approval_settings (
  company_id, no_rule_behaviour, fallback_role_id, fallback_user_id,
  allow_email_decisions, step_up_entity_types,
  auto_satisfy_duplicate_approver, default_chain_mode
) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  no_rule_behaviour = VALUES(no_rule_behaviour),
  fallback_role_id = VALUES(fallback_role_id),
  fallback_user_id = VALUES(fallback_user_id),
  allow_email_decisions = VALUES(allow_email_decisions),
  step_up_entity_types = VALUES(step_up_entity_types),
  auto_satisfy_duplicate_approver = VALUES(auto_satisfy_duplicate_approver),
  default_chain_mode = VALUES(default_chain_mode);

-- Used by company registration so a new tenant never relies on the absent-row
-- defaults.
-- name: EnsureApprovalSettings :exec
INSERT IGNORE INTO approval_settings (company_id) VALUES (?);

-- Authority limits -----------------------------------------------------------

-- name: ListAuthorityLimits :many
SELECT al.*,
       COALESCE(r.name, '') AS role_name,
       COALESCE(CONCAT(u.first_name, ' ', u.last_name), '') AS user_name
FROM authority_limits al
LEFT JOIN roles r ON r.id = al.role_id
LEFT JOIN users u ON u.id = al.user_id
WHERE al.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('entity_type') IS NULL OR al.entity_type = sqlc.narg('entity_type'))
ORDER BY al.entity_type, al.sort_order, al.max_amount IS NULL, al.max_amount, al.id;

-- name: GetAuthorityLimitByPublicID :one
SELECT * FROM authority_limits
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateAuthorityLimit :execresult
INSERT INTO authority_limits (
  public_id, company_id, entity_type, role_id, user_id, project_role,
  max_amount, currency, chain_mode, sort_order, is_active
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateAuthorityLimit :exec
UPDATE authority_limits
SET entity_type = sqlc.narg('entity_type'), role_id = sqlc.narg('role_id'),
    user_id = sqlc.narg('user_id'), project_role = sqlc.narg('project_role'),
    max_amount = sqlc.narg('max_amount'), currency = sqlc.narg('currency'),
    chain_mode = sqlc.narg('chain_mode'), sort_order = sqlc.narg('sort_order'),
    is_active = sqlc.arg('is_active'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteAuthorityLimit :exec
DELETE FROM authority_limits
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- The generator replaces only the rows it wrote; hand-edited rules survive a
-- regeneration (doc 3.10 step 3).
-- name: DeleteGeneratedApprovalRules :exec
DELETE FROM approval_rules
WHERE company_id = sqlc.arg('company_id')
  AND entity_type = sqlc.arg('entity_type')
  AND is_generated = 1;

-- Delegations ---------------------------------------------------------------

-- name: CreateApprovalDelegation :execresult
INSERT INTO approval_delegations (
  public_id, company_id, delegator_user_id, delegate_user_id, entity_types,
  max_amount, valid_from, valid_to, is_active
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetApprovalDelegationByPublicID :one
SELECT * FROM approval_delegations
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: RevokeApprovalDelegation :exec
UPDATE approval_delegations
SET is_active = 0, revoked_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND is_active = 1;

-- name: ListApprovalDelegations :many
SELECT d.*,
       CONCAT(du.first_name, ' ', du.last_name) AS delegator_name,
       CONCAT(eu.first_name, ' ', eu.last_name) AS delegate_name
FROM approval_delegations d
JOIN users du ON du.id = d.delegator_user_id
JOIN users eu ON eu.id = d.delegate_user_id
WHERE d.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('user_id') IS NULL
       OR d.delegator_user_id = sqlc.narg('user_id')
       OR d.delegate_user_id = sqlc.narg('user_id'))
ORDER BY d.is_active DESC, d.created_at DESC;

-- The delegations that let THIS user act for somebody else on THIS document.
-- The engine re-checks in Go that the delegator actually covers the step's
-- approver (role membership, project role), so this query only narrows the
-- candidate set.
-- name: ListActiveDelegationsForDelegate :many
SELECT delegator_user_id FROM approval_delegations
WHERE company_id = sqlc.arg('company_id')
  AND delegate_user_id = sqlc.arg('delegate_user_id')
  AND is_active = 1
  AND (valid_from IS NULL OR valid_from <= CURDATE())
  AND (valid_to IS NULL OR valid_to >= CURDATE())
  AND (entity_types IS NULL OR JSON_CONTAINS(entity_types, JSON_QUOTE(sqlc.arg('entity_type'))))
  AND (max_amount IS NULL OR CAST(sqlc.arg('amount') AS DECIMAL(18,2)) <= max_amount);

-- Is user_id an active member of role_id in this company? Used to test
-- whether a delegation's delegator covers a role-kind step.
-- name: HasCompanyRoleMembership :one
SELECT COUNT(*) FROM company_members
WHERE company_id = sqlc.arg('company_id')
  AND user_id = sqlc.arg('user_id')
  AND role_id = sqlc.arg('role_id')
  AND status = 'active';

-- Comments and events ---------------------------------------------------------

-- name: InsertApprovalComment :exec
INSERT INTO approval_comments (company_id, request_id, step_id, user_id, body)
VALUES (?, ?, ?, ?, ?);

-- name: ListApprovalComments :many
SELECT c.*, CONCAT(u.first_name, ' ', u.last_name) AS author_name
FROM approval_comments c
JOIN users u ON u.id = c.user_id
WHERE c.company_id = sqlc.arg('company_id') AND c.request_id = sqlc.arg('request_id')
ORDER BY c.created_at, c.id;

-- name: InsertApprovalEvent :exec
INSERT INTO approval_events (company_id, request_id, event_type, actor_user_id, payload)
VALUES (?, ?, ?, ?, ?);

-- name: ListApprovalEvents :many
SELECT id, company_id, request_id, event_type, actor_user_id,
       COALESCE(payload, 'null') AS payload, created_at
FROM approval_events
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id')
ORDER BY created_at, id;

-- Snapshots -------------------------------------------------------------------

-- name: InsertApprovalSnapshot :exec
INSERT INTO approval_snapshots (company_id, request_id, entity_type, entity_id, snapshot, sha256)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GetApprovalSnapshotByRequest :one
SELECT * FROM approval_snapshots
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id');
