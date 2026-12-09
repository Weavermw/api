ALTER TABLE purchase_orders
  DROP CHECK chk_po_status,
  ADD CONSTRAINT chk_po_status CHECK (status IN
    ('draft','pending_approval','approved','issued','partially_received','received','closed','cancelled')),
  DROP COLUMN rejection_reason;
