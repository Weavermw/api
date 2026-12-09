ALTER TABLE site_staff_assignments
  DROP INDEX uq_site_staff_site_user_role,
  ADD UNIQUE KEY uq_site_staff_site_user (company_id, site_id, user_id);
