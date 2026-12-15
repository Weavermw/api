-- Add finance and administration to the project member role check so projects
-- can staff finance and admin people alongside the site roles.
ALTER TABLE project_members DROP CHECK chk_pm_role;
ALTER TABLE project_members ADD CONSTRAINT chk_pm_role CHECK (project_role IN
  ('project_manager','site_engineer','site_supervisor','quantity_surveyor',
   'storekeeper','procurement','finance','administration','viewer'));
