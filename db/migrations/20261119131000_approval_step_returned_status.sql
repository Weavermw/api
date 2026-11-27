-- +goose Up
-- The approval engine's third decision ("return for changes", doc 3.4) writes
-- status='returned' onto the deciding step row, but chk_ars_status was never
-- widened when the request-level constraint gained 'returned' in
-- 20261113120000_approval_engine_v2.sql - every return 500'd on the CHECK.

ALTER TABLE approval_request_steps
  DROP CHECK chk_ars_status,
  ADD CONSTRAINT chk_ars_status CHECK (status IN ('pending','approved','rejected','returned','skipped'));

-- +goose Down
ALTER TABLE approval_request_steps
  DROP CHECK chk_ars_status,
  ADD CONSTRAINT chk_ars_status CHECK (status IN ('pending','approved','rejected','skipped'));
