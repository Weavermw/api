ALTER TABLE documents DROP FOREIGN KEY fk_doc_current_version;
DROP TABLE IF EXISTS document_versions;
DROP TABLE IF EXISTS documents;
