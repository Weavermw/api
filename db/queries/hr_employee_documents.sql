-- Phase 3 (doc 5.3): documents hanging off an employee's file.
--
-- These statements only ever move the link, never the document: the bytes, the number,
-- the confidentiality and the version history all stay in the Phase 2 tables and are
-- read and written through /v1/documents. The join reads the document by its public_id
-- (the shape doc 4 made document identity), and resolves the current version's file for
-- the same reason the document list does, so one round trip fills the Attachments tab.

-- name: ListEmployeeDocuments :many
SELECT hed.public_id AS link_public_id, hed.category, hed.note, hed.created_at AS attached_at,
       d.public_id AS document_public_id, d.document_number, d.title, d.status, d.confidentiality,
       d.expiry_date, d.issue_date,
       dt.code AS type_code, dt.name AS type_name,
       v.public_id AS version_public_id, v.version_number,
       f.original_name AS file_name, f.mime_type, f.size_bytes
FROM hr_employee_documents hed
JOIN documents d ON d.company_id = hed.company_id AND d.public_id = hed.document_public_id
                AND d.deleted_at IS NULL
JOIN document_types dt ON dt.company_id = d.company_id AND dt.id = d.document_type_id
LEFT JOIN document_versions v ON v.company_id = d.company_id AND v.id = d.current_version_id
LEFT JOIN files f ON f.company_id = v.company_id AND f.id = v.file_id
WHERE hed.company_id = sqlc.arg('company_id') AND hed.employee_id = sqlc.arg('employee_id')
ORDER BY hed.created_at DESC, hed.id DESC
LIMIT ? OFFSET ?;

-- name: CountEmployeeDocuments :one
SELECT COUNT(*) AS total
FROM hr_employee_documents hed
JOIN documents d ON d.company_id = hed.company_id AND d.public_id = hed.document_public_id
                AND d.deleted_at IS NULL
WHERE hed.company_id = sqlc.arg('company_id') AND hed.employee_id = sqlc.arg('employee_id');

-- The read-back after an attach, in the same shape as the list so the panel adds the new
-- row without refetching the whole page.
-- name: GetEmployeeDocument :one
SELECT hed.public_id AS link_public_id, hed.category, hed.note, hed.created_at AS attached_at,
       d.public_id AS document_public_id, d.document_number, d.title, d.status, d.confidentiality,
       d.expiry_date, d.issue_date,
       dt.code AS type_code, dt.name AS type_name,
       v.public_id AS version_public_id, v.version_number,
       f.original_name AS file_name, f.mime_type, f.size_bytes
FROM hr_employee_documents hed
JOIN documents d ON d.company_id = hed.company_id AND d.public_id = hed.document_public_id
                AND d.deleted_at IS NULL
JOIN document_types dt ON dt.company_id = d.company_id AND dt.id = d.document_type_id
LEFT JOIN document_versions v ON v.company_id = d.company_id AND v.id = d.current_version_id
LEFT JOIN files f ON f.company_id = v.company_id AND f.id = v.file_id
WHERE hed.company_id = sqlc.arg('company_id') AND hed.employee_id = sqlc.arg('employee_id')
  AND hed.document_public_id = sqlc.arg('document_public_id');

-- name: InsertEmployeeDocument :execresult
INSERT INTO hr_employee_documents (
  public_id, company_id, employee_id, document_public_id, category, note, attached_by_user_id)
VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('employee_id'),
  sqlc.arg('document_public_id'), sqlc.arg('category'), sqlc.narg('note'),
  sqlc.narg('attached_by_user_id'));

-- Removing an attachment unlinks the document; the document row itself stays in the
-- library. The (company, employee, document) triple is the same guard the unique index
-- uses, so a DELETE cannot detach another employee's copy of a shared document.
-- name: DeleteEmployeeDocument :exec
DELETE FROM hr_employee_documents
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND document_public_id = sqlc.arg('document_public_id');

-- Blocks a second attach of the same document to the same employee before the insert, so
-- the handler answers with a sentence rather than a duplicate-key database error.
-- name: CountEmployeeDocumentLink :one
SELECT COUNT(*) AS total FROM hr_employee_documents
WHERE company_id = sqlc.arg('company_id') AND employee_id = sqlc.arg('employee_id')
  AND document_public_id = sqlc.arg('document_public_id');
