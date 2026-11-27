-- Phase 4A: item catalog (doc 4.4). Categories are an adjacency-list tree with
-- a stored materialised path so subtree checks never need a recursive query.

-- name: ListCatalogCategories :many
SELECT cc.*, COUNT(cc2.id) AS child_count
FROM catalog_categories cc
LEFT JOIN catalog_categories cc2 ON cc2.parent_id = cc.id
WHERE cc.company_id = ?
GROUP BY cc.id
ORDER BY cc.path;

-- name: GetCatalogCategory :one
SELECT * FROM catalog_categories
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetCatalogCategoryByPublicID :one
SELECT * FROM catalog_categories
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateCatalogCategory :execresult
INSERT INTO catalog_categories (public_id, company_id, parent_id, path, code, name, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: SetCatalogCategoryPath :exec
UPDATE catalog_categories SET path = sqlc.arg('path')
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: UpdateCatalogCategory :exec
UPDATE catalog_categories
SET name = sqlc.arg('name'), code = sqlc.narg('code'), is_active = sqlc.arg('is_active'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteCatalogCategory :exec
DELETE FROM catalog_categories
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CountItemsInCategory :one
SELECT COUNT(*) AS total FROM catalog_items
WHERE company_id = sqlc.arg('company_id') AND category_id = sqlc.narg('category_id');

-- name: ListCatalogItems :many
SELECT ci.*
FROM catalog_items ci
WHERE ci.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('category_path') IS NULL OR EXISTS (
        SELECT 1 FROM catalog_categories c
        WHERE c.id = ci.category_id AND c.path LIKE CONCAT(sqlc.narg('category_path'), '%')))
  AND (sqlc.narg('item_type') IS NULL OR ci.item_type = sqlc.narg('item_type'))
  AND (sqlc.arg('active_only') = 0 OR ci.is_active = 1)
  AND (sqlc.narg('search') IS NULL
       OR ci.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR ci.item_code LIKE CONCAT('%', sqlc.narg('search'), '%'))
ORDER BY ci.name
LIMIT ? OFFSET ?;

-- name: CountCatalogItems :one
SELECT COUNT(*) AS total
FROM catalog_items ci
WHERE ci.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('category_path') IS NULL OR EXISTS (
        SELECT 1 FROM catalog_categories c
        WHERE c.id = ci.category_id AND c.path LIKE CONCAT(sqlc.narg('category_path'), '%')))
  AND (sqlc.narg('item_type') IS NULL OR ci.item_type = sqlc.narg('item_type'))
  AND (sqlc.arg('active_only') = 0 OR ci.is_active = 1)
  AND (sqlc.narg('search') IS NULL
       OR ci.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR ci.item_code LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- name: GetCatalogItem :one
SELECT * FROM catalog_items
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetCatalogItemByPublicID :one
SELECT * FROM catalog_items
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetCatalogItemByCode :one
SELECT * FROM catalog_items
WHERE company_id = sqlc.arg('company_id') AND item_code = sqlc.arg('item_code');

-- name: CreateCatalogItem :execresult
INSERT INTO catalog_items (
  public_id, company_id, item_code, name, description, specification, category_id,
  unit_id, item_type, default_rate, default_vat_rate, is_stocked, default_supplier_id, is_active
) VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('item_code'), sqlc.arg('name'),
  sqlc.narg('description'), sqlc.narg('specification'), sqlc.narg('category_id'),
  sqlc.arg('unit_id'), sqlc.narg('item_type'), sqlc.arg('default_rate'), sqlc.narg('default_vat_rate'),
  sqlc.arg('is_stocked'), sqlc.narg('default_supplier_id'), sqlc.arg('is_active')
);

-- name: UpdateCatalogItem :exec
UPDATE catalog_items
SET name = sqlc.arg('name'),
    description = sqlc.narg('description'),
    specification = sqlc.narg('specification'),
    category_id = sqlc.narg('category_id'),
    unit_id = sqlc.arg('unit_id'),
    item_type = sqlc.narg('item_type'),
    default_rate = sqlc.arg('default_rate'),
    default_vat_rate = sqlc.narg('default_vat_rate'),
    is_stocked = sqlc.arg('is_stocked'),
    default_supplier_id = sqlc.narg('default_supplier_id'),
    is_active = sqlc.arg('is_active'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListCatalogItemPrices :many
SELECT cip.*, s.name AS supplier_name
FROM catalog_item_prices cip
LEFT JOIN suppliers s ON s.company_id = cip.company_id AND s.id = cip.supplier_id
WHERE cip.company_id = sqlc.arg('company_id') AND cip.catalog_item_id = sqlc.arg('catalog_item_id')
ORDER BY cip.valid_from DESC
LIMIT 200;

-- name: InsertCatalogItemPrice :execresult
INSERT INTO catalog_item_prices (company_id, catalog_item_id, supplier_id, unit_price, currency, valid_from, valid_to, source, source_ref_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);
