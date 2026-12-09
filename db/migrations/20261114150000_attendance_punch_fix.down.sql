ALTER TABLE attendance_records
  DROP CHECK chk_att_present_hours,
  ADD CONSTRAINT chk_att_present_hours CHECK (status <> 'present' OR hours_worked > 0);
