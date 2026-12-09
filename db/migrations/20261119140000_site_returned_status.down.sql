ALTER TABLE site_reports
  DROP CHECK chk_srep_status,
  ADD CONSTRAINT chk_srep_status CHECK (status IN ('draft','pending','approved','rejected')),
  DROP COLUMN resolution;

ALTER TABLE site_requests
  DROP CHECK chk_sreq_status,
  ADD CONSTRAINT chk_sreq_status CHECK (status IN
    ('draft','pending','sent','delivered','received','approved','rejected','cancelled'));
