-- Permission catalog. Seeded by migrations; tenants never create permissions.

-- name: ListAllPermissions :many
SELECT p.id, p.code, p.module, p.description
FROM permissions p
WHERE (sqlc.narg('module') IS NULL OR p.module = sqlc.narg('module'))
ORDER BY p.module, p.code
LIMIT ? OFFSET ?;

-- name: CountPermissions :one
SELECT COUNT(*) AS total
FROM permissions p
WHERE (sqlc.narg('module') IS NULL OR p.module = sqlc.narg('module'));

-- name: ListPermissionModules :many
SELECT p.module, COUNT(*) AS permission_count
FROM permissions p
GROUP BY p.module
ORDER BY p.module;

-- name: GetPermissionByCode :one
SELECT * FROM permissions WHERE code = ?;

-- name: GetPermissionByID :one
SELECT * FROM permissions WHERE id = ?;

-- name: ListPermissionsByCodes :many
SELECT id, code, module, description
FROM permissions
WHERE code IN (sqlc.slice('codes'))
ORDER BY module, code;
