-- +goose Up
-- Phase 3, part 3: the records that hang off an employee (doc 5.3).
--
-- All of these are children of employees through the composite (company_id,
-- employee_id) key, so a row cannot be attached to an employee in another company and
-- ON DELETE CASCADE is safe: the company itself is the thing being deleted.
--
-- disciplinary_cases and the medical entries are restricted data. The permission check
-- happens in the API (hr.employees.view_sensitive) and every read is audited, but the
-- rows are also kept out of the directory endpoints entirely, which is the rule in
-- section 12 that matters most: a list screen must never carry this data.

CREATE TABLE employee_contacts (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  contact_type VARCHAR(20) NOT NULL,
  full_name VARCHAR(150) NOT NULL,
  relationship VARCHAR(80) NULL,
  phone VARCHAR(30) NULL,
  address VARCHAR(255) NULL,
  is_primary TINYINT(1) NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ec_public_id (public_id),
  KEY ix_ec_employee (company_id, employee_id),
  CONSTRAINT fk_ec_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ec_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_ec_type CHECK (contact_type IN ('next_of_kin','emergency','dependant','other'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Payment details, encrypted. account_number_enc holds AES-GCM ciphertext and
-- account_last4 is what a payment list shows. allocation_percent lets one person split
-- a salary across, say, a bank account and an Airtel Money number; the API enforces the
-- total reaching 100 because a CHECK constraint cannot see the other rows.
CREATE TABLE employee_payment_accounts (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  method VARCHAR(20) NOT NULL,
  bank_name VARCHAR(100) NULL,
  branch VARCHAR(100) NULL,
  account_name VARCHAR(150) NULL,
  account_number_enc VARBINARY(512) NULL,
  account_last4 CHAR(4) NULL,
  mobile_number VARCHAR(30) NULL,
  allocation_percent DECIMAL(5,2) NOT NULL DEFAULT 100.00,
  is_primary TINYINT(1) NOT NULL DEFAULT 0,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_epa_public_id (public_id),
  KEY ix_epa_employee (company_id, employee_id, is_active),
  CONSTRAINT fk_epa_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_epa_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_epa_method CHECK (method IN ('bank','airtel_money','tnm_mpamba','cash')),
  CONSTRAINT chk_epa_allocation CHECK (allocation_percent >= 0 AND allocation_percent <= 100)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE employee_pension_memberships (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  pension_fund_id BIGINT UNSIGNED NOT NULL,
  member_number VARCHAR(60) NULL,
  start_date DATE NOT NULL,
  end_date DATE NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_eppm_public_id (public_id),
  KEY ix_eppm_employee (company_id, employee_id),
  KEY ix_eppm_fund (company_id, pension_fund_id),
  CONSTRAINT fk_eppm_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_eppm_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_eppm_fund FOREIGN KEY (company_id, pension_fund_id) REFERENCES pension_funds (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_eppm_dates CHECK (end_date IS NULL OR end_date >= start_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- project_id has no foreign key yet: projects arrive in Phase 4, which adds it. The
-- column is here now so the Phase 4 migration is one ALTER instead of a data move.
CREATE TABLE employee_assignments (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  project_id BIGINT UNSIGNED NULL,
  site_name VARCHAR(150) NULL,
  role_on_site VARCHAR(100) NULL,
  start_date DATE NOT NULL,
  end_date DATE NULL,
  notes VARCHAR(255) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ea_public_id (public_id),
  KEY ix_ea_employee (company_id, employee_id, start_date),
  KEY ix_ea_project (company_id, project_id),
  CONSTRAINT fk_ea_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ea_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_ea_target CHECK (project_id IS NOT NULL OR site_name IS NOT NULL),
  CONSTRAINT chk_ea_dates CHECK (end_date IS NULL OR end_date >= start_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- A certification that is about to expire is the thing the daily job warns about, so
-- expires_on drives that query and document_id points at the Phase 2 scan of the
-- certificate itself (no foreign key: Phase 2 stores document identity as public_id).
CREATE TABLE employee_certifications (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  cert_type VARCHAR(30) NOT NULL,
  name VARCHAR(150) NOT NULL,
  number VARCHAR(80) NULL,
  issuer VARCHAR(150) NULL,
  issued_on DATE NULL,
  expires_on DATE NULL,
  document_id BINARY(16) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_e_cert_public_id (public_id),
  KEY ix_e_cert_employee (company_id, employee_id),
  KEY ix_e_cert_expiry (company_id, expires_on),
  CONSTRAINT fk_e_cert_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_e_cert_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_e_cert_type CHECK (cert_type IN ('trade_certificate','licence','safety','medical','other'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE training_records (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  course_name VARCHAR(200) NOT NULL,
  provider VARCHAR(150) NULL,
  start_date DATE NULL,
  end_date DATE NULL,
  result VARCHAR(60) NULL,
  cost DECIMAL(18,2) NULL,
  certificate_document_id BINARY(16) NULL,
  notes VARCHAR(500) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_tr_public_id (public_id),
  KEY ix_tr_employee (company_id, employee_id),
  CONSTRAINT fk_tr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_tr_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE disciplinary_cases (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  case_date DATE NOT NULL,
  category VARCHAR(60) NULL,
  action VARCHAR(30) NOT NULL,
  description TEXT NULL,
  outcome VARCHAR(255) NULL,
  appeal_status VARCHAR(20) NULL,
  document_id BINARY(16) NULL,
  recorded_by_user_id BIGINT UNSIGNED NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_dc_public_id (public_id),
  KEY ix_dc_employee (company_id, employee_id, case_date),
  CONSTRAINT fk_dc_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_dc_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_dc_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_dc_action CHECK (action IN ('verbal','written','final_warning','suspension','dismissal','none')),
  CONSTRAINT chk_dc_appeal CHECK (appeal_status IS NULL OR appeal_status IN ('none','filed','upheld','dismissed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The onboarding and offboarding list. Rows are created from the default list when an
-- employee is hired or terminated (doc 5.3), so the completion state is per employee
-- and a checklist item never has to be recomputed from a template.
CREATE TABLE employee_checklist_items (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  kind VARCHAR(20) NOT NULL,
  item VARCHAR(200) NOT NULL,
  is_done TINYINT(1) NOT NULL DEFAULT 0,
  done_at DATETIME(6) NULL,
  done_by_user_id BIGINT UNSIGNED NULL,
  sort_order INT NOT NULL DEFAULT 0,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ecl_public_id (public_id),
  KEY ix_ecl_employee (company_id, employee_id, kind),
  CONSTRAINT fk_ecl_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ecl_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ecl_done_by FOREIGN KEY (done_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_ecl_kind CHECK (kind IN ('onboarding','offboarding'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE employee_checklist_items;
DROP TABLE disciplinary_cases;
DROP TABLE training_records;
DROP TABLE employee_certifications;
DROP TABLE employee_assignments;
DROP TABLE employee_pension_memberships;
DROP TABLE employee_payment_accounts;
DROP TABLE employee_contacts;
