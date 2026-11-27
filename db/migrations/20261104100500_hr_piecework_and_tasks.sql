-- +goose Up
-- Phase 3, part 5: piecework and task output (doc 5.4).
--
-- This is where the two hardest pay bases get their money. A monthly-salaried person's
-- pay comes from a rate times a period; a piece-rate or task-based person's pay comes
-- from work that somebody measured and approved. So the rows here, not a pay setup,
-- are the earnings source for those employees, and the payroll engine reads them only
-- through the link that gets written when a run pays them.
--
-- rate is a snapshot copied off piece_rate_items.default_rate at entry time. If the
-- company re-rates an item next month, the work already paid for must not silently
-- change value, so the entry keeps the rate it was priced at and only new entries pick
-- up the new default.

CREATE TABLE piece_rate_items (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  code VARCHAR(30) NOT NULL,
  name VARCHAR(150) NOT NULL,
  unit VARCHAR(20) NOT NULL,
  default_rate DECIMAL(18,2) NOT NULL,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_prit_public_id (public_id),
  UNIQUE KEY uq_prit_company_id (company_id, id),
  UNIQUE KEY uq_prit_company_code (company_id, code),
  KEY ix_prit_company (company_id, is_active),
  CONSTRAINT fk_prit_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_prit_unit CHECK (unit IN ('m2','m3','m','no','kg','tonne','brick','block','panel','linear_m','day')),
  CONSTRAINT chk_prit_rate CHECK (default_rate >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- One measured day of work for one person. status moves draft -> approved -> paid;
-- rejected stays for the audit trail. payroll_run_item_id is the "paid exactly once"
-- guard from doc 16 rule 6, and its foreign key is added in the payroll migration
-- because that table does not exist yet.
CREATE TABLE piecework_entries (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  item_id BIGINT UNSIGNED NOT NULL,
  work_date DATE NOT NULL,
  quantity DECIMAL(14,3) NOT NULL,
  rate DECIMAL(18,2) NOT NULL,
  amount DECIMAL(18,2) NOT NULL,
  project_id BIGINT UNSIGNED NULL,
  site_name VARCHAR(150) NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'draft',
  recorded_by_user_id BIGINT UNSIGNED NOT NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  approved_at DATETIME(6) NULL,
  payroll_run_item_id BIGINT UNSIGNED NULL,
  notes VARCHAR(255) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pw_public_id (public_id),
  UNIQUE KEY uq_pw_company_id (company_id, id),
  KEY ix_pw_employee_date (company_id, employee_id, work_date),
  KEY ix_pw_status (company_id, status, work_date),
  KEY ix_pw_project (company_id, project_id),
  CONSTRAINT fk_pw_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pw_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pw_item FOREIGN KEY (company_id, item_id) REFERENCES piece_rate_items (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pw_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_pw_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_pw_status CHECK (status IN ('draft','approved','rejected','paid')),
  CONSTRAINT chk_pw_quantity CHECK (quantity > 0),
  CONSTRAINT chk_pw_rate CHECK (rate >= 0),
  -- amount is derived, never typed: the columns stay consistent or the insert fails.
  CONSTRAINT chk_pw_amount CHECK (ABS(amount - (quantity * rate)) <= 0.01),
  -- An approved entry always names who approved it and when.
  CONSTRAINT chk_pw_approval CHECK (status = 'draft' OR status = 'rejected'
    OR (approved_by_user_id IS NOT NULL AND approved_at IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- A task agreement is a lump sum for a defined job ("build this boundary wall for
-- 850,000"), paid out in milestones through task_payments. total_amount lives here and
-- the sum of payments against it is checked in the service, because a CHECK constraint
-- cannot add up other rows.
CREATE TABLE task_agreements (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  title VARCHAR(200) NOT NULL,
  description TEXT NULL,
  total_amount DECIMAL(18,2) NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'MWK',
  start_date DATE NOT NULL,
  end_date DATE NULL,
  project_id BIGINT UNSIGNED NULL,
  site_name VARCHAR(150) NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'draft',
  document_id BINARY(16) NULL,
  created_by_user_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ta_public_id (public_id),
  UNIQUE KEY uq_ta_company_id (company_id, id),
  KEY ix_ta_employee (company_id, employee_id, status),
  KEY ix_ta_company_status (company_id, status, end_date),
  CONSTRAINT fk_ta_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ta_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ta_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_ta_status CHECK (status IN ('draft','active','completed','cancelled')),
  CONSTRAINT chk_ta_amount CHECK (total_amount > 0),
  CONSTRAINT chk_ta_dates CHECK (end_date IS NULL OR end_date >= start_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE task_payments (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  task_agreement_id BIGINT UNSIGNED NOT NULL,
  description VARCHAR(255) NOT NULL,
  amount DECIMAL(18,2) NOT NULL,
  due_date DATE NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'pending',
  approved_by_user_id BIGINT UNSIGNED NULL,
  approved_at DATETIME(6) NULL,
  payroll_run_item_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_tp_public_id (public_id),
  UNIQUE KEY uq_tp_company_id (company_id, id),
  KEY ix_tp_agreement (company_id, task_agreement_id, status),
  CONSTRAINT fk_tp_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_tp_agreement FOREIGN KEY (company_id, task_agreement_id) REFERENCES task_agreements (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_tp_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_tp_status CHECK (status IN ('pending','approved','rejected','paid')),
  CONSTRAINT chk_tp_amount CHECK (amount > 0),
  CONSTRAINT chk_tp_approval CHECK (status IN ('pending','rejected')
    OR (approved_by_user_id IS NOT NULL AND approved_at IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE task_payments;
DROP TABLE task_agreements;
DROP TABLE piecework_entries;
DROP TABLE piece_rate_items;
