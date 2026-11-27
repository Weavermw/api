-- +goose Up
-- "Return for changes" (doc 3.4) now lands on the business row as a real
-- 'returned' status instead of silently resetting to draft, so the requester
-- sees the record was sent back and can read the approver's comment.

ALTER TABLE site_requests
  DROP CHECK chk_sreq_status,
  ADD CONSTRAINT chk_sreq_status CHECK (status IN
    ('draft','pending','sent','delivered','received','approved','rejected','returned','cancelled'));

ALTER TABLE site_reports
  DROP CHECK chk_srep_status,
  ADD CONSTRAINT chk_srep_status CHECK (status IN ('draft','pending','approved','rejected','returned')),
  ADD COLUMN resolution VARCHAR(1000) NULL AFTER progress_percent;

-- +goose Down
ALTER TABLE site_reports
  DROP CHECK chk_srep_status,
  ADD CONSTRAINT chk_srep_status CHECK (status IN ('draft','pending','approved','rejected')),
  DROP COLUMN resolution;

ALTER TABLE site_requests
  DROP CHECK chk_sreq_status,
  ADD CONSTRAINT chk_sreq_status CHECK (status IN
    ('draft','pending','sent','delivered','received','approved','rejected','cancelled'));
