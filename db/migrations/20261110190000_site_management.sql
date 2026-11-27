-- +goose Up
-- Construction site operations: requests, reporting periods, milestones and
-- an append-only progress trail. Existing project/site, approval and document
-- tables remain the source of truth for those relationships.

ALTER TABLE project_sites
  ADD UNIQUE KEY uq_psite_project_ref (company_id, project_id, id);

CREATE TABLE site_requests (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  project_id            BIGINT UNSIGNED NOT NULL,
  site_id               BIGINT UNSIGNED NOT NULL,
  request_number        VARCHAR(40)     NOT NULL,
  request_type          VARCHAR(25)     NOT NULL,
  priority              VARCHAR(12)     NOT NULL DEFAULT 'normal',
  title                 VARCHAR(200)    NOT NULL,
  description           TEXT            NOT NULL,
  required_by           DATE            NULL,
  estimated_cost        DECIMAL(18,2)   NOT NULL DEFAULT 0,
  status                VARCHAR(15)     NOT NULL DEFAULT 'draft',
  approval_request_id   BIGINT UNSIGNED NULL,
  resolution            VARCHAR(1000)   NULL,
  requested_by_user_id  BIGINT UNSIGNED NOT NULL,
  resolved_by_user_id   BIGINT UNSIGNED NULL,
  submitted_at          DATETIME(6)     NULL,
  resolved_at           DATETIME(6)     NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sreq_public_id (public_id),
  UNIQUE KEY uq_sreq_company_id (company_id, id),
  UNIQUE KEY uq_sreq_number (company_id, request_number),
  UNIQUE KEY uq_sreq_approval (company_id, approval_request_id),
  KEY ix_sreq_project_status (company_id, project_id, status, created_at),
  KEY ix_sreq_site (company_id, site_id, created_at),
  CONSTRAINT fk_sreq_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_sreq_site FOREIGN KEY (company_id, project_id, site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sreq_approval FOREIGN KEY (company_id, approval_request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_sreq_requester FOREIGN KEY (requested_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_sreq_resolver FOREIGN KEY (resolved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_sreq_type CHECK (request_type IN
    ('material','plant','labour','information','inspection','variation','access','other')),
  CONSTRAINT chk_sreq_priority CHECK (priority IN ('low','normal','high','urgent')),
  CONSTRAINT chk_sreq_status CHECK (status IN ('draft','pending','approved','rejected','cancelled')),
  CONSTRAINT chk_sreq_cost CHECK (estimated_cost >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE site_reports (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  project_id            BIGINT UNSIGNED NOT NULL,
  site_id               BIGINT UNSIGNED NOT NULL,
  report_number         VARCHAR(40)     NOT NULL,
  period_type           VARCHAR(10)     NOT NULL,
  period_start          DATE            NOT NULL,
  period_end            DATE            NOT NULL,
  status                VARCHAR(15)     NOT NULL DEFAULT 'draft',
  approval_request_id   BIGINT UNSIGNED NULL,
  weather               VARCHAR(120)    NULL,
  workforce_count       INT UNSIGNED    NOT NULL DEFAULT 0,
  work_completed        TEXT            NOT NULL,
  issues_and_delays     TEXT            NULL,
  safety_incidents      INT UNSIGNED    NOT NULL DEFAULT 0,
  next_period_plan      TEXT            NULL,
  progress_percent      DECIMAL(5,2)    NULL,
  submitted_by_user_id  BIGINT UNSIGNED NOT NULL,
  submitted_at          DATETIME(6)     NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_srep_public_id (public_id),
  UNIQUE KEY uq_srep_company_id (company_id, id),
  UNIQUE KEY uq_srep_number (company_id, report_number),
  UNIQUE KEY uq_srep_approval (company_id, approval_request_id),
  UNIQUE KEY uq_srep_period (company_id, site_id, period_type, period_start, period_end),
  KEY ix_srep_project_period (company_id, project_id, period_start, period_end),
  CONSTRAINT fk_srep_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_srep_site FOREIGN KEY (company_id, project_id, site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_srep_approval FOREIGN KEY (company_id, approval_request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_srep_submitter FOREIGN KEY (submitted_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_srep_period CHECK (period_type IN ('weekly','monthly')),
  CONSTRAINT chk_srep_status CHECK (status IN ('draft','pending','approved','rejected')),
  CONSTRAINT chk_srep_dates CHECK (period_end >= period_start),
  CONSTRAINT chk_srep_progress CHECK (progress_percent IS NULL OR (progress_percent >= 0 AND progress_percent <= 100))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE site_milestones (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  project_id            BIGINT UNSIGNED NOT NULL,
  site_id               BIGINT UNSIGNED NULL,
  title                 VARCHAR(200)    NOT NULL,
  description           TEXT            NULL,
  planned_start         DATE            NULL,
  planned_end           DATE            NULL,
  actual_start          DATE            NULL,
  actual_end            DATE            NULL,
  progress_percent      DECIMAL(5,2)    NOT NULL DEFAULT 0,
  status                VARCHAR(15)     NOT NULL DEFAULT 'planned',
  sort_order            INT             NOT NULL DEFAULT 0,
  created_by_user_id    BIGINT UNSIGNED NOT NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_smilestone_public_id (public_id),
  UNIQUE KEY uq_smilestone_company_id (company_id, id),
  KEY ix_smilestone_project (company_id, project_id, sort_order, planned_start),
  KEY ix_smilestone_site (company_id, site_id),
  CONSTRAINT fk_smilestone_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_smilestone_site FOREIGN KEY (company_id, project_id, site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_smilestone_creator FOREIGN KEY (created_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_smilestone_status CHECK (status IN ('planned','in_progress','completed','blocked','cancelled')),
  CONSTRAINT chk_smilestone_progress CHECK (progress_percent >= 0 AND progress_percent <= 100),
  CONSTRAINT chk_smilestone_dates CHECK (
    (planned_start IS NULL OR planned_end IS NULL OR planned_end >= planned_start)
    AND (actual_start IS NULL OR actual_end IS NULL OR actual_end >= actual_start)
  )
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE site_milestone_updates (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id            BIGINT UNSIGNED NOT NULL,
  milestone_id          BIGINT UNSIGNED NOT NULL,
  progress_percent      DECIMAL(5,2)    NOT NULL,
  status                VARCHAR(15)     NOT NULL,
  note                  VARCHAR(1000)   NULL,
  recorded_by_user_id   BIGINT UNSIGNED NOT NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_smu_milestone (company_id, milestone_id, created_at),
  CONSTRAINT fk_smu_milestone FOREIGN KEY (company_id, milestone_id)
    REFERENCES site_milestones (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_smu_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_smu_progress CHECK (progress_percent >= 0 AND progress_percent <= 100),
  CONSTRAINT chk_smu_status CHECK (status IN ('planned','in_progress','completed','blocked','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO permissions (code, module, description) VALUES
  ('sites.view',             'sites', 'View site requests, reports and milestones'),
  ('sites.requests.create',  'sites', 'Raise site requests'),
  ('sites.reports.create',   'sites', 'Create and submit weekly and monthly site reports'),
  ('sites.milestones.manage','sites', 'Create milestones and record progress'),
  ('sites.requests.approve', 'sites', 'Approve site requests and site reports');

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN
  ('sites.view','sites.requests.create','sites.reports.create','sites.milestones.manage','sites.requests.approve')
WHERE r.is_system = 1 AND r.code IN ('owner','admin','project_manager')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id=r.id AND rp.permission_id=p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code IN
  ('sites.view','sites.requests.create','sites.reports.create','sites.milestones.manage')
WHERE r.is_system = 1 AND r.code IN ('site_engineer','site_supervisor')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id=r.id AND rp.permission_id=p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code = 'sites.view'
WHERE r.is_system = 1 AND r.code IN ('quantity_surveyor','storekeeper','procurement','viewer','accountant')
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id=r.id AND rp.permission_id=p.id);

-- Site requests and site reports are approval-engine entities, but the
-- business rows own the authoritative state. The callback keeps both in sync.
-- +goose Down
DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id=rp.permission_id
WHERE p.code IN ('sites.view','sites.requests.create','sites.reports.create','sites.milestones.manage','sites.requests.approve');
DELETE FROM permissions
WHERE code IN ('sites.view','sites.requests.create','sites.reports.create','sites.milestones.manage','sites.requests.approve');
DROP TABLE IF EXISTS site_milestone_updates;
DROP TABLE IF EXISTS site_milestones;
DROP TABLE IF EXISTS site_reports;
DROP TABLE IF EXISTS site_requests;
ALTER TABLE project_sites DROP INDEX uq_psite_project_ref;
