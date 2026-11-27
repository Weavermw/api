-- +goose Up
-- Site attendance feeds payroll: employees are assigned to project sites and
-- clock in/out daily. The daily row already lives in attendance_records
-- (Phase 3); this adds the site link and the assignment table.

-- site_id is deliberately a plain column, not an FK: attendance history must
-- survive a site being removed, and a composite (company_id, site_id) FK would
-- need ON DELETE SET NULL on a NOT NULL company_id, which MySQL rejects. The
-- denormalized site_name already covers display; site_id is for filtering.
ALTER TABLE attendance_records
  ADD COLUMN site_id BIGINT UNSIGNED NULL AFTER site_name,
  ADD KEY ix_att_site (company_id, project_id, work_date, site_id);

CREATE TABLE employee_site_assignments (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  employee_id           BIGINT UNSIGNED NOT NULL,
  project_id            BIGINT UNSIGNED NOT NULL,
  site_id               BIGINT UNSIGNED NOT NULL,
  assigned_by_user_id   BIGINT UNSIGNED NULL,
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_esa_public_id (public_id),
  UNIQUE KEY uq_esa_company_id (company_id, id),
  UNIQUE KEY uq_esa_employee_site (company_id, employee_id, site_id),
  KEY ix_esa_project (company_id, project_id, site_id),
  CONSTRAINT fk_esa_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_esa_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_esa_project FOREIGN KEY (company_id, project_id) REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_esa_site FOREIGN KEY (company_id, site_id) REFERENCES project_sites (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_esa_assigner FOREIGN KEY (assigned_by_user_id) REFERENCES users (id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE employee_site_assignments;
ALTER TABLE attendance_records
  DROP KEY ix_att_site,
  DROP COLUMN site_id;
