-- +goose Up
-- Phase 3, part 4: contracts and pay (doc 5.4).
--
-- Pay is effective-dated rather than overwritten: an employee has exactly one active
-- pay setup at any date, a change closes the previous one the day before, and the old
-- rows stay for audit and for back-dated reporting. The rule that only one setup is
-- active at a time is enforced in the service inside a transaction, because MySQL
-- cannot express "one active row per employee" as a CHECK over other rows.

CREATE TABLE employment_contracts (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  contract_number VARCHAR(30) NOT NULL,
  contract_type VARCHAR(20) NOT NULL,
  position_id BIGINT UNSIGNED NULL,
  department_id BIGINT UNSIGNED NULL,
  start_date DATE NOT NULL,
  end_date DATE NULL,
  probation_end_date DATE NULL,
  work_week_days TINYINT UNSIGNED NOT NULL DEFAULT 6,
  standard_weekly_hours DECIMAL(5,2) NOT NULL DEFAULT 48.00,
  standard_daily_hours DECIMAL(5,2) NOT NULL DEFAULT 8.00,
  notice_period_value INT UNSIGNED NULL,
  notice_period_unit VARCHAR(10) NULL,
  status VARCHAR(20) NOT NULL DEFAULT 'draft',
  termination_date DATE NULL,
  termination_reason VARCHAR(255) NULL,
  final_pay_run_id BIGINT UNSIGNED NULL,
  document_id BINARY(16) NULL,
  supersedes_contract_id BIGINT UNSIGNED NULL,
  created_by_user_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_contract_public_id (public_id),
  UNIQUE KEY uq_contract_company_id (company_id, id),
  UNIQUE KEY uq_contract_company_number (company_id, contract_number),
  KEY ix_contract_employee (company_id, employee_id, status),
  CONSTRAINT fk_contract_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_contract_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_contract_position FOREIGN KEY (company_id, position_id) REFERENCES job_positions (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_contract_dept FOREIGN KEY (company_id, department_id) REFERENCES departments (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_contract_supersedes FOREIGN KEY (company_id, supersedes_contract_id) REFERENCES employment_contracts (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_contract_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_contract_type CHECK (contract_type IN
    ('permanent','fixed_term','casual','probation','piecework','task')),
  CONSTRAINT chk_contract_status CHECK (status IN ('draft','active','ended','terminated')),
  CONSTRAINT chk_contract_week_days CHECK (work_week_days IN (5,6,7)),
  CONSTRAINT chk_contract_notice_unit CHECK (notice_period_unit IS NULL OR notice_period_unit IN ('days','weeks','months')),
  CONSTRAINT chk_contract_dates CHECK (end_date IS NULL OR end_date >= start_date),
  CONSTRAINT chk_contract_probation CHECK (probation_end_date IS NULL OR probation_end_date >= start_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The company's allowance and deduction catalogue (doc 7). The three flags decide
-- where an amount lands in the engine: taxable pay, pensionable pay, or neither.
-- is_system rows are the ones the payroll writes itself (BASIC, OVERTIME, PAYE,
-- EE_PENSION, ER_PENSION, LOAN_REPAY, LEAVE_PAY) and cannot be deleted, because the
-- payslip layout and the statutory schedules assume they exist.
CREATE TABLE pay_components (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  code VARCHAR(30) NOT NULL,
  name VARCHAR(100) NOT NULL,
  kind VARCHAR(20) NOT NULL,
  calc_method VARCHAR(20) NOT NULL DEFAULT 'fixed',
  default_amount DECIMAL(18,2) NULL,
  default_percent DECIMAL(7,4) NULL,
  is_taxable TINYINT(1) NOT NULL DEFAULT 0,
  is_pensionable TINYINT(1) NOT NULL DEFAULT 0,
  is_fringe_benefit TINYINT(1) NOT NULL DEFAULT 0,
  is_system TINYINT(1) NOT NULL DEFAULT 0,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  gl_code VARCHAR(30) NULL,
  sort_order INT NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pc_public_id (public_id),
  UNIQUE KEY uq_pc_company_id (company_id, id),
  UNIQUE KEY uq_pc_company_code (company_id, code),
  KEY ix_pc_company (company_id, is_active, kind),
  CONSTRAINT fk_pc_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_pc_kind CHECK (kind IN ('earning','deduction','employer_cost','benefit')),
  CONSTRAINT chk_pc_calc CHECK (calc_method IN ('fixed','percent_of_basic','per_day_worked','per_hour','manual')),
  CONSTRAINT chk_pc_amount CHECK (default_amount IS NULL OR default_amount >= 0),
  CONSTRAINT chk_pc_percent CHECK (default_percent IS NULL OR (default_percent >= 0 AND default_percent <= 100))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE employee_pay_components (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  pay_component_id BIGINT UNSIGNED NOT NULL,
  amount DECIMAL(18,2) NULL,
  percent DECIMAL(7,4) NULL,
  effective_from DATE NOT NULL,
  effective_to DATE NULL,
  is_recurring TINYINT(1) NOT NULL DEFAULT 1,
  notes VARCHAR(255) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_epc_public_id (public_id),
  UNIQUE KEY uq_epc_employee_from (employee_id, pay_component_id, effective_from),
  KEY ix_epc_employee (company_id, employee_id, effective_to),
  CONSTRAINT fk_epc_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_epc_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_epc_component FOREIGN KEY (company_id, pay_component_id) REFERENCES pay_components (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_epc_value CHECK ((amount IS NOT NULL) OR (percent IS NOT NULL)),
  CONSTRAINT chk_epc_dates CHECK (effective_to IS NULL OR effective_to >= effective_from)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- One row per pay change (doc 6). base_rate means a different thing in each basis, so
-- the CHECK below is the only place the shape of the row is written down: salary,
-- daily and hourly must carry a rate, piece-rate and task-based must not, because
-- their money comes from the approved work items instead.
CREATE TABLE employee_pay_setups (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  contract_id BIGINT UNSIGNED NOT NULL,
  pay_group_id BIGINT UNSIGNED NOT NULL,
  pay_basis VARCHAR(20) NOT NULL,
  pay_frequency VARCHAR(12) NOT NULL,
  base_rate DECIMAL(18,2) NULL,
  currency CHAR(3) NOT NULL DEFAULT 'MWK',
  overtime_eligible TINYINT(1) NOT NULL DEFAULT 0,
  paid_public_holidays TINYINT(1) NOT NULL DEFAULT 1,
  is_pensionable TINYINT(1) NOT NULL DEFAULT 1,
  pension_fund_id BIGINT UNSIGNED NULL,
  effective_from DATE NOT NULL,
  effective_to DATE NULL,
  status VARCHAR(12) NOT NULL DEFAULT 'pending',
  reason VARCHAR(255) NULL,
  requested_by_user_id BIGINT UNSIGNED NOT NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  approved_at DATETIME(6) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ps_public_id (public_id),
  UNIQUE KEY uq_ps_company_id (company_id, id),
  UNIQUE KEY uq_ps_emp_from (employee_id, effective_from),
  KEY ix_ps_lookup (company_id, employee_id, status, effective_from),
  KEY ix_ps_group (company_id, pay_group_id, status),
  CONSTRAINT fk_ps_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ps_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ps_contract FOREIGN KEY (company_id, contract_id) REFERENCES employment_contracts (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ps_group FOREIGN KEY (company_id, pay_group_id) REFERENCES pay_groups (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_ps_fund FOREIGN KEY (company_id, pension_fund_id) REFERENCES pension_funds (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_ps_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_ps_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_ps_basis CHECK (pay_basis IN ('monthly_salary','daily_wage','hourly','piece_rate','task_based')),
  CONSTRAINT chk_ps_freq CHECK (pay_frequency IN ('monthly','fortnightly','weekly','per_task')),
  CONSTRAINT chk_ps_status CHECK (status IN ('pending','active','superseded','cancelled')),
  CONSTRAINT chk_ps_rate CHECK (
    (pay_basis IN ('piece_rate','task_based') AND base_rate IS NULL)
    OR (pay_basis IN ('monthly_salary','daily_wage','hourly') AND base_rate IS NOT NULL AND base_rate > 0)),
  CONSTRAINT chk_ps_dates CHECK (effective_to IS NULL OR effective_to >= effective_from)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- A pay setup can only be approved by somebody other than the person who asked for it
-- (doc 16 rule 4). The requester column is NOT NULL, so the pairing is checked here
-- and the owner exception is handled in the service, which is the only place that
-- knows the caller's role.
ALTER TABLE employee_pay_setups
  ADD CONSTRAINT chk_ps_not_self_approved CHECK (approved_by_user_id IS NULL OR approved_by_user_id <> requested_by_user_id);

-- +goose Down
ALTER TABLE employee_pay_setups DROP CHECK chk_ps_not_self_approved;
DROP TABLE employee_pay_setups;
DROP TABLE employee_pay_components;
DROP TABLE pay_components;
DROP TABLE employment_contracts;
