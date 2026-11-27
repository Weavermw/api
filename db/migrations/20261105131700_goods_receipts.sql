-- +goose Up
-- Tables pulled forward (doc 7.5): the budget progress query
-- in doc 9.1 sums accepted GRN quantity, so sqlc needs these tables while the
-- receiving endpoints are still written against them.

CREATE TABLE goods_receipts (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  grn_number          VARCHAR(40)     NOT NULL,
  po_id               BIGINT UNSIGNED NOT NULL,
  supplier_id         BIGINT UNSIGNED NOT NULL,
  project_id          BIGINT UNSIGNED NULL,
  site_id             BIGINT UNSIGNED NULL,
  received_date       DATE            NOT NULL,
  received_by_user_id BIGINT UNSIGNED NOT NULL,
  delivery_note_number VARCHAR(80)    NULL,
  vehicle_registration VARCHAR(30)    NULL,
  driver_name         VARCHAR(120)    NULL,
  inspection_status   VARCHAR(15)     NOT NULL DEFAULT 'not_required',
  status              VARCHAR(15)     NOT NULL DEFAULT 'draft',
  notes               VARCHAR(500)    NULL,
  document_id         BIGINT UNSIGNED NULL,
  posted_at           DATETIME(6)     NULL,
  posted_by_user_id   BIGINT UNSIGNED NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_grn_public_id (public_id),
  UNIQUE KEY uq_grn_company_id (company_id, id),
  UNIQUE KEY uq_grn_company_number (company_id, grn_number),
  KEY ix_grn_po (company_id, po_id, status),
  KEY ix_grn_project (company_id, project_id, received_date),
  KEY ix_grn_site (site_id),
  KEY ix_grn_document (document_id),
  CONSTRAINT fk_grn_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_grn_po FOREIGN KEY (company_id, po_id)
    REFERENCES purchase_orders (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_grn_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_grn_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_grn_site FOREIGN KEY (site_id)
    REFERENCES project_sites (id) ON DELETE CASCADE,
  CONSTRAINT fk_grn_receiver FOREIGN KEY (received_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_grn_document FOREIGN KEY (document_id)
    REFERENCES documents (id) ON DELETE CASCADE,
  CONSTRAINT chk_grn_inspection CHECK (inspection_status IN ('not_required','passed','partial','failed')),
  CONSTRAINT chk_grn_status CHECK (status IN ('draft','posted','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE goods_receipt_lines (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id        BIGINT UNSIGNED NOT NULL,
  grn_id            BIGINT UNSIGNED NOT NULL,
  po_line_id        BIGINT UNSIGNED NOT NULL,
  budget_line_id    BIGINT UNSIGNED NULL,
  quantity_delivered DECIMAL(18,3)  NOT NULL,
  quantity_accepted DECIMAL(18,3)    NOT NULL DEFAULT 0,
  quantity_rejected DECIMAL(18,3)    NOT NULL DEFAULT 0,
  rejection_reason  VARCHAR(255)     NULL,
  batch_or_lot      VARCHAR(60)      NULL,
  storage_location  VARCHAR(150)     NULL,
  inventory_status  VARCHAR(15)      NOT NULL DEFAULT 'pending',
  created_at        DATETIME(6)      NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_grl_company_id (company_id, id),
  KEY ix_grl_grn (grn_id),
  KEY ix_grl_po_line (company_id, po_line_id),
  KEY ix_grl_budget (budget_line_id),
  CONSTRAINT fk_grl_grn FOREIGN KEY (grn_id)
    REFERENCES goods_receipts (id) ON DELETE CASCADE,
  CONSTRAINT fk_grl_po_line FOREIGN KEY (company_id, po_line_id)
    REFERENCES purchase_order_lines (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_grl_budget FOREIGN KEY (budget_line_id)
    REFERENCES budget_lines (id) ON DELETE CASCADE,
  CONSTRAINT chk_grl_qty CHECK (quantity_delivered >= 0 AND quantity_accepted >= 0
    AND quantity_rejected >= 0),
  CONSTRAINT chk_grl_inv_status CHECK (inventory_status IN ('pending','posted'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE goods_returns (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id      BINARY(16)      NOT NULL,
  company_id     BIGINT UNSIGNED NOT NULL,
  return_number  VARCHAR(40)     NOT NULL,
  grn_id         BIGINT UNSIGNED NOT NULL,
  supplier_id    BIGINT UNSIGNED NOT NULL,
  return_date    DATE            NOT NULL,
  reason         VARCHAR(255)    NOT NULL,
  status         VARCHAR(15)     NOT NULL DEFAULT 'draft',
  notes          VARCHAR(500)    NULL,
  created_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_gr_public_id (public_id),
  UNIQUE KEY uq_gr_company_id (company_id, id),
  UNIQUE KEY uq_gr_company_number (company_id, return_number),
  KEY ix_gr_grn (grn_id),
  CONSTRAINT fk_gr_grn FOREIGN KEY (grn_id)
    REFERENCES goods_receipts (id) ON DELETE RESTRICT,
  CONSTRAINT fk_gr_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_gr_status CHECK (status IN ('draft','sent','credited','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE goods_return_lines (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id BIGINT UNSIGNED NOT NULL,
  return_id  BIGINT UNSIGNED NOT NULL,
  grn_line_id BIGINT UNSIGNED NOT NULL,
  quantity   DECIMAL(18,3)   NOT NULL,
  reason     VARCHAR(255)    NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_grl2_company_id (company_id, id),
  KEY ix_grl2_return (return_id),
  KEY ix_grl2_grn_line (grn_line_id),
  CONSTRAINT fk_grl2_return FOREIGN KEY (return_id)
    REFERENCES goods_returns (id) ON DELETE CASCADE,
  CONSTRAINT fk_grl2_grn_line FOREIGN KEY (grn_line_id)
    REFERENCES goods_receipt_lines (id) ON DELETE RESTRICT,
  CONSTRAINT chk_grl2_qty CHECK (quantity > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS goods_return_lines;
DROP TABLE IF EXISTS goods_returns;
DROP TABLE IF EXISTS goods_receipt_lines;
DROP TABLE IF EXISTS goods_receipts;
