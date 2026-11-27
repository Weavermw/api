-- +goose Up
-- Phase 3, part 6: staff loans and advances (doc 5.4).
--
-- A loan is recovered through payroll, so the three numbers that must never drift are
-- stored here rather than derived on the fly: principal (what was given),
-- installment_amount (what each run takes) and balance (what is still owed). The engine
-- reads balance, never recomputes it from the schedule, because repayments can also be
-- made in cash or through an adjustment.
--
-- kind distinguishes a loan repaid over many periods from an advance recovered in one
-- or two runs. The API refuses a repayment larger than the outstanding balance (doc 16
-- rule 7); a CHECK constraint cannot see loan_repayments, so that stays service-side.

CREATE TABLE employee_loans (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  kind VARCHAR(12) NOT NULL,
  reference VARCHAR(60) NULL,
  principal DECIMAL(18,2) NOT NULL,
  installment_amount DECIMAL(18,2) NOT NULL,
  balance DECIMAL(18,2) NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'MWK',
  start_period VARCHAR(10) NOT NULL,
  first_deduction_period VARCHAR(10) NULL,
  settled_on DATE NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'pending',
  requested_by_user_id BIGINT UNSIGNED NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  approved_at DATETIME(6) NULL,
  notes VARCHAR(500) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_loan_public_id (public_id),
  UNIQUE KEY uq_loan_company_id (company_id, id),
  KEY ix_loan_employee (company_id, employee_id, status),
  KEY ix_loan_status (company_id, status),
  CONSTRAINT fk_loan_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_loan_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_loan_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_loan_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_loan_kind CHECK (kind IN ('loan','advance')),
  CONSTRAINT chk_loan_status CHECK (status IN ('pending','active','settled','cancelled','overdue')),
  CONSTRAINT chk_loan_principal CHECK (principal > 0),
  CONSTRAINT chk_loan_installment CHECK (installment_amount > 0 AND installment_amount <= principal),
  CONSTRAINT chk_loan_balance CHECK (balance >= 0 AND balance <= principal),
  -- Separation of duties: an approval always names an approver.
  CONSTRAINT chk_loan_approval CHECK (status = 'pending' OR status = 'cancelled'
    OR (approved_by_user_id IS NOT NULL AND approved_at IS NOT NULL)),
  CONSTRAINT chk_loan_settled CHECK (status <> 'settled' OR balance = 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Every recovery, however it was made. method = 'payroll' rows carry the run item that
-- took the money, which is what lets a payslip, a loan statement and the run total
-- agree with each other. The foreign key to payroll_run_items is added in the payroll
-- migration.
CREATE TABLE loan_repayments (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  loan_id BIGINT UNSIGNED NOT NULL,
  payroll_run_item_id BIGINT UNSIGNED NULL,
  period VARCHAR(10) NULL,
  amount DECIMAL(18,2) NOT NULL,
  paid_on DATE NOT NULL,
  method VARCHAR(12) NOT NULL DEFAULT 'payroll',
  reference VARCHAR(100) NULL,
  recorded_by_user_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_lr_public_id (public_id),
  KEY ix_lr_loan (company_id, loan_id, paid_on),
  KEY ix_lr_run_item (company_id, payroll_run_item_id),
  CONSTRAINT fk_lr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_lr_loan FOREIGN KEY (company_id, loan_id) REFERENCES employee_loans (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_lr_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_lr_method CHECK (method IN ('payroll','cash','adjustment')),
  CONSTRAINT chk_lr_amount CHECK (amount > 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE loan_repayments;
DROP TABLE employee_loans;
