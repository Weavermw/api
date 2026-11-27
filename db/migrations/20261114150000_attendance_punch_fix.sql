-- +goose Up
-- Clock-in punches land with status='present' and hours_worked=0 (hours are
-- only known at clock-out). The original check demanded hours > 0 for present,
-- which rejected every site punch. Allow present with zero hours while a punch
-- is still open (clock_in set, clock_out NULL); once clocked out the hours are
-- written and the stricter reading still holds.
ALTER TABLE attendance_records
  DROP CHECK chk_att_present_hours,
  ADD CONSTRAINT chk_att_present_hours CHECK (
    status <> 'present'
    OR hours_worked > 0
    OR (clock_in IS NOT NULL AND clock_out IS NULL)
  );

-- +goose Down
ALTER TABLE attendance_records
  DROP CHECK chk_att_present_hours,
  ADD CONSTRAINT chk_att_present_hours CHECK (status <> 'present' OR hours_worked > 0);
