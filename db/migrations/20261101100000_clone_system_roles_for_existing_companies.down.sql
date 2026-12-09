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
