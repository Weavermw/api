-- +goose Up

-- Global tables

CREATE TABLE plans (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  code                VARCHAR(50)    NOT NULL,
  name                VARCHAR(200)   NOT NULL,
  description         TEXT,
  price_mwk           DECIMAL(18,2)  NOT NULL,
  billing_interval    VARCHAR(20)    NOT NULL,
  max_users           INT UNSIGNED   NOT NULL,
  max_projects        INT UNSIGNED   NOT NULL,
  features            JSON,
  is_active           TINYINT(1)     NOT NULL DEFAULT 1,
  created_at          DATETIME(6)    NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)    NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_plans_public_id (public_id),
  UNIQUE KEY uq_plans_code (code),
  CONSTRAINT chk_plans_billing_interval CHECK (billing_interval IN ('monthly', 'yearly'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE permissions (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  code        VARCHAR(100)    NOT NULL,
  module      VARCHAR(50)     NOT NULL,
  description VARCHAR(255),
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_permissions_code (code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE users (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  email                 VARCHAR(255)    NOT NULL,
  phone                 VARCHAR(20),
  password_hash         VARCHAR(255)    NOT NULL,
  first_name            VARCHAR(100)    NOT NULL,
  last_name             VARCHAR(100)    NOT NULL,
  avatar_url            VARCHAR(500),
  status                VARCHAR(30)     NOT NULL DEFAULT 'active',
  email_verified_at     DATETIME(6)     NULL,
  phone_verified_at     DATETIME(6)     NULL,
  last_login_at         DATETIME(6)     NULL,
  failed_login_count    INT UNSIGNED    NOT NULL DEFAULT 0,
  locked_until          DATETIME(6)     NULL,
  is_platform_admin     TINYINT(1)      NOT NULL DEFAULT 0,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at            DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_users_public_id (public_id),
  UNIQUE KEY uq_users_email (email),
  CONSTRAINT chk_users_status CHECK (status IN ('active', 'disabled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE roles (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id         BINARY(16)      NOT NULL,
  company_id        BIGINT UNSIGNED NULL,
  based_on_role_id  BIGINT UNSIGNED NULL,
  code              VARCHAR(50)     NOT NULL,
  name              VARCHAR(200)    NOT NULL,
  description       TEXT,
  is_system         TINYINT(1)      NOT NULL DEFAULT 0,
  created_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_roles_public_id (public_id),
  UNIQUE KEY uq_roles_company_code (company_id, code),
  UNIQUE KEY uq_roles_company_id (company_id, id),
  CONSTRAINT fk_roles_based_on FOREIGN KEY (based_on_role_id) REFERENCES roles(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE role_permissions (
  role_id       BIGINT UNSIGNED NOT NULL,
  permission_id BIGINT UNSIGNED NOT NULL,
  created_at    DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (role_id, permission_id),
  CONSTRAINT fk_role_permissions_role FOREIGN KEY (role_id) REFERENCES roles(id) ON DELETE CASCADE,
  CONSTRAINT fk_role_permissions_permission FOREIGN KEY (permission_id) REFERENCES permissions(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Tenant tables

CREATE TABLE companies (
  id                        BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id                 BINARY(16)      NOT NULL,
  name                      VARCHAR(200)    NOT NULL,
  legal_name                VARCHAR(200),
  slug                      VARCHAR(100)    NOT NULL,
  registration_number       VARCHAR(50),
  tpin                      VARCHAR(20),
  ncic_registration_number  VARCHAR(50),
  ncic_category             VARCHAR(50),
  vat_registered            TINYINT(1)      NOT NULL DEFAULT 0,
  vat_number                VARCHAR(30),
  email                     VARCHAR(255),
  phone                     VARCHAR(20),
  website                   VARCHAR(255),
  address_line              VARCHAR(255),
  city                      VARCHAR(100),
  district                  VARCHAR(100),
  region                    VARCHAR(50),
  country_code              CHAR(2)         NOT NULL DEFAULT 'MW',
  currency                  CHAR(3)         NOT NULL DEFAULT 'MWK',
  timezone                  VARCHAR(50)     NOT NULL DEFAULT 'Africa/Blantyre',
  logo_url                  VARCHAR(500),
  status                    VARCHAR(30)     NOT NULL DEFAULT 'pending_verification',
  created_by_user_id        BIGINT UNSIGNED,
  created_at                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at                DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_companies_public_id (public_id),
  UNIQUE KEY uq_companies_slug (slug),
  CONSTRAINT chk_companies_status CHECK (status IN ('pending_verification', 'active', 'suspended', 'closed')),
  CONSTRAINT chk_companies_region CHECK (region IN ('Northern', 'Central', 'Southern'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE company_settings (
  company_id              BIGINT UNSIGNED NOT NULL,
  vat_rate                DECIMAL(5,2)    NOT NULL DEFAULT 16.50,
  fiscal_year_start_month TINYINT         NOT NULL DEFAULT 7,
  date_format             VARCHAR(20)     NOT NULL DEFAULT 'DD/MM/YYYY',
  number_format           VARCHAR(20)     NOT NULL DEFAULT '#,##0.00',
  document_prefixes       JSON,
  created_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (company_id),
  CONSTRAINT fk_company_settings_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE subscriptions (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  plan_id               BIGINT UNSIGNED NOT NULL,
  status                VARCHAR(30)     NOT NULL DEFAULT 'trialing',
  trial_ends_at         DATETIME(6)     NULL,
  current_period_start  DATETIME(6)     NULL,
  current_period_end    DATETIME(6)     NULL,
  cancelled_at          DATETIME(6)     NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_subscriptions_public_id (public_id),
  UNIQUE KEY uq_subscriptions_company (company_id),
  CONSTRAINT fk_subscriptions_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_subscriptions_plan FOREIGN KEY (plan_id) REFERENCES plans(id),
  CONSTRAINT chk_subscriptions_status CHECK (status IN ('trialing', 'active', 'past_due', 'cancelled', 'expired'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE company_members (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id   BINARY(16)      NOT NULL,
  company_id  BIGINT UNSIGNED NOT NULL,
  user_id     BIGINT UNSIGNED NOT NULL,
  role_id     BIGINT UNSIGNED NOT NULL,
  job_title   VARCHAR(100),
  status      VARCHAR(30)     NOT NULL DEFAULT 'invited',
  joined_at   DATETIME(6)     NULL,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_company_members_public_id (public_id),
  UNIQUE KEY uq_company_members_company_user (company_id, user_id),
  CONSTRAINT fk_company_members_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_company_members_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_company_members_role FOREIGN KEY (company_id, role_id) REFERENCES roles(company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_company_members_status CHECK (status IN ('invited', 'active', 'suspended', 'removed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE invitations (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  email               VARCHAR(255)    NOT NULL,
  role_id             BIGINT UNSIGNED NOT NULL,
  token_hash          CHAR(64)        NOT NULL,
  invited_by_user_id  BIGINT UNSIGNED NOT NULL,
  expires_at          DATETIME(6)     NOT NULL,
  accepted_at         DATETIME(6)     NULL,
  revoked_at          DATETIME(6)     NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_invitations_public_id (public_id),
  CONSTRAINT fk_invitations_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_invitations_user FOREIGN KEY (invited_by_user_id) REFERENCES users(id),
  CONSTRAINT fk_invitations_role FOREIGN KEY (company_id, role_id) REFERENCES roles(company_id, id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Human Resources tables

CREATE TABLE departments (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id   BINARY(16)      NOT NULL,
  company_id  BIGINT UNSIGNED NOT NULL,
  name        VARCHAR(200)    NOT NULL,
  code        VARCHAR(50)     NOT NULL,
  description TEXT,
  manager_id  BIGINT UNSIGNED NULL,
  status      VARCHAR(30)     NOT NULL DEFAULT 'active',
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at  DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_departments_public_id (public_id),
  UNIQUE KEY uq_departments_company_code (company_id, code),
  UNIQUE KEY uq_departments_company_id (company_id, id),
  CONSTRAINT fk_departments_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT chk_departments_status CHECK (status IN ('active', 'inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE positions (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id   BINARY(16)      NOT NULL,
  company_id  BIGINT UNSIGNED NOT NULL,
  title       VARCHAR(200)    NOT NULL,
  code        VARCHAR(50)     NOT NULL,
  description TEXT,
  grade       VARCHAR(50),
  base_salary DECIMAL(18,2)   NULL,
  status      VARCHAR(30)     NOT NULL DEFAULT 'active',
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at  DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_positions_public_id (public_id),
  UNIQUE KEY uq_positions_company_code (company_id, code),
  UNIQUE KEY uq_positions_company_id (company_id, id),
  CONSTRAINT fk_positions_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT chk_positions_status CHECK (status IN ('active', 'inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE employees (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  employee_number     VARCHAR(50)     NOT NULL,
  first_name          VARCHAR(100)    NOT NULL,
  last_name           VARCHAR(100)    NOT NULL,
  middle_name         VARCHAR(100),
  date_of_birth       DATE,
  gender              VARCHAR(20),
  national_id         VARCHAR(50),
  phone               VARCHAR(20),
  email               VARCHAR(255),
  address             VARCHAR(255),
  city                VARCHAR(100),
  district            VARCHAR(100),
  emergency_contact_name  VARCHAR(200),
  emergency_contact_phone VARCHAR(20),
  department_id       BIGINT UNSIGNED,
  position_id         BIGINT UNSIGNED,
  hire_date           DATE            NOT NULL,
  termination_date    DATE            NULL,
  termination_reason  VARCHAR(255),
  employment_type     VARCHAR(30)     NOT NULL DEFAULT 'full_time',
  employment_status   VARCHAR(30)     NOT NULL DEFAULT 'active',
  photo_url           VARCHAR(500),
  bank_name           VARCHAR(100),
  bank_account_number VARCHAR(50),
  tax_id              VARCHAR(30),
  status              VARCHAR(30)     NOT NULL DEFAULT 'active',
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at          DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_employees_public_id (public_id),
  UNIQUE KEY uq_employees_company_number (company_id, employee_number),
  UNIQUE KEY uq_employees_company_id (company_id, id),
  CONSTRAINT fk_employees_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_employees_department FOREIGN KEY (company_id, department_id) REFERENCES departments(company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_employees_position FOREIGN KEY (company_id, position_id) REFERENCES positions(company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_employees_gender CHECK (gender IN ('male', 'female', 'other')),
  CONSTRAINT chk_employees_employment_type CHECK (employment_type IN ('full_time', 'part_time', 'contract', 'intern')),
  CONSTRAINT chk_employees_employment_status CHECK (employment_status IN ('active', 'on_leave', 'suspended', 'terminated', 'resigned')),
  CONSTRAINT chk_employees_status CHECK (status IN ('active', 'inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE employee_salaries (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id       BINARY(16)      NOT NULL,
  company_id      BIGINT UNSIGNED NOT NULL,
  employee_id     BIGINT UNSIGNED NOT NULL,
  effective_date  DATE            NOT NULL,
  basic_salary    DECIMAL(18,2)   NOT NULL,
  housing_allowance DECIMAL(18,2) NOT NULL DEFAULT 0,
  transport_allowance DECIMAL(18,2) NOT NULL DEFAULT 0,
  other_allowances DECIMAL(18,2) NOT NULL DEFAULT 0,
  total_salary    DECIMAL(18,2)     NOT NULL,
  currency        CHAR(3)          NOT NULL DEFAULT 'MWK',
  notes           TEXT,
  created_at      DATETIME(6)      NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_employee_salaries_public_id (public_id),
  KEY idx_employee_salaries_employee (employee_id),
  KEY idx_employee_salaries_effective_date (effective_date),
  CONSTRAINT fk_employee_salaries_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_employee_salaries_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees(company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE leave_types (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id   BINARY(16)      NOT NULL,
  company_id  BIGINT UNSIGNED NOT NULL,
  name        VARCHAR(200)    NOT NULL,
  code        VARCHAR(50)     NOT NULL,
  description TEXT,
  days_allowed INT UNSIGNED   NOT NULL,
  is_paid     TINYINT(1)      NOT NULL DEFAULT 1,
  requires_approval TINYINT(1) NOT NULL DEFAULT 1,
  status      VARCHAR(30)     NOT NULL DEFAULT 'active',
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at  DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_leave_types_public_id (public_id),
  UNIQUE KEY uq_leave_types_company_code (company_id, code),
  UNIQUE KEY uq_leave_types_company_id (company_id, id),
  CONSTRAINT fk_leave_types_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT chk_leave_types_status CHECK (status IN ('active', 'inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE employee_leaves (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id       BINARY(16)      NOT NULL,
  company_id      BIGINT UNSIGNED NOT NULL,
  employee_id     BIGINT UNSIGNED NOT NULL,
  leave_type_id   BIGINT UNSIGNED NOT NULL,
  start_date      DATE            NOT NULL,
  end_date        DATE            NOT NULL,
  days_requested  INT UNSIGNED    NOT NULL,
  reason          TEXT,
  status          VARCHAR(30)     NOT NULL DEFAULT 'pending',
  approved_by     BIGINT UNSIGNED NULL,
  approved_at     DATETIME(6)     NULL,
  rejection_reason TEXT,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_employee_leaves_public_id (public_id),
  KEY idx_employee_leaves_employee (employee_id),
  KEY idx_employee_leaves_dates (start_date, end_date),
  CONSTRAINT fk_employee_leaves_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_employee_leaves_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees(company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_employee_leaves_leave_type FOREIGN KEY (company_id, leave_type_id) REFERENCES leave_types(company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_employee_leaves_status CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE attendance (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id       BINARY(16)      NOT NULL,
  company_id      BIGINT UNSIGNED NOT NULL,
  employee_id     BIGINT UNSIGNED NOT NULL,
  date            DATE            NOT NULL,
  check_in_time   TIME            NULL,
  check_out_time  TIME            NULL,
  hours_worked    DECIMAL(5,2)     NULL,
  status          VARCHAR(30)     NOT NULL DEFAULT 'present',
  notes           TEXT,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_attendance_public_id (public_id),
  UNIQUE KEY uq_attendance_employee_date (company_id, employee_id, date),
  KEY idx_attendance_date (date),
  CONSTRAINT fk_attendance_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_attendance_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees(company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_attendance_status CHECK (status IN ('present', 'absent', 'late', 'half_day', 'leave', 'holiday'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Security tables

CREATE TABLE sessions (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  user_id             BIGINT UNSIGNED NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  family_id           BINARY(16)      NOT NULL,
  refresh_token_hash  CHAR(64)        NOT NULL,
  user_agent          VARCHAR(500),
  ip_address          VARCHAR(45),
  device_name         VARCHAR(100),
  last_used_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  expires_at          DATETIME(6)     NOT NULL,
  revoked_at          DATETIME(6)     NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sessions_public_id (public_id),
  CONSTRAINT fk_sessions_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT fk_sessions_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE auth_tokens (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  user_id     BIGINT UNSIGNED NOT NULL,
  purpose     VARCHAR(30)     NOT NULL,
  token_hash  CHAR(64)        NOT NULL,
  expires_at  DATETIME(6)     NOT NULL,
  used_at     DATETIME(6)     NULL,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  CONSTRAINT fk_auth_tokens_user FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
  CONSTRAINT chk_auth_tokens_purpose CHECK (purpose IN ('verify_email', 'reset_password', 'verify_phone'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE audit_logs (
  id               BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id        BINARY(16)      NOT NULL,
  company_id       BIGINT UNSIGNED NULL,
  user_id          BIGINT UNSIGNED NULL,
  action           VARCHAR(100)    NOT NULL,
  entity_type      VARCHAR(50)     NOT NULL,
  entity_public_id VARCHAR(36)     NULL,
  metadata         JSON,
  ip_address       VARCHAR(45),
  user_agent       VARCHAR(500),
  created_at       DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY idx_audit_logs_company_id (company_id),
  KEY idx_audit_logs_user_id (user_id),
  KEY idx_audit_logs_entity (entity_type, entity_public_id),
  KEY idx_audit_logs_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Seed permissions
INSERT INTO permissions (code, module, description) VALUES
  ('company.view',        'company',      'See company profile'),
  ('company.update',      'company',      'Edit company profile and settings'),
  ('company.delete',      'company',      'Close or delete the company'),
  ('users.view',          'users',        'See company members'),
  ('users.invite',        'users',        'Invite new members'),
  ('users.update',        'users',        'Change a member role or status'),
  ('users.remove',        'users',        'Remove a member'),
  ('roles.view',          'roles',        'See roles and permissions'),
  ('roles.manage',        'roles',        'Create, edit, delete custom roles'),
  ('subscription.view',   'subscription', 'See plan and billing status'),
  ('subscription.manage', 'subscription', 'Change plan and payment details'),
  ('audit.view',          'audit',        'See the audit log'),
  ('hr.employees.view',   'hr',          'View employees'),
  ('hr.employees.create', 'hr',          'Create new employees'),
  ('hr.employees.update', 'hr',          'Update employee information'),
  ('hr.employees.delete', 'hr',          'Delete or archive employees'),
  ('hr.departments.view', 'hr',          'View departments'),
  ('hr.departments.manage', 'hr',        'Manage departments'),
  ('hr.positions.view',  'hr',          'View positions'),
  ('hr.positions.manage', 'hr',         'Manage positions'),
  ('hr.salaries.view',   'hr',          'View salary information'),
  ('hr.salaries.manage', 'hr',          'Manage salary information'),
  ('hr.leave.view',      'hr',          'View leave requests'),
  ('hr.leave.manage',    'hr',          'Approve/reject leave requests'),
  ('hr.attendance.view', 'hr',          'View attendance records'),
  ('hr.attendance.manage', 'hr',         'Manage attendance records');

-- Seed system roles
INSERT INTO roles (public_id, company_id, code, name, description, is_system) VALUES
  (UUID_TO_BIN(UUID()), NULL, 'owner',            'Owner',         'Full access, billing, can close the company', 1),
  (UUID_TO_BIN(UUID()), NULL, 'admin',            'Administrator', 'Manage users, roles and settings', 1),
  (UUID_TO_BIN(UUID()), NULL, 'project_manager',  'Project Manager', 'Projects, budgets, approvals', 1),
  (UUID_TO_BIN(UUID()), NULL, 'site_engineer',    'Site Engineer', 'Site records, daily reports, requisitions', 1),
  (UUID_TO_BIN(UUID()), NULL, 'quantity_surveyor','Quantity Surveyor', 'BOQ, valuations, measurements', 1),
  (UUID_TO_BIN(UUID()), NULL, 'accountant',       'Accountant',    'Finance, invoices, payroll', 1),
  (UUID_TO_BIN(UUID()), NULL, 'procurement',      'Procurement',   'Suppliers, purchase orders, stock', 1),
  (UUID_TO_BIN(UUID()), NULL, 'hr_manager',       'HR Manager',    'Manage employees, departments, positions, salaries, leave, and attendance', 1),
  (UUID_TO_BIN(UUID()), NULL, 'viewer',           'Viewer',        'Read-only', 1);

-- Owner gets all permissions
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.code = 'owner' AND r.company_id IS NULL;

-- Admin gets everything except company.delete and subscription.manage
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.code = 'admin' AND r.company_id IS NULL
  AND p.code NOT IN ('company.delete', 'subscription.manage');

-- Accountant gets HR salaries and attendance permissions
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.code = 'accountant' AND r.company_id IS NULL
  AND p.code IN ('hr.salaries.view', 'hr.salaries.manage', 'hr.attendance.view', 'hr.attendance.manage');

-- HR Manager gets all HR permissions
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r CROSS JOIN permissions p
WHERE r.code = 'hr_manager' AND r.company_id IS NULL
  AND p.module = 'hr';

-- Viewer gets company.view only
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id FROM roles r JOIN permissions p ON p.code = 'company.view'
WHERE r.code = 'viewer' AND r.company_id IS NULL;

-- +goose Down
DROP TABLE IF EXISTS attendance;
DROP TABLE IF EXISTS employee_leaves;
DROP TABLE IF EXISTS leave_types;
DROP TABLE IF EXISTS employee_salaries;
DROP TABLE IF EXISTS employees;
DROP TABLE IF EXISTS positions;
DROP TABLE IF EXISTS departments;
DROP TABLE IF EXISTS audit_logs;
DROP TABLE IF EXISTS auth_tokens;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS invitations;
DROP TABLE IF EXISTS company_members;
DROP TABLE IF EXISTS subscriptions;
DROP TABLE IF EXISTS company_settings;
DROP TABLE IF EXISTS companies;
DROP TABLE IF EXISTS role_permissions;
DROP TABLE IF EXISTS roles;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS permissions;
DROP TABLE IF EXISTS plans;
