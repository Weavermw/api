-- +goose Up

-- Phase 2 (doc 7): backfill the document catalogue for companies that already
-- exist. RegisterCompany seeds the same list for every new company inside its
-- own transaction, so this migration only has to cover tenants that predate the
-- code path - the demo company and anything created before Phase 2 shipped.
--
-- The catalogue is written out literally here and again in internal/documents
-- (DefaultDocumentTypes). That duplication is unavoidable: goose runs at process
-- start, before any Go seed list could be consulted, and a company that is only
-- ever created through the API needs the list in code. Keep the two in step.

-- 1. The 21 document types, for every live company.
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
  seed.default_confidentiality,
  1,
  1,
  seed.sort_order,
  NOW(6),
  NOW(6)
FROM companies c
JOIN (
                    SELECT 'BUS_REG'     AS code, 'Business registration certificate' AS name, 'compliance' AS category, 'REG' AS prefix, 0 AS requires_approval, 0 AS requires_expiry, 'internal'   AS default_confidentiality,  1 AS sort_order
  UNION ALL SELECT 'TAX_CERT'  , 'Tax compliance certificate'    , 'compliance', 'TAX', 0, 1, 'internal',  2
  UNION ALL SELECT 'NCIC_CERT' , 'NCIC registration certificate' , 'compliance', 'NCI', 0, 1, 'internal',  3
  UNION ALL SELECT 'TRADE_LIC' , 'Trading / business licence'    , 'compliance', 'LIC', 0, 1, 'internal',  4
  UNION ALL SELECT 'INSURANCE' , 'Insurance policy'              , 'compliance', 'INS', 0, 1, 'internal',  5
  UNION ALL SELECT 'GUARANTEE' , 'Bond / guarantee'              , 'compliance', 'GUA', 1, 1, 'internal',  6
  UNION ALL SELECT 'CONTRACT'  , 'Contract'                      , 'commercial', 'CON', 1, 0, 'internal',  7
  UNION ALL SELECT 'TENDER'    , 'Tender / bid'                  , 'commercial', 'TND', 1, 0, 'internal',  8
  UNION ALL SELECT 'QUOTE'     , 'Quotation'                     , 'commercial', 'QUO', 0, 0, 'internal',  9
  UNION ALL SELECT 'VARIATION' , 'Variation order'               , 'commercial', 'VAR', 1, 0, 'internal', 10
  UNION ALL SELECT 'CERTIFICATE'      , 'Payment certificate'          , 'commercial', 'IPC', 1, 0, 'internal', 11
  UNION ALL SELECT 'DRAWING'   , 'Drawing'                       , 'technical' , 'DRG', 0, 0, 'internal', 12
  UNION ALL SELECT 'SPEC'      , 'Specification'                 , 'technical' , 'SPC', 0, 0, 'internal', 13
  UNION ALL SELECT 'METHOD'    , 'Method statement'              , 'technical' , 'MTH', 1, 0, 'internal', 14
  UNION ALL SELECT 'HSE'       , 'Health and safety plan'        , 'technical' , 'HSE', 1, 0, 'internal', 15
  UNION ALL SELECT 'REPORT'    , 'Report'                        , 'technical' , 'RPT', 0, 0, 'internal', 16
  UNION ALL SELECT 'LETTER'    , 'Letter / correspondence'       , 'admin'     , 'COR', 0, 0, 'internal', 17
  UNION ALL SELECT 'MINUTES'   , 'Meeting minutes'               , 'admin'     , 'MIN', 0, 0, 'internal', 18
  UNION ALL SELECT 'POLICY'    , 'Policy / procedure'            , 'admin'     , 'POL', 1, 0, 'internal', 19
  -- Staff files are restricted from the moment they are filed, so the default is
  -- part of the seed rather than something each uploader has to remember (doc 9).
  UNION ALL SELECT 'HR'        , 'HR / staff document'           , 'admin'     , 'HRD', 0, 0, 'restricted', 20
  UNION ALL SELECT 'OTHER'     , 'Other'                         , 'admin'     , 'OTH', 0, 0, 'internal', 21
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id, code FROM document_types) AS held
      WHERE held.company_id = c.id AND held.code = seed.code
  );

-- 2. One root folder per company. Its parent_id is NULL, which is the only place
--    in the tree that ever is, so "does this company already have a root" is the
--    same test as "does it have a folder with a NULL parent".
INSERT INTO document_folders
  (public_id, company_id, parent_id, name, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, NULL, 'Documents', 1, NOW(6), NOW(6)
FROM companies c
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id FROM document_folders WHERE parent_id IS NULL) AS roots
      WHERE roots.company_id = c.id
  );

-- 3. The starter folders, hung off whichever root the company now has. Run after
--    step 2 so a company backfilled for the first time is covered too.
INSERT INTO document_folders
  (public_id, company_id, parent_id, name, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), root.company_id, root.id, seed.name, 1, NOW(6), NOW(6)
FROM (
  SELECT id, company_id FROM document_folders WHERE parent_id IS NULL
) AS root
JOIN (
                    SELECT 'Company Compliance' AS name, 1 AS sort_hint
  UNION ALL SELECT 'Contracts'        , 2
  UNION ALL SELECT 'Tenders'          , 3
  UNION ALL SELECT 'Drawings'         , 4
  UNION ALL SELECT 'Correspondence'   , 5
  UNION ALL SELECT 'Policies'         , 6
  -- The name says what it is, because a restricted folder that looks ordinary
  -- invites people to file staff documents in the open one next to it.
  UNION ALL SELECT 'HR (restricted)'  , 7
) AS seed ON 1 = 1
WHERE NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id, parent_id, name FROM document_folders) AS held
      WHERE held.company_id = root.company_id
        AND held.parent_id = root.id
        AND held.name = seed.name
  );

-- +goose Down
-- Only removes seeded rows that nothing points at, so a downgrade can never
-- orphan a document. Anything a company has actually filed stays behind, which is
-- the safe direction: deleting a document type or folder that is in use is a data
-- loss, not a rollback.
DELETE dt FROM document_types dt
WHERE dt.is_system = 1
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, document_type_id FROM documents) AS d
      WHERE d.company_id = dt.company_id AND d.document_type_id = dt.id
  );

DELETE f FROM document_folders f
WHERE f.is_system = 1
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, folder_id FROM documents) AS d
      WHERE d.company_id = f.company_id AND d.folder_id = f.id
  )
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, parent_id FROM document_folders) AS child
      WHERE child.company_id = f.company_id AND child.parent_id = f.id
  );
