-- +goose Up
--
-- A supplier invoice is the claim that arrives after a delivery. Its header
-- carries the money and the workflow state; its lines carry the per-line
-- comparison against the purchase order and the accepted goods receipt that
-- the 3-way match computes. The unique key on
-- (company_id, supplier_id, supplier_invoice_number) is the duplicate-invoice
-- guard: the same supplier number can never be captured twice.
--
-- Constraint names use the sinv/sil prefixes and are schema-global (InnoDB
-- requires it), which is why they are not the same as any earlier table's.

CREATE TABLE supplier_invoices (
  id                      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id               BINARY(16)      NOT NULL,
  company_id              BIGINT UNSIGNED NOT NULL,
  internal_reference      VARCHAR(40)     NOT NULL,
  invoice_type            VARCHAR(12)     NOT NULL DEFAULT 'invoice',
  supplier_id             BIGINT UNSIGNED NOT NULL,
  po_id                   BIGINT UNSIGNED NULL,
  project_id              BIGINT UNSIGNED NULL,
  supplier_invoice_number VARCHAR(80)     NOT NULL,
  invoice_date            DATE            NOT NULL,
  due_date                DATE            NULL,
  currency                CHAR(3)         NOT NULL DEFAULT 'MWK',
  exchange_rate           DECIMAL(18,6)   NOT NULL DEFAULT 1,
  subtotal                DECIMAL(18,2)   NOT NULL,
  vat_amount              DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_amount            DECIMAL(18,2)   NOT NULL,
  wht_category            VARCHAR(12)     NOT NULL DEFAULT 'none',
  wht_rate                DECIMAL(5,2)    NOT NULL DEFAULT 0,
  wht_amount              DECIMAL(18,2)   NOT NULL DEFAULT 0,
  amount_payable          DECIMAL(18,2)   NOT NULL,
  eis_reference           VARCHAR(100)    NULL,
  eis_verified            TINYINT(1)      NOT NULL DEFAULT 0,
  input_vat_claimable     TINYINT(1)      NOT NULL DEFAULT 0,
  match_status            VARCHAR(12)     NOT NULL DEFAULT 'not_matched',
  status                  VARCHAR(18)     NOT NULL DEFAULT 'draft',
  variance_reason         VARCHAR(255)    NULL,
  approval_request_id     BIGINT UNSIGNED NULL,
  document_id             BIGINT UNSIGNED NULL,
  captured_by_user_id     BIGINT UNSIGNED NOT NULL,
  approved_by_user_id     BIGINT UNSIGNED NULL,
  approved_at             DATETIME(6)     NULL,
  created_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_si_public_id (public_id),
  UNIQUE KEY uq_si_company_id (company_id, id),
  UNIQUE KEY uq_si_internal (company_id, internal_reference),
  UNIQUE KEY uq_si_supplier_inv (company_id, supplier_id, supplier_invoice_number),
  KEY ix_si_status (company_id, status, due_date),
  KEY ix_si_po (company_id, po_id),
  KEY ix_si_project (company_id, project_id),
  KEY ix_si_document (document_id),
  CONSTRAINT fk_sinv_company FOREIGN KEY (company_id)
    REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_sinv_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sinv_po FOREIGN KEY (company_id, po_id)
    REFERENCES purchase_orders (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sinv_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sinv_document FOREIGN KEY (document_id)
    REFERENCES documents (id) ON DELETE CASCADE,
  CONSTRAINT fk_sinv_captured_by FOREIGN KEY (captured_by_user_id)
    REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_sinv_approved_by FOREIGN KEY (approved_by_user_id)
    REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_sinv_type CHECK (invoice_type IN ('invoice','credit_note','debit_note')),
  CONSTRAINT chk_sinv_status CHECK (status IN ('draft','pending_match','matched','exception',
    'pending_approval','approved','rejected','paid','void')),
  CONSTRAINT chk_sinv_match CHECK (match_status IN ('not_matched','matched','variance','no_po'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE supplier_invoice_lines (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id        BIGINT UNSIGNED NOT NULL,
  invoice_id        BIGINT UNSIGNED NOT NULL,
  po_line_id        BIGINT UNSIGNED NULL,
  grn_line_id       BIGINT UNSIGNED NULL,
  budget_line_id    BIGINT UNSIGNED NULL,
  description       VARCHAR(255)    NOT NULL,
  quantity          DECIMAL(18,3)   NOT NULL,
  unit_price        DECIMAL(18,4)   NOT NULL,
  vat_rate          DECIMAL(5,2)    NOT NULL DEFAULT 0,
  line_total        DECIMAL(18,2)   NOT NULL,
  matched_quantity  DECIMAL(18,3)   NOT NULL DEFAULT 0,
  price_variance    DECIMAL(18,4)   NOT NULL DEFAULT 0,
  quantity_variance DECIMAL(18,3)   NOT NULL DEFAULT 0,
  created_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sil_company_id (company_id, id),
  KEY ix_sil_invoice (invoice_id),
  KEY ix_sil_po_line (company_id, po_line_id),
  KEY ix_sil_grn_line (company_id, grn_line_id),
  KEY ix_sil_budget (company_id, budget_line_id),
  CONSTRAINT fk_sil_invoice FOREIGN KEY (invoice_id)
    REFERENCES supplier_invoices (id) ON DELETE CASCADE,
  CONSTRAINT fk_sil_po_line FOREIGN KEY (company_id, po_line_id)
    REFERENCES purchase_order_lines (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sil_grn_line FOREIGN KEY (company_id, grn_line_id)
    REFERENCES goods_receipt_lines (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sil_budget FOREIGN KEY (company_id, budget_line_id)
    REFERENCES budget_lines (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS supplier_invoice_lines;
DROP TABLE IF EXISTS supplier_invoices;
