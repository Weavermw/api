-- Documents, versions, approval, sharing, tags and expiry (doc 4.5 to 4.9, 6, 9).
--
-- The confidentiality filter is repeated inside every read that can surface a
-- document, because doc 9 requires it to live in SQL: a restricted document must
-- not appear in a list, a search, a detail call or a download for somebody who is
-- not on it. The one exception is the reminder job, which never shows a document
-- to a user - it only tells owners that something expires.

-- The reusable access predicate. `can_view_restricted` arrives as a 0/1 flag the
-- caller derives from documents.view_restricted, and the bare `OR ?` is how MySQL
-- takes a boolean parameter.
--
-- name: ListDocuments :many
SELECT d.id, d.public_id, d.document_number, d.title, d.status, d.confidentiality,
       d.issue_date, d.expiry_date, d.created_at, d.updated_at,
       dt.public_id AS type_public_id, dt.code AS type_code, dt.name AS type_name,
       dt.category AS type_category, dt.requires_approval AS type_requires_approval,
       fd.public_id AS folder_public_id, fd.name AS folder_name,
       BIN_TO_UUID(ou.public_id) AS owner_public_id,
       CONCAT(ou.first_name, ' ', ou.last_name) AS owner_name,
       v.id AS current_version_id, v.public_id AS current_version_public_id,
       v.version_number AS current_version_number,
       fl.original_name AS file_name, fl.mime_type AS file_mime_type,
       fl.size_bytes AS file_size_bytes
FROM documents d
JOIN document_types dt ON dt.company_id = d.company_id AND dt.id = d.document_type_id
LEFT JOIN document_folders fd ON fd.company_id = d.company_id AND fd.id = d.folder_id
JOIN users ou ON ou.id = d.owner_user_id
LEFT JOIN document_versions v ON v.company_id = d.company_id AND v.id = d.current_version_id
LEFT JOIN files fl ON fl.company_id = v.company_id AND fl.id = v.file_id
WHERE d.company_id = sqlc.arg('company_id')
  AND d.deleted_at IS NULL
  AND (sqlc.narg('folder_id') IS NULL OR d.folder_id = sqlc.narg('folder_id'))
  AND (sqlc.narg('type_id') IS NULL OR d.document_type_id = sqlc.narg('type_id'))
  AND (sqlc.narg('status') IS NULL OR d.status = sqlc.narg('status'))
  AND (sqlc.narg('confidentiality') IS NULL OR d.confidentiality = sqlc.narg('confidentiality'))
  AND (sqlc.narg('owner_id') IS NULL OR d.owner_user_id = sqlc.narg('owner_id'))
  AND (sqlc.narg('search') IS NULL
       OR d.title LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR d.document_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR d.reference_number LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (
        d.confidentiality = 'internal'
     OR d.owner_user_id = sqlc.arg('user_id')
     OR d.created_by_user_id = sqlc.arg('user_id')
     OR sqlc.arg('can_view_restricted')
     OR EXISTS (
          SELECT 1 FROM document_shares s
          WHERE s.document_id = d.id
            -- Separate parameter names from user_id, which doc 9 reuses here:
            -- document_shares columns are nullable and sqlc refuses one name
            -- compared against both a NOT NULL and a nullable column. An unset
            -- share_role_id is NULL, which never matches.
            AND (s.user_id = sqlc.arg('share_user_id') OR s.role_id = sqlc.arg('share_role_id'))
        )
  )
ORDER BY d.created_at DESC, d.id DESC
LIMIT ? OFFSET ?;

-- name: CountDocuments :one
SELECT COUNT(*) AS total
FROM documents d
WHERE d.company_id = sqlc.arg('company_id')
  AND d.deleted_at IS NULL
  AND (sqlc.narg('folder_id') IS NULL OR d.folder_id = sqlc.narg('folder_id'))
  AND (sqlc.narg('type_id') IS NULL OR d.document_type_id = sqlc.narg('type_id'))
  AND (sqlc.narg('status') IS NULL OR d.status = sqlc.narg('status'))
  AND (sqlc.narg('confidentiality') IS NULL OR d.confidentiality = sqlc.narg('confidentiality'))
  AND (sqlc.narg('owner_id') IS NULL OR d.owner_user_id = sqlc.narg('owner_id'))
  AND (sqlc.narg('search') IS NULL
       OR d.title LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR d.document_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR d.reference_number LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (
        d.confidentiality = 'internal'
     OR d.owner_user_id = sqlc.arg('user_id')
     OR d.created_by_user_id = sqlc.arg('user_id')
     OR sqlc.arg('can_view_restricted')
     OR EXISTS (
          SELECT 1 FROM document_shares s
          WHERE s.document_id = d.id
            -- Separate parameter names from user_id, which doc 9 reuses here:
            -- document_shares columns are nullable and sqlc refuses one name
            -- compared against both a NOT NULL and a nullable column. An unset
            -- share_role_id is NULL, which never matches.
            AND (s.user_id = sqlc.arg('share_user_id') OR s.role_id = sqlc.arg('share_role_id'))
        )
  );

-- One document, with everything the detail screen shows and everything the
-- service layer needs to decide whether this caller may act on it. A miss here
-- means either it does not exist or the caller may not see it, and the API
-- answers 404 in both cases so a restricted document cannot be probed for
-- existence. Columns are listed instead of d.* so the joined aliases below can
-- never collide with current_version_id.
-- name: GetDocument :one
SELECT d.id, d.public_id, d.document_type_id, d.folder_id, d.document_number, d.title,
       d.description, d.reference_number, d.issued_by, d.status, d.confidentiality,
       d.issue_date, d.effective_date, d.expiry_date, d.owner_user_id,
       d.current_version_id, d.created_by_user_id, d.created_at, d.updated_at,
       dt.public_id AS type_public_id, dt.code AS type_code, dt.name AS type_name,
       dt.category AS type_category, dt.requires_approval AS type_requires_approval,
       dt.requires_expiry AS type_requires_expiry, dt.default_confidentiality AS type_default_confidentiality,
       -- Raw BINARY(16), not BIN_TO_UUID: folder is a LEFT JOIN, so a document
       -- filed without a folder gives NULL here, and sqlc cannot see through the
       -- function call to mark the column nullable - the driver would fail the scan.
       -- The handler renders it, treating absent as no folder.
       fd.public_id AS folder_public_id, fd.name AS folder_name,
       BIN_TO_UUID(ou.public_id) AS owner_public_id,
       CONCAT(ou.first_name, ' ', ou.last_name) AS owner_name,
       BIN_TO_UUID(cu.public_id) AS created_by_public_id,
       CONCAT(cu.first_name, ' ', cu.last_name) AS created_by_name,
       v.version_number AS current_version_number,
       -- Raw BINARY(16), not BIN_TO_UUID: the version is a LEFT JOIN, so a document
       -- filed without a file gives NULL here, and sqlc cannot see through the
       -- function call to mark the column nullable - the driver would fail the scan.
       -- The handler renders it, treating absent as no current version.
       v.public_id AS current_version_public_id,
       fl.original_name AS file_name, fl.mime_type AS file_mime_type,
       fl.size_bytes AS file_size_bytes, fl.scan_status AS file_scan_status,
       (SELECT COUNT(*) FROM document_versions vc
          WHERE vc.company_id = d.company_id AND vc.document_id = d.id) AS version_count
FROM documents d
JOIN document_types dt ON dt.company_id = d.company_id AND dt.id = d.document_type_id
LEFT JOIN document_folders fd ON fd.company_id = d.company_id AND fd.id = d.folder_id
JOIN users ou ON ou.id = d.owner_user_id
JOIN users cu ON cu.id = d.created_by_user_id
LEFT JOIN document_versions v ON v.company_id = d.company_id AND v.id = d.current_version_id
LEFT JOIN files fl ON fl.company_id = v.company_id AND fl.id = v.file_id
WHERE d.company_id = sqlc.arg('company_id') AND d.public_id = sqlc.arg('public_id')
  AND d.deleted_at IS NULL
  AND (
        d.confidentiality = 'internal'
     OR d.owner_user_id = sqlc.arg('user_id')
     OR d.created_by_user_id = sqlc.arg('user_id')
     OR sqlc.arg('can_view_restricted')
     OR EXISTS (
          SELECT 1 FROM document_shares s
          WHERE s.document_id = d.id
            -- Separate parameter names from user_id, which doc 9 reuses here:
            -- document_shares columns are nullable and sqlc refuses one name
            -- compared against both a NOT NULL and a nullable column. An unset
            -- share_role_id is NULL, which never matches.
            AND (s.user_id = sqlc.arg('share_user_id') OR s.role_id = sqlc.arg('share_role_id'))
        )
  );

-- name: CountDocumentsWithNumber :one
SELECT COUNT(*) AS total FROM documents
WHERE company_id = sqlc.arg('company_id') AND document_number = sqlc.arg('document_number');

-- Two guards on edits (doc 6.2 and 13 rules 2 and 8).
-- name: CountDocumentsOfType :one
SELECT COUNT(*) AS total FROM documents
WHERE company_id = sqlc.arg('company_id') AND document_type_id = sqlc.arg('type_id')
  AND deleted_at IS NULL;

-- name: CreateDocument :execresult
INSERT INTO documents (
  public_id, company_id, document_type_id, folder_id, document_number, title, description,
  reference_number, issued_by, status, confidentiality, issue_date, effective_date, expiry_date,
  owner_user_id, created_by_user_id
) VALUES (
  ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
);

-- Metadata only. document_number, status and current_version_id each have their
-- own query, because they move under rules that this one must not bypass.
-- name: UpdateDocumentMetadata :exec
UPDATE documents
SET title               = COALESCE(sqlc.narg('title'), title),
    description         = COALESCE(sqlc.narg('description'), description),
    reference_number    = COALESCE(sqlc.narg('reference_number'), reference_number),
    issued_by           = COALESCE(sqlc.narg('issued_by'), issued_by),
    confidentiality     = COALESCE(sqlc.narg('confidentiality'), confidentiality),
    issue_date          = COALESCE(sqlc.narg('issue_date'), issue_date),
    effective_date      = COALESCE(sqlc.narg('effective_date'), effective_date),
    expiry_date         = COALESCE(sqlc.narg('expiry_date'), expiry_date),
    folder_id           = COALESCE(sqlc.narg('folder_id'), folder_id),
    owner_user_id       = COALESCE(sqlc.narg('owner_user_id'), owner_user_id),
    updated_at          = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: SetDocumentStatus :exec
UPDATE documents SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: SetDocumentCurrentVersion :exec
UPDATE documents SET current_version_id = sqlc.arg('version_id'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- Soft delete (doc 10). The number stays consumed and the versions stay on disk
-- until a retention job says otherwise.
-- name: SoftDeleteDocument :exec
UPDATE documents SET deleted_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- Sequences (doc 5.3). All three run inside the create transaction: the UPDATE
-- takes the row lock, so two people filing the same kind of document at the same
-- moment get different numbers, and a rollback gives the number back.
-- name: EnsureSequenceRow :exec
INSERT IGNORE INTO document_sequences (company_id, document_type_id, period_key, seq_value)
VALUES (?, ?, ?, 0);

-- name: IncrementSequence :exec
UPDATE document_sequences SET seq_value = seq_value + 1
WHERE company_id = ? AND document_type_id = ? AND period_key = ?;

-- name: GetSequenceValue :one
SELECT seq_value FROM document_sequences
WHERE company_id = ? AND document_type_id = ? AND period_key = ?;

-- The highest number already issued for the type in one period, used to preview
-- the next number without consuming it (doc 11). The period key is worked out the
-- same way generation works it out, so the preview cannot drift from the real thing.
-- name: PeekSequenceValue :one
SELECT CAST(COALESCE(MAX(seq_value), 0) AS UNSIGNED) AS seq_value FROM document_sequences
WHERE company_id = ? AND document_type_id = ? AND period_key = ?;

-- Versions (doc 4.6, 13 rule 4: append-only).
-- name: CreateDocumentVersion :execresult
INSERT INTO document_versions (
  public_id, company_id, document_id, version_number, file_id, change_note, uploaded_by_user_id
) VALUES (
  ?, ?, ?, ?, ?, ?, ?
);

-- name: MaxVersionNumber :one
SELECT CAST(COALESCE(MAX(version_number), 0) AS UNSIGNED) AS version_number FROM document_versions
WHERE company_id = sqlc.arg('company_id') AND document_id = sqlc.arg('document_id');

-- name: ListDocumentVersions :many
SELECT v.public_id, v.version_number, v.change_note, v.created_at,
       fl.original_name AS file_name, fl.mime_type, fl.size_bytes, fl.checksum_sha256,
       fl.extension, u.public_id AS uploaded_by_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS uploaded_by_name
FROM document_versions v
JOIN files fl ON fl.company_id = v.company_id AND fl.id = v.file_id
JOIN users u ON u.id = v.uploaded_by_user_id
WHERE v.company_id = sqlc.arg('company_id') AND v.document_id = sqlc.arg('document_id')
ORDER BY v.version_number DESC;

-- name: GetDocumentVersionByNumber :one
SELECT v.*, fl.original_name AS file_name, fl.mime_type AS file_mime_type,
       fl.size_bytes AS file_size_bytes, fl.storage_driver, fl.storage_key,
       fl.scan_status, fl.checksum_sha256
FROM document_versions v
JOIN files fl ON fl.company_id = v.company_id AND fl.id = v.file_id
WHERE v.company_id = sqlc.arg('company_id') AND v.document_id = sqlc.arg('document_id')
  AND v.version_number = sqlc.arg('version_number');

-- Approval (doc 4.7, 6.2). One pending request per document at a time.
-- name: CreateDocumentApproval :execresult
INSERT INTO document_approvals (
  public_id, company_id, document_id, version_id, requested_by_user_id, status
) VALUES (
  ?, ?, ?, ?, ?, 'pending'
);

-- name: GetPendingApproval :one
SELECT a.* FROM document_approvals a
WHERE a.company_id = sqlc.arg('company_id') AND a.document_id = sqlc.arg('document_id')
  AND a.status = 'pending'
ORDER BY a.id DESC LIMIT 1;

-- name: ListDocumentApprovals :many
SELECT a.public_id, a.status, a.comment, a.created_at, a.decided_at,
       ru.public_id AS requested_by_public_id,
       CONCAT(ru.first_name, ' ', ru.last_name) AS requested_by_name,
       au.public_id AS approver_public_id,
       -- CONCAT_WS, not CONCAT: an undecided request has no approver, and CONCAT
       -- would return NULL for the whole name while sqlc types the column NOT NULL.
       -- CONCAT_WS skips the NULL arguments, so the result really is never NULL.
       CONCAT_WS(' ', au.first_name, au.last_name) AS approver_name,
       a.version_id
FROM document_approvals a
JOIN users ru ON ru.id = a.requested_by_user_id
LEFT JOIN users au ON au.id = a.approver_user_id
WHERE a.company_id = sqlc.arg('company_id') AND a.document_id = sqlc.arg('document_id')
ORDER BY a.id DESC;

-- name: DecideApproval :exec
UPDATE document_approvals
SET status = sqlc.arg('status'),
    approver_user_id = sqlc.arg('approver_user_id'),
    comment = COALESCE(sqlc.narg('comment'), comment),
    decided_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'pending';

-- A new version or an edit voids whatever was in flight, so the open request is
-- cancelled rather than left pointing at a document that is no longer waiting.
-- name: CancelPendingApprovals :exec
UPDATE document_approvals SET status = 'cancelled', decided_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND document_id = sqlc.arg('document_id')
  AND status = 'pending';

-- Sharing (doc 4.8). Shares are replaced as a set, so PUT is one delete plus
-- inserts inside a transaction.
-- name: ListDocumentShares :many
-- A share names a person or a role, never both, so the other side of each LEFT
-- JOIN is NULL. Those two columns stay raw BINARY(16) for the same reason the
-- current version does: sqlc types a function result NOT NULL, and scanning a
-- NULL into a string fails at runtime. The handler renders them and reads an
-- absent one as "this share is of the other kind".
SELECT s.public_id, s.access, s.created_at,
       u.public_id AS user_public_id,
       -- CONCAT_WS for the same reason as the approver name: a role share has no user.
       CONCAT_WS(' ', u.first_name, u.last_name) AS user_name, u.email AS user_email,
       r.public_id AS role_public_id,
       r.name AS role_name, r.code AS role_code,
       gu.public_id AS granted_by_public_id
FROM document_shares s
LEFT JOIN users u ON u.id = s.user_id
LEFT JOIN roles r ON r.id = s.role_id
JOIN users gu ON gu.id = s.granted_by_user_id
WHERE s.company_id = sqlc.arg('company_id') AND s.document_id = sqlc.arg('document_id')
ORDER BY s.created_at;

-- name: DeleteDocumentShares :exec
DELETE FROM document_shares
WHERE company_id = sqlc.arg('company_id') AND document_id = sqlc.arg('document_id');

-- name: CreateDocumentShare :exec
INSERT INTO document_shares (
  public_id, company_id, document_id, user_id, role_id, access, granted_by_user_id
) VALUES (
  ?, ?, ?, ?, ?, ?, ?
);

-- Tags (doc 4.9).
-- name: ListCompanyTags :many
SELECT t.public_id, t.name,
       (SELECT COUNT(*) FROM document_tags dt2
          JOIN documents d ON d.id = dt2.document_id
          WHERE dt2.tag_id = t.id AND d.company_id = t.company_id AND d.deleted_at IS NULL) AS document_count
FROM tags t
WHERE t.company_id = ?
ORDER BY t.name
LIMIT ? OFFSET ?;

-- name: CountCompanyTags :one
SELECT COUNT(*) AS total FROM tags WHERE company_id = ?;

-- name: GetTagByName :one
SELECT t.* FROM tags t
WHERE t.company_id = sqlc.arg('company_id') AND t.name = sqlc.arg('name');

-- name: GetTagByID :one
SELECT t.* FROM tags t WHERE t.company_id = ? AND t.id = ?;

-- name: CreateTag :execresult
INSERT INTO tags (public_id, company_id, name) VALUES (?, ?, ?);

-- name: AddDocumentTag :exec
INSERT INTO document_tags (document_id, tag_id) VALUES (?, ?);

-- name: RemoveDocumentTag :exec
DELETE FROM document_tags
WHERE document_id = sqlc.arg('document_id') AND tag_id = sqlc.arg('tag_id')
  AND document_id IN (SELECT id FROM documents WHERE company_id = sqlc.arg('company_id'));

-- name: ListDocumentTags :many
SELECT t.public_id, t.name
FROM document_tags dt
JOIN tags t ON t.id = dt.tag_id
WHERE dt.document_id = ?
ORDER BY t.name;

-- name: DeleteDocumentTagsForDocument :exec
DELETE FROM document_tags
WHERE document_id = sqlc.arg('document_id')
  AND document_id IN (SELECT id FROM documents WHERE company_id = sqlc.arg('company_id'));

-- Expiry (doc 6.3). `horizon` is today plus the days asked for, worked out in Go
-- in the company's time zone, because MySQL will not take a placeholder inside
-- INTERVAL and CURDATE() would use the database server's date rather than the
-- tenant's. A document already past its date is included, because an expired
-- certificate is more urgent than one that expires next week.
-- name: ListExpiringDocuments :many
SELECT d.public_id, d.document_number, d.title, d.expiry_date, d.status, d.confidentiality,
       DATEDIFF(d.expiry_date, CURDATE()) AS days_until_expiry,
       dt.public_id AS type_public_id, dt.name AS type_name,
       BIN_TO_UUID(fd.public_id) AS folder_public_id,
       BIN_TO_UUID(ou.public_id) AS owner_public_id,
       CONCAT(ou.first_name, ' ', ou.last_name) AS owner_name
FROM documents d
JOIN document_types dt ON dt.company_id = d.company_id AND dt.id = d.document_type_id
LEFT JOIN document_folders fd ON fd.company_id = d.company_id AND fd.id = d.folder_id
JOIN users ou ON ou.id = d.owner_user_id
WHERE d.company_id = sqlc.arg('company_id')
  AND d.deleted_at IS NULL
  AND d.expiry_date IS NOT NULL
  AND d.status <> 'archived'
  AND d.expiry_date <= sqlc.arg('horizon')
  AND (
        d.confidentiality = 'internal'
     OR d.owner_user_id = sqlc.arg('user_id')
     OR d.created_by_user_id = sqlc.arg('user_id')
     OR sqlc.arg('can_view_restricted')
     OR EXISTS (
          SELECT 1 FROM document_shares s
          WHERE s.document_id = d.id
            -- Separate parameter names from user_id, which doc 9 reuses here:
            -- document_shares columns are nullable and sqlc refuses one name
            -- compared against both a NOT NULL and a nullable column. An unset
            -- share_role_id is NULL, which never matches.
            AND (s.user_id = sqlc.arg('share_user_id') OR s.role_id = sqlc.arg('share_role_id'))
        )
  )
ORDER BY d.expiry_date
LIMIT ? OFFSET ?;

-- name: CountExpiringDocuments :one
SELECT COUNT(*) AS total
FROM documents d
WHERE d.company_id = sqlc.arg('company_id')
  AND d.deleted_at IS NULL
  AND d.expiry_date IS NOT NULL
  AND d.status <> 'archived'
  AND d.expiry_date <= sqlc.arg('horizon')
  AND (
        d.confidentiality = 'internal'
     OR d.owner_user_id = sqlc.arg('user_id')
     OR d.created_by_user_id = sqlc.arg('user_id')
     OR sqlc.arg('can_view_restricted')
     OR EXISTS (
          SELECT 1 FROM document_shares s
          WHERE s.document_id = d.id
            -- Separate parameter names from user_id, which doc 9 reuses here:
            -- document_shares columns are nullable and sqlc refuses one name
            -- compared against both a NOT NULL and a nullable column. An unset
            -- share_role_id is NULL, which never matches.
            AND (s.user_id = sqlc.arg('share_user_id') OR s.role_id = sqlc.arg('share_role_id'))
        )
  );

-- The nightly reminder sweep (doc 6.3). One document can match several thresholds
-- on different days, and document_reminder_log makes each one fire exactly once.
-- This deliberately crosses tenants, so it returns company_id and never runs a
-- confidentiality filter: it addresses the owner, who always sees their own.
-- name: ListDocumentsDueForReminder :many
SELECT d.id AS document_id, d.company_id, BIN_TO_UUID(d.public_id) AS document_public_id,
       d.title, d.document_number, d.expiry_date, d.owner_user_id,
       DATEDIFF(d.expiry_date, CURDATE()) AS days_before,
       dt.name AS type_name, dt.id AS document_type_id
FROM documents d
JOIN document_types dt ON dt.company_id = d.company_id AND dt.id = d.document_type_id
WHERE d.deleted_at IS NULL
  AND d.status <> 'archived'
  AND d.expiry_date IS NOT NULL
  AND DATEDIFF(d.expiry_date, CURDATE()) >= 0
  AND JSON_LENGTH(dt.reminder_days) > 0
  AND JSON_CONTAINS(dt.reminder_days, CAST(DATEDIFF(d.expiry_date, CURDATE()) AS JSON))
  AND NOT EXISTS (
      SELECT 1 FROM document_reminder_log l
      WHERE l.document_id = d.id AND l.days_before = DATEDIFF(d.expiry_date, CURDATE())
  )
ORDER BY d.expiry_date
LIMIT 200;

-- name: RecordDocumentReminder :exec
INSERT INTO document_reminder_log (company_id, document_id, days_before, sent_at)
VALUES (?, ?, ?, NOW(6));

-- Who to tell: the people in this company who can approve documents are the ones
-- accountable for a lapsed certificate (doc 6.3).
-- name: ListMemberUserIDsHavingPermission :many
SELECT cm.user_id
FROM company_members cm
JOIN roles r ON r.id = cm.role_id
JOIN role_permissions rp ON rp.role_id = r.id
JOIN permissions p ON p.id = rp.permission_id
WHERE cm.company_id = sqlc.arg('company_id')
  AND cm.status = 'active'
  AND p.code = sqlc.arg('code');

-- name: GetDocumentByID :one
SELECT id, public_id, title FROM documents
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');
