-- +goose Up
-- Phase 3, part 2: the employee record (doc 5.3).
--
-- An employee is not a user: user_id is nullable and most site workers never log in.
-- The three identity fields are stored for different jobs - national_id_enc is
-- AES-GCM ciphertext that only hr.employees.view_sensitive can decrypt,
-- national_id_hash is an HMAC used to catch the same person being hired twice (the
-- unique index is what enforces it), and national_id_last4 is what a screen shows to
-- everybody else. The plaintext national_id column from the Phase 1 draft is gone: it
-- cannot be reconciled with the encryption rule in section 12, and it is exactly the
-- column a payroll system must not have.

CREATE TABLE employees (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_number VARCHAR(30) NOT NULL,
  first_name VARCHAR(100) NOT NULL,
  middle_name VARCHAR(100) NULL,
  last_name VARCHAR(100) NOT NULL,
  preferred_name VARCHAR(100) NULL,
  gender VARCHAR(10) NULL,
  date_of_birth DATE NULL,
  marital_status VARCHAR(20) NULL,
  nationality VARCHAR(50) NULL,
  national_id_enc VARBINARY(512) NULL,
  national_id_hash CHAR(64) NULL,
  national_id_last4 CHAR(4) NULL,
  passport_number VARCHAR(50) NULL,
  tpin VARCHAR(30) NULL,
  phone VARCHAR(30) NULL,
  alt_phone VARCHAR(30) NULL,
  email VARCHAR(255) NULL,
  address_line VARCHAR(255) NULL,
  city VARCHAR(80) NULL,
  district VARCHAR(80) NULL,
  region VARCHAR(80) NULL,
  photo_file_id BINARY(16) NULL,
  user_id BIGINT UNSIGNED NULL,
  line_manager_id BIGINT UNSIGNED NULL,
  department_id BIGINT UNSIGNED NULL,
  position_id BIGINT UNSIGNED NULL,
  worker_type VARCHAR(20) NOT NULL,
  status VARCHAR(20) NOT NULL DEFAULT 'active',
  hire_date DATE NOT NULL,
  termination_date DATE NULL,
  termination_reason VARCHAR(255) NULL,
  notes TEXT NULL,
  created_by_user_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at DATETIME(6) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_emp_public_id (public_id),
  UNIQUE KEY uq_emp_company_id (company_id, id),
  UNIQUE KEY uq_emp_company_number (company_id, employee_number),
  UNIQUE KEY uq_emp_company_nid (company_id, national_id_hash),
  KEY ix_emp_status (company_id, status),
  KEY ix_emp_dept (company_id, department_id),
  KEY ix_emp_position (company_id, position_id),
  KEY ix_emp_manager (company_id, line_manager_id),
  KEY ix_emp_user (user_id),
  FULLTEXT KEY ft_emp_name (first_name, last_name, employee_number),
  CONSTRAINT fk_emp_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_emp_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_emp_manager FOREIGN KEY (company_id, line_manager_id) REFERENCES employees (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_emp_dept FOREIGN KEY (company_id, department_id) REFERENCES departments (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_emp_position FOREIGN KEY (company_id, position_id) REFERENCES job_positions (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_emp_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_emp_status CHECK (status IN ('active','on_leave','suspended','terminated','inactive')),
  CONSTRAINT chk_emp_type CHECK (worker_type IN
    ('permanent','fixed_term','casual','seasonal','apprentice','contractor')),
  CONSTRAINT chk_emp_gender CHECK (gender IS NULL OR gender IN ('male','female','other')),
  CONSTRAINT chk_emp_dates CHECK (termination_date IS NULL OR termination_date >= hire_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- A department head is an employee, and an employee's manager is an employee, so the
-- two tables reference each other. The column was created above with no constraint;
-- the key is added now that both tables exist.
ALTER TABLE departments
  ADD CONSTRAINT fk_dept_head FOREIGN KEY (company_id, head_employee_id)
    REFERENCES employees (company_id, id) ON DELETE RESTRICT;

-- +goose Down
ALTER TABLE departments DROP FOREIGN KEY fk_dept_head;
DROP TABLE employees;
