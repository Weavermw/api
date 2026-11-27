-- +goose Up
--
-- A requisition is built from approved material-request lines (several
-- requests merge, one request splits) or written directly for office and yard
-- purchases with no project. estimated_total is always server-recomputed from
-- the lines; procurement_method is stamped from the policy rules at submit.

CREATE TABLE purchase_requisitions (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  requisition_number    VARCHAR(40)     NOT NULL,
  project_id            BIGINT UNSIGNED NULL,
  requested_by_user_id  BIGINT UNSIGNED NOT NULL,
  request_date          DATE            NOT NULL,
  required_date         DATE            NULL,
  purpose               TEXT            NOT NULL,
  estimated_total       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  status                VARCHAR(25)     NOT NULL DEFAULT 'draft',
  approval_request_id   BIGINT UNSIGNED NULL,
  procurement_method    VARCHAR(20)     NULL,
  rejection_reason      VARCHAR(255)    NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pr_public_id (public_id),
  UNIQUE KEY uq_pr_company_id (company_id, id),
  UNIQUE KEY uq_pr_company_number (company_id, requisition_number),
  KEY ix_pr_project (company_id, project_id, status),
  KEY ix_pr_status (company_id, status, request_date),
  -- fk_/chk_ names are schema-global in InnoDB, so they must not collide with
  -- other tables (fk_pr_company/chk_pr_status are taken by payroll_runs).
  CONSTRAINT fk_preq_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pr_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pr_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_preq_status CHECK (status IN
    ('draft','pending_approval','approved','rejected','partially_ordered','ordered','cancelled')),
  CONSTRAINT chk_pr_method CHECK (procurement_method IN
    ('single_quote','quotations','formal_tender','direct')),
  CONSTRAINT chk_pr_total CHECK (estimated_total >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE purchase_requisition_lines (
  id                        BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id                BIGINT UNSIGNED NOT NULL,
  requisition_id            BIGINT UNSIGNED NOT NULL,
  line_no                   INT             NOT NULL,
  material_request_line_id  BIGINT UNSIGNED NULL,
  budget_line_id            BIGINT UNSIGNED NULL,
  catalog_item_id           BIGINT UNSIGNED NULL,
  description               VARCHAR(255)    NOT NULL,
  unit_id                   BIGINT UNSIGNED NOT NULL,
  quantity                  DECIMAL(18,3)   NOT NULL,
  estimated_rate            DECIMAL(18,4)   NULL,
  qty_ordered               DECIMAL(18,3)   NOT NULL DEFAULT 0,
  status                    VARCHAR(15)     NOT NULL DEFAULT 'open',
  created_at                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_prl_company_id (company_id, id),
  UNIQUE KEY uq_prl_line (requisition_id, line_no),
  KEY ix_prl_requisition (requisition_id),
  KEY ix_prl_mr_line (material_request_line_id),
  KEY ix_prl_budget (budget_line_id),
  KEY ix_prl_catalog (catalog_item_id),
  CONSTRAINT fk_prl_requisition FOREIGN KEY (requisition_id)
    REFERENCES purchase_requisitions (id) ON DELETE CASCADE,
  CONSTRAINT fk_prl_mr_line FOREIGN KEY (material_request_line_id)
    REFERENCES material_request_lines (id) ON DELETE CASCADE,
  CONSTRAINT fk_prl_budget FOREIGN KEY (budget_line_id)
    REFERENCES budget_lines (id) ON DELETE CASCADE,
  CONSTRAINT fk_prl_catalog FOREIGN KEY (catalog_item_id)
    REFERENCES catalog_items (id) ON DELETE CASCADE,
  CONSTRAINT fk_prl_unit FOREIGN KEY (unit_id) REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT chk_prl_status CHECK (status IN ('open','ordered','cancelled')),
  CONSTRAINT chk_prl_qty CHECK (quantity > 0 AND qty_ordered >= 0 AND qty_ordered <= quantity)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS purchase_requisition_lines;
DROP TABLE IF EXISTS purchase_requisitions;
