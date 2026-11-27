-- +goose Up
-- "Return for changes" on a purchase requisition now lands as a real
-- 'returned' status with the approver's comment in rejection_reason, instead
-- of silently resetting to draft.

ALTER TABLE purchase_requisitions
  DROP CHECK chk_preq_status,
  ADD CONSTRAINT chk_preq_status CHECK (status IN
    ('draft','pending_approval','approved','rejected','returned','partially_ordered','ordered','cancelled'));

-- +goose Down
ALTER TABLE purchase_requisitions
  DROP CHECK chk_preq_status,
  ADD CONSTRAINT chk_preq_status CHECK (status IN
    ('draft','pending_approval','approved','rejected','partially_ordered','ordered','cancelled'));
