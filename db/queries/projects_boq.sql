-- Phase 4B: BOQs, revisions, sections, items, resources (doc 6).

-- name: CreateBoq :execresult
INSERT INTO boqs (public_id, company_id, project_id, name, boq_type, is_template,
  template_category, currency, status, created_by_user_id)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.narg('project_id'),
  sqlc.arg('name'), sqlc.arg('boq_type'), sqlc.arg('is_template'),
  sqlc.narg('template_category'), sqlc.arg('currency'), sqlc.arg('status'),
  sqlc.arg('created_by_user_id'));

-- name: GetBoq :one
SELECT * FROM boqs
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetBoqByPublicID :one
SELECT * FROM boqs
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: ListBoqsForProject :many
SELECT b.*
FROM boqs b
WHERE b.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR b.project_id = sqlc.narg('project_id'))
  AND (sqlc.arg('templates_only') = 0 OR b.is_template = 1)
ORDER BY b.is_template, b.name
LIMIT ? OFFSET ?;

-- name: CountBoqsForProject :one
SELECT COUNT(*) AS total
FROM boqs b
WHERE b.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('project_id') IS NULL OR b.project_id = sqlc.narg('project_id'))
  AND (sqlc.arg('templates_only') = 0 OR b.is_template = 1);

-- name: SetBoqCurrentRevision :exec
UPDATE boqs
SET current_revision_id = sqlc.narg('current_revision_id'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetBoqStatus :exec
UPDATE boqs
SET status = sqlc.arg('status'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteBoq :exec
DELETE FROM boqs WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: CountBoqsForProjectExcluding :one
SELECT COUNT(*) AS total FROM boqs
WHERE company_id = sqlc.arg('company_id')
  AND project_id = sqlc.narg('project_id')
  AND id <> sqlc.arg('exclude_id');

-- --- revisions ---------------------------------------------------------------

-- name: CreateBoqRevision :execresult
INSERT INTO boq_revisions (public_id, company_id, boq_id, revision_number, status,
  reason, variation_reference, effective_date, schedule_impact_days,
  markup_percent, contingency_percent, vat_percent, created_by_user_id)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('boq_id'),
  sqlc.arg('revision_number'), sqlc.arg('status'), sqlc.narg('reason'),
  sqlc.narg('variation_reference'), sqlc.narg('effective_date'), sqlc.arg('schedule_impact_days'),
  sqlc.arg('markup_percent'), sqlc.arg('contingency_percent'), sqlc.arg('vat_percent'),
  sqlc.arg('created_by_user_id'));

-- name: GetBoqRevision :one
SELECT * FROM boq_revisions
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetBoqRevisionByPublicID :one
SELECT * FROM boq_revisions
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: ListBoqRevisions :many
SELECT br.*
FROM boq_revisions br
WHERE br.company_id = sqlc.arg('company_id') AND br.boq_id = sqlc.arg('boq_id')
ORDER BY br.revision_number DESC;

-- name: MaxBoqRevisionNumber :one
SELECT COALESCE(MAX(revision_number), -1) AS max_number
FROM boq_revisions
WHERE company_id = sqlc.arg('company_id') AND boq_id = sqlc.arg('boq_id');

-- name: CountDraftRevisionsForBoq :one
SELECT COUNT(*) AS total FROM boq_revisions
WHERE company_id = sqlc.arg('company_id') AND boq_id = sqlc.arg('boq_id')
  AND status IN ('draft','pending_approval','rejected');

-- name: UpdateBoqRevisionTotals :exec
UPDATE boq_revisions
SET subtotal = sqlc.arg('subtotal'),
    markup_amount = sqlc.arg('markup_amount'),
    contingency_amount = sqlc.arg('contingency_amount'),
    total_excl_vat = sqlc.arg('total_excl_vat'),
    vat_amount = sqlc.arg('vat_amount'),
    total_incl_vat = sqlc.arg('total_incl_vat'),
    markup_percent = sqlc.arg('markup_percent'),
    contingency_percent = sqlc.arg('contingency_percent'),
    vat_percent = sqlc.arg('vat_percent'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status IN ('draft','rejected');

-- name: SetBoqRevisionCostImpact :exec
UPDATE boq_revisions
SET cost_impact = sqlc.arg('cost_impact'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status IN ('draft','rejected');

-- name: UpdateBoqRevisionMeta :exec
UPDATE boq_revisions
SET reason = sqlc.narg('reason'),
    variation_reference = sqlc.narg('variation_reference'),
    effective_date = sqlc.narg('effective_date'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id')
  AND status IN ('draft','rejected');

-- name: SetBoqRevisionApprovalRequest :exec
UPDATE boq_revisions
SET status = 'pending_approval', approval_request_id = sqlc.arg('approval_request_id'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SetBoqRevisionOutcome :exec
UPDATE boq_revisions
SET status = sqlc.arg('status'),
    approved_by_user_id = sqlc.narg('approved_by_user_id'),
    approved_at = sqlc.narg('approved_at'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: SupersedeBoqRevisions :exec
UPDATE boq_revisions
SET status = 'superseded', updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND boq_id = sqlc.arg('boq_id')
  AND status = 'approved' AND id <> sqlc.arg('keep_id');

-- --- sections ----------------------------------------------------------------

-- name: CreateBoqSection :execresult
INSERT INTO boq_sections (company_id, revision_id, section_key, parent_section_id,
  path, code, title, sort_order, subtotal)
VALUES (sqlc.arg('company_id'), sqlc.arg('revision_id'), sqlc.arg('section_key'),
  sqlc.narg('parent_section_id'), sqlc.arg('path'), sqlc.narg('code'),
  sqlc.arg('title'), sqlc.arg('sort_order'), 0);

-- name: ListBoqSections :many
SELECT * FROM boq_sections
WHERE company_id = sqlc.arg('company_id') AND revision_id = sqlc.arg('revision_id')
ORDER BY path, sort_order;

-- name: GetBoqSectionByKey :one
SELECT * FROM boq_sections
WHERE company_id = sqlc.arg('company_id') AND revision_id = sqlc.arg('revision_id')
  AND section_key = sqlc.arg('section_key');

-- name: DeleteBoqSectionsForRevision :exec
DELETE FROM boq_sections
WHERE company_id = sqlc.arg('company_id') AND revision_id = sqlc.arg('revision_id');

-- name: SetBoqSectionSubtotal :exec
UPDATE boq_sections SET subtotal = sqlc.arg('subtotal')
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- --- items -------------------------------------------------------------------

-- name: CreateBoqItem :execresult
INSERT INTO boq_items (public_id, company_id, revision_id, section_id, item_key,
  item_number, description, item_kind, unit_id, quantity, rate, amount,
  catalog_item_id, cost_rate, cost_amount, sort_order, remarks)
VALUES (sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('revision_id'),
  sqlc.narg('section_id'), sqlc.arg('item_key'), sqlc.arg('item_number'),
  sqlc.arg('description'), sqlc.arg('item_kind'), sqlc.narg('unit_id'),
  sqlc.narg('quantity'), sqlc.narg('rate'), sqlc.arg('amount'),
  sqlc.narg('catalog_item_id'), sqlc.narg('cost_rate'), sqlc.narg('cost_amount'),
  sqlc.arg('sort_order'), sqlc.narg('remarks'));

-- name: ListBoqItems :many
SELECT bi.*, u.code AS unit_code, u.name AS unit_name,
       ci.item_code AS catalog_item_code, ci.name AS catalog_item_name
FROM boq_items bi
LEFT JOIN units_of_measure u ON u.id = bi.unit_id
LEFT JOIN catalog_items ci ON ci.id = bi.catalog_item_id AND ci.company_id = bi.company_id
WHERE bi.company_id = sqlc.arg('company_id') AND bi.revision_id = sqlc.arg('revision_id')
ORDER BY bi.sort_order, bi.item_number;

-- name: GetBoqItem :one
SELECT * FROM boq_items
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetBoqItemByKey :one
SELECT * FROM boq_items
WHERE company_id = sqlc.arg('company_id') AND revision_id = sqlc.arg('revision_id')
  AND item_key = sqlc.arg('item_key');

-- name: DeleteBoqItemsForRevision :exec
DELETE FROM boq_items
WHERE company_id = sqlc.arg('company_id') AND revision_id = sqlc.arg('revision_id');

-- name: SumBoqItemAmounts :one
SELECT COALESCE(SUM(amount), 0) AS subtotal
FROM boq_items
WHERE company_id = sqlc.arg('company_id') AND revision_id = sqlc.arg('revision_id')
  AND item_kind NOT IN ('heading','note');

-- name: SumBoqSectionAmounts :one
SELECT COALESCE(SUM(amount), 0) AS subtotal
FROM boq_items
WHERE company_id = sqlc.arg('company_id') AND revision_id = sqlc.arg('revision_id')
  AND section_id = sqlc.arg('section_id')
  AND item_kind NOT IN ('heading','note');

-- --- resources ---------------------------------------------------------------

-- name: CreateBoqItemResource :execresult
INSERT INTO boq_item_resources (company_id, item_id, resource_key, resource_type,
  catalog_item_id, description, unit_id, coefficient, wastage_percent, unit_cost, is_procurable)
VALUES (sqlc.arg('company_id'), sqlc.arg('item_id'), sqlc.arg('resource_key'),
  sqlc.arg('resource_type'), sqlc.narg('catalog_item_id'), sqlc.arg('description'),
  sqlc.narg('unit_id'), sqlc.arg('coefficient'), sqlc.arg('wastage_percent'),
  sqlc.arg('unit_cost'), sqlc.arg('is_procurable'));

-- name: ListBoqItemResources :many
SELECT * FROM boq_item_resources
WHERE company_id = sqlc.arg('company_id') AND item_id = sqlc.arg('item_id')
ORDER BY id;

-- name: ListBoqResourcesForRevision :many
SELECT r.*
FROM boq_item_resources r
JOIN boq_items i ON i.id = r.item_id
WHERE r.company_id = sqlc.arg('company_id') AND i.revision_id = sqlc.arg('revision_id')
ORDER BY r.item_id, r.id;

-- name: DeleteBoqResourcesForRevision :exec
DELETE r.*
FROM boq_item_resources r
JOIN boq_items i ON i.id = r.item_id
WHERE r.company_id = sqlc.arg('company_id') AND i.revision_id = sqlc.arg('revision_id');

-- name: SetBoqSectionPath :exec
UPDATE boq_sections SET path = sqlc.arg('path')
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');
