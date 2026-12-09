ALTER TABLE site_requests DROP CHECK chk_sreq_status;
ALTER TABLE site_requests ADD CONSTRAINT chk_sreq_status CHECK (status IN
  ('draft','pending','approved','rejected','cancelled'));
