-- +goose Up
-- Widen the site request status check for the procurement lifecycle:
-- draft -> sent -> delivered -> received (legacy approval statuses kept so
-- existing rows remain valid).
ALTER TABLE site_requests DROP CHECK chk_sreq_status;
ALTER TABLE site_requests ADD CONSTRAINT chk_sreq_status CHECK (status IN
  ('draft','pending','sent','delivered','received','approved','rejected','cancelled'));

-- +goose Down
ALTER TABLE site_requests DROP CHECK chk_sreq_status;
ALTER TABLE site_requests ADD CONSTRAINT chk_sreq_status CHECK (status IN
  ('draft','pending','approved','rejected','cancelled'));
