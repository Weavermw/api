-- Phase 4A: projects, sites, members, phases (doc 5.3, 11).
-- The data-scope filter from doc 11 lives in the SQL, not in Go: a caller
-- without projects.view_all only ever rows over projects they belong to.

-- name: ListProjects :many
SELECT p.*, COALESCE(BIN_TO_UUID(u.public_id), '') AS project_manager_user_public_id,
       COALESCE(CONCAT(u.first_name, ' ', u.last_name), '') AS project_manager_name
FROM projects p
LEFT JOIN users u ON u.id = p.project_manager_user_id
WHERE p.company_id = sqlc.arg('company_id')
  AND p.deleted_at IS NULL
  AND (sqlc.arg('view_all') = 1
       OR EXISTS (SELECT 1 FROM project_members pm
                  WHERE pm.company_id = p.company_id AND pm.project_id = p.id
                    AND pm.user_id = sqlc.arg('user_id')
                    AND (pm.end_date IS NULL OR pm.end_date >= CURDATE()))
       OR EXISTS (SELECT 1 FROM site_staff_assignments ssa
                  WHERE ssa.company_id = p.company_id AND ssa.project_id = p.id
                    AND ssa.user_id = sqlc.arg('user_id')))
  AND (sqlc.narg('status') IS NULL OR p.status = sqlc.narg('status'))
  AND (sqlc.narg('client_id') IS NULL OR p.client_id = sqlc.narg('client_id'))
  AND (sqlc.narg('search') IS NULL
       OR p.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.project_number LIKE CONCAT('%', sqlc.narg('search'), '%'))
ORDER BY p.created_at DESC, p.id DESC
LIMIT ? OFFSET ?;

-- name: CountProjects :one
SELECT COUNT(*) AS total
FROM projects p
WHERE p.company_id = sqlc.arg('company_id')
  AND p.deleted_at IS NULL
  AND (sqlc.arg('view_all') = 1
       OR EXISTS (SELECT 1 FROM project_members pm
                  WHERE pm.company_id = p.company_id AND pm.project_id = p.id
                    AND pm.user_id = sqlc.arg('user_id')
                    AND (pm.end_date IS NULL OR pm.end_date >= CURDATE()))
       OR EXISTS (SELECT 1 FROM site_staff_assignments ssa
                  WHERE ssa.company_id = p.company_id AND ssa.project_id = p.id
                    AND ssa.user_id = sqlc.arg('user_id')))
  AND (sqlc.narg('status') IS NULL OR p.status = sqlc.narg('status'))
  AND (sqlc.narg('client_id') IS NULL OR p.client_id = sqlc.narg('client_id'))
  AND (sqlc.narg('search') IS NULL
       OR p.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.project_number LIKE CONCAT('%', sqlc.narg('search'), '%'));

-- The plan limit counts every project the company has ever created; only a
-- soft-deleted row frees its slot. Status does not matter - closed and
-- cancelled work still occupies a seat on the plan.
-- name: CountProjectsForPlanLimit :one
SELECT COUNT(*) AS total
FROM projects p
WHERE p.company_id = ?
  AND p.deleted_at IS NULL;

-- name: GetProjectByPublicID :one
SELECT p.*, c.name AS client_name, c.client_code AS client_code,
       COALESCE(BIN_TO_UUID(u.public_id), '') AS project_manager_user_public_id,
       COALESCE(CONCAT(u.first_name, ' ', u.last_name), '') AS project_manager_name
FROM projects p
LEFT JOIN clients c ON c.company_id = p.company_id AND c.id = p.client_id
LEFT JOIN users u ON u.id = p.project_manager_user_id
WHERE p.company_id = sqlc.arg('company_id')
  AND p.public_id = sqlc.arg('public_id')
  AND p.deleted_at IS NULL;

-- name: GetProjectByID :one
SELECT * FROM projects
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: GetProjectByIDScoped :one
SELECT p.*
FROM projects p
WHERE p.company_id = sqlc.arg('company_id')
  AND p.id = sqlc.arg('id')
  AND p.deleted_at IS NULL
  AND (sqlc.arg('view_all') = 1
       OR EXISTS (SELECT 1 FROM project_members pm
                  WHERE pm.company_id = p.company_id AND pm.project_id = p.id
                    AND pm.user_id = sqlc.arg('user_id')
                    AND (pm.end_date IS NULL OR pm.end_date >= CURDATE()))
       OR EXISTS (SELECT 1 FROM site_staff_assignments ssa
                  WHERE ssa.company_id = p.company_id AND ssa.project_id = p.id
                    AND ssa.user_id = sqlc.arg('user_id')));

-- name: GetProjectByNumber :one
SELECT * FROM projects
WHERE company_id = sqlc.arg('company_id') AND project_number = sqlc.arg('project_number');

-- name: CreateProject :execresult
INSERT INTO projects (
  public_id, company_id, project_number, name, description, client_id,
  contract_type, contract_reference, contract_sum, currency,
  start_date, planned_end_date, actual_end_date,
  defects_liability_months, retention_percent, status,
  project_manager_user_id, project_manager_employee_id,
  region, district, location_description, latitude, longitude
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateProject :exec
UPDATE projects
SET name = ?,
    description = ?,
    client_id = ?,
    contract_type = ?,
    contract_reference = ?,
    currency = ?,
    start_date = ?,
    planned_end_date = ?,
    actual_end_date = ?,
    defects_liability_months = ?,
    retention_percent = ?,
    project_manager_user_id = ?,
    project_manager_employee_id = ?,
    region = ?,
    district = ?,
    location_description = ?,
    latitude = ?,
    longitude = ?,
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: UpdateProjectStatus :exec
UPDATE projects
SET status = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- Kept in sync when a project_members row with the project_manager role is
-- added or ended, so the project's manager field always reflects the team.
-- name: SetProjectManagerUser :exec
UPDATE projects
SET project_manager_user_id = sqlc.narg('user_id'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- Set by the 4B budget sync when a BOQ revision is approved (doc 6.2 rule 4).
-- name: UpdateProjectContractSum :exec
UPDATE projects
SET contract_sum = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- name: ApplyBoqRevisionScheduleImpact :execresult
UPDATE projects
SET planned_end_date = DATE_ADD(planned_end_date, INTERVAL CAST(sqlc.arg('days') AS SIGNED) DAY),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id')
  AND id = sqlc.arg('id')
  AND deleted_at IS NULL
  AND planned_end_date IS NOT NULL
  AND DATE_ADD(planned_end_date, INTERVAL CAST(sqlc.arg('days') AS SIGNED) DAY) >= COALESCE(start_date, '1000-01-01');

-- name: SoftDeleteProject :exec
UPDATE projects SET deleted_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND deleted_at IS NULL;

-- Sites

-- name: ListProjectSites :many
SELECT * FROM project_sites
WHERE project_sites.company_id = sqlc.arg('company_id') AND project_sites.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('scope_user_id') = 0 OR project_sites.id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY is_default_delivery DESC, name;

-- name: GetProjectSite :one
SELECT * FROM project_sites
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetProjectSiteByPublicID :one
SELECT * FROM project_sites
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateProjectSite :execresult
INSERT INTO project_sites (
  public_id, company_id, project_id, name, address, district,
  latitude, longitude, contact_name, contact_phone, is_default_delivery
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateProjectSite :exec
UPDATE project_sites
SET name = ?, address = ?, district = ?,
    latitude = ?, longitude = ?,
    contact_name = ?, contact_phone = ?,
    is_default_delivery = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteProjectSite :exec
DELETE FROM project_sites
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: ClearDefaultProjectSite :exec
UPDATE project_sites SET is_default_delivery = 0
WHERE company_id = sqlc.arg('company_id') AND project_id = sqlc.arg('project_id') AND is_default_delivery = 1;

-- Members

-- name: ListProjectMembers :many
SELECT pm.*, u.public_id AS user_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS user_name, u.email AS user_email
FROM project_members pm
JOIN users u ON u.id = pm.user_id
WHERE pm.company_id = sqlc.arg('company_id') AND pm.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('include_inactive') = 1 OR pm.end_date IS NULL OR pm.end_date >= CURDATE())
ORDER BY pm.project_role, user_name;

-- name: AddProjectMember :execresult
INSERT INTO project_members (public_id, company_id, project_id, user_id, project_role, start_date, end_date)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- (project, user, role) is unique even after a membership ends, so re-adding
-- the same person to the same role reopens the ended row instead of inserting.
-- name: ReactivateProjectMember :execrows
UPDATE project_members
SET end_date = NULL, start_date = ?, updated_at = NOW(6)
WHERE company_id = ?
  AND project_id = ?
  AND user_id = ?
  AND project_role = ?
  AND end_date IS NOT NULL;

-- name: GetProjectMemberPublicIDByKey :one
SELECT public_id FROM project_members
WHERE company_id = ? AND project_id = ? AND user_id = ? AND project_role = ?;

-- name: GetProjectMember :one
SELECT * FROM project_members
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: EndProjectMember :exec
UPDATE project_members SET end_date = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: RemoveProjectMember :exec
DELETE FROM project_members
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- The approval engine resolves project roles through project membership. The
-- assigned project manager is stored directly on projects, so include that
-- assignment as well as an explicit project_members row.
-- name: HasActiveProjectRole :one
SELECT
  (SELECT COUNT(*) FROM project_members pm
   WHERE pm.company_id = sqlc.arg('company_id')
     AND pm.project_id = sqlc.arg('project_id')
     AND pm.user_id = sqlc.narg('user_id')
     AND pm.project_role = sqlc.arg('project_role')
     AND (pm.end_date IS NULL OR pm.end_date >= CURDATE()))
  +
  (SELECT COUNT(*) FROM projects p
   WHERE sqlc.arg('project_role') = 'project_manager'
     AND p.company_id = sqlc.arg('company_id')
     AND p.id = sqlc.arg('project_id')
     AND p.project_manager_user_id = sqlc.narg('user_id')) AS matched;

-- Phases

-- name: ListProjectPhases :many
SELECT * FROM project_phases
WHERE company_id = sqlc.arg('company_id') AND project_id = sqlc.arg('project_id')
ORDER BY sort_order, id;

-- name: CreateProjectPhase :execresult
INSERT INTO project_phases (public_id, company_id, project_id, name, planned_start, planned_end, status, sort_order)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateProjectPhase :exec
UPDATE project_phases
SET name = ?, planned_start = ?, planned_end = ?, status = ?, sort_order = ?, updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: DeleteProjectPhase :exec
DELETE FROM project_phases
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: GetProjectMemberByPublicID :one
SELECT * FROM project_members
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetProjectPhaseByPublicID :one
SELECT * FROM project_phases
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: ListProjectMemberEmailsByRole :many
SELECT DISTINCT u.email, u.first_name, u.last_name
FROM project_members pm
JOIN users u ON u.id = pm.user_id
WHERE pm.company_id = sqlc.arg('company_id')
  AND pm.project_id = sqlc.arg('project_id')
  AND pm.project_role = sqlc.arg('project_role')
  AND (pm.end_date IS NULL OR pm.end_date >= CURDATE());
