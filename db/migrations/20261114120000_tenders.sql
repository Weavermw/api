-- +goose Up
-- Tenders: project-linked procurement opportunities. Documents attach through
-- the existing document_relations table with entity_type='tender'; approval
-- routing reuses the approval engine v2 (entity_type 'tender').

CREATE TABLE tenders (
  id                       BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id                BINARY(16)      NOT NULL,
  company_id               BIGINT UNSIGNED NOT NULL,
  project_id               BIGINT UNSIGNED NOT NULL,
  tender_number            VARCHAR(30)     NOT NULL,
  title                    VARCHAR(200)    NOT NULL,
  description              TEXT            NULL,
  status                   VARCHAR(20)     NOT NULL DEFAULT 'draft',
  closing_date             DATE            NULL,
  estimated_value          DECIMAL(18,2)   NULL,
  currency                 CHAR(3)         NOT NULL DEFAULT 'ZMW',
  awarded_supplier_id      BIGINT UNSIGNED NULL,
  submitted_by_user_id     BIGINT UNSIGNED NULL,
  approved_by_user_id      BIGINT UNSIGNED NULL,
  approved_at              DATETIME(6)     NULL,
  created_by_user_id       BIGINT UNSIGNED NOT NULL,
  created_at               DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at               DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_tender_public (public_id),
  UNIQUE KEY uq_tender_number (company_id, tender_number),
  UNIQUE KEY uq_tender_company_id (company_id, id),
  KEY ix_tender_project (company_id, project_id, status),
  CONSTRAINT chk_tender_status CHECK (status IN
    ('draft','submitted','under_review','awarded','declined','closed','cancelled')),
  CONSTRAINT chk_tender_value CHECK (estimated_value IS NULL OR estimated_value >= 0),
  CONSTRAINT fk_tender_company FOREIGN KEY (company_id) REFERENCES companies (id),
  CONSTRAINT fk_tender_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_tender_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id),
  CONSTRAINT fk_tender_submitter FOREIGN KEY (submitted_by_user_id) REFERENCES users (id),
  CONSTRAINT fk_tender_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id)
);

-- Tender permission catalogue (module 'tenders', same seed-only convention).
INSERT INTO permissions (code, module, description) VALUES
  ('tenders.view', 'tenders', 'See tenders and their linked documents'),
  ('tenders.manage', 'tenders', 'Create and edit tenders, upload and link documents'),
  ('tenders.approve', 'tenders', 'Approve, award, decline and close tenders')
ON DUPLICATE KEY UPDATE description = VALUES(description);

-- Owner gets everything; admin gets everything except approve decisions.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.module = 'tenders'
WHERE r.is_system = 1 AND r.code = 'owner'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.module = 'tenders' AND p.code <> 'tenders.approve'
WHERE r.is_system = 1 AND r.code = 'admin'
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Procurement and project-manager roles can work tenders day to day.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.module = 'tenders' AND p.code IN ('tenders.view','tenders.manage')
WHERE r.is_system = 1 AND r.code IN ('procurement','project_manager')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code = 'tenders.view'
WHERE r.is_system = 1 AND r.code IN ('accountant','site_engineer')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module = 'tenders';
DELETE FROM permissions WHERE module = 'tenders';
DROP TABLE IF EXISTS tenders;
