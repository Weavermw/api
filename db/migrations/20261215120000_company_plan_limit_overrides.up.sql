-- Per-company plan limit overrides. NULL means "inherit the plan's cap";
-- a value replaces it for this company only (0 = unlimited, matching the
-- plan-level convention). The console sets these for comped or negotiated
-- accounts without touching the plan catalogue every other tenant shares.

ALTER TABLE companies
  ADD COLUMN max_users_override    INT UNSIGNED NULL,
  ADD COLUMN max_projects_override INT UNSIGNED NULL;
