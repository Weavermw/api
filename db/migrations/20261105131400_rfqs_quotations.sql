-- +goose Up
-- RFQs, invitations, quotations.
--
-- Quote money is typed in by the buyer from the supplier's document and
-- re-added server-side (subtotal/vat/total from lines); an award can split
-- across suppliers per line, so selection lives on quotation_lines, not on
-- the quotation header. Every quotation may carry the supplier's PDF as a
-- document.

CREATE TABLE rfqs (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id         BINARY(16)      NOT NULL,
  company_id        BIGINT UNSIGNED NOT NULL,
  rfq_number        VARCHAR(40)     NOT NULL,
  requisition_id    BIGINT UNSIGNED NULL,
  project_id        BIGINT UNSIGNED NULL,
  title             VARCHAR(255)    NOT NULL,
  issue_date        DATE            NULL,
  closing_date      DATE            NULL,
  delivery_site_id  BIGINT UNSIGNED NULL,
  required_date     DATE            NULL,
  terms             TEXT            NULL,
  status            VARCHAR(15)     NOT NULL DEFAULT 'draft',
  award_note        VARCHAR(500)    NULL,
  sole_reason       VARCHAR(255)    NULL,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_rfq_public_id (public_id),
  UNIQUE KEY uq_rfq_company_id (company_id, id),
  UNIQUE KEY uq_rfq_company_number (company_id, rfq_number),
  KEY ix_rfq_requisition (requisition_id),
  KEY ix_rfq_status (company_id, status, closing_date),
  CONSTRAINT fk_rfq_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_rfq_requisition FOREIGN KEY (requisition_id)
    REFERENCES purchase_requisitions (id) ON DELETE CASCADE,
  CONSTRAINT fk_rfq_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_rfq_site FOREIGN KEY (delivery_site_id)
    REFERENCES project_sites (id) ON DELETE CASCADE,
  CONSTRAINT fk_rfq_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_rfq_status CHECK (status IN ('draft','issued','closed','awarded','cancelled')),
  CONSTRAINT chk_rfq_closing CHECK (closing_date IS NULL OR issue_date IS NULL
    OR closing_date >= issue_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE rfq_lines (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id          BIGINT UNSIGNED NOT NULL,
  rfq_id              BIGINT UNSIGNED NOT NULL,
  line_no             INT             NOT NULL,
  requisition_line_id BIGINT UNSIGNED NULL,
  catalog_item_id     BIGINT UNSIGNED NULL,
  description         VARCHAR(255)    NOT NULL,
  specification       TEXT            NULL,
  unit_id             BIGINT UNSIGNED NOT NULL,
  quantity            DECIMAL(18,3)   NOT NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_rfl_company_id (company_id, id),
  UNIQUE KEY uq_rfl_line (rfq_id, line_no),
  KEY ix_rfl_rfq (rfq_id),
  KEY ix_rfl_requisition_line (requisition_line_id),
  KEY ix_rfl_catalog (catalog_item_id),
  CONSTRAINT fk_rfl_rfq FOREIGN KEY (rfq_id)
    REFERENCES rfqs (id) ON DELETE CASCADE,
  CONSTRAINT fk_rfl_requisition_line FOREIGN KEY (requisition_line_id)
    REFERENCES purchase_requisition_lines (id) ON DELETE CASCADE,
  CONSTRAINT fk_rfl_catalog FOREIGN KEY (catalog_item_id)
    REFERENCES catalog_items (id) ON DELETE CASCADE,
  CONSTRAINT fk_rfl_unit FOREIGN KEY (unit_id) REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT chk_rfl_qty CHECK (quantity > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE rfq_suppliers (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id   BIGINT UNSIGNED NOT NULL,
  rfq_id       BIGINT UNSIGNED NOT NULL,
  supplier_id  BIGINT UNSIGNED NOT NULL,
  invited_at   DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  sent_via     VARCHAR(10)     NULL,
  responded_at DATETIME(6)     NULL,
  status       VARCHAR(15)     NOT NULL DEFAULT 'invited',
  PRIMARY KEY (id),
  UNIQUE KEY uq_rfs_company_id (company_id, id),
  UNIQUE KEY uq_rfs_rfq_supplier (rfq_id, supplier_id),
  KEY ix_rfs_rfq (rfq_id),
  KEY ix_rfs_supplier (company_id, supplier_id),
  CONSTRAINT fk_rfs_rfq FOREIGN KEY (rfq_id)
    REFERENCES rfqs (id) ON DELETE CASCADE,
  CONSTRAINT fk_rfs_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_rfs_via CHECK (sent_via IN ('email','print','hand')),
  CONSTRAINT chk_rfs_status CHECK (status IN ('invited','responded','declined','no_response'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE quotations (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id          BINARY(16)      NOT NULL,
  company_id         BIGINT UNSIGNED NOT NULL,
  rfq_id             BIGINT UNSIGNED NOT NULL,
  supplier_id        BIGINT UNSIGNED NOT NULL,
  quotation_number   VARCHAR(80)     NOT NULL,
  quote_date         DATE            NOT NULL,
  valid_until        DATE            NULL,
  currency           CHAR(3)         NOT NULL DEFAULT 'MWK',
  exchange_rate      DECIMAL(18,6)   NOT NULL DEFAULT 1,
  delivery_days      INT             NULL,
  payment_terms_days INT             NULL,
  subtotal           DECIMAL(18,2)   NOT NULL DEFAULT 0,
  vat_amount         DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total              DECIMAL(18,2)   NOT NULL DEFAULT 0,
  evaluation_score   DECIMAL(6,2)    NULL,
  status             VARCHAR(15)     NOT NULL DEFAULT 'received',
  rejection_reason   VARCHAR(255)    NULL,
  document_id        BIGINT UNSIGNED NULL,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_qt_public_id (public_id),
  UNIQUE KEY uq_qt_company_id (company_id, id),
  UNIQUE KEY uq_qt_supplier_ref (company_id, rfq_id, supplier_id, quotation_number),
  KEY ix_qt_rfq_id (rfq_id),
  KEY ix_qt_rfq (company_id, rfq_id, status),
  CONSTRAINT fk_qt_rfq FOREIGN KEY (rfq_id)
    REFERENCES rfqs (id) ON DELETE CASCADE,
  CONSTRAINT fk_qt_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_qt_document FOREIGN KEY (document_id)
    REFERENCES documents (id) ON DELETE CASCADE,
  CONSTRAINT fk_qt_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_qt_status CHECK (status IN ('received','shortlisted','selected','rejected')),
  CONSTRAINT chk_qt_validity CHECK (valid_until IS NULL OR valid_until >= quote_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE quotation_lines (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  quotation_id    BIGINT UNSIGNED NOT NULL,
  rfq_line_id     BIGINT UNSIGNED NOT NULL,
  unit_price      DECIMAL(18,4)   NOT NULL,
  quantity        DECIMAL(18,3)   NOT NULL,
  vat_rate        DECIMAL(5,2)    NOT NULL DEFAULT 0,
  line_total      DECIMAL(18,2)   NOT NULL,
  brand_or_spec   VARCHAR(255)    NULL,
  lead_time_days  INT             NULL,
  is_selected     TINYINT(1)      NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  UNIQUE KEY uq_ql_company_id (company_id, id),
  UNIQUE KEY uq_ql_line (quotation_id, rfq_line_id),
  KEY ix_ql_quotation (quotation_id),
  KEY ix_ql_rfq_line (rfq_line_id),
  KEY ix_ql_rfq_line_company (company_id, rfq_line_id),
  CONSTRAINT fk_ql_quotation FOREIGN KEY (quotation_id)
    REFERENCES quotations (id) ON DELETE CASCADE,
  CONSTRAINT fk_ql_rfq_line FOREIGN KEY (rfq_line_id)
    REFERENCES rfq_lines (id) ON DELETE CASCADE,
  CONSTRAINT chk_ql_price CHECK (unit_price >= 0 AND quantity > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS quotation_lines;
DROP TABLE IF EXISTS quotations;
DROP TABLE IF EXISTS rfq_suppliers;
DROP TABLE IF EXISTS rfq_lines;
DROP TABLE IF EXISTS rfqs;
