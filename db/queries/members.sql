-- Company membership: the bridge between a global user and one tenant.
-- Every list/count query takes company_id and is paged with LIMIT/OFFSET.

-- name: GetMemberScope :one
-- Resolves the public IDs carried in the JWT to the numeric IDs these queries
-- need, in a single round trip. Also proves the user is a member of the company.
SELECT cm.id AS member_id, cm.public_id AS member_public_id, cm.company_id, cm.user_id, cm.role_id, cm.job_title,
       cm.status AS member_status, cm.joined_at,
       r.code AS role_code, r.name AS role_name,
       u.email AS user_email, u.status AS user_status, u.is_platform_admin
FROM company_members cm
JOIN companies c ON c.id = cm.company_id
JOIN users u ON u.id = cm.user_id
JOIN roles r ON r.id = cm.role_id
WHERE c.public_id = sqlc.arg('company_public_id')
  AND u.public_id = sqlc.arg('user_public_id')
  AND cm.status <> 'removed'
  AND c.deleted_at IS NULL;

-- name: ListCompanyMembers :many
SELECT cm.public_id, cm.job_title, cm.status, cm.joined_at, cm.created_at, cm.updated_at,
       u.public_id AS user_public_id, u.email AS user_email, u.status AS user_status,
       u.first_name AS user_first_name, u.last_name AS user_last_name,
       r.public_id AS role_public_id, r.code AS role_code, r.name AS role_name
FROM company_members cm
JOIN users u ON u.id = cm.user_id
JOIN roles r ON r.id = cm.role_id
WHERE cm.company_id = sqlc.arg('company_id')
  -- 'removed' archives a membership rather than describing a live one, so those
  -- rows never come back in the team list.
  AND cm.status <> 'removed'
  AND (sqlc.narg('status') IS NULL OR cm.status = sqlc.narg('status'))
  AND (sqlc.narg('role_code') IS NULL OR r.code = sqlc.narg('role_code'))
  AND (sqlc.narg('search') IS NULL
       OR u.email LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR CONCAT(u.first_name, ' ', u.last_name) LIKE CONCAT('%', sqlc.narg('search'), '%'))
ORDER BY u.first_name, u.last_name
LIMIT ? OFFSET ?;

-- name: CountCompanyMembers :one
SELECT COUNT(*) AS total
FROM company_members cm
JOIN users u ON u.id = cm.user_id
JOIN roles r ON r.id = cm.role_id
WHERE cm.company_id = sqlc.arg('company_id')
  AND cm.status <> 'removed'
  AND (sqlc.narg('status') IS NULL OR cm.status = sqlc.narg('status'))
  AND (sqlc.narg('role_code') IS NULL OR r.code = sqlc.narg('role_code'))
  AND (sqlc.narg('search') IS NULL
       OR u.email LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR CONCAT(u.first_name, ' ', u.last_name) LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- name: GetCompanyMemberByUserPublicID :one
-- Turns the user public_id a client sends into the numeric user_id these queries
-- need, and proves the person belongs to this company at the same time. Documents
-- are owned by a member and shared with members, so a public_id from another
-- tenant must never resolve (doc 13 rule 1). A removed membership is not returned,
-- so the caller sees 404 rather than silently filing a document against somebody
-- who has left. status is returned because ownership needs an active member while
-- a share only needs a real one.
SELECT cm.id AS member_id, cm.user_id, cm.status, cm.job_title,
       u.public_id AS user_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS user_name
FROM company_members cm
JOIN users u ON u.id = cm.user_id
WHERE cm.company_id = sqlc.arg('company_id') AND u.public_id = sqlc.arg('user_public_id')
  AND cm.status <> 'removed';

-- name: GetCompanyMember :one
SELECT cm.*, r.code AS role_code, r.name AS role_name
FROM company_members cm
JOIN roles r ON r.id = cm.role_id
WHERE cm.company_id = ? AND cm.user_id = ?;

-- name: GetCompanyMemberByID :one
SELECT cm.*, r.code AS role_code, r.name AS role_name
FROM company_members cm
JOIN roles r ON r.id = cm.role_id
WHERE cm.id = ?;

-- name: GetCompanyMemberByPublicID :one
SELECT cm.*, r.code AS role_code, r.name AS role_name,
       u.public_id AS user_public_id, u.email AS user_email,
       u.first_name AS user_first_name, u.last_name AS user_last_name
FROM company_members cm
JOIN roles r ON r.id = cm.role_id
JOIN users u ON u.id = cm.user_id
WHERE cm.company_id = sqlc.arg('company_id') AND cm.public_id = sqlc.arg('public_id');

-- name: CreateCompanyMember :execresult
INSERT INTO company_members (public_id, company_id, user_id, role_id, job_title, status, joined_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: UpdateCompanyMemberRole :exec
UPDATE company_members SET role_id = sqlc.arg('role_id'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: UpdateCompanyMemberStatus :exec
UPDATE company_members
SET status = sqlc.arg('status'),
    joined_at = CASE WHEN sqlc.arg('status') = 'active' AND joined_at IS NULL THEN NOW(6) ELSE joined_at END,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: UpdateCompanyMemberJobTitle :exec
UPDATE company_members SET job_title = sqlc.arg('job_title'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: RemoveCompanyMember :exec
UPDATE company_members SET status = 'removed', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Last-owner protection (doc 7.6 rule 2) -------------------------------------

-- name: CountActiveOwners :one
SELECT COUNT(*) AS total
FROM company_members cm
JOIN roles r ON r.id = cm.role_id
WHERE cm.company_id = sqlc.arg('company_id')
  AND cm.status = 'active'
  AND r.code = 'owner';

-- name: CountActiveMembersInRole :one
SELECT COUNT(*) AS total
FROM company_members cm
WHERE cm.company_id = ? AND cm.role_id = ? AND cm.status IN ('active', 'invited');

-- name: ListActiveMemberEmailsByRoleCode :many
SELECT u.email, u.first_name, u.last_name
FROM company_members cm
JOIN roles r ON r.id = cm.role_id
JOIN users u ON u.id = cm.user_id
WHERE cm.company_id = sqlc.arg('company_id')
  AND cm.status = 'active'
  AND r.code = sqlc.arg('role_code');

-- name: ListActiveMemberEmailsByRoleID :many
SELECT u.email, u.first_name, u.last_name
FROM company_members cm
JOIN users u ON u.id = cm.user_id
WHERE cm.company_id = sqlc.arg('company_id')
  AND cm.status = 'active'
  AND cm.role_id = sqlc.arg('role_id');
