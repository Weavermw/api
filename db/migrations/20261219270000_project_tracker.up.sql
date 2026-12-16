CREATE TABLE IF NOT EXISTS project_tracker_tasks (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id          BINARY(16)      NOT NULL,
  company_id         BIGINT UNSIGNED NOT NULL,
  project_id         BIGINT UNSIGNED NOT NULL,
  phase_id           BIGINT UNSIGNED NULL,
  title              VARCHAR(200)    NOT NULL,
  description        TEXT            NULL,
  assignee_user_id   BIGINT UNSIGNED NULL,
  status             VARCHAR(20)     NOT NULL DEFAULT 'not_started',
  priority           VARCHAR(10)     NOT NULL DEFAULT 'normal',
  progress_percent   DECIMAL(5,2)    NOT NULL DEFAULT 0,
  planned_start      DATE            NULL,
  planned_end        DATE            NULL,
  actual_start       DATE            NULL,
  actual_end         DATE            NULL,
  estimated_hours    DECIMAL(8,2)    NULL,
  sort_order         INT             NOT NULL DEFAULT 0,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ptask_public_id (public_id),
  UNIQUE KEY uq_ptask_company_id (company_id, id),
  UNIQUE KEY uq_ptask_company_project_id (company_id, project_id, id),
  KEY ix_ptask_project_status (company_id, project_id, status, planned_end),
  KEY ix_ptask_phase_order (company_id, phase_id, sort_order),
  KEY ix_ptask_assignee (company_id, project_id, assignee_user_id),
  CONSTRAINT fk_ptask_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ptask_phase FOREIGN KEY (company_id, phase_id)
    REFERENCES project_phases (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_ptask_assignee FOREIGN KEY (assignee_user_id)
    REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_ptask_creator FOREIGN KEY (created_by_user_id)
    REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_ptask_status CHECK (status IN
    ('not_started','in_progress','blocked','completed','cancelled')),
  CONSTRAINT chk_ptask_priority CHECK (priority IN ('low','normal','high','urgent')),
  CONSTRAINT chk_ptask_progress CHECK (progress_percent BETWEEN 0 AND 100),
  CONSTRAINT chk_ptask_dates CHECK
    (planned_start IS NULL OR planned_end IS NULL OR planned_end >= planned_start),
  CONSTRAINT chk_ptask_actual_dates CHECK
    (actual_start IS NULL OR actual_end IS NULL OR actual_end >= actual_start),
  CONSTRAINT chk_ptask_estimated_hours CHECK
    (estimated_hours IS NULL OR estimated_hours > 0),
  CONSTRAINT chk_ptask_sort_order CHECK (sort_order >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS project_tracker_task_dependencies (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id         BIGINT UNSIGNED NOT NULL,
  project_id         BIGINT UNSIGNED NOT NULL,
  task_id            BIGINT UNSIGNED NOT NULL,
  depends_on_task_id BIGINT UNSIGNED NOT NULL,
  created_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ptdep_task_dependency (company_id, task_id, depends_on_task_id),
  KEY ix_ptdep_dependency (company_id, project_id, depends_on_task_id),
  CONSTRAINT fk_ptdep_task FOREIGN KEY (company_id, project_id, task_id)
    REFERENCES project_tracker_tasks (company_id, project_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ptdep_dependency FOREIGN KEY (company_id, project_id, depends_on_task_id)
    REFERENCES project_tracker_tasks (company_id, project_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ptdep_creator FOREIGN KEY (created_by_user_id)
    REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_ptdep_not_self CHECK (task_id <> depends_on_task_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS project_tracker_task_updates (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id         BIGINT UNSIGNED NOT NULL,
  task_id            BIGINT UNSIGNED NOT NULL,
  status             VARCHAR(20)     NOT NULL,
  progress_percent   DECIMAL(5,2)    NOT NULL,
  note               VARCHAR(1000)   NULL,
  recorded_by_user_id BIGINT UNSIGNED NOT NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_ptupdate_task_created (company_id, task_id, created_at),
  CONSTRAINT fk_ptupdate_task FOREIGN KEY (company_id, task_id)
    REFERENCES project_tracker_tasks (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ptupdate_recorder FOREIGN KEY (recorded_by_user_id)
    REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_ptupdate_status CHECK (status IN
    ('not_started','in_progress','blocked','completed','cancelled')),
  CONSTRAINT chk_ptupdate_progress CHECK (progress_percent BETWEEN 0 AND 100)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
