-- +goose Up
-- Site staff assignments: supervisor, clerk, engineer per site
-- This enables role-based site visibility - users assigned to a site can only see that site

CREATE TABLE site_staff_assignments (
  id                    BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id             BINARY(16)      NOT NULL,
  company_id            BIGINT UNSIGNED NOT NULL,
  project_id            BIGINT UNSIGNED NOT NULL,
  site_id               BIGINT UNSIGNED NOT NULL,
  user_id               BIGINT UNSIGNED NOT NULL,
  role                  VARCHAR(20)     NOT NULL,
  assigned_by_user_id   BIGINT UNSIGNED NOT NULL,
  assigned_at           DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  created_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at            DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_site_staff_public_id (public_id),
  UNIQUE KEY uq_site_staff_company_id (company_id, id),
  UNIQUE KEY uq_site_staff_site_user (company_id, site_id, user_id),
  KEY ix_site_staff_project (company_id, project_id, site_id),
  KEY ix_site_staff_user (company_id, user_id),
  CONSTRAINT fk_site_staff_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_site_staff_site FOREIGN KEY (company_id, project_id, site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_site_staff_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT fk_site_staff_assigner FOREIGN KEY (assigned_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_site_staff_role CHECK (role IN ('site_supervisor','site_clerk','site_engineer'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Permission to manage site staff
INSERT INTO permissions (code, module, description) VALUES
  ('sites.staff.manage', 'sites', 'Assign staff to sites (supervisor, clerk, engineer)');

-- Grant site staff management to owner, admin, and project_manager
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r JOIN permissions p ON p.code = 'sites.staff.manage'
WHERE r.is_system = 1 AND r.code IN ('owner','admin','project_manager')
AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id=r.id AND rp.permission_id=p.id);

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id=rp.permission_id
WHERE p.code = 'sites.staff.manage';
DELETE FROM permissions WHERE code = 'sites.staff.manage';
DROP TABLE IF EXISTS site_staff_assignments;
