-- +goose Up
-- Phase 3, part 8: leave (doc 5.5).
--
-- Three tables that have to be read together.
--
-- leave_types is the company's catalogue. pay_percent is what a day of that leave is
-- worth (100, 50 or 0) and is the reason SICK_FULL and SICK_HALF are separate types
-- rather than a flag on a request: the payroll engine pays a day of leave by looking at
-- its type, so the rate has to live on the type.
--
-- leave_ledger is the balance. It is append-only, and a balance is always
-- SUM(days) over the ledger - never a column that something updates. Accruals, taken
-- days, carry-over, expiry, payout on termination and a manual correction are all the
-- same kind of row, so the history explains itself and a correction is visible instead
-- of having overwritten the number it fixed. The API never issues UPDATE or DELETE on
-- this table.
--
-- leave_requests is the workflow. Its days column is the computed working-day count
-- with rest days and public holidays removed, which is why it is stored rather than
-- derived at read time: it has to match the ledger entry that the approval writes.

CREATE TABLE leave_types (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  code VARCHAR(30) NOT NULL,
  name VARCHAR(100) NOT NULL,
  is_paid TINYINT(1) NOT NULL DEFAULT 1,
  pay_percent DECIMAL(5,2) NOT NULL DEFAULT 100.00,
  annual_entitlement_days DECIMAL(6,2) NULL,
  entitlement_rule VARCHAR(20) NOT NULL DEFAULT 'fixed',
  accrual VARCHAR(10) NOT NULL DEFAULT 'annual',
  min_service_months INT UNSIGNED NULL,
  carry_over_max_days DECIMAL(6,2) NULL,
  count_weekends TINYINT(1) NOT NULL DEFAULT 0,
  requires_document TINYINT(1) NOT NULL DEFAULT 0,
  document_after_days INT UNSIGNED NULL,
  gender_restriction VARCHAR(10) NULL,
  is_statutory TINYINT(1) NOT NULL DEFAULT 0,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  sort_order INT NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_lt_public_id (public_id),
  UNIQUE KEY uq_lt_company_id (company_id, id),
  UNIQUE KEY uq_lt_company_code (company_id, code),
  KEY ix_lt_company (company_id, is_active),
  CONSTRAINT fk_lt_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_lt_pay CHECK (is_paid = 0 OR pay_percent > 0),
  CONSTRAINT chk_lt_pay_percent CHECK (pay_percent >= 0 AND pay_percent <= 100),
  CONSTRAINT chk_lt_rule CHECK (entitlement_rule IN ('fixed','by_work_week','none')),
  CONSTRAINT chk_lt_accrual CHECK (accrual IN ('annual','monthly','none')),
  CONSTRAINT chk_lt_gender CHECK (gender_restriction IS NULL OR gender_restriction IN ('male','female')),
  CONSTRAINT chk_lt_entitlement CHECK (annual_entitlement_days IS NULL OR annual_entitlement_days >= 0),
  CONSTRAINT chk_lt_carryover CHECK (carry_over_max_days IS NULL OR carry_over_max_days >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- An unpaid request still occupies the calendar, so is_paid lives on the type and not
-- on the request: one person's unpaid leave is another's absence, decided the same way.
CREATE TABLE leave_requests (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  leave_type_id BIGINT UNSIGNED NOT NULL,
  start_date DATE NOT NULL,
  end_date DATE NOT NULL,
  start_half TINYINT(1) NOT NULL DEFAULT 0,
  end_half TINYINT(1) NOT NULL DEFAULT 0,
  days DECIMAL(6,2) NOT NULL,
  reason VARCHAR(500) NULL,
  document_id BINARY(16) NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'pending',
  requested_by_user_id BIGINT UNSIGNED NULL,
  approver_user_id BIGINT UNSIGNED NULL,
  decided_at DATETIME(6) NULL,
  decision_note VARCHAR(500) NULL,
  cancels_request_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_lrq_public_id (public_id),
  UNIQUE KEY uq_lrq_company_id (company_id, id),
  KEY ix_lrq_employee (company_id, employee_id, status),
  KEY ix_lrq_inbox (company_id, status, start_date),
  KEY ix_lrq_dates (company_id, start_date, end_date),
  CONSTRAINT fk_lrq_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_lrq_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_lrq_type FOREIGN KEY (company_id, leave_type_id) REFERENCES leave_types (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_lrq_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_lrq_approver FOREIGN KEY (approver_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_lrq_cancels FOREIGN KEY (company_id, cancels_request_id) REFERENCES leave_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_lrq_status CHECK (status IN ('pending','approved','rejected','cancelled','taken')),
  CONSTRAINT chk_lrq_dates CHECK (end_date >= start_date),
  CONSTRAINT chk_lrq_days CHECK (days > 0 AND days <= (DATEDIFF(end_date, start_date) + 1)),
  -- A decision always names who made it and when, and nobody approves their own
  -- request (doc 16 rule 4, same separation as pay changes).
  CONSTRAINT chk_lrq_decision CHECK (status = 'pending'
    OR (approver_user_id IS NOT NULL AND decided_at IS NOT NULL)),
  CONSTRAINT chk_lrq_not_self CHECK (approver_user_id IS NULL OR requested_by_user_id IS NULL
    OR approver_user_id <> requested_by_user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- days is signed: positive rows add entitlement (accrual, carry-over, a correction
-- upward) and negative rows remove it (taken, expiry, a correction downward). A payout
-- on termination is its own entry type so cleared leave on an active balance does not
-- look like leave that was taken. leave_request_id ties a 'taken' row to the approval
-- that caused it, which is how a double-booked period is caught on read.
CREATE TABLE leave_ledger (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  leave_type_id BIGINT UNSIGNED NOT NULL,
  leave_year INT UNSIGNED NOT NULL,
  entry_date DATE NOT NULL,
  entry_type VARCHAR(15) NOT NULL,
  days DECIMAL(6,2) NOT NULL,
  leave_request_id BIGINT UNSIGNED NULL,
  note VARCHAR(255) NULL,
  created_by_user_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_lldg_public_id (public_id),
  UNIQUE KEY uq_lldg_company_id (company_id, id),
  KEY ix_lldg_balance (company_id, employee_id, leave_type_id, leave_year),
  KEY ix_lldg_year (company_id, leave_year),
  KEY ix_lldg_request (company_id, leave_request_id),
  CONSTRAINT fk_lldg_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_lldg_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_lldg_type FOREIGN KEY (company_id, leave_type_id) REFERENCES leave_types (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_lldg_request FOREIGN KEY (company_id, leave_request_id) REFERENCES leave_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_lldg_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_lldg_type CHECK (entry_type IN
    ('accrual','taken','adjustment','carry_over','expiry','payout')),
  -- The sign is part of the entry type's meaning, not a free choice: an accrual can
  -- only add, a taken day / expiry / payout can only remove, and a correction may go
  -- either way. Getting this backwards is how a balance quietly starts lying.
  CONSTRAINT chk_lldg_sign CHECK (
    (entry_type IN ('accrual','carry_over') AND days > 0)
    OR (entry_type IN ('taken','expiry','payout') AND days < 0)
    OR (entry_type = 'adjustment')),
  -- Every 'taken' row must point at the request that caused it, and only a taken day
  -- or a manual correction may carry that link at all.
  CONSTRAINT chk_lldg_request_link CHECK (
    (entry_type = 'taken' AND leave_request_id IS NOT NULL)
    OR (entry_type <> 'taken' AND (leave_request_id IS NULL OR entry_type = 'adjustment')))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE leave_ledger;
DROP TABLE leave_requests;
DROP TABLE leave_types;
