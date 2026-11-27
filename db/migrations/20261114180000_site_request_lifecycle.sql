-- +goose Up
-- Site request procurement lifecycle: draft -> sent -> delivered -> received.
-- 'sent' means handed to procurement (a draft PR is raised); 'delivered' means
-- goods arrived on site; 'received' means the clerk confirmed them into the
-- site store, which writes site_store_movements rows.
ALTER TABLE site_requests
  ADD COLUMN sent_at DATETIME(6) NULL AFTER submitted_at,
  ADD COLUMN delivered_at DATETIME(6) NULL AFTER sent_at,
  ADD COLUMN received_at DATETIME(6) NULL AFTER delivered_at,
  ADD COLUMN received_by_user_id BIGINT UNSIGNED NULL AFTER received_at,
  ADD KEY ix_sreq_lifecycle (company_id, status);

-- +goose Down
ALTER TABLE site_requests
  DROP KEY ix_sreq_lifecycle,
  DROP COLUMN received_by_user_id,
  DROP COLUMN received_at,
  DROP COLUMN delivered_at,
  DROP COLUMN sent_at;
