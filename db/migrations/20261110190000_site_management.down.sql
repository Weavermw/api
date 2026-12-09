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
