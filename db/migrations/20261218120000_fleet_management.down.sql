DROP TABLE IF EXISTS vehicle_maintenance_logs;
DROP TABLE IF EXISTS vehicle_fuel_logs;
DROP TABLE IF EXISTS vehicles;

DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module = 'fleet';

DELETE FROM permissions WHERE module = 'fleet';
