-- Site requests

-- name: ListSiteRequests :many
SELECT sr.*, s.name AS site_name, BIN_TO_UUID(s.public_id) AS site_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS requester_name,
       pr.requisition_number AS pr_number, pr.status AS pr_status, COALESCE(BIN_TO_UUID(pr.public_id), '') AS pr_public_id
FROM site_requests sr
JOIN project_sites s ON s.company_id = sr.company_id AND s.id = sr.site_id
JOIN users u ON u.id = sr.requested_by_user_id
LEFT JOIN purchase_requisitions pr ON pr.company_id = sr.company_id AND pr.site_request_id = sr.id
WHERE sr.company_id = sqlc.arg('company_id')
  AND sr.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('site_id') = 0 OR sr.site_id = sqlc.arg('site_id'))
  AND (sqlc.arg('scope_user_id') = 0 OR sr.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY sr.created_at DESC, sr.id DESC
LIMIT ? OFFSET ?;

-- name: CountSiteRequests :one
SELECT COUNT(*) FROM site_requests
WHERE site_requests.company_id = sqlc.arg('company_id') AND site_requests.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('site_id') = 0 OR site_requests.site_id = sqlc.arg('site_id'))
  AND (sqlc.arg('scope_user_id') = 0 OR site_requests.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')));

-- Procurement's Project Material Requests list includes material-type requests
-- raised from Site Management, scoped to the caller's accessible projects.
-- name: ListProcurementSiteMaterialRequests :many
SELECT sr.id, sr.public_id, sr.request_number, sr.title, sr.status, sr.priority,
       sr.required_by, sr.created_at, p.project_number, p.name AS project_name,
       s.name AS site_name, CONCAT(u.first_name, ' ', u.last_name) AS requested_by_name,
       pr.public_id AS requisition_public_id,
       COALESCE(pr.requisition_number, '') AS requisition_number,
       (SELECT COUNT(*) FROM site_request_items i
        WHERE i.company_id = sr.company_id AND i.request_id = sr.id) AS line_count
FROM site_requests sr
JOIN projects p ON p.company_id = sr.company_id AND p.id = sr.project_id AND p.deleted_at IS NULL
JOIN project_sites s ON s.company_id = sr.company_id AND s.project_id = sr.project_id AND s.id = sr.site_id
JOIN users u ON u.id = sr.requested_by_user_id
LEFT JOIN purchase_requisitions pr ON pr.company_id = sr.company_id AND pr.site_request_id = sr.id
WHERE sr.company_id = sqlc.arg('company_id')
  AND sr.request_type = 'material'
  AND (sqlc.narg('status') IS NULL OR sr.status = sqlc.narg('status'))
  AND (sqlc.narg('search') IS NULL
       OR sr.request_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR sr.title LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.project_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR s.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR CONCAT(u.first_name, ' ', u.last_name) LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = sr.company_id AND pm.project_id = sr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())))
ORDER BY sr.created_at DESC, sr.id DESC
LIMIT ? OFFSET ?;

-- name: CountProcurementSiteMaterialRequests :one
SELECT COUNT(*)
FROM site_requests sr
JOIN projects p ON p.company_id = sr.company_id AND p.id = sr.project_id AND p.deleted_at IS NULL
JOIN project_sites s ON s.company_id = sr.company_id AND s.project_id = sr.project_id AND s.id = sr.site_id
JOIN users u ON u.id = sr.requested_by_user_id
WHERE sr.company_id = sqlc.arg('company_id')
  AND sr.request_type = 'material'
  AND (sqlc.narg('status') IS NULL OR sr.status = sqlc.narg('status'))
  AND (sqlc.narg('search') IS NULL
       OR sr.request_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR sr.title LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.project_number LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR p.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR s.name LIKE CONCAT('%', sqlc.narg('search'), '%')
       OR CONCAT(u.first_name, ' ', u.last_name) LIKE CONCAT('%', sqlc.narg('search'), '%'))
  AND (sqlc.arg('view_all') = 1 OR EXISTS (
        SELECT 1 FROM project_members pm
        WHERE pm.company_id = sr.company_id AND pm.project_id = sr.project_id
          AND pm.user_id = sqlc.narg('member_user_id')
          AND (pm.end_date IS NULL OR pm.end_date >= CURDATE())));

-- name: GetSiteRequestByPublicID :one
SELECT * FROM site_requests
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetSiteRequestByApprovalID :one
SELECT * FROM site_requests
WHERE company_id = sqlc.arg('company_id')
  AND approval_request_id = sqlc.arg('approval_request_id');

-- name: CreateSiteRequest :execresult
INSERT INTO site_requests (
  public_id, company_id, project_id, site_id, request_number, request_type,
  priority, title, description, required_by, estimated_cost, requested_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetSiteRequestApproval :exec
UPDATE site_requests
SET status = ?, approval_request_id = ?, submitted_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status IN ('draft', 'returned');

-- name: UpdateSiteRequestApprovalOutcome :exec
UPDATE site_requests
SET status = ?, resolved_by_user_id = ?, resolved_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND approval_request_id = ?;

-- name: ReturnSiteRequestForChanges :exec
UPDATE site_requests
SET status = 'returned', resolution = ?, resolved_by_user_id = ?, resolved_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND approval_request_id = ?;

-- name: ResetSiteRequestAfterApprovalCancel :exec
UPDATE site_requests
SET status = 'draft', approval_request_id = NULL, submitted_at = NULL,
    resolved_by_user_id = NULL, resolved_at = NULL, updated_at = NOW(6)
WHERE company_id = ? AND approval_request_id = ?;

-- Site request line items

-- name: InsertSiteRequestItem :exec
INSERT INTO site_request_items (company_id, request_id, item_number, description, quantity, unit_code)
VALUES (?, ?, ?, ?, ?, ?);

-- name: ListSiteRequestItems :many
SELECT id, item_number, description, quantity, unit_code
FROM site_request_items
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id')
ORDER BY item_number, id;

-- name: ListSiteRequestItemsForRequests :many
SELECT request_id, id, item_number, description, quantity, unit_code
FROM site_request_items
WHERE company_id = sqlc.arg('company_id') AND request_id IN (sqlc.slice('request_ids'))
ORDER BY request_id, item_number, id;

-- Site reports

-- name: ListSiteReports :many
SELECT sr.*, s.name AS site_name, BIN_TO_UUID(s.public_id) AS site_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS author_name
FROM site_reports sr
JOIN project_sites s ON s.company_id = sr.company_id AND s.id = sr.site_id
JOIN users u ON u.id = sr.submitted_by_user_id
WHERE sr.company_id = sqlc.arg('company_id')
  AND sr.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('site_id') = 0 OR sr.site_id = sqlc.arg('site_id'))
  AND (sqlc.arg('scope_user_id') = 0 OR sr.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY sr.period_start DESC, sr.created_at DESC, sr.id DESC
LIMIT ? OFFSET ?;

-- name: CountSiteReports :one
SELECT COUNT(*) FROM site_reports
WHERE site_reports.company_id = sqlc.arg('company_id') AND site_reports.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('site_id') = 0 OR site_reports.site_id = sqlc.arg('site_id'))
  AND (sqlc.arg('scope_user_id') = 0 OR site_reports.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')));

-- name: GetSiteReportByPublicID :one
SELECT * FROM site_reports
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetSiteReportByApprovalID :one
SELECT * FROM site_reports
WHERE company_id = sqlc.arg('company_id')
  AND approval_request_id = sqlc.arg('approval_request_id');

-- name: CreateSiteReport :execresult
INSERT INTO site_reports (
  public_id, company_id, project_id, site_id, report_number, period_type,
  period_start, period_end, weather, workforce_count, work_completed,
  issues_and_delays, safety_incidents, next_period_plan, progress_percent,
  submitted_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: SetSiteReportApproval :exec
UPDATE site_reports
SET status = ?, approval_request_id = ?, submitted_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND id = ? AND status IN ('draft', 'returned');

-- name: UpdateSiteReportApprovalOutcome :exec
UPDATE site_reports
SET status = ?, updated_at = NOW(6)
WHERE company_id = ? AND approval_request_id = ?;

-- name: ReturnSiteReportForChanges :exec
UPDATE site_reports
SET status = 'returned', resolution = ?, updated_at = NOW(6)
WHERE company_id = ? AND approval_request_id = ?;

-- name: ResetSiteReportAfterApprovalCancel :exec
UPDATE site_reports
SET status = 'draft', approval_request_id = NULL, submitted_at = NULL, updated_at = NOW(6)
WHERE company_id = ? AND approval_request_id = ?;

-- Milestones and their immutable progress history

-- name: ListSiteMilestones :many
SELECT sm.*, COALESCE(s.name, 'Project wide') AS site_name
FROM site_milestones sm
LEFT JOIN project_sites s ON s.company_id = sm.company_id AND s.id = sm.site_id
WHERE sm.company_id = sqlc.arg('company_id') AND sm.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('site_id') = 0 OR sm.site_id = sqlc.arg('site_id') OR sm.site_id IS NULL)
  AND (sm.site_id IS NULL OR sqlc.arg('scope_user_id') = 0 OR sm.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY sm.sort_order, sm.planned_start, sm.id
LIMIT ? OFFSET ?;

-- name: CountSiteMilestones :one
SELECT COUNT(*) FROM site_milestones
WHERE site_milestones.company_id = sqlc.arg('company_id') AND site_milestones.project_id = sqlc.arg('project_id')
  AND (sqlc.arg('site_id') = 0 OR site_milestones.site_id = sqlc.arg('site_id') OR site_milestones.site_id IS NULL)
  AND (site_milestones.site_id IS NULL OR sqlc.arg('scope_user_id') = 0 OR site_milestones.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.project_id = sqlc.arg('scope_project_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')));

-- name: GetSiteMilestoneByPublicID :one
SELECT * FROM site_milestones
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateSiteMilestone :execresult
INSERT INTO site_milestones (
  public_id, company_id, project_id, site_id, title, description,
  planned_start, planned_end, progress_percent, status, sort_order, created_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, 'planned', ?, ?);

-- name: UpdateSiteMilestoneProgress :exec
UPDATE site_milestones
SET progress_percent = ?, status = ?,
    actual_start = CASE WHEN ? > 0 AND actual_start IS NULL THEN CURDATE() ELSE actual_start END,
    actual_end = CASE WHEN ? = 100 THEN COALESCE(actual_end, CURDATE()) ELSE actual_end END,
    updated_at = NOW(6)
WHERE company_id = ? AND id = ?;

-- name: InsertSiteMilestoneUpdate :exec
INSERT INTO site_milestone_updates (
  company_id, milestone_id, progress_percent, status, note, recorded_by_user_id
) VALUES (?, ?, ?, ?, ?, ?);

-- name: ListSiteMilestoneUpdates :many
SELECT smu.*, CONCAT(u.first_name, ' ', u.last_name) AS recorder_name
FROM site_milestone_updates smu
JOIN users u ON u.id = smu.recorded_by_user_id
WHERE smu.company_id = sqlc.arg('company_id')
  AND smu.milestone_id = sqlc.arg('milestone_id')
ORDER BY smu.created_at DESC, smu.id DESC;

-- Shared Documents library integration. The target entity id is always resolved
-- server-side and document_links remains the canonical relationship table.

-- name: GetSiteRequestIDByPublicID :one
SELECT id FROM site_requests
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetSiteReportIDByPublicID :one
SELECT id FROM site_reports
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetSiteMilestoneIDByPublicID :one
SELECT id FROM site_milestones
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetDocumentForSiteLink :one
SELECT id, public_id, title, document_number, status, confidentiality
FROM documents
WHERE company_id = sqlc.arg('company_id')
  AND public_id = sqlc.arg('public_id') AND deleted_at IS NULL;

-- name: ListSiteRecordDocuments :many
SELECT d.public_id, d.title, d.document_number, d.status, d.confidentiality,
       d.id AS document_id, v.version_number AS current_version_number,
       fl.original_name AS file_name
FROM document_links dl
JOIN documents d ON d.company_id = dl.company_id AND d.id = dl.document_id
LEFT JOIN document_versions v ON v.company_id = d.company_id AND v.id = d.current_version_id
LEFT JOIN files fl ON fl.company_id = v.company_id AND fl.id = v.file_id
WHERE dl.company_id = sqlc.arg('company_id')
  AND dl.entity_type = sqlc.arg('entity_type')
  AND dl.entity_id = sqlc.arg('entity_id')
  AND d.deleted_at IS NULL
  AND (
       d.confidentiality = 'internal'
       OR d.owner_user_id = sqlc.arg('user_id')
       OR d.created_by_user_id = sqlc.arg('user_id')
       OR sqlc.arg('can_view_restricted') = 1
       OR EXISTS (
         SELECT 1 FROM document_shares ds
         WHERE ds.company_id = d.company_id AND ds.document_id = d.id
           AND (ds.user_id = sqlc.arg('share_user_id') OR ds.role_id = sqlc.arg('share_role_id'))
       )
  )
ORDER BY d.updated_at DESC, d.id DESC;

-- name: CreateSiteRecordDocumentLink :exec
INSERT INTO document_links (company_id, document_id, entity_type, entity_id)
VALUES (?, ?, ?, ?);

-- name: DeleteSiteRecordDocumentLink :exec
DELETE FROM document_links
WHERE company_id = ? AND document_id = ? AND entity_type = ? AND entity_id = ?;

-- name: GetSiteRecordDocumentLink :one
SELECT dl.document_id
FROM document_links dl
WHERE dl.company_id = sqlc.arg('company_id')
  AND dl.entity_type = sqlc.arg('entity_type')
  AND dl.entity_id = sqlc.arg('entity_id')
  AND dl.document_id = sqlc.arg('document_id');

-- Site staff assignments

-- name: ListSiteStaff :many
SELECT ssa.*, BIN_TO_UUID(ssa.public_id) AS public_id,
       BIN_TO_UUID(u.public_id) AS user_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS user_name,
       u.email AS user_email,
       ps.name AS site_name,
       BIN_TO_UUID(ps.public_id) AS site_public_id
FROM site_staff_assignments ssa
JOIN users u ON u.id = ssa.user_id
JOIN project_sites ps ON ps.company_id = ssa.company_id AND ps.id = ssa.site_id
WHERE ssa.company_id = sqlc.arg('company_id')
  AND ssa.project_id = sqlc.arg('scope_project_id')
ORDER BY ssa.created_at DESC;

-- name: GetSiteStaffByPublicID :one
SELECT * FROM site_staff_assignments
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: CreateSiteStaffAssignment :execresult
INSERT INTO site_staff_assignments (
  public_id, company_id, project_id, site_id, user_id, role, assigned_by_user_id
) VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: DeleteSiteStaffAssignment :exec
DELETE FROM site_staff_assignments
WHERE company_id = ? AND public_id = ?;

-- name: GetUserAssignedSites :many
SELECT ps.id, ps.public_id, ps.name, ps.address, ps.district,
       BIN_TO_UUID(ps.public_id) AS site_public_id,
       ssa.role AS user_role
FROM site_staff_assignments ssa
JOIN project_sites ps ON ps.company_id = ssa.company_id AND ps.id = ssa.site_id
WHERE ssa.company_id = sqlc.arg('company_id')
  AND ssa.user_id = sqlc.arg('user_id')
ORDER BY ps.name;

-- name: ListCallerAssignedSiteIDs :many
SELECT ssa.site_id
FROM site_staff_assignments ssa
WHERE ssa.company_id = sqlc.arg('company_id')
  AND ssa.project_id = sqlc.arg('scope_project_id')
  AND ssa.user_id = sqlc.arg('user_id');

-- name: GetSiteRequestByID :one
SELECT * FROM site_requests
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Site request procurement lifecycle: draft -> sent -> delivered -> received.
-- name: SendSiteRequestToProcurement :execresult
UPDATE site_requests
SET status = 'sent', sent_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'draft';

-- name: MarkSiteRequestDelivered :execresult
UPDATE site_requests
SET status = 'delivered', delivered_at = NOW(6), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'sent';

-- name: ReceiveSiteRequest :execresult
UPDATE site_requests
SET status = 'received', received_at = NOW(6), received_by_user_id = sqlc.arg('received_by_user_id'), updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status = 'delivered';

-- name: UpdateSiteRequestDraft :execresult
UPDATE site_requests
SET request_type = sqlc.arg('request_type'), priority = sqlc.arg('priority'),
    title = sqlc.arg('title'), description = sqlc.arg('description'),
    required_by = sqlc.narg('required_by'), estimated_cost = sqlc.arg('estimated_cost'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status IN ('draft', 'returned');

-- name: DeleteSiteRequestItems :exec
DELETE FROM site_request_items
WHERE company_id = sqlc.arg('company_id') AND request_id = sqlc.arg('request_id');

-- name: DeleteSiteRequest :execresult
DELETE FROM site_requests
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id') AND status IN ('draft', 'returned');

-- HR routed requests: approved labour/access site requests awaiting HR action.
-- A request leaves the queue once resolution is set (marked fulfilled).

-- name: ListHRRoutedSiteRequests :many
SELECT sr.*, s.name AS site_name, BIN_TO_UUID(s.public_id) AS site_public_id,
       BIN_TO_UUID(p.public_id) AS project_public_id, p.project_number, p.name AS project_name,
       CONCAT(u.first_name, ' ', u.last_name) AS requester_name
FROM site_requests sr
JOIN project_sites s ON s.company_id = sr.company_id AND s.id = sr.site_id
JOIN projects p ON p.company_id = sr.company_id AND p.id = sr.project_id
JOIN users u ON u.id = sr.requested_by_user_id
WHERE sr.company_id = sqlc.arg('company_id')
  AND sr.status = 'approved'
  AND sr.request_type IN ('labour', 'access')
  AND (sr.resolution IS NULL OR sr.resolution = '')
ORDER BY sr.created_at DESC, sr.id DESC
LIMIT ? OFFSET ?;

-- name: CountHRRoutedSiteRequests :one
SELECT COUNT(*) FROM site_requests
WHERE company_id = sqlc.arg('company_id')
  AND status = 'approved'
  AND request_type IN ('labour', 'access')
  AND (resolution IS NULL OR resolution = '');

-- name: FulfilSiteRequest :execresult
UPDATE site_requests
SET resolution = ?, resolved_by_user_id = ?, resolved_at = NOW(6), updated_at = NOW(6)
WHERE company_id = ? AND public_id = ?
  AND status = 'approved'
  AND request_type IN ('labour', 'access')
  AND (resolution IS NULL OR resolution = '');

-- name: ListCallerAllAssignedSiteIDs :many
SELECT ssa.site_id
FROM site_staff_assignments ssa
WHERE ssa.company_id = sqlc.arg('company_id')
  AND ssa.user_id = sqlc.arg('user_id');

-- Company-wide site picker for site staff: every site the caller may work on,
-- with its project. scope_user_id = 0 means unrestricted (all company sites);
-- otherwise only sites the user is assigned to via site_staff_assignments.
-- name: ListCompanySites :many
SELECT BIN_TO_UUID(ps.public_id) AS site_public_id,
       ps.name, ps.address, ps.district, ps.latitude, ps.longitude,
       ps.contact_name, ps.contact_phone, ps.is_default_delivery,
       BIN_TO_UUID(p.public_id) AS project_public_id,
       p.name AS project_name
FROM project_sites ps
JOIN projects p ON p.company_id = ps.company_id AND p.id = ps.project_id
WHERE ps.company_id = sqlc.arg('company_id')
  AND p.deleted_at IS NULL
  AND (sqlc.arg('scope_user_id') = 0 OR ps.id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY p.name, ps.name;

-- Company-wide site reports list for the Reports module. Scoped exactly like
-- ListCompanySites: scope_user_id = 0 sees everything, otherwise only reports
-- from sites the caller is assigned to. Optional filters: site_id, status,
-- period_type (empty string = no filter).
-- name: ListCompanySiteReports :many
SELECT sr.*, s.name AS site_name, BIN_TO_UUID(s.public_id) AS site_public_id,
       p.name AS project_name, BIN_TO_UUID(p.public_id) AS project_public_id,
       CONCAT(u.first_name, ' ', u.last_name) AS author_name
FROM site_reports sr
JOIN project_sites s ON s.company_id = sr.company_id AND s.id = sr.site_id
JOIN projects p ON p.company_id = sr.company_id AND p.id = sr.project_id
JOIN users u ON u.id = sr.submitted_by_user_id
WHERE sr.company_id = sqlc.arg('company_id')
  AND p.deleted_at IS NULL
  AND (sqlc.arg('site_id') = 0 OR sr.site_id = sqlc.arg('site_id'))
  AND (sqlc.arg('status') = '' OR sr.status = sqlc.arg('status'))
  AND (sqlc.arg('period_type') = '' OR sr.period_type = sqlc.arg('period_type'))
  AND (sqlc.arg('scope_user_id') = 0 OR sr.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')))
ORDER BY sr.period_start DESC, sr.created_at DESC, sr.id DESC
LIMIT ? OFFSET ?;

-- name: CountCompanySiteReports :one
SELECT COUNT(*) FROM site_reports sr
JOIN project_sites s ON s.company_id = sr.company_id AND s.id = sr.site_id
JOIN projects p ON p.company_id = sr.company_id AND p.id = sr.project_id
WHERE sr.company_id = sqlc.arg('company_id')
  AND p.deleted_at IS NULL
  AND (sqlc.arg('site_id') = 0 OR sr.site_id = sqlc.arg('site_id'))
  AND (sqlc.arg('status') = '' OR sr.status = sqlc.arg('status'))
  AND (sqlc.arg('period_type') = '' OR sr.period_type = sqlc.arg('period_type'))
  AND (sqlc.arg('scope_user_id') = 0 OR sr.site_id IN (
    SELECT ssa.site_id FROM site_staff_assignments ssa
    WHERE ssa.company_id = sqlc.arg('company_id')
      AND ssa.user_id = sqlc.arg('scope_user_id')));
