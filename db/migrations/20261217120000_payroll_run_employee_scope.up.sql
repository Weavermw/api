-- Payroll run employee scope: an empty set means "every active setup in the pay
-- group" (regular runs); a populated set restricts the run to those employees.
-- off_cycle and final_settlement runs require it, bonus and regular accept it.

CREATE TABLE payroll_run_employees (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id BIGINT UNSIGNED NOT NULL,
  run_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pre_company_run_emp (company_id, run_id, employee_id),
  KEY ix_pre_run (company_id, run_id),
  CONSTRAINT fk_pre_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pre_run FOREIGN KEY (company_id, run_id) REFERENCES payroll_runs (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pre_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
