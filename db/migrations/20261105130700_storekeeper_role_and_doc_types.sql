-- +goose Up
-- (doc 5.4): the storekeeper system role and the supplier/procurement
-- document types.
--
-- Keep this list in step with DefaultDocumentTypes in internal/documents and
-- with seedProjectsCatalogue in the handlers: the migration covers companies
-- that already exist, the Go lists cover RegisterCompany.

-- 1. storekeeper: receives goods and runs the stores. The role arrives before
--    its permissions (granted in the permissions migration) so a company that
--    logs in between migrations sees a correctly named, empty role.
INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), NULL, NULL, seed.code, seed.name, seed.description, 1, NOW(6), NOW(6)
FROM (
  SELECT 'storekeeper' AS code, 'Storekeeper' AS name,
         'Receives goods against purchase orders, runs the stores' AS description
) AS seed
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT id, code FROM roles WHERE company_id IS NULL) AS held
    WHERE held.code = seed.code
  );

INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, s.id, s.code, s.name, s.description, 1, NOW(6), NOW(6)
FROM companies c
JOIN (
    SELECT id, code, name, description
    FROM roles
    WHERE company_id IS NULL AND code = 'storekeeper'
) AS s ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id, code FROM roles WHERE company_id IS NOT NULL) AS held
      WHERE held.company_id = c.id AND held.code = s.code
    );

-- 2. Supplier and procurement document types (doc 5.4). SRG/STC are compliance
--    papers with expiry reminders; SQT, DLN, SIV are transaction attachments;
--    PCT is the signed project contract and SIN the site instruction a revision
--    references.
INSERT INTO document_types
  (public_id, company_id, code, name, category, prefix, number_format, sequence_reset,
   requires_approval, requires_expiry, reminder_days, default_confidentiality,
   is_system, is_active, sort_order, created_at, updated_at)
SELECT
  UUID_TO_BIN(UUID()),
  c.id,
  seed.code,
  seed.name,
  seed.category,
  seed.prefix,
  '{PREFIX}-{YYYY}-{SEQ:4}',
  'yearly',
  seed.requires_approval,
  seed.requires_expiry,
  CASE WHEN seed.requires_expiry = 1 THEN JSON_ARRAY(90, 60, 30, 7) ELSE NULL END,
  'internal',
  1,
  1,
  100 + seed.sort_order,
  NOW(6),
  NOW(6)
FROM companies c
JOIN (
                    SELECT 'SUPP_REG'  AS code, 'Supplier registration'            AS name, 'compliance' AS category, 'SRG' AS prefix, 0 AS requires_approval, 0 AS requires_expiry, 1 AS sort_order
  UNION ALL SELECT 'SUPP_TAX_CERT' , 'Supplier tax compliance certificate', 'compliance', 'STC', 0, 1, 2
  UNION ALL SELECT 'SUPP_QUOTE'    , 'Supplier quotation'                 , 'commercial', 'SQT', 0, 0, 3
  UNION ALL SELECT 'DELIVERY_NOTE' , 'Delivery note'                      , 'commercial', 'DLN', 0, 0, 4
  UNION ALL SELECT 'SUPP_INVOICE'  , 'Supplier invoice scan'              , 'commercial', 'SIV', 0, 0, 5
  UNION ALL SELECT 'PROJ_CONTRACT' , 'Project contract'                   , 'commercial', 'PCT', 1, 0, 6
  UNION ALL SELECT 'SITE_INSTR'    , 'Site instruction'                   , 'technical' , 'SIN', 0, 0, 7
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM document_types existing
      WHERE existing.company_id = c.id AND existing.code = seed.code
    );

-- +goose Down
DELETE dt FROM document_types dt
JOIN (
  SELECT 'SUPP_REG' AS code UNION ALL SELECT 'SUPP_TAX_CERT' UNION ALL SELECT 'SUPP_QUOTE'
  UNION ALL SELECT 'DELIVERY_NOTE' UNION ALL SELECT 'SUPP_INVOICE' UNION ALL SELECT 'PROJ_CONTRACT'
  UNION ALL SELECT 'SITE_INSTR'
) AS gone ON dt.code = gone.code;

DELETE FROM roles WHERE code = 'storekeeper';
