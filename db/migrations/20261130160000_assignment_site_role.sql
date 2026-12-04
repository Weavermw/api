-- +goose Up
ALTER TABLE employee_site_assignments
  ADD COLUMN role_on_site VARCHAR(100) NULL AFTER site_id;

-- +goose Down
ALTER TABLE employee_site_assignments
  DROP COLUMN role_on_site;
