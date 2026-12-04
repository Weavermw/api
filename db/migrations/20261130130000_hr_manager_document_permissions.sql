-- +goose Up
-- Contract attachments (offer letters, scanned contracts) are filed through the
-- Documents library, so roles that manage contracts need the matching document
-- permissions — not just documents.view_restricted.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('documents.view', 'documents.create', 'documents.download')
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

-- +goose Down
DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE r.is_system = 1 AND r.code = 'hr_manager'
  AND p.code IN ('documents.view', 'documents.create', 'documents.download');
