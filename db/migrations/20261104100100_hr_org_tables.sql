-- +goose Up
-- Phase 3, part 1: organisation (doc 5.2).
--
-- Every table that another table points at with a composite (company_id, id) foreign
-- key carries UNIQUE (company_id, id). That index is the whole tenant-safety trick:
-- a row in one company physically cannot reference a row in another, because the pair
-- will not match. The earlier Phase 3 migrations left this index out, which is why
-- their composite foreign keys could not be created at all.
--
-- Delete rules for those composite keys, applied consistently through the rest of this
-- set: CASCADE where the child row is meaningless without the parent (an employee's
-- contacts, a run's items), RESTRICT everywhere else. ON DELETE SET NULL is not
-- available on a composite key at all - MySQL rejects the table with error 1830,
-- because setting the key to NULL would have to nullify company_id too. That is not a
-- limitation worth working around: a link that survives by being blanked would quietly
-- detach an employee from a department or a payslip from its contract, which is worse
-- than refusing the delete. Rows that a RESTRICT edge protects are taken out of service
-- with is_active = 0, not deleted, and closing a company is a soft delete.
--
-- The same RESTRICT applies to single-column approver keys (users.id) whenever the
-- column also appears in a CHECK constraint: MySQL rejects that combination with error
-- 3823, because a SET NULL would retroactively change the value the CHECK was written
-- over. Every approver column that a separation-of-duties check reads - who approved a
-- pay change, an attendance day, a leave request, a run - is therefore RESTRICT, and the
-- only thing that can clear it is a deliberate decision recorded as a new row.

CREATE TABLE departments (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  code VARCHAR(20) NOT NULL,
  name VARCHAR(100) NOT NULL,
  head_employee_id BIGINT UNSIGNED NULL,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_dept_public_id (public_id),
  UNIQUE KEY uq_dept_company_id (company_id, id),
  UNIQUE KEY uq_dept_company_code (company_id, code),
  KEY ix_dept_company (company_id, is_active),
  CONSTRAINT fk_dept_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE job_positions (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  department_id BIGINT UNSIGNED NULL,
  code VARCHAR(20) NOT NULL,
  title VARCHAR(100) NOT NULL,
  grade VARCHAR(20) NULL,
  default_pay_basis VARCHAR(20) NULL,
  min_rate DECIMAL(18,2) NULL,
  max_rate DECIMAL(18,2) NULL,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pos_public_id (public_id),
  UNIQUE KEY uq_pos_company_id (company_id, id),
  UNIQUE KEY uq_pos_company_code (company_id, code),
  KEY ix_pos_company (company_id, is_active),
  KEY ix_pos_dept (company_id, department_id),
  CONSTRAINT fk_pos_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pos_dept FOREIGN KEY (company_id, department_id) REFERENCES departments (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_pos_basis CHECK (default_pay_basis IS NULL OR default_pay_basis IN
    ('monthly_salary','daily_wage','hourly','piece_rate','task_based')),
  CONSTRAINT chk_pos_rate_range CHECK (min_rate IS NULL OR max_rate IS NULL OR max_rate >= min_rate)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- A pay group is the calendar a set of employees is paid on. period_anchor says which
-- day the period starts or ends on, and pay_day_offset how many days after the period
-- end the money is actually paid, so a run's due date is derivable instead of guessed.
CREATE TABLE pay_groups (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  code VARCHAR(20) NOT NULL,
  name VARCHAR(100) NOT NULL,
  frequency VARCHAR(20) NOT NULL,
  period_anchor VARCHAR(30) NULL,
  pay_day_offset INT NOT NULL DEFAULT 0,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pg_public_id (public_id),
  UNIQUE KEY uq_pg_company_id (company_id, id),
  UNIQUE KEY uq_pg_company_code (company_id, code),
  KEY ix_pg_company (company_id, is_active),
  CONSTRAINT fk_pg_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_pg_freq CHECK (frequency IN ('monthly','fortnightly','weekly','per_task'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE pension_funds (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  name VARCHAR(120) NOT NULL,
  registration_number VARCHAR(60) NULL,
  contact VARCHAR(255) NULL,
  is_default TINYINT(1) NOT NULL DEFAULT 0,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pf_public_id (public_id),
  UNIQUE KEY uq_pf_company_id (company_id, id),
  KEY ix_pf_company (company_id, is_active),
  CONSTRAINT fk_pf_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The company's HR rules (doc 5.7). The statutory floors are not stored here as
-- truth: hr_settings holds the rate the company has chosen, and the API refuses a
-- value below the effective-dated figure in statutory_rates, so a budget change is a
-- data update rather than a code release.
--
-- hourly_rate_divisor is nullable on purpose. When it is NULL the engine derives it
-- from the contract's standard weekly hours (weekly_hours x 52 / 12), which is what
-- section 8.2 step 3 says; a company that has been given a different divisor by its
-- accountant stores it here and wins.
CREATE TABLE hr_settings (
  company_id BIGINT UNSIGNED NOT NULL,
  employee_number_format VARCHAR(50) NOT NULL DEFAULT 'EMP-{SEQ:4}',
  contract_number_format VARCHAR(50) NOT NULL DEFAULT 'CON-{SEQ:4}',
  payroll_run_number_format VARCHAR(50) NOT NULL DEFAULT 'PR-{YYYY}-{MM}-{SEQ:2}',
  proration_method VARCHAR(20) NOT NULL DEFAULT 'calendar_days',
  hourly_rate_divisor DECIMAL(8,2) NULL,
  employer_pension_rate DECIMAL(5,2) NOT NULL DEFAULT 10.00,
  employee_pension_rate DECIMAL(5,2) NOT NULL DEFAULT 5.00,
  employee_pension_reduces_paye TINYINT(1) NOT NULL DEFAULT 0,
  paye_rounding VARCHAR(20) NOT NULL DEFAULT 'nearest_kwacha',
  overtime_normal_mult DECIMAL(5,2) NOT NULL DEFAULT 1.50,
  overtime_rest_mult DECIMAL(5,2) NOT NULL DEFAULT 2.00,
  overtime_holiday_mult DECIMAL(5,2) NOT NULL DEFAULT 2.00,
  pay_changes_need_approval TINYINT(1) NOT NULL DEFAULT 0,
  enforce_minimum_wage VARCHAR(20) NOT NULL DEFAULT 'warn',
  max_deduction_percent DECIMAL(5,2) NULL,
  leave_year_start_month TINYINT UNSIGNED NOT NULL DEFAULT 1,
  sick_leave_document_after_days INT UNSIGNED NULL,
  tax_month_basis VARCHAR(20) NOT NULL DEFAULT 'pay_date',
  paid_public_holidays_for_casuals TINYINT(1) NOT NULL DEFAULT 0,
  negative_leave_allowed TINYINT(1) NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (company_id),
  CONSTRAINT fk_hs_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_hs_proration CHECK (proration_method IN ('calendar_days','working_days','fixed_26','fixed_30')),
  CONSTRAINT chk_hs_rounding CHECK (paye_rounding IN ('none','nearest_kwacha')),
  CONSTRAINT chk_hs_minwage CHECK (enforce_minimum_wage IN ('warn','block','off')),
  CONSTRAINT chk_hs_taxbasis CHECK (tax_month_basis IN ('pay_date','period_end')),
  CONSTRAINT chk_hs_pension_rates CHECK (employer_pension_rate >= 0 AND employee_pension_rate >= 0),
  CONSTRAINT chk_hs_overtime CHECK (overtime_normal_mult >= 1 AND overtime_rest_mult >= 1 AND overtime_holiday_mult >= 1),
  CONSTRAINT chk_hs_deduction_cap CHECK (max_deduction_percent IS NULL OR (max_deduction_percent > 0 AND max_deduction_percent <= 100))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE hr_settings;
DROP TABLE pension_funds;
DROP TABLE pay_groups;
DROP TABLE job_positions;
DROP TABLE departments;
