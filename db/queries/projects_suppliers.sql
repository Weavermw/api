-- Phase 4A: suppliers (doc 5.2). TPIN uniqueness is a code check on purpose:
-- MySQL unique indexes let many NULLs through and most small suppliers have no
-- TPIN, so GetSupplierByTPIN is the guard the handler runs inside the create
-- transaction, with the plain index for speed.

-- name: ListSuppliers :many
SELECT s.*
FROM suppliers s
WHERE s.company_id = sqlc.arg('company_id')
  AND s.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR s.status = sqlc.narg('status'))
  AND (sqlc.narg('supplier_kind') IS NULL OR s.supplier_kind = sqlc.narg('supplier_kind'))
  AND (sqlc.narg('category_id') IS NULL OR EXISTS (
        SELECT 1 FROM supplier_category_links l
        WHERE l.supplier_id = s.id AND l.category_id = sqlc.narg('category_id')))
  AND (sqlc.narg('search') IS NULL
       OR s.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR s.trading_name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR s.supplier_code LIKE CONCAT('%', sqlc.narg('search'), '%'))
ORDER BY s.name
LIMIT ? OFFSET ?;

-- name: CountSuppliers :one
SELECT COUNT(*) AS total
FROM suppliers s
WHERE s.company_id = sqlc.arg('company_id')
  AND s.deleted_at IS NULL
  AND (sqlc.narg('status') IS NULL OR s.status = sqlc.narg('status'))
  AND (sqlc.narg('supplier_kind') IS NULL OR s.supplier_kind = sqlc.narg('supplier_kind'))
  AND (sqlc.narg('category_id') IS NULL
       OR EXISTS (SELECT 1 FROM supplier_category_links scl
                  WHERE scl.company_id = s.company_id AND scl.supplier_id = s.id
                    AND scl.category_id = sqlc.narg('category_id')))
  AND (sqlc.narg('search') IS NULL
       OR s.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR s.supplier_code LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- name: GetSupplierByPublicID :one
SELECT * FROM suppliers
WHERE company_id = sqlc.arg('company_id')
  AND public_id = sqlc.arg('public_id')
  AND deleted_at IS NULL;

-- name: GetSupplierByID :one
SELECT * FROM suppliers
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: GetSupplierByTPIN :one
SELECT * FROM suppliers
WHERE company_id = sqlc.arg('company_id') AND tpin = sqlc.arg('tpin') AND deleted_at IS NULL;

-- name: CreateSupplier :execresult
INSERT INTO suppliers (
  public_id, company_id, supplier_code, name, trading_name, supplier_kind, tpin,
  vat_registered, vat_number, registration_number, email, phone, address_line,
  city, district, payment_terms_days, wht_category, wht_rate_override,
  status, status_reason, notes
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateSupplier :exec
UPDATE suppliers
SET name = ?,
    trading_name = ?,
    supplier_kind = ?,
    tpin = ?,
    vat_registered = ?,
    vat_number = ?,
    registration_number = ?,
    email = ?,
    phone = ?,
    address_line = ?,
    city = ?,
    district = ?,
    payment_terms_days = ?,
    wht_category = ?,
    wht_rate_override = ?,
    notes = ?,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: UpdateSupplierStatus :exec
UPDATE suppliers
SET status = ?,
    status_reason = ?,
    approved_by_user_id = ?,
    approved_at = ?,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: ListSupplierContacts :many
SELECT * FROM supplier_contacts
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id')
ORDER BY is_primary DESC, name;

-- name: CreateSupplierContact :execresult
INSERT INTO supplier_contacts (public_id, company_id, supplier_id, name, job_title, phone, email, is_primary)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateSupplierContact :exec
UPDATE supplier_contacts
SET name = ?, job_title = ?, phone = ?, email = ?, is_primary = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteSupplierContact :exec
DELETE FROM supplier_contacts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ClearPrimarySupplierContact :exec
UPDATE supplier_contacts SET is_primary = 0
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id') AND is_primary = 1;

-- name: ListSupplierPaymentAccounts :many
SELECT * FROM supplier_payment_accounts
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id')
ORDER BY is_primary DESC, id;

-- name: GetSupplierPaymentAccount :one
SELECT * FROM supplier_payment_accounts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CreateSupplierPaymentAccount :execresult
INSERT INTO supplier_payment_accounts (
  public_id, company_id, supplier_id, method, bank_name, branch, account_name,
  account_number_enc, account_number_hash, account_last4,
  mobile_number_enc, mobile_number_hash, is_primary, is_active
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateSupplierPaymentAccount :exec
UPDATE supplier_payment_accounts
SET method = ?, bank_name = ?, branch = ?, account_name = ?,
    account_number_enc = ?, account_number_hash = ?, account_last4 = ?,
    mobile_number_enc = ?, mobile_number_hash = ?,
    is_primary = ?, is_active = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteSupplierPaymentAccount :exec
DELETE FROM supplier_payment_accounts
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ClearPrimarySupplierPaymentAccount :exec
UPDATE supplier_payment_accounts SET is_primary = 0
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id') AND is_primary = 1;

-- name: ListSupplierCategories :many
SELECT * FROM supplier_categories
WHERE company_id = ?
ORDER BY name;

-- name: CreateSupplierCategory :execresult
INSERT INTO supplier_categories (public_id, company_id, name) VALUES (?, ?, ?);

-- name: ListSupplierCategoryLinks :many
SELECT category_id FROM supplier_category_links
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id');

-- name: LinkSupplierCategory :exec
INSERT IGNORE INTO supplier_category_links (company_id, supplier_id, category_id)
VALUES (?, ?, ?);

-- name: UnlinkAllSupplierCategories :exec
DELETE FROM supplier_category_links
WHERE company_id = sqlc.arg('company_id') AND supplier_id = sqlc.arg('supplier_id');

-- name: GetSupplierContactByPublicID :one
SELECT * FROM supplier_contacts
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetSupplierPaymentAccountByPublicID :one
SELECT * FROM supplier_payment_accounts
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetSupplierCategoryByPublicID :one
SELECT * FROM supplier_categories
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');
