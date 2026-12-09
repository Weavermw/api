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
