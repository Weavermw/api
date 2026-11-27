-- +goose Up
-- (doc 18 / 0037): seed the reference data for companies that
-- already exist. RegisterCompany writes the same lists for new companies
-- inside its own transaction (seedProjectCatalogue in the handlers) - keep the
-- two in step.
--
-- Number series rows are optional by design (a missing row means the built-in
-- default), but seeding them makes each company's prefixes visible and editable
-- from day one. Approval rules are seeded WITHOUT amounts: doc 10 says the
-- setup wizard asks the company for its own thresholds.

-- 1. Numbering series defaults (doc 4.2).
INSERT INTO number_series_settings (company_id, series_code, prefix, number_format, sequence_reset)
SELECT c.id, seed.series_code, seed.prefix, seed.number_format, seed.sequence_reset
FROM companies c
JOIN (
                    SELECT 'PRJ' AS series_code, 'PRJ' AS prefix, '{PREFIX}-{YYYY}-{SEQ:3}' AS number_format, 'yearly' AS sequence_reset
  UNION ALL SELECT 'MR' , 'MR' , '{PREFIX}-{PROJ}-{SEQ:4}' , 'never'
  UNION ALL SELECT 'PR' , 'PR' , '{PREFIX}-{YYYY}-{SEQ:4}' , 'yearly'
  UNION ALL SELECT 'RFQ', 'RFQ', '{PREFIX}-{YYYY}-{SEQ:4}' , 'yearly'
  UNION ALL SELECT 'PO' , 'PO' , '{PREFIX}-{YYYY}-{SEQ:4}' , 'yearly'
  UNION ALL SELECT 'GRN', 'GRN', '{PREFIX}-{YYYY}-{SEQ:4}' , 'yearly'
  UNION ALL SELECT 'GRT', 'GRT', '{PREFIX}-{YYYY}-{SEQ:4}' , 'yearly'
  UNION ALL SELECT 'SIN', 'SIN', '{PREFIX}-{YYYY}-{SEQ:4}' , 'yearly'
  UNION ALL SELECT 'SUP', 'SUP', '{PREFIX}-{SEQ:4}'        , 'never'
  UNION ALL SELECT 'CLI', 'CLI', '{PREFIX}-{SEQ:4}'        , 'never'
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM number_series_settings existing
      WHERE existing.company_id = c.id AND existing.series_code = seed.series_code
    );

-- 2. Approval rules without amounts (doc 10). Steps are seeded in order; the
--    engine picks the rules whose amount range matches at submit time.
--    Supplier and requisition steps point at the company's procurement role,
--    invoice steps at its accountant role, BOQ and request steps at the project
--    manager project role, and the PO second step at the owner role.
INSERT INTO approval_rules
  (public_id, company_id, entity_type, amount_from, amount_to, step_order,
   approver_kind, approver_role_id, approver_user_id, approver_project_role, is_active)
SELECT
  UUID_TO_BIN(UUID()),
  c.id,
  seed.entity_type,
  0,
  NULL,
  seed.step_order,
  seed.approver_kind,
  CASE seed.approver_kind
    WHEN 'role' THEN r.id
    ELSE NULL
  END,
  NULL,
  CASE seed.approver_kind
    WHEN 'project_role' THEN seed.project_role
    ELSE NULL
  END,
  1
FROM companies c
JOIN (
                    SELECT 'supplier'             AS entity_type, 1 AS step_order, 'role'          AS approver_kind, 'procurement'     AS role_code, NULL AS project_role
  UNION ALL SELECT 'boq_revision'       , 1, 'project_role', NULL        , 'project_manager'
  UNION ALL SELECT 'material_request'   , 1, 'project_role', NULL        , 'project_manager'
  UNION ALL SELECT 'purchase_requisition', 1, 'role'       , 'procurement', NULL
  UNION ALL SELECT 'purchase_order'     , 1, 'project_role', NULL         , 'project_manager'
  UNION ALL SELECT 'purchase_order'     , 2, 'role'        , 'owner'      , NULL
  UNION ALL SELECT 'supplier_invoice'   , 1, 'role'        , 'accountant' , NULL
) AS seed ON 1 = 1
LEFT JOIN roles r ON r.company_id = c.id AND r.code = seed.role_code
WHERE c.deleted_at IS NULL
  AND (seed.approver_kind <> 'role' OR r.id IS NOT NULL)
  AND NOT EXISTS (
      SELECT 1 FROM approval_rules existing
      WHERE existing.company_id = c.id
        AND existing.entity_type = seed.entity_type
        AND existing.step_order = seed.step_order
        AND existing.amount_from = 0
        AND existing.amount_to IS NULL
    );

-- 3. Catalog categories for Malawian construction (doc 18) and the matching
--    supplier categories (doc 5.2). Flat list first; companies grow the tree
--    under these.
INSERT INTO catalog_categories (public_id, company_id, parent_id, path, code, name, is_active)
SELECT UUID_TO_BIN(UUID()), c.id, NULL, '/', seed.code, seed.name, 1
FROM companies c
JOIN (
                    SELECT 'CEM' AS code, 'Cement and binders'         AS name
  UNION ALL SELECT 'AGR', 'Aggregates and sand'
  UNION ALL SELECT 'BRK', 'Bricks and blocks'
  UNION ALL SELECT 'STL', 'Steel and reinforcement'
  UNION ALL SELECT 'TMB', 'Timber'
  UNION ALL SELECT 'ROF', 'Roofing'
  UNION ALL SELECT 'PLM', 'Plumbing'
  UNION ALL SELECT 'ELE', 'Electrical'
  UNION ALL SELECT 'PNT', 'Paints and finishes'
  UNION ALL SELECT 'DWD', 'Doors and windows'
  UNION ALL SELECT 'TIL', 'Tiles and flooring'
  UNION ALL SELECT 'HDW', 'Hardware and fasteners'
  UNION ALL SELECT 'FRM', 'Formwork and scaffolding'
  UNION ALL SELECT 'FUEL', 'Fuel and lubricants'
  UNION ALL SELECT 'PPE', 'PPE and safety'
  UNION ALL SELECT 'TLS', 'Tools and small equipment'
  UNION ALL SELECT 'PLANT', 'Plant and equipment hire'
  UNION ALL SELECT 'TRANS', 'Transport'
  UNION ALL SELECT 'PROF', 'Professional services'
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM catalog_categories existing
      WHERE existing.company_id = c.id AND existing.name = seed.name
    );

-- path is a materialised id trail; fix the seeded rows now that their ids exist.
UPDATE catalog_categories
SET path = CONCAT('/', id, '/')
WHERE parent_id IS NULL AND path = '/';

INSERT INTO supplier_categories (public_id, company_id, name)
SELECT UUID_TO_BIN(UUID()), c.id, seed.name
FROM companies c
JOIN (
  SELECT DISTINCT company_id, name FROM catalog_categories
  WHERE parent_id IS NULL AND code IN
    ('CEM','AGR','BRK','STL','TMB','ROF','PLM','ELE','PNT','DWD','TIL','HDW','FRM','FUEL','PPE','TLS','PLANT','TRANS','PROF')
) AS seed ON seed.company_id = c.id
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM supplier_categories existing
      WHERE existing.company_id = c.id AND existing.name = seed.name
    );

-- +goose Down
DELETE sc FROM supplier_categories sc
JOIN catalog_categories cc ON cc.company_id = sc.company_id AND cc.name = sc.name
WHERE cc.parent_id IS NULL AND cc.code IN
  ('CEM','AGR','BRK','STL','TMB','ROF','PLM','ELE','PNT','DWD','TIL','HDW','FRM','FUEL','PPE','TLS','PLANT','TRANS','PROF');

DELETE FROM catalog_categories WHERE parent_id IS NULL AND code IN
  ('CEM','AGR','BRK','STL','TMB','ROF','PLM','ELE','PNT','DWD','TIL','HDW','FRM','FUEL','PPE','TLS','PLANT','TRANS','PROF');

DELETE FROM approval_rules WHERE entity_type IN
  ('supplier','boq_revision','material_request','purchase_requisition','purchase_order','supplier_invoice');

DELETE FROM number_series_settings WHERE series_code IN
  ('PRJ','MR','PR','RFQ','PO','GRN','GRT','SIN','SUP','CLI');
