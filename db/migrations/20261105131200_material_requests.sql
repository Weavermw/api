-- +goose Up
--
-- Lines point at budget lines when the request consumes BOQ budget; an
-- unmapped line is unbudgeted by definition, so the flag is generated, never
-- typed. qty_converted is maintained by the requisition builder inside the
-- same transaction (doc 8.2) so a line can never be requested twice.

CREATE TABLE material_requests (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  request_number      VARCHAR(40)     NOT NULL,
  project_id          BIGINT UNSIGNED NOT NULL,
  site_id             BIGINT UNSIGNED NULL,
  requested_by_user_id BIGINT UNSIGNED NOT NULL,
  request_date        DATE            NOT NULL,
  required_date       DATE            NULL,
  priority            VARCHAR(10)     NOT NULL DEFAULT 'normal',
  reason              TEXT            NULL,
  status              VARCHAR(25)     NOT NULL DEFAULT 'draft',
  approval_request_id BIGINT UNSIGNED NULL,
  rejection_reason    VARCHAR(255)    NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_mr_public_id (public_id),
  UNIQUE KEY uq_mr_company_id (company_id, id),
  UNIQUE KEY uq_mr_company_number (company_id, request_number),
  KEY ix_mr_project (company_id, project_id, status),
  KEY ix_mr_status (company_id, status, required_date),
  CONSTRAINT fk_mr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_mr_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_mr_site FOREIGN KEY (site_id)
    REFERENCES project_sites (id) ON DELETE CASCADE,
  CONSTRAINT fk_mr_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_mr_priority CHECK (priority IN ('low','normal','urgent')),
  CONSTRAINT chk_mr_status CHECK (status IN
    ('draft','submitted','approved','rejected','partially_converted','converted','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE material_request_lines (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  request_id      BIGINT UNSIGNED NOT NULL,
  line_no         INT             NOT NULL,
  budget_line_id  BIGINT UNSIGNED NULL,
  catalog_item_id BIGINT UNSIGNED NULL,
  description     VARCHAR(255)    NOT NULL,
  unit_id         BIGINT UNSIGNED NOT NULL,
  quantity        DECIMAL(18,3)   NOT NULL,
  estimated_rate  DECIMAL(18,4)   NULL,
  -- VIRTUAL, not STORED: MySQL rejects ON DELETE CASCADE on a column that a
  -- stored generated column depends on (error 1215), and budget_line_id is
  -- cascaded like every other procurement line's budget reference.
  is_unbudgeted   TINYINT(1)      GENERATED ALWAYS AS (budget_line_id IS NULL) VIRTUAL,
  qty_converted   DECIMAL(18,3)   NOT NULL DEFAULT 0,
  status          VARCHAR(15)     NOT NULL DEFAULT 'open',
  notes           VARCHAR(255)    NULL,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_mrl_company_id (company_id, id),
  UNIQUE KEY uq_mrl_line (request_id, line_no),
  KEY ix_mrl_request (request_id),
  KEY ix_mrl_budget (budget_line_id),
  KEY ix_mrl_catalog (catalog_item_id),
  CONSTRAINT fk_mrl_request FOREIGN KEY (request_id)
    REFERENCES material_requests (id) ON DELETE CASCADE,
  CONSTRAINT fk_mrl_budget FOREIGN KEY (budget_line_id)
    REFERENCES budget_lines (id) ON DELETE CASCADE,
  CONSTRAINT fk_mrl_catalog FOREIGN KEY (catalog_item_id)
    REFERENCES catalog_items (id) ON DELETE CASCADE,
  CONSTRAINT fk_mrl_unit FOREIGN KEY (unit_id) REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT chk_mrl_status CHECK (status IN ('open','converted','cancelled')),
  CONSTRAINT chk_mrl_qty CHECK (quantity > 0 AND qty_converted >= 0
    AND qty_converted <= quantity)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS material_request_lines;
DROP TABLE IF EXISTS material_requests;
