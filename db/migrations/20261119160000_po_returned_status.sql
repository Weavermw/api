-- +goose Up
-- "Return for changes" on a purchase order now lands as a real 'returned'
-- status with the approver's comment in rejection_reason, instead of
-- silently resetting to draft.

ALTER TABLE purchase_orders
  DROP CHECK chk_po_status,
  ADD CONSTRAINT chk_po_status CHECK (status IN
    ('draft','pending_approval','approved','rejected','returned','issued',
     'partially_received','received','closed','cancelled')),
  ADD COLUMN rejection_reason VARCHAR(1000) NULL AFTER status;

-- +goose Down
ALTER TABLE purchase_orders
  DROP CHECK chk_po_status,
  ADD CONSTRAINT chk_po_status CHECK (status IN
    ('draft','pending_approval','approved','issued','partially_received','received','closed','cancelled')),
  DROP COLUMN rejection_reason;
