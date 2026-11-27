-- Stored objects (doc 4.4). A files row is only bytes and metadata: it becomes a
-- document when a document_versions row points at it, which is why an upload and
-- a create are two separate calls (doc 6.1).

-- name: CreateFile :execresult
INSERT INTO files (
  public_id, company_id, storage_driver, storage_key, original_name, extension,
  mime_type, size_bytes, checksum_sha256, scan_status, uploaded_by_user_id
) VALUES (
  ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
);

-- name: GetFileByPublicID :one
SELECT f.* FROM files f
WHERE f.company_id = sqlc.arg('company_id') AND f.public_id = sqlc.arg('public_id');

-- name: GetFileByID :one
SELECT f.* FROM files f
WHERE f.company_id = sqlc.arg('company_id') AND f.id = sqlc.arg('id');

-- Storage quota, checked before any bytes are written (doc 10). The plan limit
-- comes from the subscription, so the caller only needs the used total here.
-- name: SumCompanyFileBytes :one
SELECT CAST(COALESCE(SUM(size_bytes), 0) AS UNSIGNED) AS total_bytes FROM files WHERE company_id = ?;

-- Files that were uploaded and never attached are removed nightly (doc 6.1).
-- Anything referenced by a version is permanent, because versions are append-only.
-- The cutoff is a timestamp the caller works out, because MySQL will not take a
-- placeholder inside INTERVAL.
-- name: ListUnattachedFiles :many
SELECT f.id, f.public_id, f.company_id, f.storage_driver, f.storage_key, f.size_bytes, f.created_at
FROM files f
WHERE f.created_at < sqlc.arg('older_than')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, file_id FROM document_versions) AS v
      WHERE v.company_id = f.company_id AND v.file_id = f.id
  )
ORDER BY f.created_at
LIMIT ?;

-- name: MarkFileScanned :exec
UPDATE files SET scan_status = ? WHERE company_id = ? AND id = ?;

-- The row only ever becomes history once nothing references it, so this is used
-- by the retention job and never by a user action.
-- name: DeleteFile :exec
DELETE FROM files WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- A version's file is needed to stream a download: the document says what it is,
-- the version says which one, the file says where the bytes are.
-- name: GetFileForVersion :one
SELECT f.* FROM files f
JOIN document_versions v ON v.company_id = f.company_id AND v.file_id = f.id
WHERE v.company_id = sqlc.arg('company_id') AND v.id = sqlc.arg('version_id');

-- A files row becomes permanent when a document_versions row points at it, and
-- that may only happen once: re-attaching the same stored object to a second
-- document would leave two documents whose retention depends on each other.
-- name: CountVersionsForFile :one
SELECT CAST(COUNT(*) AS UNSIGNED) AS version_count FROM document_versions
WHERE company_id = sqlc.arg('company_id') AND file_id = sqlc.arg('file_id');
