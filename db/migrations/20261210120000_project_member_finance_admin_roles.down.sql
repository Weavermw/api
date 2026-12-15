ALTER TABLE project_members DROP CHECK chk_pm_role;
ALTER TABLE project_members ADD CONSTRAINT chk_pm_role CHECK (project_role IN
  ('project_manager','site_engineer','site_supervisor','quantity_surveyor',
   'storekeeper','procurement','viewer'));
