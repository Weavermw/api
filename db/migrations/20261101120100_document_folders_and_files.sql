-- +goose Up

-- Phase 2 (doc 4.3, 4.4): the folder tree and the stored objects.
--
-- `files` is deliberately generic. It holds the bytes and nothing about the
-- business, so the clients, suppliers, projects and payroll modules in later
-- phases attach their own documents to the same table instead of building a
-- second upload path. A row here is not a document yet; it becomes one when a
-- `document_versions` row points at it.

CREATE TABLE document_folders (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  -- NULL only on the root folder, which every company gets exactly one of at
  -- registration. Keeping normal folders under a real parent is what makes the
  -- unique name below actually apply, because MySQL treats NULLs as distinct in
  -- a unique key (doc 4.3).
  parent_id           BIGINT UNSIGNED NULL,
  name                VARCHAR(120)    NOT NULL,
  is_system           TINYINT(1)      NOT NULL DEFAULT 0,
  created_by_user_id  BIGINT UNSIGNED NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at          DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_folders_public_id (public_id),
  UNIQUE KEY uq_folders_company_parent_name (company_id, parent_id, name),
  UNIQUE KEY uq_folders_company_id (company_id, id),
  KEY ix_folders_company_parent (company_id, parent_id),
  CONSTRAINT fk_folders_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_folders_parent FOREIGN KEY (company_id, parent_id)
    REFERENCES document_folders (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_folders_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE files (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  storage_driver        VARCHAR(10)     NOT NULL,
  -- Never contains the uploader's file name: that is metadata in original_name.
  -- Keeping the key derived from this row's own public_id means an odd character
  -- or a name collision can never reach the storage layer.
  storage_key           VARCHAR(500)    NOT NULL,
  original_name         VARCHAR(255)    NOT NULL,
  extension             VARCHAR(20)     NOT NULL,
  mime_type             VARCHAR(100)    NOT NULL,
  size_bytes            BIGINT UNSIGNED NOT NULL,
  checksum_sha256       CHAR(64)        NOT NULL,
  -- Left at 'skipped' until a scanner is wired up; the column exists so the
  -- download rule "block when infected" needs no schema change later (doc 10).
  scan_status           VARCHAR(10)     NOT NULL DEFAULT 'pending',
  uploaded_by_user_id   BIGINT UNSIGNED NOT NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_files_public_id (public_id),
  UNIQUE KEY uq_files_company_id (company_id, id),
  KEY ix_files_company_checksum (company_id, checksum_sha256),
  KEY ix_files_company_created (company_id, created_at),
  CONSTRAINT fk_files_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_files_uploader FOREIGN KEY (uploaded_by_user_id) REFERENCES users (id),
  CONSTRAINT chk_files_driver CHECK (storage_driver IN ('local', 's3')),
  CONSTRAINT chk_files_scan CHECK (scan_status IN ('pending', 'clean', 'infected', 'skipped'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS files;
DROP TABLE IF EXISTS document_folders;
