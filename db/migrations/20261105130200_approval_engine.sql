-- +goose Up
-- Phase 4A (doc 4.3): the shared approval engine.
--
-- One engine for every document that needs multi-step, amount-banded approval
-- instead of a per-module approval table. A document module submits an
-- approval_request; the engine materialises steps from the company's rules, and
-- calls the module back when the request finishes. entity_id is polymorphic, so
-- there is no foreign key on it - the owning module is responsible for the
-- reference, and engine callbacks never trust a stored status without re-reading.

CREATE TABLE approval_rules (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  entity_type           VARCHAR(40)     NOT NULL,
  amount_from           DECIMAL(18,2)   NOT NULL DEFAULT 0,
  amount_to             DECIMAL(18,2)   NULL,
  step_order            INT             NOT NULL,
  approver_kind         VARCHAR(15)     NOT NULL,
  approver_role_id      BIGINT UNSIGNED NULL,
  approver_user_id      BIGINT UNSIGNED NULL,
  approver_project_role VARCHAR(30)     NULL,
  is_active             TINYINT(1)      NOT NULL DEFAULT 1,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ar_public_id (public_id),
  UNIQUE KEY uq_ar_company_id (company_id, id),
  KEY ix_ar_lookup (company_id, entity_type, amount_from),
  CONSTRAINT fk_ar_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ar_role FOREIGN KEY (approver_role_id) REFERENCES roles (id) ON DELETE RESTRICT,
  CONSTRAINT fk_ar_user FOREIGN KEY (approver_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_ar_kind CHECK (approver_kind IN ('role','user','project_role')),
  CONSTRAINT chk_ar_amount CHECK (amount_from >= 0 AND (amount_to IS NULL OR amount_to > amount_from))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE approval_requests (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  entity_type           VARCHAR(40)     NOT NULL,
  entity_id             BIGINT UNSIGNED NOT NULL,
  project_id            BIGINT UNSIGNED NULL,
  amount                DECIMAL(18,2)   NOT NULL DEFAULT 0,
  status                VARCHAR(15)     NOT NULL DEFAULT 'pending',
  current_step          INT             NOT NULL DEFAULT 1,
  requested_by_user_id  BIGINT UNSIGNED NOT NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  completed_at          DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_areq_public_id (public_id),
  UNIQUE KEY uq_areq_company_id (company_id, id),
  KEY ix_areq_entity (company_id, entity_type, entity_id),
  KEY ix_areq_status (company_id, status, created_at),
  KEY ix_areq_project (company_id, project_id),
  CONSTRAINT fk_areq_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_areq_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_areq_status CHECK (status IN ('pending','approved','rejected','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE approval_request_steps (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id            BIGINT UNSIGNED NOT NULL,
  request_id            BIGINT UNSIGNED NOT NULL,
  step_order            INT             NOT NULL,
  approver_kind         VARCHAR(15)     NOT NULL,
  approver_role_id      BIGINT UNSIGNED NULL,
  approver_user_id      BIGINT UNSIGNED NULL,
  approver_project_role VARCHAR(30)     NULL,
  status                VARCHAR(10)     NOT NULL DEFAULT 'pending',
  acted_by_user_id      BIGINT UNSIGNED NULL,
  acted_at              DATETIME(6)     NULL,
  comment               VARCHAR(500)    NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ars_request_step (request_id, step_order),
  KEY ix_ars_company (company_id, status),
  CONSTRAINT fk_ars_request FOREIGN KEY (company_id, request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ars_actor FOREIGN KEY (acted_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_ars_kind CHECK (approver_kind IN ('role','user','project_role')),
  CONSTRAINT chk_ars_status CHECK (status IN ('pending','approved','rejected','skipped'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- approval_requests cannot carry a composite foreign key to projects in this
-- file: projects is created by the next migration. It is added there, together
-- with every other Phase 4 reference to projects.

-- +goose Down
DROP TABLE IF EXISTS approval_request_steps;
DROP TABLE IF EXISTS approval_requests;
DROP TABLE IF EXISTS approval_rules;
