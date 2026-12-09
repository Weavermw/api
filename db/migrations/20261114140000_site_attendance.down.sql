DROP TABLE employee_site_assignments;
ALTER TABLE attendance_records
  DROP KEY ix_att_site,
  DROP COLUMN site_id;
