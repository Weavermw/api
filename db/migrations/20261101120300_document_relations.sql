-- +goose Up

-- Phase 2 (doc 4.7 to 4.11): the tables that hang off a document.
--
-- Approval is single-step in this phase. version_id is stored so a multi-step
-- chain can be added later without losing which version a decision was about.

CREATE TABLE document_approvals (
  id                      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id               BINARY(16)      NOT NULL,
  company_id              BIGINT UNSIGNED NOT NULL,
  document_id             BIGINT UNSIGNED NOT NULL,
  version_id              BIGINT UNSIGNED NULL,
  requested_by_user_id    BIGINT UNSIGNED NOT NULL,
  approver_user_id        BIGINT UNSIGNED NULL,
  status                  VARCHAR(20)     NOT NULL DEFAULT 'pending',
  comment                 VARCHAR(500)    NULL,
  decided_at              DATETIME(6)     NULL,
  created_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_doc_approvals_public_id (public_id),
  KEY ix_doc_approvals_document (company_id, document_id, status),
  CONSTRAINT fk_doc_approvals_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_approvals_document FOREIGN KEY (company_id, document_id)
    REFERENCES documents (company_id, id) ON DELETE CASCADE,
  -- RESTRICT rather than SET NULL: MySQL rejects SET NULL on a composite key whose
  -- leading company_id is NOT NULL (error 1830), and versions are append-only, so
  -- an approval that records which version was judged should never lose that fact.
  CONSTRAINT fk_doc_approvals_version FOREIGN KEY (company_id, version_id)
    REFERENCES document_versions (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_doc_approvals_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id),
  -- RESTRICT, not SET NULL, for two reasons: MySQL forbids a CHECK constraint on a
  -- column that a foreign key nulls (error 3823), and a decision trail that
  -- silently loses its approver is worse than one that blocks the deletion.
  CONSTRAINT fk_doc_approvals_approver FOREIGN KEY (approver_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_doc_approvals_status CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
  -- A decision is only a decision once someone made it (doc 13 rule 7 keeps the
  -- requester from being that someone, which the service enforces).
  CONSTRAINT chk_doc_approvals_decision CHECK (
    (status = 'pending' AND approver_user_id IS NULL AND decided_at IS NULL)
    OR (status <> 'pending' AND approver_user_id IS NOT NULL AND decided_at IS NOT NULL)
  )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Only consulted for confidentiality = 'restricted' (doc 9). Exactly one of
-- user_id or role_id is set: a share is either with a person or with a role.
CREATE TABLE document_shares (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  document_id         BIGINT UNSIGNED NOT NULL,
  user_id             BIGINT UNSIGNED NULL,
  role_id             BIGINT UNSIGNED NULL,
  access              VARCHAR(10)     NOT NULL DEFAULT 'view',
  granted_by_user_id  BIGINT UNSIGNED NOT NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_doc_shares_public_id (public_id),
  UNIQUE KEY uq_doc_shares_document_user (document_id, user_id),
  UNIQUE KEY uq_doc_shares_document_role (document_id, role_id),
  KEY ix_doc_shares_company (company_id, document_id),
  CONSTRAINT fk_doc_shares_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_shares_document FOREIGN KEY (company_id, document_id)
    REFERENCES documents (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_shares_user FOREIGN KEY (company_id, user_id)
    REFERENCES company_members (company_id, user_id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_shares_role FOREIGN KEY (company_id, role_id)
    REFERENCES roles (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_shares_granter FOREIGN KEY (granted_by_user_id) REFERENCES users (id),
  CONSTRAINT chk_doc_shares_access CHECK (access IN ('view', 'edit')),
  CONSTRAINT chk_doc_shares_target CHECK (
    (user_id IS NULL) <> (role_id IS NULL)
  )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE document_tags (
  document_id     BIGINT UNSIGNED NOT NULL,
  tag_id          BIGINT UNSIGNED NOT NULL,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (document_id, tag_id),
  CONSTRAINT fk_doc_tags_document FOREIGN KEY (document_id) REFERENCES documents (id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_tags_tag FOREIGN KEY (tag_id) REFERENCES tags (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Ready for Phase 3. There is no foreign key on entity_id because the target
-- table varies, so the service must verify that the entity belongs to the same
-- company before a link is written (doc 4.10).
CREATE TABLE document_links (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id    BIGINT UNSIGNED NOT NULL,
  document_id   BIGINT UNSIGNED NOT NULL,
  entity_type   VARCHAR(40)     NOT NULL,
  entity_id     BIGINT UNSIGNED NOT NULL,
  created_at    DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_doc_links_target (document_id, entity_type, entity_id),
  KEY ix_doc_links_entity (company_id, entity_type, entity_id),
  CONSTRAINT fk_doc_links_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_links_document FOREIGN KEY (company_id, document_id)
    REFERENCES documents (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- What the daily expiry job has already sent, so the same reminder can never go
-- out twice for the same threshold (doc 4.11).
CREATE TABLE document_reminder_log (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id    BIGINT UNSIGNED NOT NULL,
  document_id   BIGINT UNSIGNED NOT NULL,
  days_before   INT             NOT NULL,
  sent_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_doc_reminders (document_id, days_before),
  KEY ix_doc_reminders_company (company_id, sent_at),
  CONSTRAINT fk_doc_reminders_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_doc_reminders_document FOREIGN KEY (company_id, document_id)
    REFERENCES documents (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS document_reminder_log;
DROP TABLE IF EXISTS document_links;
DROP TABLE IF EXISTS document_tags;
DROP TABLE IF EXISTS document_shares;
DROP TABLE IF EXISTS document_approvals;
