-- +goose Up
-- Phase 7 (phase-6-7 doc section 5): the ledger core, payables and payments,
-- receivables scaffolding. Double-entry journals are immutable once posted;
-- business documents post through posting_events (the outbox), never by hand.

CREATE TABLE accounts (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id          BINARY(16)      NOT NULL,
  company_id         BIGINT UNSIGNED NOT NULL,
  code               VARCHAR(20)     NOT NULL,
  name               VARCHAR(150)    NOT NULL,
  account_type       VARCHAR(20)     NOT NULL,
  account_subtype    VARCHAR(40)     NULL,
  parent_id          BIGINT UNSIGNED NULL,
  normal_balance     VARCHAR(6)      NOT NULL DEFAULT 'debit',
  report_group       VARCHAR(40)     NULL,
  is_control_account TINYINT(1)      NOT NULL DEFAULT 0,
  control_type       VARCHAR(20)     NULL,
  allow_manual_posting TINYINT(1)    NOT NULL DEFAULT 1,
  requires_project   TINYINT(1)      NOT NULL DEFAULT 0,
  is_active          TINYINT(1)      NOT NULL DEFAULT 1,
  currency           CHAR(3)         NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_acc_public (public_id),
  UNIQUE KEY uq_acc_code (company_id, code),
  UNIQUE KEY uq_acc_company_id (company_id, id),
  CONSTRAINT fk_acc_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_acc_parent FOREIGN KEY (company_id, parent_id)
    REFERENCES accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_acc_type CHECK (account_type IN ('asset','liability','equity','income','cost_of_sales','expense')),
  CONSTRAINT chk_acc_normal CHECK (normal_balance IN ('debit','credit'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE fiscal_years (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id  BIGINT UNSIGNED NOT NULL,
  name        VARCHAR(40)     NOT NULL,
  start_date  DATE            NOT NULL,
  end_date    DATE            NOT NULL,
  status      VARCHAR(10)     NOT NULL DEFAULT 'open',
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_fy_company_id (company_id, id),
  CONSTRAINT fk_fy_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_fy_status CHECK (status IN ('open','closed')),
  CONSTRAINT chk_fy_dates CHECK (end_date > start_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE accounting_periods (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id   BIGINT UNSIGNED NOT NULL,
  fiscal_year_id BIGINT UNSIGNED NOT NULL,
  period_no    INT             NOT NULL,
  start_date   DATE            NOT NULL,
  end_date     DATE            NOT NULL,
  status       VARCHAR(15)     NOT NULL DEFAULT 'open',
  created_at   DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ap_fy_period (fiscal_year_id, period_no),
  UNIQUE KEY uq_ap_company_id (company_id, id),
  CONSTRAINT fk_ap_fy FOREIGN KEY (company_id, fiscal_year_id)
    REFERENCES fiscal_years (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_ap_status CHECK (status IN ('open','soft_closed','closed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE cost_codes (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id         BIGINT UNSIGNED NOT NULL,
  parent_id          BIGINT UNSIGNED NULL,
  code               VARCHAR(30)     NOT NULL,
  name               VARCHAR(150)    NOT NULL,
  cost_type          VARCHAR(20)     NOT NULL DEFAULT 'other',
  default_account_id BIGINT UNSIGNED NULL,
  is_active          TINYINT(1)      NOT NULL DEFAULT 1,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_cc_code (company_id, code),
  UNIQUE KEY uq_cc_company_id (company_id, id),
  CONSTRAINT fk_cc_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_cc_parent FOREIGN KEY (company_id, parent_id)
    REFERENCES cost_codes (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_cc_account FOREIGN KEY (company_id, default_account_id)
    REFERENCES accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_cc_type CHECK (cost_type IN ('materials','labour','plant','subcontract','preliminaries','overheads','other'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE tax_codes (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id     BIGINT UNSIGNED NOT NULL,
  code           VARCHAR(20)     NOT NULL,
  name           VARCHAR(150)    NOT NULL,
  tax_type       VARCHAR(20)     NOT NULL,
  rate           DECIMAL(7,4)    NOT NULL DEFAULT 0,
  effective_from DATE            NOT NULL,
  effective_to   DATE            NULL,
  is_recoverable TINYINT(1)      NOT NULL DEFAULT 1,
  is_active      TINYINT(1)      NOT NULL DEFAULT 1,
  created_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_tc_code (company_id, code),
  UNIQUE KEY uq_tc_company_id (company_id, id),
  CONSTRAINT fk_tc_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_tc_type CHECK (tax_type IN ('vat_output','vat_input','wht','levy','other'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE currencies (
  code        CHAR(3)      NOT NULL,
  name        VARCHAR(60)  NOT NULL,
  symbol      VARCHAR(10)  NULL,
  is_active   TINYINT(1)   NOT NULL DEFAULT 1,
  created_at  DATETIME(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO currencies (code, name, symbol) VALUES
  ('MWK','Malawian Kwacha','MK'),('USD','US Dollar','$'),('ZAR','South African Rand','R'),
  ('GBP','Pound Sterling','£'),('EUR','Euro','€')
ON DUPLICATE KEY UPDATE name = VALUES(name);

CREATE TABLE exchange_rates (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id  BIGINT UNSIGNED NOT NULL,
  from_currency CHAR(3)       NOT NULL,
  to_currency CHAR(3)         NOT NULL DEFAULT 'MWK',
  rate        DECIMAL(18,6)   NOT NULL,
  rate_date   DATE            NOT NULL,
  source      VARCHAR(30)     NOT NULL DEFAULT 'manual',
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_er_rate (company_id, from_currency, to_currency, rate_date),
  CONSTRAINT fk_er_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_er_rate CHECK (rate > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE journal_entries (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  journal_type     VARCHAR(15)     NOT NULL DEFAULT 'general',
  entry_number     VARCHAR(40)     NOT NULL,
  entry_date       DATE            NOT NULL,
  period_id        BIGINT UNSIGNED NOT NULL,
  description      VARCHAR(255)    NOT NULL,
  source_type      VARCHAR(30)     NULL,
  source_id        BIGINT UNSIGNED NULL,
  currency         CHAR(3)         NOT NULL DEFAULT 'MWK',
  exchange_rate    DECIMAL(18,6)   NOT NULL DEFAULT 1,
  status           VARCHAR(18)     NOT NULL DEFAULT 'draft',
  approval_request_id BIGINT UNSIGNED NULL,
  reversal_of_id   BIGINT UNSIGNED NULL,
  total_debit      DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_credit     DECIMAL(18,2)   NOT NULL DEFAULT 0,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  posted_by_user_id BIGINT UNSIGNED NULL,
  posted_at        DATETIME(6)     NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_je_public (public_id),
  UNIQUE KEY uq_je_number (company_id, entry_number),
  UNIQUE KEY uq_je_company_id (company_id, id),
  KEY ix_je_period (company_id, period_id, entry_date),
  KEY ix_je_source (company_id, source_type, source_id),
  CONSTRAINT fk_je_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_je_period FOREIGN KEY (company_id, period_id)
    REFERENCES accounting_periods (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_je_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_je_poster FOREIGN KEY (posted_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_je_reversal FOREIGN KEY (company_id, reversal_of_id)
    REFERENCES journal_entries (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_je_status CHECK (status IN ('draft','pending_approval','posted','reversed')),
  CONSTRAINT chk_je_balanced CHECK (status <> 'posted' OR total_debit = total_credit)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE journal_lines (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id   BIGINT UNSIGNED NOT NULL,
  entry_id     BIGINT UNSIGNED NOT NULL,
  line_no      INT             NOT NULL,
  account_id   BIGINT UNSIGNED NOT NULL,
  debit        DECIMAL(18,2)   NOT NULL DEFAULT 0,
  credit       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  currency_debit  DECIMAL(18,2) NULL,
  currency_credit DECIMAL(18,2) NULL,
  tax_code_id  BIGINT UNSIGNED NULL,
  project_id   BIGINT UNSIGNED NULL,
  site_id      BIGINT UNSIGNED NULL,
  cost_code_id BIGINT UNSIGNED NULL,
  budget_line_id BIGINT UNSIGNED NULL,
  supplier_id  BIGINT UNSIGNED NULL,
  client_id    BIGINT UNSIGNED NULL,
  employee_id  BIGINT UNSIGNED NULL,
  department_id BIGINT UNSIGNED NULL,
  description  VARCHAR(255)    NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_jl_line (entry_id, line_no),
  KEY ix_jl_account (company_id, account_id),
  KEY ix_jl_project (company_id, project_id, cost_code_id),
  CONSTRAINT fk_jl_entry FOREIGN KEY (company_id, entry_id)
    REFERENCES journal_entries (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_jl_account FOREIGN KEY (company_id, account_id)
    REFERENCES accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_jl_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_jl_costcode FOREIGN KEY (company_id, cost_code_id)
    REFERENCES cost_codes (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_jl_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_jl_client FOREIGN KEY (company_id, client_id)
    REFERENCES clients (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_jl_taxcode FOREIGN KEY (company_id, tax_code_id)
    REFERENCES tax_codes (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_jl_side CHECK ((debit > 0 AND credit = 0) OR (credit > 0 AND debit = 0))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Posting rules: how each business event becomes journal lines (doc 5.3).
CREATE TABLE posting_rules (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id     BIGINT UNSIGNED NOT NULL,
  event_type     VARCHAR(40)     NOT NULL,
  condition_json JSON            NULL,
  debit_account_id  BIGINT UNSIGNED NULL,
  credit_account_id BIGINT UNSIGNED NULL,
  amount_source  VARCHAR(30)     NOT NULL DEFAULT 'total',
  is_active      TINYINT(1)      NOT NULL DEFAULT 1,
  created_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pr_event (company_id, event_type),
  CONSTRAINT fk_postrule_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pr_debit FOREIGN KEY (company_id, debit_account_id)
    REFERENCES accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pr_credit FOREIGN KEY (company_id, credit_account_id)
    REFERENCES accounts (company_id, id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The posting outbox (doc 5.3): written in the same transaction as the
-- business document; a worker turns pending events into journals.
CREATE TABLE posting_events (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id     BIGINT UNSIGNED NOT NULL,
  event_type     VARCHAR(40)     NOT NULL,
  source_type    VARCHAR(30)     NOT NULL,
  source_id      BIGINT UNSIGNED NOT NULL,
  payload        JSON            NOT NULL,
  status         VARCHAR(10)     NOT NULL DEFAULT 'pending',
  journal_entry_id BIGINT UNSIGNED NULL,
  error          VARCHAR(500)    NULL,
  attempts       INT             NOT NULL DEFAULT 0,
  created_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  processed_at   DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_pe_once (company_id, event_type, source_type, source_id),
  KEY ix_pe_status (status, created_at),
  CONSTRAINT fk_pe_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_pe_status CHECK (status IN ('pending','posted','failed','skipped'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Bank and mobile-money accounts (doc 5.4). Numbers are encrypted at the
-- handler layer; only the last four digits are stored in clear.
CREATE TABLE bank_accounts (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  account_kind     VARCHAR(15)     NOT NULL DEFAULT 'bank',
  name             VARCHAR(150)    NOT NULL,
  bank_name        VARCHAR(150)    NULL,
  account_number_enc TEXT          NULL,
  account_last4    VARCHAR(4)      NULL,
  currency         CHAR(3)         NOT NULL DEFAULT 'MWK',
  gl_account_id    BIGINT UNSIGNED NULL,
  opening_balance  DECIMAL(18,2)   NOT NULL DEFAULT 0,
  status           VARCHAR(15)     NOT NULL DEFAULT 'active',
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ba_public (public_id),
  UNIQUE KEY uq_ba_company_id (company_id, id),
  CONSTRAINT fk_ba_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ba_gl FOREIGN KEY (company_id, gl_account_id)
    REFERENCES accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_ba_kind CHECK (account_kind IN ('bank','mobile_money','cash','petty_cash')),
  CONSTRAINT chk_ba_status CHECK (status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Payment batches and payments (doc 5.4): only approved supplier invoices can
-- be allocated; release produces bank/mobile-money files.
CREATE TABLE finance_payment_batches (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  batch_number     VARCHAR(40)     NOT NULL,
  bank_account_id  BIGINT UNSIGNED NOT NULL,
  method           VARCHAR(20)     NOT NULL DEFAULT 'bank_transfer',
  currency         CHAR(3)         NOT NULL DEFAULT 'MWK',
  total_amount     DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_wht        DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_charges    DECIMAL(18,2)   NOT NULL DEFAULT 0,
  status           VARCHAR(20)     NOT NULL DEFAULT 'draft',
  prepared_by_user_id BIGINT UNSIGNED NOT NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  released_by_user_id BIGINT UNSIGNED NULL,
  approval_request_id BIGINT UNSIGNED NULL,
  file_id          BIGINT UNSIGNED NULL,
  released_at      DATETIME(6)     NULL,
  confirmed_at     DATETIME(6)     NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pb_public (public_id),
  UNIQUE KEY uq_pb_number (company_id, batch_number),
  UNIQUE KEY uq_pb_company_id (company_id, id),
  CONSTRAINT fk_fpb_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pb_account FOREIGN KEY (company_id, bank_account_id)
    REFERENCES bank_accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pb_preparer FOREIGN KEY (prepared_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_pb_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_pb_releaser FOREIGN KEY (released_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_pb_approval FOREIGN KEY (company_id, approval_request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_fpb_status CHECK (status IN ('draft','pending_approval','approved','released','partly_failed','confirmed','cancelled')),
  CONSTRAINT chk_fpb_method CHECK (method IN ('bank_transfer','mobile_money','cheque','cash'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE finance_payments (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  batch_id         BIGINT UNSIGNED NOT NULL,
  supplier_id      BIGINT UNSIGNED NOT NULL,
  payee_account_id BIGINT UNSIGNED NULL,
  amount_gross     DECIMAL(18,2)   NOT NULL,
  wht_amount       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  levy_amount      DECIMAL(18,2)   NOT NULL DEFAULT 0,
  bank_charges     DECIMAL(18,2)   NOT NULL DEFAULT 0,
  amount_net       DECIMAL(18,2)   NOT NULL,
  reference        VARCHAR(60)     NULL,
  status           VARCHAR(15)     NOT NULL DEFAULT 'queued',
  failure_reason   VARCHAR(255)    NULL,
  idempotency_key  VARCHAR(80)     NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pay_public (public_id),
  UNIQUE KEY uq_pay_company_id (company_id, id),
  UNIQUE KEY uq_pay_idem (company_id, idempotency_key),
  KEY ix_pay_batch (batch_id),
  CONSTRAINT fk_pay_batch FOREIGN KEY (company_id, batch_id)
    REFERENCES finance_payment_batches (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pay_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pay_account FOREIGN KEY (company_id, payee_account_id)
    REFERENCES supplier_payment_accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_pay_status CHECK (status IN ('queued','sent','confirmed','failed','reversed')),
  CONSTRAINT chk_pay_amounts CHECK (amount_net = amount_gross - wht_amount - levy_amount - bank_charges)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE finance_payment_allocations (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id          BIGINT UNSIGNED NOT NULL,
  payment_id          BIGINT UNSIGNED NOT NULL,
  supplier_invoice_id BIGINT UNSIGNED NULL,
  supplier_credit_note_id BIGINT UNSIGNED NULL,
  amount              DECIMAL(18,2)   NOT NULL,
  wht_amount          DECIMAL(18,2)   NOT NULL DEFAULT 0,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_pa_payment (payment_id),
  KEY ix_pa_invoice (supplier_invoice_id),
  CONSTRAINT fk_pa_payment FOREIGN KEY (company_id, payment_id)
    REFERENCES finance_payments (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pa_invoice FOREIGN KEY (company_id, supplier_invoice_id)
    REFERENCES supplier_invoices (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_pa_amount CHECK (amount > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE wht_deductions (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id        BIGINT UNSIGNED NOT NULL,
  payment_id        BIGINT UNSIGNED NOT NULL,
  supplier_id       BIGINT UNSIGNED NOT NULL,
  category          VARCHAR(40)     NULL,
  rate              DECIMAL(7,4)    NOT NULL,
  base_amount       DECIMAL(18,2)   NOT NULL,
  amount            DECIMAL(18,2)   NOT NULL,
  certificate_number VARCHAR(60)    NULL,
  remittance_id     BIGINT UNSIGNED NULL,
  created_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_wht_payment (payment_id),
  CONSTRAINT fk_wht_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_wht_payment FOREIGN KEY (company_id, payment_id)
    REFERENCES finance_payments (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_wht_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE supplier_credit_notes (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  credit_note_number VARCHAR(40)   NOT NULL,
  supplier_id      BIGINT UNSIGNED NOT NULL,
  supplier_invoice_id BIGINT UNSIGNED NULL,
  goods_return_id  BIGINT UNSIGNED NULL,
  amount           DECIMAL(18,2)   NOT NULL,
  reason           VARCHAR(255)    NULL,
  status           VARCHAR(15)     NOT NULL DEFAULT 'approved',
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_scn_public (public_id),
  UNIQUE KEY uq_scn_number (company_id, credit_note_number),
  CONSTRAINT fk_scn_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_scn_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_scn_invoice FOREIGN KEY (company_id, supplier_invoice_id)
    REFERENCES supplier_invoices (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_scn_return FOREIGN KEY (company_id, goods_return_id)
    REFERENCES goods_returns (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_scn_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_scn_status CHECK (status IN ('draft','approved','applied','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Receivables (doc 5.5): client contracts, valuations, invoices, receipts,
-- retention. Valuations carry the certified-to-bill amounts.
CREATE TABLE client_contracts (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  project_id            BIGINT UNSIGNED NOT NULL,
  client_id             BIGINT UNSIGNED NOT NULL,
  contract_sum          DECIMAL(18,2)   NOT NULL DEFAULT 0,
  currency              CHAR(3)         NOT NULL DEFAULT 'MWK',
  vat_applicable        TINYINT(1)      NOT NULL DEFAULT 1,
  retention_percent     DECIMAL(5,2)    NULL,
  retention_cap_percent DECIMAL(5,2)    NULL,
  advance_payment_amount DECIMAL(18,2)  NULL,
  advance_recovery_percent DECIMAL(5,2) NULL,
  payment_terms_days    INT             NULL,
  valuation_frequency   VARCHAR(20)     NULL,
  defects_liability_months INT          NULL,
  liquidated_damages_per_day DECIMAL(18,2) NULL,
  ld_cap                DECIMAL(18,2)   NULL,
  client_withholds_tax  TINYINT(1)      NOT NULL DEFAULT 0,
  wht_rate              DECIMAL(7,4)    NULL,
  status                VARCHAR(15)     NOT NULL DEFAULT 'active',
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_cct_public (public_id),
  UNIQUE KEY uq_cct_company_id (company_id, id),
  CONSTRAINT fk_cct_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_cct_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_cct_client FOREIGN KEY (company_id, client_id)
    REFERENCES clients (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_cct_status CHECK (status IN ('draft','active','completed','terminated'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE valuations (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  project_id       BIGINT UNSIGNED NOT NULL,
  valuation_number VARCHAR(40)     NOT NULL,
  period_start     DATE            NOT NULL,
  period_end       DATE            NOT NULL,
  status           VARCHAR(20)     NOT NULL DEFAULT 'draft',
  gross_work_done  DECIMAL(18,2)   NOT NULL DEFAULT 0,
  variations_approved DECIMAL(18,2) NOT NULL DEFAULT 0,
  materials_on_site DECIMAL(18,2)  NOT NULL DEFAULT 0,
  previous_certified DECIMAL(18,2) NOT NULL DEFAULT 0,
  this_period_gross DECIMAL(18,2)  NOT NULL DEFAULT 0,
  retention_deducted DECIMAL(18,2) NOT NULL DEFAULT 0,
  advance_recovered DECIMAL(18,2)  NOT NULL DEFAULT 0,
  other_deductions DECIMAL(18,2)   NOT NULL DEFAULT 0,
  net_before_vat   DECIMAL(18,2)   NOT NULL DEFAULT 0,
  vat_amount       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  wht_withheld_by_client DECIMAL(18,2) NOT NULL DEFAULT 0,
  net_payable      DECIMAL(18,2)   NOT NULL DEFAULT 0,
  client_certified_amount DECIMAL(18,2) NULL,
  certified_date   DATE            NULL,
  approval_request_id BIGINT UNSIGNED NULL,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_val_public (public_id),
  UNIQUE KEY uq_val_number (company_id, valuation_number),
  UNIQUE KEY uq_val_company_id (company_id, id),
  CONSTRAINT fk_val_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_val_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_val_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_val_status CHECK (status IN ('draft','qs_verified','pm_approved','finance_approved','submitted_to_client','certified','invoiced','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE valuation_lines (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id       BIGINT UNSIGNED NOT NULL,
  valuation_id     BIGINT UNSIGNED NOT NULL,
  boq_item_key     VARCHAR(60)     NULL,
  description      VARCHAR(255)    NOT NULL,
  unit_id          BIGINT UNSIGNED NULL,
  rate             DECIMAL(18,4)   NOT NULL DEFAULT 0,
  previous_qty     DECIMAL(18,3)   NOT NULL DEFAULT 0,
  this_period_qty  DECIMAL(18,3)   NOT NULL DEFAULT 0,
  cumulative_qty   DECIMAL(18,3)   NOT NULL DEFAULT 0,
  amount           DECIMAL(18,2)   NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  KEY ix_vl_val (valuation_id),
  CONSTRAINT fk_vl_valuation FOREIGN KEY (company_id, valuation_id)
    REFERENCES valuations (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE client_invoices (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  invoice_number   VARCHAR(40)     NOT NULL,
  project_id       BIGINT UNSIGNED NOT NULL,
  client_id        BIGINT UNSIGNED NOT NULL,
  valuation_id     BIGINT UNSIGNED NULL,
  invoice_date     DATE            NOT NULL,
  due_date         DATE            NULL,
  subtotal         DECIMAL(18,2)   NOT NULL DEFAULT 0,
  vat_amount       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total            DECIMAL(18,2)   NOT NULL DEFAULT 0,
  currency         CHAR(3)         NOT NULL DEFAULT 'MWK',
  status           VARCHAR(20)     NOT NULL DEFAULT 'draft',
  eis_reference    VARCHAR(80)     NULL,
  eis_qr_data      TEXT            NULL,
  eis_submitted_at DATETIME(6)     NULL,
  eis_status       VARCHAR(20)     NULL,
  document_id      BIGINT UNSIGNED NULL,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ci_public (public_id),
  UNIQUE KEY uq_ci_number (company_id, invoice_number),
  UNIQUE KEY uq_ci_company_id (company_id, id),
  CONSTRAINT fk_ci_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ci_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_ci_client FOREIGN KEY (company_id, client_id)
    REFERENCES clients (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_ci_valuation FOREIGN KEY (company_id, valuation_id)
    REFERENCES valuations (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_ci_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_ci_status CHECK (status IN ('draft','pending_eis','issued','part_paid','paid','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE client_credit_notes (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  credit_note_number VARCHAR(40)   NOT NULL,
  client_invoice_id BIGINT UNSIGNED NOT NULL,
  amount           DECIMAL(18,2)   NOT NULL,
  reason           VARCHAR(255)    NULL,
  status           VARCHAR(15)     NOT NULL DEFAULT 'draft',
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ccn_public (public_id),
  UNIQUE KEY uq_ccn_number (company_id, credit_note_number),
  CONSTRAINT fk_ccn_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ccn_invoice FOREIGN KEY (company_id, client_invoice_id)
    REFERENCES client_invoices (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_ccn_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_ccn_status CHECK (status IN ('draft','issued','applied','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE client_receipts (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NOT NULL,
  client_id        BIGINT UNSIGNED NOT NULL,
  project_id       BIGINT UNSIGNED NULL,
  receipt_number   VARCHAR(40)     NOT NULL,
  receipt_date     DATE            NOT NULL,
  method           VARCHAR(20)     NOT NULL DEFAULT 'bank_transfer',
  reference        VARCHAR(80)     NULL,
  amount           DECIMAL(18,2)   NOT NULL,
  wht_withheld     DECIMAL(18,2)   NOT NULL DEFAULT 0,
  bank_account_id  BIGINT UNSIGNED NULL,
  status           VARCHAR(15)     NOT NULL DEFAULT 'confirmed',
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_cr_public (public_id),
  UNIQUE KEY uq_cr_number (company_id, receipt_number),
  UNIQUE KEY uq_cr_company_id (company_id, id),
  CONSTRAINT fk_cr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_cr_client FOREIGN KEY (company_id, client_id)
    REFERENCES clients (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_cr_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_cr_account FOREIGN KEY (company_id, bank_account_id)
    REFERENCES bank_accounts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_cr_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_cr_status CHECK (status IN ('draft','confirmed','reversed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE receipt_allocations (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id       BIGINT UNSIGNED NOT NULL,
  receipt_id       BIGINT UNSIGNED NOT NULL,
  client_invoice_id BIGINT UNSIGNED NULL,
  client_credit_note_id BIGINT UNSIGNED NULL,
  amount           DECIMAL(18,2)   NOT NULL,
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_ra_receipt (receipt_id),
  CONSTRAINT fk_ra_receipt FOREIGN KEY (company_id, receipt_id)
    REFERENCES client_receipts (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ra_invoice FOREIGN KEY (company_id, client_invoice_id)
    REFERENCES client_invoices (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_ra_amount CHECK (amount > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Retention held from clients (receivable) and held from subcontractors
-- (payable), released on contract conditions (doc 5.5).
CREATE TABLE retention_ledger (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id       BIGINT UNSIGNED NOT NULL,
  project_id       BIGINT UNSIGNED NOT NULL,
  party_type       VARCHAR(15)     NOT NULL,
  party_id         BIGINT UNSIGNED NOT NULL,
  entry_type       VARCHAR(15)     NOT NULL,
  amount           DECIMAL(18,2)   NOT NULL,
  valuation_id     BIGINT UNSIGNED NULL,
  release_condition VARCHAR(30)    NULL,
  due_date         DATE            NULL,
  status           VARCHAR(15)     NOT NULL DEFAULT 'held',
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_rl_project (company_id, project_id, status),
  CONSTRAINT fk_rl_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_rl_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_rl_valuation FOREIGN KEY (company_id, valuation_id)
    REFERENCES valuations (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_rl_party CHECK (party_type IN ('client','subcontractor')),
  CONSTRAINT chk_rl_entry CHECK (entry_type IN ('held','released','written_off')),
  CONSTRAINT chk_rl_status CHECK (status IN ('held','pending_release','released','written_off'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Payroll cost allocation (doc 5.6): labour cost lands on projects through
-- the ledger, allocated from payroll run items.
CREATE TABLE payroll_cost_allocations (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id          BIGINT UNSIGNED NOT NULL,
  payroll_run_item_id BIGINT UNSIGNED NOT NULL,
  project_id          BIGINT UNSIGNED NULL,
  site_id             BIGINT UNSIGNED NULL,
  cost_code_id        BIGINT UNSIGNED NULL,
  amount              DECIMAL(18,2)   NOT NULL,
  basis               VARCHAR(20)     NOT NULL DEFAULT 'manual',
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_pca_run (payroll_run_item_id),
  KEY ix_pca_project (company_id, project_id),
  CONSTRAINT fk_pca_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pca_item FOREIGN KEY (company_id, payroll_run_item_id)
    REFERENCES payroll_run_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pca_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pca_costcode FOREIGN KEY (company_id, cost_code_id)
    REFERENCES cost_codes (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_pca_basis CHECK (basis IN ('attendance_days','hours','piecework','manual'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Tax remittance tracker extension (doc 5.8): W-9 style schedule per tax type.
CREATE TABLE tax_remittances (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id  BIGINT UNSIGNED NOT NULL,
  tax_type    VARCHAR(30)     NOT NULL,
  period      VARCHAR(10)     NOT NULL,
  amount_due  DECIMAL(18,2)   NOT NULL DEFAULT 0,
  due_date    DATE            NULL,
  paid_on     DATE            NULL,
  reference   VARCHAR(80)     NULL,
  status      VARCHAR(15)     NOT NULL DEFAULT 'pending',
  payment_id  BIGINT UNSIGNED NULL,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_tr_period (company_id, tax_type, period),
  CONSTRAINT fk_taxrem_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_tr_payment FOREIGN KEY (company_id, payment_id)
    REFERENCES finance_payments (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_tr_type CHECK (tax_type IN ('vat','wht','paye','pension','tevet','corporate_provisional','levy','other')),
  CONSTRAINT chk_tr_status CHECK (status IN ('pending','partial','paid','overdue'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Starter chart of accounts for every existing company (doc 5.2 template).
-- Codes are stable; new companies get the same set at registration in Go.
INSERT INTO accounts (public_id, company_id, code, name, account_type, normal_balance, is_control_account, control_type, allow_manual_posting, requires_project, report_group)
SELECT UUID_TO_BIN(UUID()), c.id, t.code, t.name, t.account_type, t.normal_balance, t.is_control, t.control_type, t.allow_manual, t.req_project, t.report_group
FROM companies c
JOIN (
  SELECT '1000' code, 'Bank - Main' name, 'asset' account_type, 'debit' normal_balance, 1 is_control, 'bank' control_type, 0 allow_manual, 0 req_project, 'balance_sheet' report_group
  UNION ALL SELECT '1010','Petty Cash','asset','debit',1,'cash',0,0,'balance_sheet'
  UNION ALL SELECT '1100','Accounts Receivable - Clients','asset','debit',1,'client',0,1,'balance_sheet'
  UNION ALL SELECT '1200','Retention Receivable','asset','debit',1,'client',0,1,'balance_sheet'
  UNION ALL SELECT '1300','WHT Receivable','asset','debit',0,NULL,0,0,'balance_sheet'
  UNION ALL SELECT '1400','Stock on Hand','asset','debit',0,NULL,0,0,'balance_sheet'
  UNION ALL SELECT '1500','Work in Progress','asset','debit',0,NULL,0,1,'balance_sheet'
  UNION ALL SELECT '1600','Fixed Assets','asset','debit',0,NULL,0,0,'balance_sheet'
  UNION ALL SELECT '1610','Accumulated Depreciation','asset','credit',0,NULL,0,0,'balance_sheet'
  UNION ALL SELECT '2000','Accounts Payable - Suppliers','liability','credit',1,'supplier',0,0,'balance_sheet'
  UNION ALL SELECT '2100','VAT Payable','liability','credit',1,'tax',0,0,'balance_sheet'
  UNION ALL SELECT '2110','WHT Payable','liability','credit',1,'tax',0,0,'balance_sheet'
  UNION ALL SELECT '2120','PAYE Payable','liability','credit',1,'tax',0,0,'balance_sheet'
  UNION ALL SELECT '2130','Pension Payable','liability','credit',1,'tax',0,0,'balance_sheet'
  UNION ALL SELECT '2200','Retention Payable - Subcontractors','liability','credit',1,'subcontractor',0,0,'balance_sheet'
  UNION ALL SELECT '2300','Accrued Expenses','liability','credit',0,NULL,0,0,'balance_sheet'
  UNION ALL SELECT '3000','Share Capital','equity','credit',0,NULL,0,0,'balance_sheet'
  UNION ALL SELECT '3100','Retained Earnings','equity','credit',0,NULL,0,0,'balance_sheet'
  UNION ALL SELECT '4000','Contract Revenue','income','credit',0,NULL,0,1,'profit_loss'
  UNION ALL SELECT '4100','Variations Revenue','income','credit',0,NULL,0,1,'profit_loss'
  UNION ALL SELECT '4900','Other Income','income','credit',0,NULL,0,0,'profit_loss'
  UNION ALL SELECT '5000','Cost of Materials','cost_of_sales','debit',0,NULL,0,1,'profit_loss'
  UNION ALL SELECT '5100','Subcontractor Costs','cost_of_sales','debit',0,NULL,0,1,'profit_loss'
  UNION ALL SELECT '5200','Plant and Equipment Costs','cost_of_sales','debit',0,NULL,0,1,'profit_loss'
  UNION ALL SELECT '6000','Site Labour Costs','expense','debit',0,NULL,0,1,'profit_loss'
  UNION ALL SELECT '6100','Site Overheads','expense','debit',0,NULL,0,1,'profit_loss'
  UNION ALL SELECT '6200','Head Office Overheads','expense','debit',0,NULL,0,0,'profit_loss'
  UNION ALL SELECT '6300','Depreciation','expense','debit',0,NULL,0,0,'profit_loss'
  UNION ALL SELECT '6900','Other Expenses','expense','debit',0,NULL,0,0,'profit_loss'
) t
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.company_id = c.id AND a.code = t.code);

-- +goose Down
DROP TABLE IF EXISTS tax_remittances;
DROP TABLE IF EXISTS payroll_cost_allocations;
DROP TABLE IF EXISTS retention_ledger;
DROP TABLE IF EXISTS receipt_allocations;
DROP TABLE IF EXISTS client_receipts;
DROP TABLE IF EXISTS client_credit_notes;
DROP TABLE IF EXISTS client_invoices;
DROP TABLE IF EXISTS valuation_lines;
DROP TABLE IF EXISTS valuations;
DROP TABLE IF EXISTS client_contracts;
DROP TABLE IF EXISTS wht_deductions;
DROP TABLE IF EXISTS finance_payment_allocations;
DROP TABLE IF EXISTS finance_payments;
DROP TABLE IF EXISTS finance_payment_batches;
DROP TABLE IF EXISTS bank_accounts;
DROP TABLE IF EXISTS posting_events;
DROP TABLE IF EXISTS posting_rules;
DROP TABLE IF EXISTS journal_lines;
DROP TABLE IF EXISTS journal_entries;
DROP TABLE IF EXISTS exchange_rates;
DROP TABLE IF EXISTS currencies;
DROP TABLE IF EXISTS tax_codes;
DROP TABLE IF EXISTS cost_codes;
DROP TABLE IF EXISTS accounting_periods;
DROP TABLE IF EXISTS fiscal_years;
DROP TABLE IF EXISTS accounts;
