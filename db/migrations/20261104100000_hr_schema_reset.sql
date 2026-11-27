-- +goose Up
-- Phase 3, part 0: reset the HR schema.
--
-- Two generations of HR tables are sitting in the database at once. Phase 1's init
-- migration created a first pass (departments, positions, employees,
-- employee_salaries, leave_types, employee_leaves, attendance) before HR was ever
-- scoped, and the Phase 3 migrations that followed all said CREATE TABLE IF NOT
-- EXISTS - so for `departments` and `leave_types` the Phase 1 shape silently won and
-- the Phase 3 columns (head_employee_id, is_active, pay_percent, accrual,
-- carry_over_max_days, is_statutory ...) were never created anywhere.
-- `attendance_records` and 15 `employees` columns existed only in one developer's
-- database, added by hand and therefore invisible to any fresh install, and
-- `leave_requests` was never created at all.
--
-- Every one of these tables is empty, so the honest fix is to drop them and rebuild
-- the Phase 3 schema from the spec in the migrations that follow. DROP TABLE IF
-- EXISTS makes this a no-op on a database that never had them, so a fresh install and
-- an existing one converge on the same schema.
--
-- Foreign key checks are off for the block because the tables reference each other in
-- a circle (employees.line_manager_id, attendance.locked_run_id,
-- contracts.final_pay_run_id); order cannot save us here. The Phase 1 and Phase 2
-- tables (companies, users, roles, permissions, documents, files) are not touched.
SET FOREIGN_KEY_CHECKS = 0;

-- Generation 1 (Phase 1 init).
DROP TABLE IF EXISTS employee_leaves;
DROP TABLE IF EXISTS employee_salaries;
DROP TABLE IF EXISTS attendance;
DROP TABLE IF EXISTS leave_types;
DROP TABLE IF EXISTS positions;
DROP TABLE IF EXISTS departments;
DROP TABLE IF EXISTS employees;

-- Generation 2 (the Phase 3 attempts, live and abandoned).
DROP TABLE IF EXISTS payroll_item_lines;
DROP TABLE IF EXISTS payroll_run_items;
DROP TABLE IF EXISTS payroll_adjustments;
DROP TABLE IF EXISTS payroll_runs;
DROP TABLE IF EXISTS payment_batches;
DROP TABLE IF EXISTS statutory_remittances;
DROP TABLE IF EXISTS leave_requests;
DROP TABLE IF EXISTS leave_ledger;
DROP TABLE IF EXISTS attendance_records;
DROP TABLE IF EXISTS loan_repayments;
DROP TABLE IF EXISTS employee_loans;
DROP TABLE IF EXISTS task_payments;
DROP TABLE IF EXISTS task_agreements;
DROP TABLE IF EXISTS piecework_entries;
DROP TABLE IF EXISTS piece_rate_items;
DROP TABLE IF EXISTS employee_pay_setups;
DROP TABLE IF EXISTS employee_pay_components;
DROP TABLE IF EXISTS pay_components;
DROP TABLE IF EXISTS employment_contracts;
DROP TABLE IF EXISTS employee_checklist_items;
DROP TABLE IF EXISTS disciplinary_cases;
DROP TABLE IF EXISTS training_records;
DROP TABLE IF EXISTS employee_certifications;
DROP TABLE IF EXISTS employee_assignments;
DROP TABLE IF EXISTS employee_pension_memberships;
DROP TABLE IF EXISTS employee_payment_accounts;
DROP TABLE IF EXISTS employee_contacts;
DROP TABLE IF EXISTS hr_settings;
DROP TABLE IF EXISTS pension_funds;
DROP TABLE IF EXISTS pay_groups;
DROP TABLE IF EXISTS job_positions;

SET FOREIGN_KEY_CHECKS = 1;

-- The 2026 PAYE bands, pension/TEVET/overtime rates and the Malawi holiday list that
-- 20261101120800 seeded are platform-wide reference data and stay exactly as they are.
-- The minimum-wage rows, however, carry a gazette reference that the Phase 3 document
-- itself says it could not confirm, so they are marked as placeholders rather than
-- deleted: a company that switches enforce_minimum_wage to 'block' must be able to see
-- that the figure it would block on has not been verified by a human.
UPDATE minimum_wage_rates
SET gazette_ref = 'UNVERIFIED PLACEHOLDER - load the gazetted construction figure for this sector and area before using enforce_minimum_wage = block'
WHERE gazette_ref = 'Gazette revision effective 1 June 2026';

-- The same silent divergence exists in the permission catalogue, so it is reset here
-- too. init.sql seeded fourteen hr.* codes with a shape this module does not use
-- (hr.salaries.view, hr.departments.manage, hr.employees.delete, hr.attendance.manage),
-- and the abandoned 20261101122600 then inserted a partial copy of the Phase 3 list on
-- top of them. The result is a database where the API checks one code, the grants hold
-- another, and a fresh install does not match either. role_permissions cascades with the
-- permission rows, so clearing both tables is the whole job; 20261104101200 writes the
-- catalogue from the spec and re-grants every role in one place.
DELETE rp FROM role_permissions rp
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module IN ('hr', 'self');

DELETE FROM permissions WHERE module IN ('hr', 'self');

-- +goose Down
-- The reset cannot be reversed: dropping the old tables discards definitions that no
-- longer exist as SQL anywhere. Rolling back leaves the database without HR tables,
-- which the follow-up migrations recreate on the next run.
SELECT 1;
