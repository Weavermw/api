-- +goose Up
--
-- One settings row per company, created on first touch (the handler upserts),
-- with the built-in defaults mirrored in code so a missing row never blocks a
-- document. Policy rules replace hard-coded thresholds: the requisition's
-- estimated total picks the method and the minimum quote count, and the RFQ
-- award checks itself against them.

CREATE TABLE procurement_settings (
  company_id                                BIGINT UNSIGNED NOT NULL,
  default_vat_rate                          DECIMAL(5,2)    NOT NULL DEFAULT 17.50,
  default_payment_terms_days                INT             NULL,
  over_budget_action                        VARCHAR(20)     NOT NULL DEFAULT 'warn',
  block_unapproved_suppliers                TINYINT(1)      NOT NULL DEFAULT 1,
  expired_supplier_docs_action              VARCHAR(10)     NOT NULL DEFAULT 'warn',
  grn_over_delivery_tolerance_percent       DECIMAL(5,2)    NOT NULL DEFAULT 0,
  invoice_price_tolerance_percent           DECIMAL(5,2)    NOT NULL DEFAULT 0,
  invoice_qty_tolerance_percent             DECIMAL(5,2)    NOT NULL DEFAULT 0,
  require_separate_grn_and_po_users         TINYINT(1)      NOT NULL DEFAULT 1,
  require_separate_invoice_capture_and_approval TINYINT(1)  NOT NULL DEFAULT 1,
  auto_close_po_on_full_receipt             TINYINT(1)      NOT NULL DEFAULT 1,
  allow_unmatched_invoices                  TINYINT(1)      NOT NULL DEFAULT 0,
  created_at                                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (company_id),
  -- Schema-global InnoDB name: fk_ps_company is already taken by employee_pay_setups.
  CONSTRAINT fk_procset_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_ps_over_budget CHECK (over_budget_action IN ('warn','extra_approval','block')),
  CONSTRAINT chk_ps_expired_docs CHECK (expired_supplier_docs_action IN ('warn','block')),
  CONSTRAINT chk_ps_vat CHECK (default_vat_rate >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE procurement_policy_rules (
  id                                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id                           BINARY(16)      NOT NULL,
  company_id                          BIGINT UNSIGNED NOT NULL,
  amount_from                         DECIMAL(18,2)   NOT NULL DEFAULT 0,
  amount_to                           DECIMAL(18,2)   NULL,
  method                              VARCHAR(20)     NOT NULL,
  min_quotes                          INT             NOT NULL DEFAULT 1,
  require_justification_if_not_lowest TINYINT(1)      NOT NULL DEFAULT 1,
  is_active                           TINYINT(1)      NOT NULL DEFAULT 1,
  created_at                          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ppr_public_id (public_id),
  UNIQUE KEY uq_ppr_company_id (company_id, id),
  KEY ix_ppr_lookup (company_id, amount_from),
  CONSTRAINT fk_ppr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_ppr_method CHECK (method IN ('single_quote','min_quotes','formal_tender')),
  CONSTRAINT chk_ppr_amounts CHECK (amount_from >= 0 AND (amount_to IS NULL OR amount_to > amount_from)),
  CONSTRAINT chk_ppr_quotes CHECK (min_quotes >= 1)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Starter policy so a new company's first requisition already shows a method
-- (doc 10: seed rules without amounts and let the wizard adjust them). The
-- amounts are the built-in suggestion, editable via the API; seeding happens
-- in RegisterCompany and the existing-company data migration, same as the
-- approval rules - see projects_seed.go.

-- +goose Down
DROP TABLE IF EXISTS procurement_policy_rules;
DROP TABLE IF EXISTS procurement_settings;
