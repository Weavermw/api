-- MySQL doesn't support IF EXISTS for DROP FOREIGN KEY, so we check first
SET @sql = (SELECT IF(
  (SELECT COUNT(*) FROM information_schema.table_constraints
   WHERE constraint_schema = DATABASE()
   AND constraint_name = 'fk_areq_project'
   AND table_name = 'approval_requests') > 0,
  'ALTER TABLE approval_requests DROP FOREIGN KEY fk_areq_project',
  'SELECT 1'
));
PREPARE stmt FROM @sql;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
DROP TABLE IF EXISTS project_phases;
DROP TABLE IF EXISTS project_members;
DROP TABLE IF EXISTS project_sites;
DROP TABLE IF EXISTS projects;
