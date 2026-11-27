-- +goose Up
-- purchase orders.
--
-- VAT is calculated per line at the line's rate and summed, matching how the
-- supplier's e-invoice will show it (doc 7.4). line_total is the VAT-inclusive
-- line value; the header carries net, discount and VAT separately so the
-- three-way match can compare excluding VAT. After approval nothing is
-- edited in place: an amend snapshots the old version, bumps revision_number
-- and re-runs approval.

CREATE TABLE purchase_orders (
  id                     BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id              BINARY(16)      NOT NULL,
  company_id             BIGINT UNSIGNED NOT NULL,
  po_number              VARCHAR(40)     NOT NULL,
  revision_number        INT             NOT NULL DEFAULT 0,
  order_type             VARCHAR(25)     NOT NULL DEFAULT 'goods',
  project_id             BIGINT UNSIGNED NULL,
  supplier_id            BIGINT UNSIGNED NOT NULL,
  rfq_id                 BIGINT UNSIGNED NULL,
  quotation_id           BIGINT UNSIGNED NULL,
  requisition_id         BIGINT UNSIGNED NULL,
  order_date             DATE            NOT NULL,
  required_date          DATE            NULL,
  delivery_site_id       BIGINT UNSIGNED NULL,
  delivery_address       VARCHAR(255)    NULL,
  currency               CHAR(3)         NOT NULL DEFAULT 'MWK',
  exchange_rate          DECIMAL(18,6)   NOT NULL DEFAULT 1,
  payment_terms_days     INT             NULL,
  subtotal               DECIMAL(18,2)   NOT NULL DEFAULT 0,
  discount_amount        DECIMAL(18,2)   NOT NULL DEFAULT 0,
  vat_amount             DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_amount           DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_amount_base      DECIMAL(18,2)   NOT NULL DEFAULT 0,
  terms_and_conditions   TEXT            NULL,
  notes                  TEXT            NULL,
  status                 VARCHAR(25)     NOT NULL DEFAULT 'draft',
  approval_request_id    BIGINT UNSIGNED NULL,
  issued_at              DATETIME(6)     NULL,
  issued_by_user_id      BIGINT UNSIGNED NULL,
  supplier_acknowledged_at DATETIME(6)   NULL,
  cancelled_reason       VARCHAR(255)    NULL,
  created_by_user_id     BIGINT UNSIGNED NOT NULL,
  created_at             DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at             DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_po_public_id (public_id),
  UNIQUE KEY uq_po_company_id (company_id, id),
  UNIQUE KEY uq_po_company_number (company_id, po_number),
  KEY ix_po_supplier (company_id, supplier_id, status),
  KEY ix_po_project (company_id, project_id, status),
  KEY ix_po_status (company_id, status, order_date),
  KEY ix_po_rfq (rfq_id),
  KEY ix_po_quotation (quotation_id),
  KEY ix_po_requisition (requisition_id),
  KEY ix_po_site (delivery_site_id),
  CONSTRAINT fk_po_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_po_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_po_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_po_rfq FOREIGN KEY (rfq_id)
    REFERENCES rfqs (id) ON DELETE CASCADE,
  CONSTRAINT fk_po_quotation FOREIGN KEY (quotation_id)
    REFERENCES quotations (id) ON DELETE CASCADE,
  CONSTRAINT fk_po_requisition FOREIGN KEY (requisition_id)
    REFERENCES purchase_requisitions (id) ON DELETE CASCADE,
  CONSTRAINT fk_po_site FOREIGN KEY (delivery_site_id)
    REFERENCES project_sites (id) ON DELETE CASCADE,
  CONSTRAINT fk_po_issuer FOREIGN KEY (issued_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_po_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_po_type CHECK (order_type IN ('goods','services','equipment_hire','subcontract')),
  CONSTRAINT chk_po_status CHECK (status IN
    ('draft','pending_approval','approved','issued','partially_received','received','closed','cancelled')),
  CONSTRAINT chk_po_totals CHECK (subtotal >= 0 AND discount_amount >= 0 AND vat_amount >= 0
    AND total_amount >= 0 AND total_amount_base >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE purchase_order_lines (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id        BIGINT UNSIGNED NOT NULL,
  po_id             BIGINT UNSIGNED NOT NULL,
  line_no           INT             NOT NULL,
  budget_line_id    BIGINT UNSIGNED NULL,
  requisition_line_id BIGINT UNSIGNED NULL,
  quotation_line_id BIGINT UNSIGNED NULL,
  catalog_item_id   BIGINT UNSIGNED NULL,
  description       VARCHAR(255)    NOT NULL,
  unit_id           BIGINT UNSIGNED NOT NULL,
  quantity          DECIMAL(18,3)   NOT NULL,
  unit_price        DECIMAL(18,4)   NOT NULL,
  discount_percent  DECIMAL(5,2)    NOT NULL DEFAULT 0,
  vat_rate          DECIMAL(5,2)    NOT NULL DEFAULT 0,
  line_total        DECIMAL(18,2)   NOT NULL DEFAULT 0,
  qty_received      DECIMAL(18,3)   NOT NULL DEFAULT 0,
  qty_invoiced      DECIMAL(18,3)   NOT NULL DEFAULT 0,
  required_date     DATE            NULL,
  status            VARCHAR(10)     NOT NULL DEFAULT 'open',
  created_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pol_company_id (company_id, id),
  UNIQUE KEY uq_pol_line (po_id, line_no),
  KEY ix_pol_po (po_id),
  KEY ix_pol_budget (budget_line_id),
  KEY ix_pol_requisition_line (requisition_line_id),
  KEY ix_pol_catalog (catalog_item_id),
  KEY ix_pol_quotation_line (quotation_line_id),
  CONSTRAINT fk_pol_po FOREIGN KEY (po_id)
    REFERENCES purchase_orders (id) ON DELETE CASCADE,
  CONSTRAINT fk_pol_budget FOREIGN KEY (budget_line_id)
    REFERENCES budget_lines (id) ON DELETE CASCADE,
  CONSTRAINT fk_pol_requisition_line FOREIGN KEY (requisition_line_id)
    REFERENCES purchase_requisition_lines (id) ON DELETE CASCADE,
  CONSTRAINT fk_pol_quotation_line FOREIGN KEY (quotation_line_id)
    REFERENCES quotation_lines (id) ON DELETE CASCADE,
  CONSTRAINT fk_pol_catalog FOREIGN KEY (catalog_item_id)
    REFERENCES catalog_items (id) ON DELETE CASCADE,
  CONSTRAINT fk_pol_unit FOREIGN KEY (unit_id) REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT chk_pol_status CHECK (status IN ('open','closed','cancelled')),
  CONSTRAINT chk_pol_qty CHECK (quantity > 0 AND qty_received >= 0 AND qty_invoiced >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE purchase_order_snapshots (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id         BIGINT UNSIGNED NOT NULL,
  po_id              BIGINT UNSIGNED NOT NULL,
  revision_number    INT             NOT NULL,
  snapshot           JSON            NOT NULL,
  reason             VARCHAR(255)    NULL,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_poss_po_revision (po_id, revision_number),
  KEY ix_poss_po (po_id),
  CONSTRAINT fk_poss_po FOREIGN KEY (po_id)
    REFERENCES purchase_orders (id) ON DELETE CASCADE,
  CONSTRAINT fk_poss_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS purchase_order_snapshots;
DROP TABLE IF EXISTS purchase_order_lines;
DROP TABLE IF EXISTS purchase_orders;
