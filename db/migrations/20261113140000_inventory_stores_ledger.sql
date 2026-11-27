-- +goose Up
-- Phase 6A/6B (phase-6-7 doc section 4): stores, stock ledger and balances,
-- issues and returns. The ledger is append-only; balances are maintained in
-- the same transaction as every ledger insert.

CREATE TABLE stores (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  store_code            VARCHAR(30)     NOT NULL,
  name                  VARCHAR(150)    NOT NULL,
  store_type            VARCHAR(15)     NOT NULL DEFAULT 'central',
  project_id            BIGINT UNSIGNED NULL,
  site_id               BIGINT UNSIGNED NULL,
  custodian_user_id     BIGINT UNSIGNED NULL,
  custodian_employee_id BIGINT UNSIGNED NULL,
  address               VARCHAR(255)    NULL,
  status                VARCHAR(15)     NOT NULL DEFAULT 'active',
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_stores_public (public_id),
  UNIQUE KEY uq_stores_code (company_id, store_code),
  UNIQUE KEY uq_stores_company_id (company_id, id),
  KEY ix_stores_project (company_id, project_id),
  CONSTRAINT fk_stores_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_stores_project FOREIGN KEY (company_id, project_id) REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_stores_site FOREIGN KEY (company_id, site_id) REFERENCES project_sites (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_stores_custodian FOREIGN KEY (custodian_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_stores_type CHECK (store_type IN ('central','site','yard','container')),
  CONSTRAINT chk_stores_status CHECK (status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE store_locations (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id BIGINT UNSIGNED NOT NULL,
  store_id   BIGINT UNSIGNED NOT NULL,
  code       VARCHAR(30)     NOT NULL,
  name       VARCHAR(100)    NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_sloc_code (store_id, code),
  CONSTRAINT fk_sloc_store FOREIGN KEY (company_id, store_id)
    REFERENCES stores (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE item_stock_settings (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id       BIGINT UNSIGNED NOT NULL,
  catalog_item_id  BIGINT UNSIGNED NOT NULL,
  store_id         BIGINT UNSIGNED NULL,
  reorder_level    DECIMAL(18,3)   NULL,
  reorder_quantity DECIMAL(18,3)   NULL,
  max_level        DECIMAL(18,3)   NULL,
  is_stocked       TINYINT(1)      NOT NULL DEFAULT 1,
  receipt_mode     VARCHAR(20)     NOT NULL DEFAULT 'stock',
  is_controlled    TINYINT(1)      NOT NULL DEFAULT 0,
  valuation_method VARCHAR(20)     NOT NULL DEFAULT 'weighted_average',
  batch_tracked    TINYINT(1)      NOT NULL DEFAULT 0,
  shelf_life_days  INT             NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_iss_item_store (company_id, catalog_item_id, store_id),
  CONSTRAINT fk_iss_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_iss_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_iss_store FOREIGN KEY (company_id, store_id)
    REFERENCES stores (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_iss_receipt_mode CHECK (receipt_mode IN ('stock','direct_to_site')),
  CONSTRAINT chk_iss_valuation CHECK (valuation_method IN ('weighted_average'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE item_unit_conversions (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  from_unit_id    BIGINT UNSIGNED NOT NULL,
  to_unit_id      BIGINT UNSIGNED NOT NULL,
  factor          DECIMAL(18,6)   NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_iuc (company_id, catalog_item_id, from_unit_id, to_unit_id),
  CONSTRAINT fk_iuc_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_iuc_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_iuc_from_unit FOREIGN KEY (company_id, from_unit_id)
    REFERENCES units_of_measure (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_iuc_to_unit FOREIGN KEY (company_id, to_unit_id)
    REFERENCES units_of_measure (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_iuc_factor CHECK (factor > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE batches (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  batch_code      VARCHAR(60)     NOT NULL,
  expiry_date     DATE            NULL,
  supplier_id     BIGINT UNSIGNED NULL,
  grn_line_id     BIGINT UNSIGNED NULL,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_batches_code (company_id, catalog_item_id, batch_code),
  CONSTRAINT fk_batches_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_batches_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_batches_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Append-only stock ledger (doc 4.3 sample DDL, adapted to this schema's
-- composite keys). Never updated or deleted; corrections are reversals.
CREATE TABLE stock_ledger (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id       BIGINT UNSIGNED NOT NULL,
  store_id         BIGINT UNSIGNED NOT NULL,
  location_id      BIGINT UNSIGNED NULL,
  catalog_item_id  BIGINT UNSIGNED NOT NULL,
  batch_id         BIGINT UNSIGNED NULL,
  movement_type    VARCHAR(20)     NOT NULL,
  quantity         DECIMAL(18,3)   NOT NULL,
  unit_id          BIGINT UNSIGNED NOT NULL,
  unit_cost        DECIMAL(18,4)   NOT NULL,
  total_cost       DECIMAL(18,2)   NOT NULL,
  avg_cost_after   DECIMAL(18,4)   NOT NULL,
  qty_after        DECIMAL(18,3)   NOT NULL,
  project_id       BIGINT UNSIGNED NULL,
  site_id          BIGINT UNSIGNED NULL,
  budget_line_id   BIGINT UNSIGNED NULL,
  task_id          BIGINT UNSIGNED NULL,
  cost_code_id     BIGINT UNSIGNED NULL,
  source_type      VARCHAR(30)     NOT NULL,
  source_id        BIGINT UNSIGNED NOT NULL,
  reference        VARCHAR(60)     NULL,
  reversal_of_id   BIGINT UNSIGNED NULL,
  posted_by_user_id BIGINT UNSIGNED NOT NULL,
  posted_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_sl_item_store (company_id, store_id, catalog_item_id, posted_at),
  KEY ix_sl_project (company_id, project_id, budget_line_id),
  KEY ix_sl_source (company_id, source_type, source_id),
  CONSTRAINT fk_sl_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_sl_store FOREIGN KEY (company_id, store_id)
    REFERENCES stores (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sl_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sl_unit FOREIGN KEY (company_id, unit_id)
    REFERENCES units_of_measure (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sl_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sl_budget FOREIGN KEY (company_id, budget_line_id)
    REFERENCES budget_lines (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sl_poster FOREIGN KEY (posted_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_sl_type CHECK (movement_type IN ('opening','receipt','issue','return_in',
    'return_to_supplier','transfer_out','transfer_in','adjustment_in','adjustment_out')),
  CONSTRAINT chk_sl_sign CHECK (
    (movement_type IN ('opening','receipt','return_in','transfer_in','adjustment_in') AND quantity > 0)
    OR (movement_type IN ('issue','return_to_supplier','transfer_out','adjustment_out') AND quantity < 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE stock_balances (
  company_id    BIGINT UNSIGNED NOT NULL,
  store_id      BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  batch_id      BIGINT UNSIGNED NOT NULL DEFAULT 0,
  qty_on_hand   DECIMAL(18,3) NOT NULL DEFAULT 0,
  qty_reserved  DECIMAL(18,3) NOT NULL DEFAULT 0,
  avg_cost      DECIMAL(18,4) NOT NULL DEFAULT 0,
  stock_value   DECIMAL(18,2) NOT NULL DEFAULT 0,
  updated_at    DATETIME(6)   NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (company_id, store_id, catalog_item_id, batch_id),
  CONSTRAINT fk_sb_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_sb_nonneg CHECK (qty_on_hand >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Issues (doc 4.3): material issued from a store to a project/budget line.
CREATE TABLE stock_issues (
  id                     BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id              BINARY(16)      NOT NULL,
  company_id             BIGINT UNSIGNED NOT NULL,
  issue_number           VARCHAR(40)     NOT NULL,
  store_id               BIGINT UNSIGNED NOT NULL,
  project_id             BIGINT UNSIGNED NOT NULL,
  site_id                BIGINT UNSIGNED NULL,
  issue_date             DATE            NOT NULL,
  issued_to_type         VARCHAR(20)     NOT NULL DEFAULT 'project',
  issued_to_name         VARCHAR(150)    NULL,
  purpose                VARCHAR(255)    NULL,
  status                 VARCHAR(20)     NOT NULL DEFAULT 'draft',
  approval_request_id    BIGINT UNSIGNED NULL,
  issued_by_user_id      BIGINT UNSIGNED NOT NULL,
  received_signature_file_id BIGINT UNSIGNED NULL,
  notes                  TEXT            NULL,
  created_at             DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at             DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_si_public (public_id),
  UNIQUE KEY uq_si_number (company_id, issue_number),
  UNIQUE KEY uq_si_company_id (company_id, id),
  KEY ix_si_project (company_id, project_id, status),
  CONSTRAINT fk_si_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_si_store FOREIGN KEY (company_id, store_id)
    REFERENCES stores (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_si_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_si_approval FOREIGN KEY (company_id, approval_request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_si_issuer FOREIGN KEY (issued_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_si_status CHECK (status IN ('draft','pending_approval','issued','cancelled')),
  CONSTRAINT chk_si_to_type CHECK (issued_to_type IN ('project','employee','subcontractor','crew','task'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE stock_issue_lines (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id     BIGINT UNSIGNED NOT NULL,
  issue_id       BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  batch_id       BIGINT UNSIGNED NULL,
  quantity       DECIMAL(18,3) NOT NULL,
  unit_id        BIGINT UNSIGNED NOT NULL,
  budget_line_id BIGINT UNSIGNED NULL,
  task_id        BIGINT UNSIGNED NULL,
  unit_cost      DECIMAL(18,4) NULL,
  is_unbudgeted  TINYINT(1)    NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  KEY ix_sil_issue (issue_id),
  CONSTRAINT fk_sil_issue FOREIGN KEY (company_id, issue_id)
    REFERENCES stock_issues (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_sil_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sil_unit FOREIGN KEY (company_id, unit_id)
    REFERENCES units_of_measure (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_stockil_budget FOREIGN KEY (company_id, budget_line_id)
    REFERENCES budget_lines (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_sil_qty CHECK (quantity > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Returns to store from site (doc 4.5): surplus material coming back, valued
-- at the original issue cost.
CREATE TABLE stock_returns (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id       BINARY(16)      NOT NULL,
  company_id      BIGINT UNSIGNED NOT NULL,
  return_number   VARCHAR(40)     NOT NULL,
  store_id        BIGINT UNSIGNED NOT NULL,
  project_id      BIGINT UNSIGNED NOT NULL,
  site_id         BIGINT UNSIGNED NULL,
  return_date     DATE            NOT NULL,
  reason          VARCHAR(60)     NULL,
  status          VARCHAR(15)     NOT NULL DEFAULT 'draft',
  returned_by_user_id BIGINT UNSIGNED NOT NULL,
  notes           TEXT            NULL,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sr_public (public_id),
  UNIQUE KEY uq_sr_number (company_id, return_number),
  UNIQUE KEY uq_sr_company_id (company_id, id),
  CONSTRAINT fk_sr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_sr_store FOREIGN KEY (company_id, store_id)
    REFERENCES stores (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sr_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sr_user FOREIGN KEY (returned_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_sr_status CHECK (status IN ('draft','posted','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE stock_return_lines (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  return_id       BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  batch_id        BIGINT UNSIGNED NULL,
  quantity        DECIMAL(18,3) NOT NULL,
  unit_id         BIGINT UNSIGNED NOT NULL,
  unit_cost       DECIMAL(18,4) NULL,
  item_condition   VARCHAR(10)    NOT NULL DEFAULT 'good',
  note            VARCHAR(255)  NULL,
  PRIMARY KEY (id),
  KEY ix_srl_return (return_id),
  CONSTRAINT fk_srl_return FOREIGN KEY (company_id, return_id)
    REFERENCES stock_returns (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_srl_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_srl_unit FOREIGN KEY (company_id, unit_id)
    REFERENCES units_of_measure (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_srl_qty CHECK (quantity > 0),
  CONSTRAINT chk_srl_condition CHECK (item_condition IN ('good','damaged'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Seed one central store per existing company so stock has somewhere to land.
INSERT INTO stores (public_id, company_id, store_code, name, store_type, status)
SELECT UUID_TO_BIN(UUID()), c.id, 'MAIN', 'Main store', 'central', 'active'
FROM companies c
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM stores s WHERE s.company_id = c.id);

-- +goose Down
DROP TABLE IF EXISTS stock_return_lines;
DROP TABLE IF EXISTS stock_returns;
DROP TABLE IF EXISTS stock_issue_lines;
DROP TABLE IF EXISTS stock_issues;
DROP TABLE IF EXISTS stock_balances;
DROP TABLE IF EXISTS stock_ledger;
DROP TABLE IF EXISTS batches;
DROP TABLE IF EXISTS item_unit_conversions;
DROP TABLE IF EXISTS item_stock_settings;
DROP TABLE IF EXISTS store_locations;
DROP TABLE IF EXISTS stores;
