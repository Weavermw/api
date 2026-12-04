-- +goose Up
-- payroll_runs.warnings was nullable; the sqlc JSON scan cannot read NULL.
-- Backfill existing rows and give the column a non-null default.
UPDATE payroll_runs SET warnings = JSON_ARRAY() WHERE warnings IS NULL;
ALTER TABLE payroll_runs
  MODIFY COLUMN warnings JSON NOT NULL DEFAULT (JSON_ARRAY());

-- +goose Down
ALTER TABLE payroll_runs
  MODIFY COLUMN warnings JSON NULL DEFAULT NULL;
