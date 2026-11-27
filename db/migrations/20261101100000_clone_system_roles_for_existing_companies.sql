-- +goose Up
-- Every company owns a clone of each system role. That is what RegisterCompany
-- does inside one transaction, and it is necessary because company_members has a
-- composite foreign key on (company_id, role_id): the global catalogue rows
-- (company_id IS NULL) can never be assigned to a member directly.
--
-- Tenants that predate that code path - the seeded demo company - only carry the
-- single owner role, so their admin sees one option in the role picker and cannot
-- invite anyone as, say, a Site Engineer. This backfills the missing clones and
-- aligns the ones that already exist with the same is_system flag.

-- 1. Clone every system role the company does not already have a copy of.
INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
SELECT
    UUID_TO_BIN(UUID()),
    c.id,
    s.id,
    s.code,
    s.name,
    s.description,
    1,
    NOW(6),
    NOW(6)
FROM companies c
JOIN (
    SELECT id, code, name, description
    FROM roles
    WHERE company_id IS NULL
) AS s ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id, code FROM roles WHERE company_id IS NOT NULL) AS held
      WHERE held.company_id = c.id AND held.code = s.code
  );

-- 2. A tenant role that carries the same code as the system role it was cloned
--    from is a catalogue clone, so it must be immutable like its parent. Duplicated
--    roles always get a new code (uq_roles_company_code forbids a second copy of
--    the same code in one company), so they are never caught by this test.
UPDATE roles
SET is_system = 1,
    updated_at = NOW(6)
WHERE company_id IS NOT NULL
  AND is_system = 0
  AND based_on_role_id IS NOT NULL
  AND EXISTS (
      SELECT 1
      FROM (SELECT id, code FROM roles WHERE company_id IS NULL) AS catalogue
      WHERE catalogue.id = roles.based_on_role_id AND catalogue.code = roles.code
  );

-- 3. Give every clone the permission set of its parent. Custom roles are skipped:
--    their permissions belong to whoever edited them, and silently re-granting a
--    removed permission would undo that choice.
INSERT INTO role_permissions (role_id, permission_id)
SELECT clone.id, parent_permission.permission_id
FROM roles clone
JOIN roles parent ON parent.id = clone.based_on_role_id
JOIN role_permissions parent_permission ON parent_permission.role_id = parent.id
WHERE clone.company_id IS NOT NULL
  AND clone.is_system = 1
  AND NOT EXISTS (
      SELECT 1 FROM role_permissions rp
      WHERE rp.role_id = clone.id AND rp.permission_id = parent_permission.permission_id
  );



-- +goose Down
-- Intentionally conservative: this only removes clones that nobody holds, so a
-- company that has already assigned members to its catalogue roles keeps working
-- after a downgrade. role_permissions rows cascade away with the role.
DELETE FROM roles
WHERE company_id IS NOT NULL
  AND is_system = 1
  AND based_on_role_id IS NOT NULL
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT role_id, company_id FROM company_members WHERE status <> 'removed') AS m
      WHERE m.company_id = roles.company_id AND m.role_id = roles.id
  );
