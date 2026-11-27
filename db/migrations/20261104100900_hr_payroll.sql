-- +goose Up
-- Phase 3, part 9: payroll (doc 5.6).
--
-- A run is the unit of money leaving the company, and its lifecycle is the reason the
-- totals are stored instead of always being summed from items: once a run is approved
-- it is immutable (doc 16 rule 5), so the numbers on the run row are the record of what
-- was approved, even if the underlying attendance or piecework rows are later corrected
-- for a different period.
--
-- tax_month is the calendar month PAYE is computed against, and it is a column rather
-- than something derived from period_start because a weekly run spans two months. The
-- engine groups a month-to-date PAYE catch-up by this value (doc 8.3), so two runs in
-- the same month must agree on it.
--
-- Every money column is DECIMAL(18,2) and the engine does the arithmetic in decimal
-- with half-up rounding (doc 16 rule 14). Float does not appear anywhere in this file.

CREATE TABLE payroll_runs (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  run_number VARCHAR(40) NOT NULL,
  pay_group_id BIGINT UNSIGNED NOT NULL,
  run_type VARCHAR(20) NOT NULL DEFAULT 'regular',
  period_start DATE NOT NULL,
  period_end DATE NOT NULL,
  pay_date DATE NOT NULL,
  tax_month CHAR(7) NOT NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'draft',
  tax_table_id BIGINT UNSIGNED NULL,
  employee_count INT UNSIGNED NOT NULL DEFAULT 0,
  total_gross DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_taxable DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_pensionable DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_deductions DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_net DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_paye DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_pension DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_employer_cost DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  warnings JSON NULL,
  calculated_at DATETIME(6) NULL,
  calculated_by_user_id BIGINT UNSIGNED NULL,
  approved_at DATETIME(6) NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  paid_at DATETIME(6) NULL,
  locked_at DATETIME(6) NULL,
  cancelled_at DATETIME(6) NULL,
  notes VARCHAR(500) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pr_public_id (public_id),
  UNIQUE KEY uq_pr_company_id (company_id, id),
  UNIQUE KEY uq_pr_company_number (company_id, run_number),
  KEY ix_pr_status (company_id, status, pay_date),
  KEY ix_pr_group (company_id, pay_group_id, period_end),
  KEY ix_pr_tax_month (company_id, tax_month),
  CONSTRAINT fk_pr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pr_group FOREIGN KEY (company_id, pay_group_id) REFERENCES pay_groups (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pr_tax_table FOREIGN KEY (tax_table_id) REFERENCES tax_tables (id) ON DELETE SET NULL,
  CONSTRAINT fk_pr_calculator FOREIGN KEY (calculated_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_pr_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_pr_run_type CHECK (run_type IN ('regular','off_cycle','final_settlement','bonus')),
  CONSTRAINT chk_pr_status CHECK (status IN ('draft','calculated','approved','paid','closed','cancelled')),
  CONSTRAINT chk_pr_tax_month CHECK (tax_month REGEXP '^[0-9]{4}-(0[1-9]|1[0-2])$'),
  CONSTRAINT chk_pr_period CHECK (period_end >= period_start),
  CONSTRAINT chk_pr_totals CHECK (total_gross >= 0 AND total_deductions >= 0 AND total_net >= 0
    AND total_employer_cost >= 0),
  -- The stored total must be the arithmetic, or a review screen and a bank file will
  -- disagree about what the company owes.
  CONSTRAINT chk_pr_net CHECK (ABS(total_net - (total_gross - total_deductions)) <= 0.01),
  -- Nobody may calculate a run and then approve their own work (doc 16 rule 4). The
  -- owner exception is applied in the service, which is the only place that knows roles.
  CONSTRAINT chk_pr_not_self_approved CHECK (approved_by_user_id IS NULL
    OR calculated_by_user_id IS NULL OR approved_by_user_id <> calculated_by_user_id),
  CONSTRAINT chk_pr_lifecycle CHECK (
    (status = 'draft' AND calculated_at IS NULL AND approved_at IS NULL)
    OR (status = 'calculated' AND calculated_at IS NOT NULL AND approved_at IS NULL)
    OR (status IN ('approved','paid','closed') AND calculated_at IS NOT NULL
        AND approved_at IS NOT NULL AND approved_by_user_id IS NOT NULL)
    OR (status = 'cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- One row per employee per run, and the row a payslip is printed from. pay_basis and
-- base_rate are snapshots copied off the pay setup at calculation time: if a rate
-- changes tomorrow, the payslip issued today must still show the rate it was computed
-- with. calc_details holds the inputs the engine used (days, hours, bands, warnings) so
-- a disputed figure can be reconstructed without recalculating anything.
CREATE TABLE payroll_run_items (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  run_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  pay_setup_id BIGINT UNSIGNED NOT NULL,
  contract_id BIGINT UNSIGNED NULL,
  pay_basis VARCHAR(20) NOT NULL,
  pay_frequency VARCHAR(12) NOT NULL,
  base_rate DECIMAL(18,2) NULL,
  days_worked DECIMAL(6,2) NOT NULL DEFAULT 0.00,
  days_paid DECIMAL(6,2) NOT NULL DEFAULT 0.00,
  hours_worked DECIMAL(7,2) NOT NULL DEFAULT 0.00,
  hours_paid DECIMAL(7,2) NOT NULL DEFAULT 0.00,
  overtime_hours DECIMAL(7,2) NOT NULL DEFAULT 0.00,
  gross_pay DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  taxable_pay DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  pensionable_pay DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  paye DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  employee_pension DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  other_deductions DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  net_pay DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  employer_pension DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  employer_other_cost DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  total_employer_cost DECIMAL(18,2) NOT NULL DEFAULT 0.00,
  payment_status VARCHAR(12) NOT NULL DEFAULT 'pending',
  payment_reference VARCHAR(100) NULL,
  paid_at DATETIME(6) NULL,
  hold_reason VARCHAR(255) NULL,
  calc_details JSON NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pri_public_id (public_id),
  UNIQUE KEY uq_pri_company_id (company_id, id),
  UNIQUE KEY uq_pri_run_emp (company_id, run_id, employee_id),
  KEY ix_pri_run (company_id, run_id),
  KEY ix_pri_employee (company_id, employee_id),
  KEY ix_pri_payment (company_id, payment_status),
  CONSTRAINT fk_pri_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pri_run FOREIGN KEY (company_id, run_id) REFERENCES payroll_runs (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pri_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pri_setup FOREIGN KEY (company_id, pay_setup_id) REFERENCES employee_pay_setups (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_pri_contract FOREIGN KEY (company_id, contract_id) REFERENCES employment_contracts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_pri_basis CHECK (pay_basis IN ('monthly_salary','daily_wage','hourly','piece_rate','task_based')),
  CONSTRAINT chk_pri_freq CHECK (pay_frequency IN ('monthly','fortnightly','weekly','per_task')),
  CONSTRAINT chk_pri_pay CHECK (payment_status IN ('pending','paid','failed','held')),
  -- Doc 16 rule 7: a negative net pay is a bug, not a business case.
  CONSTRAINT chk_pri_net CHECK (net_pay >= 0),
  CONSTRAINT chk_pri_gross CHECK (gross_pay >= 0 AND taxable_pay >= 0 AND pensionable_pay >= 0
    AND paye >= 0 AND employee_pension >= 0 AND other_deductions >= 0),
  CONSTRAINT chk_pri_net_math CHECK (
    ABS(net_pay - (gross_pay - paye - employee_pension - other_deductions)) <= 0.01),
  CONSTRAINT chk_pri_cost CHECK (
    ABS(total_employer_cost - (gross_pay + employer_pension + employer_other_cost)) <= 0.01)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The breakdown behind the four totals on the item. Every kwacha on a payslip line has
-- to be traceable to something, and this is that something: basic pay, the overtime
-- claim that was approved, the piecework entries for the period, the loan instalment,
-- the PAYE band. source_ref_id points back at the row that produced the amount and is
-- deliberately untyped (an attendance batch, a piecework entry, a loan, an adjustment),
-- so it is indexed rather than constrained.
CREATE TABLE payroll_item_lines (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  run_item_id BIGINT UNSIGNED NOT NULL,
  pay_component_id BIGINT UNSIGNED NULL,
  line_type VARCHAR(15) NOT NULL,
  code VARCHAR(30) NOT NULL,
  description VARCHAR(200) NOT NULL,
  quantity DECIMAL(14,3) NULL,
  rate DECIMAL(18,2) NULL,
  amount DECIMAL(18,2) NOT NULL,
  is_taxable TINYINT(1) NOT NULL DEFAULT 0,
  is_pensionable TINYINT(1) NOT NULL DEFAULT 0,
  source VARCHAR(20) NOT NULL,
  source_ref_id BIGINT UNSIGNED NULL,
  sort_order INT NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pil_public_id (public_id),
  KEY ix_pil_item (company_id, run_item_id, line_type),
  KEY ix_pil_component (company_id, pay_component_id),
  KEY ix_pil_source (company_id, source, source_ref_id),
  CONSTRAINT fk_pil_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pil_item FOREIGN KEY (company_id, run_item_id) REFERENCES payroll_run_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pil_component FOREIGN KEY (company_id, pay_component_id) REFERENCES pay_components (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_pil_type CHECK (line_type IN ('earning','deduction','employer_cost','statutory')),
  CONSTRAINT chk_pil_source CHECK (source IN
    ('basic','attendance','overtime','piecework','task','leave','allowance','loan','statutory','adjustment','bonus')),
  CONSTRAINT chk_pil_amount CHECK (amount >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- A one-off earning or deduction waiting for the next run. Rows are never edited in
-- place once applied; status moves pending -> applied and the run item that consumed it
-- is recorded, so a correction is a new row and the trail stays intact.
CREATE TABLE payroll_adjustments (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  pay_component_id BIGINT UNSIGNED NOT NULL,
  amount DECIMAL(18,2) NOT NULL,
  currency CHAR(3) NOT NULL DEFAULT 'MWK',
  reason VARCHAR(255) NOT NULL,
  applies_to_run_id BIGINT UNSIGNED NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'pending',
  applied_run_item_id BIGINT UNSIGNED NULL,
  applied_at DATETIME(6) NULL,
  requested_by_user_id BIGINT UNSIGNED NOT NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  approved_at DATETIME(6) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_adj_public_id (public_id),
  UNIQUE KEY uq_adj_company_id (company_id, id),
  KEY ix_adj_pending (company_id, status, employee_id),
  KEY ix_adj_employee (company_id, employee_id),
  CONSTRAINT fk_adj_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_adj_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_adj_component FOREIGN KEY (company_id, pay_component_id) REFERENCES pay_components (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_adj_run FOREIGN KEY (company_id, applies_to_run_id) REFERENCES payroll_runs (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_adj_item FOREIGN KEY (company_id, applied_run_item_id) REFERENCES payroll_run_items (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_adj_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_adj_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_adj_status CHECK (status IN ('pending','approved','applied','cancelled')),
  CONSTRAINT chk_adj_amount CHECK (amount <> 0),
  CONSTRAINT chk_adj_approval CHECK (status = 'pending' OR status = 'cancelled'
    OR (approved_by_user_id IS NOT NULL AND approved_at IS NOT NULL)),
  CONSTRAINT chk_adj_not_self_approved CHECK (approved_by_user_id IS NULL
    OR approved_by_user_id <> requested_by_user_id),
  CONSTRAINT chk_adj_applied CHECK (status <> 'applied' OR (applied_run_item_id IS NOT NULL AND applied_at IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The keys that could not be expressed at creation time because the target table did
-- not exist yet. Each of these columns was created as a plain BIGINT UNSIGNED.
ALTER TABLE employment_contracts
  ADD CONSTRAINT fk_contract_final_run FOREIGN KEY (company_id, final_pay_run_id)
    REFERENCES payroll_runs (company_id, id) ON DELETE RESTRICT;

ALTER TABLE attendance_records
  ADD CONSTRAINT fk_att_locked_run FOREIGN KEY (company_id, locked_run_id)
    REFERENCES payroll_runs (company_id, id) ON DELETE RESTRICT;

ALTER TABLE piecework_entries
  ADD CONSTRAINT fk_pw_run_item FOREIGN KEY (company_id, payroll_run_item_id)
    REFERENCES payroll_run_items (company_id, id) ON DELETE RESTRICT;

ALTER TABLE task_payments
  ADD CONSTRAINT fk_tp_run_item FOREIGN KEY (company_id, payroll_run_item_id)
    REFERENCES payroll_run_items (company_id, id) ON DELETE RESTRICT;

ALTER TABLE loan_repayments
  ADD CONSTRAINT fk_lr_run_item FOREIGN KEY (company_id, payroll_run_item_id)
    REFERENCES payroll_run_items (company_id, id) ON DELETE RESTRICT;

-- +goose Down
ALTER TABLE loan_repayments DROP FOREIGN KEY fk_lr_run_item;
ALTER TABLE task_payments DROP FOREIGN KEY fk_tp_run_item;
ALTER TABLE piecework_entries DROP FOREIGN KEY fk_pw_run_item;
ALTER TABLE attendance_records DROP FOREIGN KEY fk_att_locked_run;
ALTER TABLE employment_contracts DROP FOREIGN KEY fk_contract_final_run;
DROP TABLE payroll_adjustments;
DROP TABLE payroll_item_lines;
DROP TABLE payroll_run_items;
DROP TABLE payroll_runs;
