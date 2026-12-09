ALTER TABLE task_agreements DROP FOREIGN KEY fk_ta_project;
ALTER TABLE piecework_entries DROP FOREIGN KEY fk_pw_project;
ALTER TABLE employee_assignments DROP FOREIGN KEY fk_ea_project;
ALTER TABLE attendance_records DROP FOREIGN KEY fk_att_project;
