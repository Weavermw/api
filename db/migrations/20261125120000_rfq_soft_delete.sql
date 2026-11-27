-- +goose Up
-- Soft delete for RFQs: deleted records stay in the table for audit/history
-- but are hidden from lists and lookups.
ALTER TABLE rfqs
  ADD COLUMN deleted_at DATETIME(6) NULL DEFAULT NULL,
  ADD KEY ix_rfq_deleted (company_id, deleted_at);

-- +goose Down
ALTER TABLE rfqs
  DROP KEY ix_rfq_deleted,
  DROP COLUMN deleted_at;
