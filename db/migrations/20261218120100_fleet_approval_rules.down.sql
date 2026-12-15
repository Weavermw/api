DELETE ar FROM approval_rules ar
JOIN companies c ON c.id = ar.company_id
WHERE ar.entity_type IN ('fleet_fuel_log', 'fleet_maintenance_log')
  AND ar.amount_from = 0
  AND ar.amount_to IS NULL
  AND ar.step_order = 1
  AND ar.approver_kind = 'role';
