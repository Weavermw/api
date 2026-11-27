-- +goose Up
-- Phase 3, part 10: getting the money out and the statutory part of it in (doc 5.6).
--
-- A payment batch is one instruction file for one channel. The file itself is stored
-- through the Phase 2 storage layer, so file_id is a public_id and not a foreign key -
-- that is the same convention the rest of the codebase uses for Phase 2 objects, and it
-- keeps the download permission check in one place (hr.payroll.pay) instead of two.
--
-- statutory_remittances is the tracker for what the company owes MRA, the pension fund
-- and TEVET. period is a string ('2026-11', or a year for TEVET annual) rather than a
-- DATE because the three bodies do not use the same period granularity. There is no
-- unique key across (kind, period) because a company can remit to several pension funds
-- in the same month; the service prevents a duplicate for the single-fund case, which is
-- what the one funded plan actually is.

CREATE TABLE payment_batches (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  run_id BIGINT UNSIGNED NOT NULL,
  batch_number VARCHAR(40) NOT NULL,
  method VARCHAR(20) NOT NULL,
  total_amount DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  item_count INT UNSIGNED NOT NULL DEFAULT 0,
  file_id BINARY(16) NULL,
  file_name VARCHAR(255) NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'draft',
  exported_by_user_id BIGINT UNSIGNED NULL,
  exported_at DATETIME(6) NULL,
  confirmed_at DATETIME(6) NULL,
  confirmed_by_user_id BIGINT UNSIGNED NULL,
  notes VARCHAR(500) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pb_public_id (public_id),
  UNIQUE KEY uq_pb_company_id (company_id, id),
  UNIQUE KEY uq_pb_company_number (company_id, batch_number),
  KEY ix_pb_run (company_id, run_id),
  KEY ix_pb_status (company_id, status),
  CONSTRAINT fk_pb_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pb_run FOREIGN KEY (company_id, run_id) REFERENCES payroll_runs (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pb_exporter FOREIGN KEY (exported_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_pb_confirmer FOREIGN KEY (confirmed_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_pb_method CHECK (method IN ('bank','airtel_money','tnm_mpamba','cash')),
  CONSTRAINT chk_pb_status CHECK (status IN ('draft','exported','confirmed','cancelled')),
  CONSTRAINT chk_pb_amount CHECK (total_amount >= 0),
  -- An exported batch must say who exported it and where the file went; a confirmed
  -- batch must say when, because "we paid it" needs a date the auditor can test.
  CONSTRAINT chk_pb_exported CHECK (status = 'draft'
    OR (exported_by_user_id IS NOT NULL AND exported_at IS NOT NULL)),
  CONSTRAINT chk_pb_confirmed CHECK (status <> 'confirmed' OR confirmed_at IS NOT NULL)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Every amount in a run that did not go to an employee goes here. The run link is kept
-- so a schedule can be reconciled against the payroll that generated it, and the
-- document is the proof of payment filed in Phase 2.
CREATE TABLE statutory_remittances (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  kind VARCHAR(15) NOT NULL,
  period VARCHAR(10) NOT NULL,
  description VARCHAR(200) NULL,
  amount_due DECIMAL(18,2) NOT NULL,
  amount_paid DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  due_date DATE NOT NULL,
  paid_on DATE NULL,
  reference VARCHAR(100) NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'pending',
  run_id BIGINT UNSIGNED NULL,
  pension_fund_id BIGINT UNSIGNED NULL,
  document_id BINARY(16) NULL,
  recorded_by_user_id BIGINT UNSIGNED NULL,
  notes VARCHAR(500) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_srmt_public_id (public_id),
  UNIQUE KEY uq_srmt_company_id (company_id, id),
  KEY ix_srmt_due (company_id, status, due_date),
  KEY ix_srmt_period (company_id, kind, period),
  KEY ix_srmt_run (company_id, run_id),
  CONSTRAINT fk_srmt_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_srmt_run FOREIGN KEY (company_id, run_id) REFERENCES payroll_runs (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_srmt_fund FOREIGN KEY (company_id, pension_fund_id) REFERENCES pension_funds (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_srmt_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_srmt_kind CHECK (kind IN ('paye','pension','tevet','wcf','other')),
  CONSTRAINT chk_srmt_status CHECK (status IN ('pending','partial','paid','overdue')),
  CONSTRAINT chk_srmt_amounts CHECK (amount_due >= 0 AND amount_paid >= 0 AND amount_paid <= amount_due),
  -- Pension is the only kind that is owed to a named fund, and when it is recorded it
  -- must name one, because the schedule is produced per fund.
  CONSTRAINT chk_srmt_fund CHECK (kind <> 'pension' OR pension_fund_id IS NOT NULL),
  CONSTRAINT chk_srmt_paid CHECK (status <> 'paid' OR (paid_on IS NOT NULL AND amount_paid = amount_due)),
  CONSTRAINT chk_srmt_period CHECK (period REGEXP '^[0-9]{4}(-([0-9]{2}|W[0-9]{2}))?$')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE statutory_remittances;
DROP TABLE payment_batches;
