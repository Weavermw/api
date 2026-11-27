-- Phase 4A: clients (doc 5.1).

-- name: ListClients :many
SELECT c.*
FROM clients c
WHERE c.company_id = sqlc.arg('company_id')
  AND c.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR c.status = sqlc.narg('status'))
  AND (sqlc.narg('search') IS NULL
       OR c.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR c.client_code LIKE CONCAT('%', sqlc.narg('search'), '%'))
ORDER BY c.name
LIMIT ? OFFSET ?;

-- name: CountClients :one
SELECT COUNT(*) AS total
FROM clients c
WHERE c.company_id = sqlc.arg('company_id')
  AND c.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR c.status = sqlc.narg('status'))
  AND (sqlc.narg('search') IS NULL
       OR c.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR c.client_code LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- name: GetClientByPublicID :one
SELECT * FROM clients
WHERE company_id = sqlc.arg('company_id')
  AND public_id = sqlc.arg('public_id')
  AND deleted_at IS NULL;

-- name: GetClientByID :one
SELECT * FROM clients
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: GetClientByCode :one
SELECT * FROM clients
WHERE company_id = sqlc.arg('company_id') AND client_code = sqlc.arg('client_code');

-- name: CreateClient :execresult
INSERT INTO clients (
  public_id, company_id, client_code, name, client_type, tpin, vat_number,
  registration_number, email, phone, address_line, city, district,
  payment_terms_days, status, notes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateClient :exec
UPDATE clients
SET name = ?,
    client_type = ?,
    tpin = ?,
    vat_number = ?,
    registration_number = ?,
    email = ?,
    phone = ?,
    address_line = ?,
    city = ?,
    district = ?,
    payment_terms_days = ?,
    status = ?,
    notes = ?,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: SoftDeleteClient :exec
UPDATE clients SET deleted_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: ListClientContacts :many
SELECT * FROM client_contacts
WHERE company_id = sqlc.arg('company_id') AND client_id = sqlc.arg('client_id')
ORDER BY is_primary DESC, name;

-- name: CreateClientContact :execresult
INSERT INTO client_contacts (public_id, company_id, client_id, name, job_title, phone, email, is_primary)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateClientContact :exec
UPDATE client_contacts
SET name = ?, job_title = ?, phone = ?, email = ?, is_primary = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteClientContact :exec
DELETE FROM client_contacts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ClearPrimaryClientContact :exec
UPDATE client_contacts SET is_primary = 0
WHERE company_id = sqlc.arg('company_id') AND client_id = sqlc.arg('client_id') AND is_primary = 1;

-- name: GetClientContactByPublicID :one
SELECT * FROM client_contacts
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CountProjectsForClient :one
SELECT COUNT(*) AS total FROM projects
WHERE company_id = sqlc.arg('company_id') AND client_id = sqlc.arg('client_id')
  AND deleted_at IS NULL;
