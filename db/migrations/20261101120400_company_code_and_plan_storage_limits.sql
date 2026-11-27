-- +goose Up

-- Phase 2 (doc 4.12): the two changes Phase 2 makes to Phase 1 tables.
--
-- company_code is the short token behind the {CO} number token (ABC/CON/2026/0007
-- style numbering). It lives with the rest of the numbering configuration rather
-- than on companies, because it is a formatting choice, not identity.
ALTER TABLE company_settings
  ADD COLUMN company_code VARCHAR(10) NULL AFTER number_format;

-- Storage limits are per-plan so an upload can be refused before any bytes are
-- written (doc 10: check quotas first). Only the trial plan is seeded today, so
-- it is set explicitly and every later plan inherits the column default.
ALTER TABLE plans
  ADD COLUMN max_storage_mb   INT UNSIGNED NOT NULL DEFAULT 5120 AFTER max_projects,
  ADD COLUMN max_file_size_mb INT UNSIGNED NOT NULL DEFAULT 50   AFTER max_storage_mb;

-- A trial is a look-around, not an archive: 25 MB per file is enough for a
-- scanned certificate or a modest drawing, and 1 GB total keeps a trial company
-- clear of a storage bill it never agreed to.
UPDATE plans SET max_storage_mb = 1024, max_file_size_mb = 25 WHERE code = 'trial';

-- +goose Down
ALTER TABLE plans
  DROP COLUMN max_file_size_mb,
  DROP COLUMN max_storage_mb;

ALTER TABLE company_settings
  DROP COLUMN company_code;
