ALTER TABLE site_reports
  DROP CHECK chk_srep_status,
  ADD CONSTRAINT chk_srep_status CHECK (status IN ('draft','pending','approved','rejected','returned'));
