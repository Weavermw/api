-- Roles. System roles (company_id IS NULL) are the catalog companies clone
-- from; every assignable role is company-scoped because the composite foreign
-- key company_members (company_id, role_id) -> roles (company_id, id) rejects
-- a parent row whose company_id is NULL.

-- name: ListCompanyRoles :many
SELECT r.public_id, r.code, r.name, r.description, r.is_system, r.based_on_role_id,
       r.created_at, r.updated_at,
       COUNT(DISTINCT rp.permission_id) AS permission_count,
       COUNT(DISTINCT cm.id) AS member_count
FROM roles r
LEFT JOIN role_permissions rp ON rp.role_id = r.id
LEFT JOIN company_members cm ON cm.role_id = r.id AND cm.status <> 'removed'
WHERE r.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('search') IS NULL
       OR r.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR r.code LIKE CONCAT('%', sqlc.narg('search'), '%'))
GROUP BY r.id, r.public_id, r.code, r.name, r.description, r.is_system,
         r.based_on_role_id, r.created_at, r.updated_at
ORDER BY r.is_system DESC, r.name
LIMIT ? OFFSET ?;

-- name: CountCompanyRoles :one
SELECT COUNT(*) AS total
FROM roles r
WHERE r.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('search') IS NULL
       OR r.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR r.code LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- name: ListSystemRoles :many
SELECT r.public_id, r.code, r.name, r.description, r.created_at, r.updated_at,
       COUNT(DISTINCT rp.permission_id) AS permission_count
FROM roles r
LEFT JOIN role_permissions rp ON rp.role_id = r.id
WHERE r.company_id IS NULL
GROUP BY r.id, r.public_id, r.code, r.name, r.description, r.created_at, r.updated_at
ORDER BY r.name
LIMIT ? OFFSET ?;

-- name: CountSystemRoles :one
SELECT COUNT(*) AS total FROM roles WHERE company_id IS NULL;

-- Full catalog used inside the registration transaction, which has to clone
-- every system role and therefore must not page through them.
-- name: ListAllSystemRoles :many
SELECT * FROM roles WHERE company_id IS NULL ORDER BY name;

-- name: GetRoleByID :one
SELECT * FROM roles WHERE id = ?;

-- Tenant-safe lookup: the role must belong to this company.
-- name: GetCompanyRole :one
SELECT * FROM roles WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetRoleByPublicID :one
SELECT * FROM roles WHERE public_id = ?;

-- name: GetSystemRoleByCode :one
SELECT * FROM roles WHERE company_id IS NULL AND code = ?;

-- name: GetCompanyRoleByCode :one
SELECT * FROM roles WHERE company_id = ? AND code = ?;

-- Company registration clones the system catalogue, so is_system is a
-- parameter rather than a literal: a cloned default is still a system role and
-- must stay immutable inside the company.
-- name: CreateRole :execresult
INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: UpdateRole :exec
UPDATE roles
SET name = COALESCE(sqlc.narg('name'), name),
    description = COALESCE(sqlc.narg('description'), description),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- A system role has company_id NULL and is never touched by this query.
-- name: DeleteRole :exec
DELETE FROM roles WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Role permissions -----------------------------------------------------------

-- name: ListRolePermissionCodes :many
SELECT p.code
FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE rp.role_id = ?
ORDER BY p.module, p.code;

-- name: ListRolePermissions :many
SELECT p.id, p.code, p.module, p.description
FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE rp.role_id = ?
ORDER BY p.module, p.code;

-- name: DeleteRolePermissions :exec
DELETE FROM role_permissions WHERE role_id = ?;

-- name: InsertRolePermission :exec
INSERT INTO role_permissions (role_id, permission_id)
VALUES (?, ?);

-- Used when cloning a role (duplicate endpoint and company registration).
-- name: CopyRolePermissions :exec
INSERT INTO role_permissions (role_id, permission_id)
SELECT sqlc.arg('target_role_id'), rp.permission_id
FROM role_permissions rp
WHERE rp.role_id = sqlc.arg('source_role_id');

-- name: GetCompanyRoleByPublicID :one
-- The company-scoped twin of GetRoleByPublicID. A document share names a role, and
-- document_shares carries a composite key on (company_id, role_id), so a role from
-- another tenant - or a system role, whose company_id is NULL - can never be a
-- valid target. Resolving it here turns that into a clear 404 instead of a foreign
-- key error (doc 4.8, 13 rule 1).
SELECT * FROM roles
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');
