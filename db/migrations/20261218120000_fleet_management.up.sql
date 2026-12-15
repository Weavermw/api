-- Fleet management: the company vehicle register plus the fuel and maintenance
-- logs that run against it. Fuel and maintenance entries are purchases, so they
-- travel the same path as every other spend: draft -> approval request ->
-- approved -> finance posting event. Approval state lives on the entity row
-- (status + approval_request_id), exactly like site requests.

CREATE TABLE vehicles (
  id                             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id                      BINARY(16)      NOT NULL,
  company_id                     BIGINT UNSIGNED NOT NULL,
  registration_number            VARCHAR(30)     NOT NULL,
  make                           VARCHAR(60)     NULL,
  model                          VARCHAR(80)     NULL,
  year                           SMALLINT        NULL,
  color                          VARCHAR(30)     NULL,
  fuel_type                      VARCHAR(15)     NOT NULL DEFAULT 'diesel',
  tank_capacity_litres           DECIMAL(8,2)    NULL,
  current_odometer_km            DECIMAL(12,1)   NOT NULL DEFAULT 0,
  assigned_driver_employee_id    BIGINT UNSIGNED NULL,
  status                         VARCHAR(12)     NOT NULL DEFAULT 'active',
  purchase_date                  DATE            NULL,
  purchase_cost                  DECIMAL(14,2)   NULL,
  notes                          VARCHAR(500)    NULL,
  created_at                     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at                     DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_vehicle_public_id (public_id),
  UNIQUE KEY uq_vehicle_company_id (company_id, id),
  UNIQUE KEY uq_vehicle_reg (company_id, registration_number),
  KEY ix_vehicle_company_status (company_id, status, deleted_at),
  CONSTRAINT fk_vehicle_driver FOREIGN KEY (company_id, assigned_driver_employee_id)
    REFERENCES employees (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_vehicle_fuel CHECK (fuel_type IN ('petrol','diesel','electric','hybrid','other')),
  CONSTRAINT chk_vehicle_status CHECK (status IN ('active','maintenance','retired')),
  CONSTRAINT chk_vehicle_cost CHECK (purchase_cost IS NULL OR purchase_cost >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE vehicle_fuel_logs (
  id                      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id               BINARY(16)      NOT NULL,
  company_id              BIGINT UNSIGNED NOT NULL,
  vehicle_id              BIGINT UNSIGNED NOT NULL,
  log_number              VARCHAR(40)     NOT NULL,
  log_date                DATE            NOT NULL,
  odometer_km             DECIMAL(12,1)   NOT NULL,
  litres                  DECIMAL(10,2)   NOT NULL,
  price_per_litre         DECIMAL(10,2)   NOT NULL,
  total_cost              DECIMAL(14,2)   NOT NULL,
  distance_since_last_km  DECIMAL(12,1)   NULL,
  litres_per_100km        DECIMAL(8,2)    NULL,
  station_name            VARCHAR(120)    NULL,
  receipt_ref             VARCHAR(80)     NULL,
  notes                   VARCHAR(500)    NULL,
  status                  VARCHAR(15)     NOT NULL DEFAULT 'draft',
  approval_request_id     BIGINT UNSIGNED NULL,
  resolution              VARCHAR(1000)   NULL,
  recorded_by_user_id     BIGINT UNSIGNED NOT NULL,
  resolved_by_user_id     BIGINT UNSIGNED NULL,
  submitted_at            DATETIME(6)     NULL,
  resolved_at             DATETIME(6)     NULL,
  created_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_vfuel_public_id (public_id),
  UNIQUE KEY uq_vfuel_company_id (company_id, id),
  UNIQUE KEY uq_vfuel_number (company_id, log_number),
  UNIQUE KEY uq_vfuel_approval (company_id, approval_request_id),
  KEY ix_vfuel_vehicle_date (company_id, vehicle_id, log_date),
  KEY ix_vfuel_status (company_id, status, created_at),
  CONSTRAINT fk_vfuel_vehicle FOREIGN KEY (company_id, vehicle_id)
    REFERENCES vehicles (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_vfuel_approval FOREIGN KEY (company_id, approval_request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_vfuel_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_vfuel_resolver FOREIGN KEY (resolved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_vfuel_status CHECK (status IN ('draft','pending','approved','rejected','cancelled')),
  CONSTRAINT chk_vfuel_amounts CHECK (odometer_km >= 0 AND litres > 0 AND price_per_litre >= 0 AND total_cost >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE vehicle_maintenance_logs (
  id                      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id               BINARY(16)      NOT NULL,
  company_id              BIGINT UNSIGNED NOT NULL,
  vehicle_id              BIGINT UNSIGNED NOT NULL,
  log_number              VARCHAR(40)     NOT NULL,
  log_date                DATE            NOT NULL,
  maintenance_type        VARCHAR(20)     NOT NULL,
  description             VARCHAR(500)    NOT NULL,
  cost                    DECIMAL(14,2)   NOT NULL,
  garage_name             VARCHAR(120)    NULL,
  invoice_ref             VARCHAR(80)     NULL,
  odometer_km             DECIMAL(12,1)   NULL,
  notes                   VARCHAR(500)    NULL,
  status                  VARCHAR(15)     NOT NULL DEFAULT 'draft',
  approval_request_id     BIGINT UNSIGNED NULL,
  resolution              VARCHAR(1000)   NULL,
  recorded_by_user_id     BIGINT UNSIGNED NOT NULL,
  resolved_by_user_id     BIGINT UNSIGNED NULL,
  submitted_at            DATETIME(6)     NULL,
  resolved_at             DATETIME(6)     NULL,
  created_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_vmnt_public_id (public_id),
  UNIQUE KEY uq_vmnt_company_id (company_id, id),
  UNIQUE KEY uq_vmnt_number (company_id, log_number),
  UNIQUE KEY uq_vmnt_approval (company_id, approval_request_id),
  KEY ix_vmnt_vehicle_date (company_id, vehicle_id, log_date),
  KEY ix_vmnt_status (company_id, status, created_at),
  CONSTRAINT fk_vmnt_vehicle FOREIGN KEY (company_id, vehicle_id)
    REFERENCES vehicles (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_vmnt_approval FOREIGN KEY (company_id, approval_request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_vmnt_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT fk_vmnt_resolver FOREIGN KEY (resolved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_vmnt_type CHECK (maintenance_type IN ('service','repair','tyres','inspection','other')),
  CONSTRAINT chk_vmnt_status CHECK (status IN ('draft','pending','approved','rejected','cancelled')),
  CONSTRAINT chk_vmnt_cost CHECK (cost >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Fleet permission catalogue. Two codes: fleet.view reads the register and the
-- logs; fleet.manage writes them and submits them for approval. Approving is not
-- a fleet permission - it belongs to the approval rules engine, exactly like
-- every other spend flow.
INSERT INTO permissions (code, module, description) VALUES
  ('fleet.view',   'fleet', 'See vehicles, fuel logs and maintenance logs'),
  ('fleet.manage', 'fleet', 'Manage vehicles and record fuel and maintenance expenses');

-- Role matrix. Owner takes the module wholesale (same rule as every other
-- module); admin and the project manager run day-to-day fleet operations; the
-- accountant sees the costs but records nothing - the approval side of the
-- spend already routes to them through the seeded approval rules.
INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.module = 'fleet'
WHERE r.is_system = 1 AND r.code = 'owner'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code IN ('fleet.view', 'fleet.manage')
WHERE r.is_system = 1 AND r.code IN ('admin', 'project_manager')
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);

INSERT INTO role_permissions (role_id, permission_id)
SELECT r.id, p.id
FROM roles r
JOIN permissions p ON p.code = 'fleet.view'
WHERE r.is_system = 1 AND r.code = 'accountant'
  AND NOT EXISTS (
    SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id);
