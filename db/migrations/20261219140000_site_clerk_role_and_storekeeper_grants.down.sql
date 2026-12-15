-- Reverses 20261219140000_site_clerk_role_and_storekeeper_grants.up.sql.
-- Removes the site_clerk role (system row and company clones) and the
-- storekeeper grants that migration added. Grants an admin added by hand are
-- indistinguishable and will be removed too - review role_permissions before
-- relying on this on a production database.

DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE r.code = 'site_clerk'
   OR (r.code = 'storekeeper' AND p.code IN (
        'inventory.manage_stores', 'inventory.view_cost',
        'inventory.adjust_approve', 'inventory.transfer_approve'));

DELETE FROM roles WHERE code = 'site_clerk';
