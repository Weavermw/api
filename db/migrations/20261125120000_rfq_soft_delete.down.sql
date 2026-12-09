ALTER TABLE rfqs
  DROP KEY ix_rfq_deleted,
  DROP COLUMN deleted_at;
