-- +goose Up
-- Phase 3, part 7: attendance (doc 5.5).
--
-- One row per employee per calendar day, and only for days that were expected to be
-- recorded: the daily grid writes absent rows for a scheduled working day, so "no row"
-- means "not scheduled", not "did not turn up". That is what makes the monthly
-- days-worked count a SUM instead of a subtraction against a roster.
--
-- Two status columns, because they answer different questions. status is what happened
-- on the day (present, absent, on paid leave, a public holiday) and drives pay.
-- record_status is the workflow state of the row itself (draft, approved, locked) and
-- drives who may still change it.
--
-- locked_run_id is set when a payroll run that consumed this row is approved. After
-- that the row is immutable, because a payslip has been issued against it (doc 16 rule
-- 5). The foreign key is added in the payroll migration, where payroll_runs is created.
--
-- overtime_hours is what the supervisor entered; overtime_approved_hours is what the
-- approver agreed to and the only figure the engine may pay. They differ whenever part
-- of a claim is struck out, and keeping both is what makes that decision visible later.

CREATE TABLE attendance_records (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  employee_id BIGINT UNSIGNED NOT NULL,
  work_date DATE NOT NULL,
  status VARCHAR(20) NOT NULL,
  clock_in TIME NULL,
  clock_out TIME NULL,
  hours_worked DECIMAL(5,2) NOT NULL DEFAULT 0.00,
  overtime_hours DECIMAL(5,2) NOT NULL DEFAULT 0.00,
  overtime_approved_hours DECIMAL(5,2) NOT NULL DEFAULT 0.00,
  overtime_type VARCHAR(12) NULL,
  project_id BIGINT UNSIGNED NULL,
  site_name VARCHAR(150) NULL,
  source VARCHAR(12) NOT NULL DEFAULT 'manual',
  recorded_by_user_id BIGINT UNSIGNED NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  approved_at DATETIME(6) NULL,
  record_status VARCHAR(12) NOT NULL DEFAULT 'draft',
  locked_run_id BIGINT UNSIGNED NULL,
  notes VARCHAR(255) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_att_public_id (public_id),
  UNIQUE KEY uq_att_company_id (company_id, id),
  UNIQUE KEY uq_att_employee_day (company_id, employee_id, work_date),
  KEY ix_att_date (company_id, work_date, status),
  KEY ix_att_status (company_id, record_status, work_date),
  KEY ix_att_employee (company_id, employee_id, record_status),
  KEY ix_att_project (company_id, project_id),
  CONSTRAINT fk_att_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_att_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_att_recorder FOREIGN KEY (recorded_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_att_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_att_status CHECK (status IN
    ('present','absent','half_day','paid_leave','unpaid_leave','public_holiday','rest_day')),
  CONSTRAINT chk_att_ot_type CHECK (overtime_type IS NULL OR overtime_type IN ('normal','rest_day','holiday')),
  CONSTRAINT chk_att_source CHECK (source IN ('manual','register','import','device')),
  CONSTRAINT chk_att_record_status CHECK (record_status IN ('draft','approved','locked')),
  CONSTRAINT chk_att_hours CHECK (hours_worked >= 0 AND hours_worked <= 24),
  CONSTRAINT chk_att_overtime CHECK (overtime_hours >= 0 AND overtime_approved_hours >= 0
    AND overtime_approved_hours <= overtime_hours),
  CONSTRAINT chk_att_clock CHECK (clock_in IS NULL OR clock_out IS NULL OR clock_out > clock_in),
  -- Overtime needs to know which multiplier applies, so a claim without a type cannot
  -- be approved.
  CONSTRAINT chk_att_ot_type_required CHECK (overtime_approved_hours = 0 OR overtime_type IS NOT NULL),
  CONSTRAINT chk_att_present_hours CHECK (status <> 'present' OR hours_worked > 0),
  -- An approved or locked row always names its approver.
  CONSTRAINT chk_att_approval CHECK (record_status = 'draft'
    OR (approved_by_user_id IS NOT NULL AND approved_at IS NOT NULL))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE attendance_records;
