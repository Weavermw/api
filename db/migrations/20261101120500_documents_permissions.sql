-- +goose Up

-- Phase 2 (doc 8): the documents module permissions and the role matrix.
--
-- Codes are seeded, never created by a tenant, exactly like the Phase 1
-- catalogue. module = 'documents' is what groups them in the permissions screen.
INSERT INTO permissions (code, module, description) VALUES
  ('documents.view',             'documents', 'See document list and details'),
  ('documents.create',           'documents', 'Upload and create documents, add versions'),
  ('documents.update',           'documents', 'Edit metadata, move between folders, submit for approval'),
  ('documents.delete',           'documents', 'Delete (soft delete) documents'),
  ('documents.download',         'documents', 'Download files'),
  ('documents.approve',          'documents', 'Approve or reject documents'),
  ('documents.share',            'documents', 'Share restricted documents with users or roles'),
  ('documents.view_restricted',  'documents', 'See restricted documents without being shared on them'),
  ('documents.manage_types',     'documents', 'Edit document types, prefixes and number formats'),
  ('documents.manage_folders',   'documents', 'Create, rename and delete folders');

-- The grants are written for `is_system = 1` roles, which is both the global
-- catalogue rows (company_id IS NULL) and every company's clone of them, so one
-- statement serves new and existing companies. Custom roles are deliberately
-- excluded: doc 8 requires they start with no document permissions until an
-- administrator ticks them.
--
-- Owner takes the whole module, as it takes everything else in Phase 1.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.module = 'documents'
WHERE r.is_system = 1 AND r.code = 'owner'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Everyone in the matrix except the read-only viewer can work on documents.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('documents.view', 'documents.download')
WHERE r.is_system = 1
  AND r.code IN ('admin', 'project_manager', 'site_engineer', 'quantity_surveyor', 'accountant', 'procurement', 'viewer')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('documents.create', 'documents.update')
WHERE r.is_system = 1
  AND r.code IN ('admin', 'project_manager', 'site_engineer', 'quantity_surveyor', 'accountant', 'procurement')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Approval, sharing and the folder tree belong to the people who run projects.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('documents.approve', 'documents.share', 'documents.manage_folders')
WHERE r.is_system = 1 AND r.code IN ('admin', 'project_manager')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('documents.delete', 'documents.manage_types')
WHERE r.is_system = 1 AND r.code = 'admin'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- Restricted documents are HR and money: only those two roles see them without
-- being shared on them.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'documents.view_restricted'
WHERE r.is_system = 1 AND r.code IN ('admin', 'accountant')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module = 'documents';

DELETE FROM permissions WHERE module = 'documents';
