ALTER TABLE approval_request_steps
  DROP CHECK chk_ars_status,
  ADD CONSTRAINT chk_ars_status CHECK (status IN ('pending','approved','rejected','skipped'));
