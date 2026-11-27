-- +goose Up
-- (doc 5.3): projects, sites, members and phases.
--
-- project_members is the data-scope table: a user without projects.view_all
-- only sees projects they belong to, and the project_role stored here is what
-- the approval engine resolves a "project manager" step against.

CREATE TABLE IF NOT EXISTS projects (
  id                         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id                  BINARY(16)      NOT NULL,
  company_id                 BIGINT UNSIGNED NOT NULL,
  project_number             VARCHAR(30)     NOT NULL,
  name                       VARCHAR(200)    NOT NULL,
  description                TEXT            NULL,
  client_id                  BIGINT UNSIGNED NULL,
  contract_type              VARCHAR(20)     NOT NULL DEFAULT 'lump_sum',
  contract_reference         VARCHAR(100)    NULL,
  contract_sum               DECIMAL(18,2)   NOT NULL DEFAULT 0,
  currency                   CHAR(3)         NOT NULL DEFAULT 'MWK',
  start_date                 DATE            NULL,
  planned_end_date           DATE            NULL,
  actual_end_date            DATE            NULL,
  defects_liability_months   INT             NULL,
  retention_percent          DECIMAL(5,2)    NULL,
  status                     VARCHAR(30)     NOT NULL DEFAULT 'tender',
  project_manager_user_id    BIGINT UNSIGNED NULL,
  project_manager_employee_id BIGINT UNSIGNED NULL,
  region                     VARCHAR(80)     NULL,
  district                   VARCHAR(80)     NULL,
  location_description       VARCHAR(255)    NULL,
  latitude                   DECIMAL(9,6)    NULL,
  longitude                  DECIMAL(9,6)    NULL,
  created_at                 DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                 DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at                 DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_prj_public_id (public_id),
  UNIQUE KEY uq_prj_company_id (company_id, id),
  UNIQUE KEY uq_prj_company_number (company_id, project_number),
  KEY ix_prj_status (company_id, status),
  KEY ix_prj_client (company_id, client_id),
  FULLTEXT KEY ft_prj_name (name),
  CONSTRAINT fk_prj_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_prj_client FOREIGN KEY (company_id, client_id)
    REFERENCES clients (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_prj_pm_user FOREIGN KEY (project_manager_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_prj_pm_employee FOREIGN KEY (project_manager_employee_id)
    REFERENCES employees(id) ON DELETE SET NULL,
  CONSTRAINT chk_prj_contract_type CHECK (contract_type IN
    ('lump_sum','remeasurement','cost_plus','design_build','internal')),
  CONSTRAINT chk_prj_status CHECK (status IN
    ('tender','awarded','mobilising','active','on_hold','practical_completion',
     'defects_liability','closed','cancelled')),
  CONSTRAINT chk_prj_money CHECK (contract_sum >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS project_sites (
  id                      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id               BINARY(16)      NOT NULL,
  company_id              BIGINT UNSIGNED NOT NULL,
  project_id              BIGINT UNSIGNED NOT NULL,
  name                    VARCHAR(150)    NOT NULL,
  address                 VARCHAR(255)    NULL,
  district                VARCHAR(80)     NULL,
  latitude                DECIMAL(9,6)    NULL,
  longitude               DECIMAL(9,6)    NULL,
  contact_name            VARCHAR(150)    NULL,
  contact_phone           VARCHAR(30)     NULL,
  is_default_delivery     TINYINT(1)      NOT NULL DEFAULT 0,
  created_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_psite_public_id (public_id),
  UNIQUE KEY uq_psite_company_id (company_id, id),
  UNIQUE KEY uq_psite_project_name (project_id, name),
  KEY ix_psite_project (company_id, project_id),
  CONSTRAINT fk_psite_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS project_members (
  id           BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id    BINARY(16)      NOT NULL,
  company_id   BIGINT UNSIGNED NOT NULL,
  project_id   BIGINT UNSIGNED NOT NULL,
  user_id      BIGINT UNSIGNED NOT NULL,
  project_role VARCHAR(25)     NOT NULL,
  start_date   DATE            NULL,
  end_date     DATE            NULL,
  created_at   DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at   DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pm_public_id (public_id),
  UNIQUE KEY uq_pm_company_id (company_id, id),
  UNIQUE KEY uq_pm_project_user_role (project_id, user_id, project_role),
  KEY ix_pm_user (company_id, user_id),
  CONSTRAINT fk_pm_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_pm_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT chk_pm_role CHECK (project_role IN
    ('project_manager','site_engineer','site_supervisor','quantity_surveyor',
     'storekeeper','procurement','viewer'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS project_phases (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id     BINARY(16)      NOT NULL,
  company_id    BIGINT UNSIGNED NOT NULL,
  project_id    BIGINT UNSIGNED NOT NULL,
  name          VARCHAR(150)    NOT NULL,
  planned_start DATE            NULL,
  planned_end   DATE            NULL,
  status        VARCHAR(15)     NOT NULL DEFAULT 'planned',
  sort_order    INT             NOT NULL DEFAULT 0,
  created_at    DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at    DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pphase_public_id (public_id),
  UNIQUE KEY uq_pphase_company_id (company_id, id),
  KEY ix_pphase_project (company_id, project_id, sort_order),
  CONSTRAINT fk_pphase_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_pphase_status CHECK (status IN ('planned','active','done','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The approval engine stores a nullable project reference; the foreign key can
-- only exist now that projects does.
-- MySQL doesn't support IF NOT EXISTS for ADD CONSTRAINT, so we use a prepared approach
SET @sql = (SELECT IF(
  (SELECT COUNT(*) FROM information_schema.table_constraints
   WHERE constraint_schema = DATABASE()
   AND constraint_name = 'fk_areq_project'
   AND table_name = 'approval_requests') > 0,
  'SELECT 1',
  CONCAT('ALTER TABLE approval_requests ADD CONSTRAINT fk_areq_project FOREIGN KEY (company_id, project_id) REFERENCES projects (company_id, id) ON DELETE CASCADE')
));
PREPARE stmt FROM @sql;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- +goose Down
-- MySQL doesn't support IF EXISTS for DROP FOREIGN KEY, so we check first
SET @sql = (SELECT IF(
  (SELECT COUNT(*) FROM information_schema.table_constraints
   WHERE constraint_schema = DATABASE()
   AND constraint_name = 'fk_areq_project'
   AND table_name = 'approval_requests') > 0,
  'ALTER TABLE approval_requests DROP FOREIGN KEY fk_areq_project',
  'SELECT 1'
));
PREPARE stmt FROM @sql;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
DROP TABLE IF EXISTS project_phases;
DROP TABLE IF EXISTS project_members;
DROP TABLE IF EXISTS project_sites;
DROP TABLE IF EXISTS projects;
