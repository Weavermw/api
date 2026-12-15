-- Site store ledger: stock-in and stock-out movements per project site.
-- Balances are always derived from the ledger, never stored.

-- name: CreateSiteStoreMovement :execresult
INSERT INTO site_store_movements (
  public_id, company_id, project_id, site_id, movement_date,
  direction, item, catalog_item_id, quantity, unit, note, recorded_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetSiteStoreMovement :one
SELECT * FROM site_store_movements
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: DeleteSiteStoreMovement :exec
DELETE FROM site_store_movements
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ListSiteStoreMovements :many
SELECT m.public_id, m.movement_date, m.direction,
       COALESCE(ci.name, m.item) AS item,
       COALESCE(u.code, m.unit) AS unit,
       m.quantity, m.note, m.created_at,
       BIN_TO_UUID(s.public_id) AS site_public_id, s.name AS site_name,
       BIN_TO_UUID(ci.public_id) AS catalog_item_public_id,
       TRIM(CONCAT(COALESCE(u2.first_name, ''), ' ', COALESCE(u2.last_name, ''))) AS recorded_by_name
FROM site_store_movements m
JOIN project_sites s ON s.company_id = m.company_id AND s.id = m.site_id
LEFT JOIN catalog_items ci ON ci.company_id = m.company_id AND ci.id = m.catalog_item_id
LEFT JOIN units_of_measure u ON u.company_id = m.company_id AND u.id = ci.unit_id
LEFT JOIN users u2 ON u2.id = m.recorded_by_user_id
WHERE m.company_id = sqlc.arg('company_id')
  AND m.project_id = sqlc.arg('project_id')
  AND (sqlc.narg('site_id') IS NULL OR m.site_id = sqlc.narg('site_id'))
  AND (sqlc.narg('direction') IS NULL OR m.direction = sqlc.narg('direction'))
  AND (sqlc.narg('from_date') IS NULL OR m.movement_date >= sqlc.narg('from_date'))
  AND (sqlc.narg('to_date') IS NULL OR m.movement_date <= sqlc.narg('to_date'))
  AND (sqlc.arg('scope_user_id') = 0 OR m.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY m.movement_date DESC, m.created_at DESC
LIMIT ? OFFSET ?;

-- Current stock per item per site: in minus out, grouped. Linked catalog items
-- group by catalog id and show the catalog name/unit; free-text rows keep
-- grouping by the typed text.
-- name: ListSiteStoreStock :many
SELECT s.public_id AS site_public_id, s.name AS site_name,
       COALESCE(ci.name, m.item) AS item,
       COALESCE(u.code, m.unit) AS unit,
       SUM(CASE WHEN m.direction = 'in' THEN m.quantity ELSE 0 END) AS qty_in,
       SUM(CASE WHEN m.direction = 'out' THEN m.quantity ELSE 0 END) AS qty_out,
       SUM(CASE WHEN m.direction = 'in' THEN m.quantity ELSE -m.quantity END) AS balance,
       MAX(m.movement_date) AS last_movement
FROM site_store_movements m
JOIN project_sites s ON s.company_id = m.company_id AND s.id = m.site_id
LEFT JOIN catalog_items ci ON ci.company_id = m.company_id AND ci.id = m.catalog_item_id
LEFT JOIN units_of_measure u ON u.company_id = m.company_id AND u.id = ci.unit_id
WHERE m.company_id = sqlc.arg('company_id')
  AND m.project_id = sqlc.arg('project_id')
  AND (sqlc.narg('site_id') IS NULL OR m.site_id = sqlc.narg('site_id'))
  AND (sqlc.arg('scope_user_id') = 0 OR m.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
GROUP BY s.id, s.name, COALESCE(ci.name, m.item), COALESCE(u.code, m.unit)
ORDER BY s.name, item;
