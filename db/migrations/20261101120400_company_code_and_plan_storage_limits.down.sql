ALTER TABLE plans
  DROP COLUMN max_file_size_mb,
  DROP COLUMN max_storage_mb;

ALTER TABLE company_settings
  DROP COLUMN company_code;
