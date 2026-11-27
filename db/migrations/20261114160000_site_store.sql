-- +goose Up
-- Site store: a per-site stock ledger. The clerk records what came into the
-- site store and what moved out; balances are derived, never stored, so the
-- ledger stays the single source of truth.

CREATE TABLE site_store_movements (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  project_id          BIGINT UNSIGNED NOT NULL,
  site_id             BIGINT UNSIGNED NOT NULL,
  movement_date       DATE            NOT NULL,
  direction           VARCHAR(3)      NOT NULL,
  item                VARCHAR(150)    NOT NULL,
  quantity            DECIMAL(12,3)   NOT NULL,
  unit                VARCHAR(30)     NULL,
  note                VARCHAR(255)    NULL,
  recorded_by_user_id BIGINT UNSIGNED NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ssm_public_id (public_id),
  KEY ix_ssm_site_date (company_id, site_id, movement_date),
  KEY ix_ssm_project (company_id, project_id, movement_date),
  CONSTRAINT fk_ssm_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ssm_project FOREIGN KEY (company_id, project_id) REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ssm_site FOREIGN KEY (company_id, site_id) REFERENCES project_sites (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ssm_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_ssm_direction CHECK (direction IN ('in','out')),
  CONSTRAINT chk_ssm_quantity CHECK (quantity > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE site_store_movements;
