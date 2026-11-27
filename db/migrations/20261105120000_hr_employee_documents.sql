-- +goose Up
-- Phase 3 (doc 5.3): documents attached to a person's file - CV, National ID copy,
-- qualification, medical certificate, offer letter, the signed contract.
--
-- This is a link table, not a copy. The bytes and every Phase 2 rule that governs
-- them (numbering, confidentiality, versions, the download permission) stay exactly
-- where they are: an attachment is a row that says "this document belongs on this
-- employee's file, under this heading". The document is still opened, downloaded and
-- audited through /v1/documents, which is what enforces doc 9's confidentiality.
--
-- document_public_id holds the Phase 2 document's UUID rather than a numeric id and
-- carries no foreign key, precisely as employment_contracts.document_id does: doc 4
-- made document identity a public_id, and the document tables key on (company_id, id),
-- so an HR row cannot hold a usable reference to it. refHRDocument / GetHRDocumentRef
-- are what prove the document is real and in this company before a link is written.
--
-- category is the HR-side heading, kept separate from the document's own type so the
-- Attachments tab can group a person's file without the library knowing anything about
-- employees. A document may sit on only one employee (uq on the triple), because a CV
-- scanned for one person is not the same record as another's.
CREATE TABLE hr_employee_documents (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  document_public_id BINARY(16) NOT NULL,
  category VARCHAR(30) NOT NULL,
  note VARCHAR(500) NULL,
  attached_by_user_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_hred_public_id (public_id),
  UNIQUE KEY uq_hred_employee_document (company_id, employee_id, document_public_id),
  KEY ix_hred_employee (company_id, employee_id, category),
  CONSTRAINT fk_hred_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_hred_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_hred_attacher FOREIGN KEY (attached_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_hred_category CHECK (category IN
    ('cv', 'national_id', 'qualification', 'medical', 'offer_letter', 'contract', 'other'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS hr_employee_documents;
