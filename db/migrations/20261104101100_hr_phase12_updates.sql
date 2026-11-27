-- +goose Up
-- Phase 3 (doc 5.9, 15 / 0019): the changes this phase makes to Phase 1 and Phase 2
-- tables. Kept in its own migration because MySQL DDL is not transactional and a
-- failed ALTER should not take the payroll tables down with it.

-- An employee is not a user, so it needs its own quota. Most site workers never get a
-- login and never should: a labour-hire company with 300 casuals and 6 people who sign
-- in must be able to pay all 300 without buying 300 seats.
--
-- MySQL has no ALTER TABLE ... ADD COLUMN IF NOT EXISTS, and at least one developer
-- database already carries this column from hand, so its presence is looked up and the
-- column is either added or normalised to the definition below. Both paths end on the
-- same schema, which is the only reason a migration is allowed to ask the question.
SET @has_max_employees := (
  SELECT COUNT(*) FROM information_schema.columns
  WHERE table_schema = DATABASE() AND table_name = 'plans' AND column_name = 'max_employees'
);
SET @ddl := IF(@has_max_employees = 0,
  'ALTER TABLE plans ADD COLUMN max_employees INT UNSIGNED NOT NULL DEFAULT 200 AFTER max_users',
  'ALTER TABLE plans MODIFY COLUMN max_employees INT UNSIGNED NOT NULL DEFAULT 200 AFTER max_users');
-- The hand-added copy of this column is nullable and empty, and MySQL refuses to make a
-- column NOT NULL while rows still hold NULL (error 1138), so the existing rows are
-- filled with the intended default before the definition is normalised. Nothing is
-- invented here: the plans catalogue has exactly one row, and 200 is what a plan with no
-- stated cap means.
SET @fill := IF(@has_max_employees = 0, 'SELECT 1',
  'UPDATE plans SET max_employees = 200 WHERE max_employees IS NULL');
PREPARE fill FROM @fill;
EXECUTE fill;
DEALLOCATE PREPARE fill;
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- A trial is capped well below the default, in the same spirit as the storage caps
-- Phase 2 added.
UPDATE plans SET max_employees = 10 WHERE code = 'trial';

-- Phase 2 needs no schema change for HR files: document_links.entity_type is a free
-- VARCHAR(40) with no CHECK and no Go-side allow-list, so 'employee' is simply a new
-- value. The HR document types themselves are per-company rows and are seeded in the
-- backfill migration, next to every other per-company catalogue.
--
-- What does have to change is who can open them. A scanned national ID or a disciplinary
-- record is filed as a restricted document, and restricted documents are only visible to
-- a role holding documents.view_restricted. Doc 5.9 grants that to hr_manager, which
-- happens in the permissions migration alongside the role itself.

-- +goose Down
ALTER TABLE plans
  DROP COLUMN max_employees;
