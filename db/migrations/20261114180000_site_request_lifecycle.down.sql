ALTER TABLE site_requests
  DROP KEY ix_sreq_lifecycle,
  DROP COLUMN received_by_user_id,
  DROP COLUMN received_at,
  DROP COLUMN delivered_at,
  DROP COLUMN sent_at;
