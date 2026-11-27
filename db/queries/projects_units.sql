-- Phase 4A: units of measure and numbering series settings (doc 4.1, 4.2).
-- The counters themselves stay in number_sequences (Phase 3), shared with the
-- HR series; only the per-company prefix/format lives here.

-- name: ListUnits :many
SELECT u.id, u.public_id, u.company_id, u.code, u.name, u.dimension, u.is_active
FROM units_of_measure u
WHERE (u.company_id IS NULL OR u.company_id = sqlc.arg('company_id'))
  AND (sqlc.arg('active_only') = 0 OR u.is_active = 1)
ORDER BY u.company_id IS NOT NULL, u.dimension, u.name
LIMIT 300;

-- name: GetUnit :one
SELECT * FROM units_of_measure
WHERE id = sqlc.arg('id')
  AND (company_id IS NULL OR company_id = sqlc.arg('company_id'));

-- name: GetUnitByPublicID :one
SELECT * FROM units_of_measure
WHERE public_id = ?;

-- name: GetUnitByCode :one
SELECT * FROM units_of_measure
WHERE code = sqlc.arg('code')
  AND (company_id IS NULL OR company_id = sqlc.arg('company_id'))
ORDER BY company_id IS NOT NULL
LIMIT 1;

-- name: CreateUnit :execresult
INSERT INTO units_of_measure (public_id, company_id, code, name, dimension, is_active)
VALUES (?, ?, ?, ?, ?, ?);

-- name: UpdateUnit :exec
UPDATE units_of_measure
SET name = sqlc.arg('name'),
    dimension = sqlc.arg('dimension'),
    is_active = sqlc.arg('is_active'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListNumberSeriesSettings :many
SELECT * FROM number_series_settings
WHERE company_id = ?
ORDER BY series_code;

-- name: GetNumberSeriesSetting :one
SELECT * FROM number_series_settings
WHERE company_id = sqlc.arg('company_id') AND series_code = sqlc.arg('series_code');

-- name: UpsertNumberSeriesSetting :exec
INSERT INTO number_series_settings (company_id, series_code, prefix, number_format, sequence_reset)
VALUES (?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
  prefix = VALUES(prefix),
  number_format = VALUES(number_format),
  sequence_reset = VALUES(sequence_reset),
  updated_at = NOW(6);
