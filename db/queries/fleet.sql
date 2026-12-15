-- Fleet management: the vehicle register and the fuel/maintenance expense logs.
-- Approval state lives on the log rows (status + approval_request_id) exactly
-- like site requests; the approval engine owns the request itself.

-- Vehicles ---------------------------------------------------------------

-- name: CreateVehicle :execresult
INSERT INTO vehicles (public_id, company_id, registration_number, make, model,
  year, color, fuel_type, tank_capacity_litres, current_odometer_km,
  assigned_driver_employee_id, status, purchase_date, purchase_cost, notes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetVehicleByPublicID :one
SELECT v.*, e.public_id AS driver_public_id,
       CONCAT_WS(' ', e.first_name, e.last_name) AS driver_name
FROM vehicles v
LEFT JOIN employees e ON e.company_id = v.company_id AND e.id = v.assigned_driver_employee_id
WHERE v.company_id = ? AND v.public_id = ? AND v.deleted_at IS NULL;

-- name: GetVehicleByID :one
SELECT * FROM vehicles
WHERE company_id = ? AND id = ? AND deleted_at IS NULL;

-- name: LockVehicleForUpdate :one
SELECT * FROM vehicles
WHERE company_id = ? AND id = ? AND deleted_at IS NULL
FOR UPDATE;

-- name: ListVehicles :many
SELECT v.*, e.public_id AS driver_public_id,
       CONCAT_WS(' ', e.first_name, e.last_name) AS driver_name
FROM vehicles v
LEFT JOIN employees e ON e.company_id = v.company_id AND e.id = v.assigned_driver_employee_id
WHERE v.company_id = ? AND v.deleted_at IS NULL
  AND (? = '' OR v.status = ?)
  AND (? = '' OR v.registration_number LIKE CONCAT('%', ?, '%')
       OR v.make LIKE CONCAT('%', ?, '%')
       OR v.model LIKE CONCAT('%', ?, '%'))
ORDER BY v.registration_number
LIMIT ? OFFSET ?;

-- name: CountVehicles :one
SELECT COUNT(*) FROM vehicles v
WHERE v.company_id = ? AND v.deleted_at IS NULL
  AND (? = '' OR v.status = ?)
  AND (? = '' OR v.registration_number LIKE CONCAT('%', ?, '%')
       OR v.make LIKE CONCAT('%', ?, '%')
       OR v.model LIKE CONCAT('%', ?, '%'));

-- name: UpdateVehicle :exec
UPDATE vehicles SET registration_number = ?, make = ?, model = ?, year = ?,
  color = ?, fuel_type = ?, tank_capacity_litres = ?,
  assigned_driver_employee_id = ?, status = ?, purchase_date = ?,
  purchase_cost = ?, notes = ?
WHERE company_id = ? AND id = ?;

-- name: SetVehicleOdometer :exec
UPDATE vehicles SET current_odometer_km = GREATEST(current_odometer_km, ?)
WHERE company_id = ? AND id = ?;

-- name: RetireVehicle :exec
UPDATE vehicles SET status = 'retired', deleted_at = NULL
WHERE company_id = ? AND id = ?;

-- Fuel logs ---------------------------------------------------------------

-- name: CreateFuelLog :execresult
INSERT INTO vehicle_fuel_logs (public_id, company_id, vehicle_id, log_number,
  log_date, odometer_km, litres, price_per_litre, total_cost,
  distance_since_last_km, litres_per_100km, station_name, receipt_ref, notes,
  recorded_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetFuelLogByPublicID :one
SELECT f.*, v.registration_number AS vehicle_registration,
       v.public_id AS vehicle_public_id,
       ar.public_id AS approval_request_public_id
FROM vehicle_fuel_logs f
JOIN vehicles v ON v.company_id = f.company_id AND v.id = f.vehicle_id
LEFT JOIN approval_requests ar ON ar.company_id = f.company_id
  AND ar.id = f.approval_request_id
WHERE f.company_id = ? AND f.public_id = ?;

-- name: GetFuelLogByID :one
SELECT * FROM vehicle_fuel_logs
WHERE company_id = ? AND id = ?;

-- name: LockFuelLogForUpdate :one
SELECT * FROM vehicle_fuel_logs
WHERE company_id = ? AND id = ?
FOR UPDATE;

-- name: ListFuelLogs :many
SELECT f.*, v.registration_number AS vehicle_registration,
       v.public_id AS vehicle_public_id,
       ar.public_id AS approval_request_public_id
FROM vehicle_fuel_logs f
JOIN vehicles v ON v.company_id = f.company_id AND v.id = f.vehicle_id
LEFT JOIN approval_requests ar ON ar.company_id = f.company_id
  AND ar.id = f.approval_request_id
WHERE f.company_id = ?
  AND (? = 0 OR f.vehicle_id = ?)
  AND (? = '' OR FIND_IN_SET(f.status, ?) > 0)
ORDER BY f.log_date DESC, f.id DESC
LIMIT ? OFFSET ?;

-- name: CountFuelLogs :one
SELECT COUNT(*) FROM vehicle_fuel_logs f
WHERE f.company_id = ?
  AND (? = 0 OR f.vehicle_id = ?)
  AND (? = '' OR FIND_IN_SET(f.status, ?) > 0);

-- Latest odometer on any non-cancelled log for the vehicle. Drafts count:
-- two open drafts must not both claim the same reading.
-- name: GetLatestFuelLogOdometer :one
SELECT odometer_km FROM vehicle_fuel_logs
WHERE company_id = ? AND vehicle_id = ? AND status != 'cancelled'
ORDER BY odometer_km DESC, id DESC
LIMIT 1;

-- name: DeleteFuelLog :execresult
DELETE FROM vehicle_fuel_logs
WHERE company_id = ? AND id = ? AND status = 'draft';

-- name: SubmitFuelLog :exec
UPDATE vehicle_fuel_logs
SET status = 'pending', approval_request_id = ?, submitted_at = CURRENT_TIMESTAMP(6)
WHERE company_id = ? AND id = ?;

-- name: UpdateFuelLogApprovalOutcome :exec
UPDATE vehicle_fuel_logs
SET status = ?, resolution = ?, resolved_by_user_id = ?,
    resolved_at = CURRENT_TIMESTAMP(6), updated_at = CURRENT_TIMESTAMP(6)
WHERE company_id = ? AND approval_request_id = ?;

-- name: ResetFuelLogAfterApprovalCancel :exec
UPDATE vehicle_fuel_logs
SET status = 'draft', approval_request_id = NULL, resolution = NULL,
    resolved_by_user_id = NULL, resolved_at = NULL, submitted_at = NULL,
    updated_at = CURRENT_TIMESTAMP(6)
WHERE company_id = ? AND approval_request_id = ?;

-- Maintenance logs ---------------------------------------------------------

-- name: CreateMaintenanceLog :execresult
INSERT INTO vehicle_maintenance_logs (public_id, company_id, vehicle_id, log_number,
  log_date, maintenance_type, description, cost, garage_name, invoice_ref,
  odometer_km, notes, recorded_by_user_id)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetMaintenanceLogByPublicID :one
SELECT m.*, v.registration_number AS vehicle_registration,
       v.public_id AS vehicle_public_id,
       ar.public_id AS approval_request_public_id
FROM vehicle_maintenance_logs m
JOIN vehicles v ON v.company_id = m.company_id AND v.id = m.vehicle_id
LEFT JOIN approval_requests ar ON ar.company_id = m.company_id
  AND ar.id = m.approval_request_id
WHERE m.company_id = ? AND m.public_id = ?;

-- name: GetMaintenanceLogByID :one
SELECT * FROM vehicle_maintenance_logs
WHERE company_id = ? AND id = ?;

-- name: LockMaintenanceLogForUpdate :one
SELECT * FROM vehicle_maintenance_logs
WHERE company_id = ? AND id = ?
FOR UPDATE;

-- name: ListMaintenanceLogs :many
SELECT m.*, v.registration_number AS vehicle_registration,
       v.public_id AS vehicle_public_id,
       ar.public_id AS approval_request_public_id
FROM vehicle_maintenance_logs m
JOIN vehicles v ON v.company_id = m.company_id AND v.id = m.vehicle_id
LEFT JOIN approval_requests ar ON ar.company_id = m.company_id
  AND ar.id = m.approval_request_id
WHERE m.company_id = ?
  AND (? = 0 OR m.vehicle_id = ?)
  AND (? = '' OR FIND_IN_SET(m.status, ?) > 0)
ORDER BY m.log_date DESC, m.id DESC
LIMIT ? OFFSET ?;

-- name: CountMaintenanceLogs :one
SELECT COUNT(*) FROM vehicle_maintenance_logs m
WHERE m.company_id = ?
  AND (? = 0 OR m.vehicle_id = ?)
  AND (? = '' OR FIND_IN_SET(m.status, ?) > 0);

-- name: DeleteMaintenanceLog :execresult
DELETE FROM vehicle_maintenance_logs
WHERE company_id = ? AND id = ? AND status = 'draft';

-- name: SubmitMaintenanceLog :exec
UPDATE vehicle_maintenance_logs
SET status = 'pending', approval_request_id = ?, submitted_at = CURRENT_TIMESTAMP(6)
WHERE company_id = ? AND id = ?;

-- name: UpdateMaintenanceLogApprovalOutcome :exec
UPDATE vehicle_maintenance_logs
SET status = ?, resolution = ?, resolved_by_user_id = ?,
    resolved_at = CURRENT_TIMESTAMP(6), updated_at = CURRENT_TIMESTAMP(6)
WHERE company_id = ? AND approval_request_id = ?;

-- name: ResetMaintenanceLogAfterApprovalCancel :exec
UPDATE vehicle_maintenance_logs
SET status = 'draft', approval_request_id = NULL, resolution = NULL,
    resolved_by_user_id = NULL, resolved_at = NULL, submitted_at = NULL,
    updated_at = CURRENT_TIMESTAMP(6)
WHERE company_id = ? AND approval_request_id = ?;

-- Vehicle history -----------------------------------------------------------

-- name: ListVehicleFuelHistory :many
SELECT * FROM vehicle_fuel_logs
WHERE company_id = ? AND vehicle_id = ? AND status != 'cancelled'
ORDER BY log_date DESC, id DESC
LIMIT 50;

-- name: ListVehicleMaintenanceHistory :many
SELECT * FROM vehicle_maintenance_logs
WHERE company_id = ? AND vehicle_id = ? AND status != 'cancelled'
ORDER BY log_date DESC, id DESC
LIMIT 50;

-- name: SumVehicleFuelCost :one
SELECT COALESCE(SUM(total_cost), 0) FROM vehicle_fuel_logs
WHERE company_id = ? AND vehicle_id = ? AND status = 'approved';

-- name: SumVehicleMaintenanceCost :one
SELECT COALESCE(SUM(cost), 0) FROM vehicle_maintenance_logs
WHERE company_id = ? AND vehicle_id = ? AND status = 'approved';
