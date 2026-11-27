-- +goose Up
-- Allow a user to hold multiple site roles on the same site
-- (e.g. site_supervisor + site_engineer). Uniqueness is now per
-- site + user + role instead of site + user.

ALTER TABLE site_staff_assignments
  DROP INDEX uq_site_staff_site_user,
  ADD UNIQUE KEY uq_site_staff_site_user_role (company_id, site_id, user_id, role);

-- +goose Down
ALTER TABLE site_staff_assignments
  DROP INDEX uq_site_staff_site_user_role,
  ADD UNIQUE KEY uq_site_staff_site_user (company_id, site_id, user_id);
