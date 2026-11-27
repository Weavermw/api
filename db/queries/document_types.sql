-- Document types: the per-company catalogue that controls prefixes, number
-- formats, approval and expiry rules (doc 4.1, 11).
--
-- reminder_days is nullable JSON and the driver cannot scan NULL into
-- json.RawMessage, so every read substitutes an empty array.

-- name: ListDocumentTypes :many
SELECT dt.public_id, dt.code, dt.name, dt.category, dt.prefix, dt.number_format,
       dt.sequence_reset, dt.requires_approval, dt.requires_expiry,
       COALESCE(dt.reminder_days, JSON_ARRAY()) AS reminder_days,
       dt.default_confidentiality, dt.is_system, dt.is_active, dt.sort_order,
       dt.created_at, dt.updated_at,
       -- An administrator needs to see that a type is in use before deactivating
       -- it, and doc 13 rule 8 forbids deleting it at all.
       (SELECT COUNT(*) FROM documents d
          WHERE d.company_id = dt.company_id AND d.document_type_id = dt.id
            AND d.deleted_at IS NULL) AS document_count
FROM document_types dt
WHERE dt.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('category') IS NULL OR dt.category = sqlc.narg('category'))
  AND (sqlc.narg('search') IS NULL
       OR dt.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR dt.code LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR dt.prefix LIKE CONCAT('%', sqlc.narg('search'), '%'))
ORDER BY dt.sort_order, dt.name
LIMIT ? OFFSET ?;

-- name: CountDocumentTypes :one
SELECT COUNT(*) AS total
FROM document_types dt
WHERE dt.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('category') IS NULL OR dt.category = sqlc.narg('category'))
  AND (sqlc.narg('search') IS NULL
       OR dt.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR dt.code LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR dt.prefix LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- The picker in the upload dialog only offers active types, and the whole list
-- is small enough to return without paging.
-- name: ListActiveDocumentTypes :many
SELECT dt.public_id, dt.code, dt.name, dt.category, dt.prefix, dt.number_format,
       dt.sequence_reset, dt.requires_approval, dt.requires_expiry,
       COALESCE(dt.reminder_days, JSON_ARRAY()) AS reminder_days,
       dt.default_confidentiality, dt.is_system, dt.sort_order
FROM document_types dt
WHERE dt.company_id = ? AND dt.is_active = 1
ORDER BY dt.sort_order, dt.name;

-- Both reads list columns explicitly rather than using dt.*: reminder_days is
-- NULL for most types and the driver cannot scan NULL into []byte.
-- name: GetDocumentTypeByPublicID :one
SELECT dt.id, dt.public_id, dt.company_id, dt.code, dt.name, dt.category, dt.prefix,
       dt.number_format, dt.sequence_reset, dt.requires_approval, dt.requires_expiry,
       COALESCE(dt.reminder_days, JSON_ARRAY()) AS reminder_days,
       dt.default_confidentiality, dt.is_system, dt.is_active, dt.sort_order,
       dt.created_at, dt.updated_at
FROM document_types dt
WHERE dt.company_id = sqlc.arg('company_id') AND dt.public_id = sqlc.arg('public_id');

-- name: GetDocumentTypeByID :one
SELECT dt.id, dt.public_id, dt.company_id, dt.code, dt.name, dt.category, dt.prefix,
       dt.number_format, dt.sequence_reset, dt.requires_approval, dt.requires_expiry,
       COALESCE(dt.reminder_days, JSON_ARRAY()) AS reminder_days,
       dt.default_confidentiality, dt.is_system, dt.is_active, dt.sort_order,
       dt.created_at, dt.updated_at
FROM document_types dt
WHERE dt.company_id = sqlc.arg('company_id') AND dt.id = sqlc.arg('id');

-- name: CreateDocumentType :execresult
INSERT INTO document_types (
  public_id, company_id, code, name, category, prefix, number_format, sequence_reset,
  requires_approval, requires_expiry, reminder_days, default_confidentiality,
  is_system, is_active, sort_order
) VALUES (
  ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 1, ?
);

-- name: UpdateDocumentType :exec
UPDATE document_types
SET name             = COALESCE(sqlc.narg('name'), name),
    prefix           = COALESCE(sqlc.narg('prefix'), prefix),
    number_format    = COALESCE(sqlc.narg('number_format'), number_format),
    sequence_reset   = COALESCE(sqlc.narg('sequence_reset'), sequence_reset),
    requires_approval = COALESCE(sqlc.narg('requires_approval'), requires_approval),
    requires_expiry   = COALESCE(sqlc.narg('requires_expiry'), requires_expiry),
    reminder_days    = COALESCE(sqlc.narg('reminder_days'), reminder_days),
    default_confidentiality = COALESCE(sqlc.narg('default_confidentiality'), default_confidentiality),
    is_active        = COALESCE(sqlc.narg('is_active'), is_active),
    sort_order       = COALESCE(sqlc.narg('sort_order'), sort_order),
    updated_at       = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Prefixes must be unique inside a company because two types sharing one would
-- generate the same number (doc 5.2). The code is excluded so an edit that keeps
-- its own prefix is not mistaken for a clash.
-- name: CountTypesWithPrefix :one
SELECT COUNT(*) AS total
FROM document_types
WHERE company_id = sqlc.arg('company_id')
  AND prefix = sqlc.arg('prefix')
  AND code <> sqlc.arg('code');

-- name: CountTypesWithCode :one
SELECT COUNT(*) AS total
FROM document_types
WHERE company_id = sqlc.arg('company_id') AND code = sqlc.arg('code');

-- The next sort_order for a custom type, so new ones always land at the bottom
-- of the list instead of on top of the seeded catalogue.
-- name: MaxDocumentTypeSortOrder :one
SELECT CAST(COALESCE(MAX(sort_order), 0) AS SIGNED) AS max_sort_order
FROM document_types WHERE company_id = ?;

-- Seeding a brand new company: one row per catalogue entry, in the same order
-- the migration uses (doc 7).
--
-- reminder_days is derived from requires_expiry rather than passed in, so a type
-- that does not expire gets SQL NULL exactly as the backfill migration writes it.
-- A JSON column cannot take an empty string, and the driver sends a nil []byte
-- as one, so "no reminders" cannot be expressed as a parameter.
-- name: InsertSeedDocumentType :exec
INSERT INTO document_types (
  public_id, company_id, code, name, category, prefix, number_format, sequence_reset,
  requires_approval, requires_expiry, reminder_days, default_confidentiality,
  is_system, is_active, sort_order
) VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('code'), sqlc.arg('name'),
  sqlc.arg('category'), sqlc.arg('prefix'), '{PREFIX}-{YYYY}-{SEQ:4}', 'yearly',
  sqlc.arg('requires_approval'), sqlc.arg('requires_expiry'),
  CASE WHEN sqlc.arg('requires_expiry') = 1 THEN JSON_ARRAY(90, 60, 30, 7) ELSE NULL END,
  sqlc.arg('default_confidentiality'), 1, 1, sqlc.arg('sort_order')
);
