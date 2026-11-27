-- +goose Up
-- (doc 5.4): the foreign keys into projects.
--
-- attendance_records, employee_assignments, piecework_entries and
-- task_agreements all carried a nullable project_id with no constraint, waiting
-- for this file. Every stored value is NULL today - projects did not exist to
-- point at - so the foreign keys attach cleanly.
--
-- The doc 5.4 site_name backfill has nothing to migrate: site_name text lived
-- on employee_assignments without a project to hang a project_sites row from.
-- From now on the assignment screen offers real sites and site_name stays as
-- the free-text fallback for work outside any project.

ALTER TABLE attendance_records
  ADD CONSTRAINT fk_att_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE;

ALTER TABLE employee_assignments
  ADD CONSTRAINT fk_ea_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE;

ALTER TABLE piecework_entries
  ADD CONSTRAINT fk_pw_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE;

ALTER TABLE task_agreements
  ADD CONSTRAINT fk_ta_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE task_agreements DROP FOREIGN KEY fk_ta_project;
ALTER TABLE piecework_entries DROP FOREIGN KEY fk_pw_project;
ALTER TABLE employee_assignments DROP FOREIGN KEY fk_ea_project;
ALTER TABLE attendance_records DROP FOREIGN KEY fk_att_project;
