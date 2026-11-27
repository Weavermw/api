-- The folder tree (doc 4.3, 11). Every read is company-scoped and never returns
-- a soft-deleted folder unless the query says so.

-- name: ListFolders :many
SELECT f.public_id, f.name, f.is_system,
       -- No BIN_TO_UUID here: sqlc cannot see through a function call, so it would
       -- type the column NOT NULL and the driver would fail to scan the root's NULL.
       -- The raw BINARY(16) keeps its nullability, and the handler renders it.
       p.public_id AS parent_public_id,
       p.name AS parent_name,
       f.created_at, f.updated_at,
       (SELECT COUNT(*) FROM documents d
          WHERE d.company_id = f.company_id AND d.folder_id = f.id
            AND d.deleted_at IS NULL) AS document_count
FROM document_folders f
LEFT JOIN document_folders p ON p.company_id = f.company_id AND p.id = f.parent_id
WHERE f.company_id = sqlc.arg('company_id')
  AND f.deleted_at IS NULL
  AND (sqlc.narg('parent_id') IS NULL OR f.parent_id = sqlc.narg('parent_id'))
ORDER BY f.is_system DESC, f.name
LIMIT ? OFFSET ?;

-- name: CountFolders :one
SELECT COUNT(*) AS total
FROM document_folders f
WHERE f.company_id = sqlc.arg('company_id')
  AND f.deleted_at IS NULL
  AND (sqlc.narg('parent_id') IS NULL OR f.parent_id = sqlc.narg('parent_id'));

-- The whole tree in one round trip. A company has dozens of folders at most, so
-- the desktop app builds the hierarchy client side instead of asking per level.
-- name: ListAllFolders :many
SELECT f.id, f.public_id, f.company_id, f.parent_id, f.name, f.is_system, f.created_at, f.updated_at
FROM document_folders f
WHERE f.company_id = ? AND f.deleted_at IS NULL
ORDER BY f.parent_id IS NULL DESC, f.name;

-- name: GetRootFolder :one
SELECT f.* FROM document_folders f
WHERE f.company_id = ? AND f.parent_id IS NULL AND f.deleted_at IS NULL
LIMIT 1;

-- name: GetFolderByPublicID :one
SELECT f.* FROM document_folders f
WHERE f.company_id = sqlc.arg('company_id') AND f.public_id = sqlc.arg('public_id');

-- name: GetFolderByID :one
SELECT f.* FROM document_folders f
WHERE f.company_id = sqlc.arg('company_id') AND f.id = sqlc.arg('id');

-- name: CreateFolder :execresult
INSERT INTO document_folders (public_id, company_id, parent_id, name, is_system, created_by_user_id)
VALUES (?, ?, ?, ?, 0, ?);

-- The seven starter folders a company is born with (doc 7). They are ordinary
-- folders that a company may rename or delete, and is_system only marks where
-- they came from.
-- name: InsertSeedFolder :exec
INSERT INTO document_folders (public_id, company_id, parent_id, name, is_system)
VALUES (?, ?, ?, ?, 1);

-- A company that predates Phase 2 gets its root back-filled by the migration, so
-- registration is the only place a root is made.
-- name: InsertRootFolder :execresult
INSERT INTO document_folders (public_id, company_id, parent_id, name, is_system)
VALUES (?, ?, NULL, 'Documents', 1);

-- name: RenameFolder :exec
UPDATE document_folders SET name = sqlc.arg('name'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: MoveFolder :exec
UPDATE document_folders SET parent_id = sqlc.arg('parent_id'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Soft delete only (doc 10): the documents inside stay reachable through their
-- own folder path until someone files them elsewhere.
-- name: SoftDeleteFolder :exec
UPDATE document_folders SET deleted_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Both counts guard a delete: doc 4.3 keeps the tree honest by refusing to remove
-- a folder that still holds something.
-- name: CountChildFolders :one
SELECT COUNT(*) AS total FROM document_folders
WHERE company_id = sqlc.arg('company_id') AND parent_id = sqlc.arg('parent_id')
  AND deleted_at IS NULL;

-- name: CountDocumentsInFolder :one
SELECT COUNT(*) AS total FROM documents
WHERE company_id = sqlc.arg('company_id') AND folder_id = sqlc.arg('folder_id')
  AND deleted_at IS NULL;

-- Two siblings cannot share a name. parent_id is never NULL here because the
-- root always exists, so the unique key really does apply.
-- name: CountFoldersNamed :one
SELECT COUNT(*) AS total FROM document_folders
WHERE company_id = sqlc.arg('company_id') AND parent_id = sqlc.arg('parent_id')
  AND name = sqlc.arg('name') AND deleted_at IS NULL;

-- Moving a folder inside its own subtree would make everything below it
-- unreachable, so the service walks ListAllFolders in Go and refuses the move.
-- A recursive CTE is deliberately not used here: the tree is small, and keeping
-- the check in one place makes the reason for a refusal easier to explain to the
-- person who triggered it.
