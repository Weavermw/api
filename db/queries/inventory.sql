-- Inventory (Phase 6): stores, stock settings, ledger, balances, issues,
-- returns. The ledger is append-only; balances move in the same transaction.

-- Stores -------------------------------------------------------------------

-- name: ListStores :many
SELECT s.id, s.public_id, s.company_id, s.store_code, s.name, s.store_type,
       s.project_id, s.site_id, s.custodian_user_id, s.custodian_employee_id,
       s.address, s.status, s.created_at, s.updated_at,
       COALESCE(CONCAT(u.first_name, ' ', u.last_name), '') AS custodian_name
FROM stores s
LEFT JOIN users u ON u.id = s.custodian_user_id
WHERE s.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR s.status = sqlc.arg('status'))
  AND (sqlc.arg('store_type') = '' OR s.store_type = sqlc.arg('store_type'))
ORDER BY s.store_code;

-- name: GetStoreByPublicID :one
SELECT * FROM stores WHERE company_id = ? AND public_id = ?;

-- name: GetStoreByID :one
SELECT * FROM stores WHERE company_id = ? AND id = ?;

-- name: CreateStore :execresult
INSERT INTO stores (public_id, company_id, store_code, name, store_type, project_id,
                    site_id, custodian_user_id, custodian_employee_id, address, status)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateStore :exec
UPDATE stores
SET store_code = ?, name = ?, store_type = ?, project_id = ?, site_id = ?,
    custodian_user_id = ?, custodian_employee_id = ?, address = ?, status = ?
WHERE company_id = ? AND id = ?;

-- name: CreateStoreLocation :execresult
INSERT INTO store_locations (company_id, store_id, code, name) VALUES (?, ?, ?, ?);

-- name: ListStoreLocations :many
SELECT id, company_id, store_id, code, name FROM store_locations
WHERE company_id = ? AND store_id = ? ORDER BY code;

-- name: DeleteStoreLocation :exec
DELETE FROM store_locations WHERE company_id = ? AND store_id = ? AND code = ?;

-- Item stock settings -------------------------------------------------------

-- name: ListItemStockSettings :many
SELECT iss.*, ci.item_code AS item_code, ci.name AS item_name,
       u.code AS unit_code
FROM item_stock_settings iss
JOIN catalog_items ci ON ci.company_id = iss.company_id AND ci.id = iss.catalog_item_id
LEFT JOIN units_of_measure u ON u.company_id = iss.company_id AND u.id = ci.unit_id
WHERE iss.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('store_id') = 0 OR iss.store_id = sqlc.arg('store_id'))
ORDER BY ci.item_code;

-- name: UpsertItemStockSetting :exec
INSERT INTO item_stock_settings (company_id, catalog_item_id, store_id, reorder_level,
    reorder_quantity, max_level, is_stocked, receipt_mode, is_controlled,
    valuation_method, batch_tracked, shelf_life_days)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON DUPLICATE KEY UPDATE
    reorder_level = VALUES(reorder_level), reorder_quantity = VALUES(reorder_quantity),
    max_level = VALUES(max_level), is_stocked = VALUES(is_stocked),
    receipt_mode = VALUES(receipt_mode), is_controlled = VALUES(is_controlled),
    valuation_method = VALUES(valuation_method), batch_tracked = VALUES(batch_tracked),
    shelf_life_days = VALUES(shelf_life_days);

-- name: ListUnitConversions :many
SELECT * FROM item_unit_conversions
WHERE company_id = ? AND catalog_item_id = ?;

-- name: CreateUnitConversion :execresult
INSERT INTO item_unit_conversions (company_id, catalog_item_id, from_unit_id, to_unit_id, factor)
VALUES (?, ?, ?, ?, ?);

-- name: DeleteUnitConversion :exec
DELETE FROM item_unit_conversions
WHERE company_id = ? AND catalog_item_id = ? AND from_unit_id = ? AND to_unit_id = ?;

-- Batches -------------------------------------------------------------------

-- name: ListBatches :many
SELECT b.*, ci.item_code AS item_code
FROM batches b
JOIN catalog_items ci ON ci.company_id = b.company_id AND ci.id = b.catalog_item_id
WHERE b.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('catalog_item_id') = 0 OR b.catalog_item_id = sqlc.arg('catalog_item_id'))
ORDER BY b.batch_code;

-- name: CreateBatch :execresult
INSERT INTO batches (company_id, catalog_item_id, batch_code, expiry_date, supplier_id, grn_line_id)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GetBatchByID :one
SELECT * FROM batches WHERE company_id = ? AND id = ?;

-- Stock balances ------------------------------------------------------------

-- name: ListStockBalances :many
SELECT sb.company_id, sb.store_id, sb.catalog_item_id, sb.batch_id,
       sb.qty_on_hand, sb.qty_reserved, sb.avg_cost, sb.stock_value,
       s.store_code, s.name AS store_name,
       ci.item_code AS item_code, ci.name AS item_name, u.code AS unit_code,
       iss.reorder_level, iss.is_stocked, iss.is_controlled, iss.receipt_mode
FROM stock_balances sb
JOIN stores s ON s.company_id = sb.company_id AND s.id = sb.store_id
JOIN catalog_items ci ON ci.company_id = sb.company_id AND ci.id = sb.catalog_item_id
LEFT JOIN units_of_measure u ON u.company_id = sb.company_id AND u.id = ci.unit_id
LEFT JOIN item_stock_settings iss
  ON iss.company_id = sb.company_id AND iss.catalog_item_id = sb.catalog_item_id
 AND (iss.store_id = sb.store_id OR iss.store_id IS NULL)
WHERE sb.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('store_id') = 0 OR sb.store_id = sqlc.arg('store_id'))
  AND (sqlc.arg('catalog_item_id') = 0 OR sb.catalog_item_id = sqlc.arg('catalog_item_id'))
  AND (sqlc.arg('search') = '' OR ci.item_code LIKE CONCAT('%', sqlc.arg('search'), '%') OR ci.name LIKE CONCAT('%', sqlc.arg('search'), '%'))
ORDER BY s.store_code, ci.item_code;

-- name: GetStockBalance :one
SELECT * FROM stock_balances
WHERE company_id = ? AND store_id = ? AND catalog_item_id = ? AND batch_id = ?;

-- name: UpsertStockBalance :exec
INSERT INTO stock_balances (company_id, store_id, catalog_item_id, batch_id,
    qty_on_hand, qty_reserved, avg_cost, stock_value)
VALUES (?, ?, ?, ?, ?, 0, ?, ?)
ON DUPLICATE KEY UPDATE
    qty_on_hand = qty_on_hand + VALUES(qty_on_hand),
    avg_cost = VALUES(avg_cost),
    stock_value = stock_value + VALUES(stock_value);

-- Stock ledger --------------------------------------------------------------

-- name: InsertStockLedger :execresult
INSERT INTO stock_ledger (company_id, store_id, location_id, catalog_item_id,
    batch_id, movement_type, quantity, unit_id, unit_cost, total_cost,
    avg_cost_after, qty_after, project_id, site_id, budget_line_id, task_id,
    cost_code_id, source_type, source_id, reference, reversal_of_id, posted_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListStockLedger :many
SELECT sl.*, s.store_code, ci.item_code AS item_code, ci.name AS item_name, u.code AS unit_code,
       CONCAT(usr.first_name, ' ', usr.last_name) AS posted_by_name
FROM stock_ledger sl
JOIN stores s ON s.company_id = sl.company_id AND s.id = sl.store_id
JOIN catalog_items ci ON ci.company_id = sl.company_id AND ci.id = sl.catalog_item_id
JOIN units_of_measure u ON u.company_id = sl.company_id AND u.id = sl.unit_id
LEFT JOIN users usr ON usr.id = sl.posted_by_user_id
WHERE sl.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('store_id') = 0 OR sl.store_id = sqlc.arg('store_id'))
  AND (sqlc.arg('catalog_item_id') = 0 OR sl.catalog_item_id = sqlc.arg('catalog_item_id'))
  AND (sqlc.arg('movement_type') = '' OR sl.movement_type = sqlc.arg('movement_type'))
ORDER BY sl.posted_at DESC, sl.id DESC
LIMIT ? OFFSET ?;

-- name: CountStockLedger :one
SELECT COUNT(*) FROM stock_ledger sl
WHERE sl.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('store_id') = 0 OR sl.store_id = sqlc.arg('store_id'))
  AND (sqlc.arg('catalog_item_id') = 0 OR sl.catalog_item_id = sqlc.arg('catalog_item_id'))
  AND (sqlc.arg('movement_type') = '' OR sl.movement_type = sqlc.arg('movement_type'));

-- name: GetStockOnHand :one
SELECT COALESCE(SUM(quantity), 0) FROM stock_ledger
WHERE company_id = ? AND store_id = ? AND catalog_item_id = ? AND batch_id = ?;

-- Stock issues --------------------------------------------------------------

-- name: ListStockIssues :many
SELECT si.*, s.store_code, s.name AS store_name,
       p.name AS project_name, CONCAT(u.first_name, ' ', u.last_name) AS issued_by_name,
       (SELECT COUNT(*) FROM stock_issue_lines sil WHERE sil.issue_id = si.id) AS line_count
FROM stock_issues si
JOIN stores s ON s.company_id = si.company_id AND s.id = si.store_id
JOIN projects p ON p.company_id = si.company_id AND p.id = si.project_id
LEFT JOIN users u ON u.id = si.issued_by_user_id
WHERE si.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR si.status = sqlc.arg('status'))
  AND (sqlc.arg('project_id') = 0 OR si.project_id = sqlc.arg('project_id'))
  AND (sqlc.arg('search') = '' OR si.issue_number LIKE CONCAT('%', sqlc.arg('search'), '%'))
ORDER BY si.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountStockIssues :one
SELECT COUNT(*) FROM stock_issues si
WHERE si.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR si.status = sqlc.arg('status'))
  AND (sqlc.arg('project_id') = 0 OR si.project_id = sqlc.arg('project_id'))
  AND (sqlc.arg('search') = '' OR si.issue_number LIKE CONCAT('%', sqlc.arg('search'), '%'));

-- name: GetStockIssueByPublicID :one
SELECT * FROM stock_issues WHERE company_id = ? AND public_id = ?;

-- name: GetStockIssueByID :one
SELECT * FROM stock_issues WHERE company_id = ? AND id = ?;

-- name: CreateStockIssue :execresult
INSERT INTO stock_issues (public_id, company_id, issue_number, store_id, project_id,
    site_id, issue_date, issued_to_type, issued_to_name, purpose, status,
    approval_request_id, issued_by_user_id, notes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateStockIssueStatus :exec
UPDATE stock_issues SET status = ?, approval_request_id = ?
WHERE company_id = ? AND id = ?;

-- name: AddStockIssueLine :execresult
INSERT INTO stock_issue_lines (company_id, issue_id, catalog_item_id, batch_id,
    quantity, unit_id, budget_line_id, task_id, unit_cost, is_unbudgeted)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListStockIssueLines :many
SELECT sil.*, ci.item_code AS item_code, ci.name AS item_name, u.code AS unit_code
FROM stock_issue_lines sil
JOIN catalog_items ci ON ci.company_id = sil.company_id AND ci.id = sil.catalog_item_id
JOIN units_of_measure u ON u.company_id = sil.company_id AND u.id = sil.unit_id
WHERE sil.company_id = ? AND sil.issue_id = ?;

-- name: DeleteStockIssueLines :exec
DELETE FROM stock_issue_lines WHERE company_id = ? AND issue_id = ?;

-- name: GetIssueLineQtyIssued :one
-- Total quantity already issued for an item on a posted issue, used for
-- duplicate-issue warnings and remaining-qty checks.
SELECT COALESCE(SUM(sil.quantity), 0)
FROM stock_issue_lines sil
JOIN stock_issues si ON si.company_id = sil.company_id AND si.id = sil.issue_id
WHERE sil.company_id = ? AND si.project_id = ? AND sil.catalog_item_id = ? AND si.status = 'issued';

-- Stock returns -------------------------------------------------------------

-- name: ListStockReturns :many
SELECT sr.*, s.store_code, p.name AS project_name,
       CONCAT(u.first_name, ' ', u.last_name) AS returned_by_name
FROM stock_returns sr
JOIN stores s ON s.company_id = sr.company_id AND s.id = sr.store_id
JOIN projects p ON p.company_id = sr.company_id AND p.id = sr.project_id
LEFT JOIN users u ON u.id = sr.returned_by_user_id
WHERE sr.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR sr.status = sqlc.arg('status'))
  AND (sqlc.arg('project_id') = 0 OR sr.project_id = sqlc.arg('project_id'))
ORDER BY sr.created_at DESC
LIMIT ? OFFSET ?;

-- name: GetStockReturnByPublicID :one
SELECT * FROM stock_returns WHERE company_id = ? AND public_id = ?;

-- name: CreateStockReturn :execresult
INSERT INTO stock_returns (public_id, company_id, return_number, store_id, project_id,
    site_id, return_date, reason, status, returned_by_user_id, notes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateStockReturnStatus :exec
UPDATE stock_returns SET status = ? WHERE company_id = ? AND id = ?;

-- name: AddStockReturnLine :execresult
INSERT INTO stock_return_lines (company_id, return_id, catalog_item_id, batch_id,
    quantity, unit_id, unit_cost, item_condition, note)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListStockReturnLines :many
SELECT srl.*, ci.item_code AS item_code, ci.name AS item_name, u.code AS unit_code
FROM stock_return_lines srl
JOIN catalog_items ci ON ci.company_id = srl.company_id AND ci.id = srl.catalog_item_id
JOIN units_of_measure u ON u.company_id = srl.company_id AND u.id = srl.unit_id
WHERE srl.company_id = ? AND srl.return_id = ?;

-- name: GetItemStockSetting :one
SELECT * FROM item_stock_settings
WHERE company_id = ? AND catalog_item_id = ?
  AND (store_id = ? OR store_id IS NULL)
ORDER BY store_id DESC
LIMIT 1;

-- name: GetDefaultStore :one
SELECT * FROM stores
WHERE company_id = ? AND status = 'active'
ORDER BY (store_type = 'central') DESC, id
LIMIT 1;

-- name: GetStoreBySiteID :one
SELECT * FROM stores
WHERE company_id = ? AND site_id = ? AND status = 'active'
LIMIT 1;

-- name: SetGRNLineInventoryStatus :exec
UPDATE goods_receipt_lines SET inventory_status = ?
WHERE company_id = ? AND grn_id = ? AND id = ?;

-- name: GetCatalogItemByID :one
SELECT id, public_id, company_id, item_code, name, unit_id, item_type, is_stocked
FROM catalog_items WHERE company_id = ? AND id = ?;

-- name: CountStockReturns :one
SELECT COUNT(*) FROM stock_returns sr
WHERE sr.company_id = sqlc.arg('company_id')
  AND (sqlc.arg('status') = '' OR sr.status = sqlc.arg('status'))
  AND (sqlc.arg('project_id') = 0 OR sr.project_id = sqlc.arg('project_id'));
