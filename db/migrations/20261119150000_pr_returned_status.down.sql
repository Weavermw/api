ALTER TABLE purchase_requisitions
  DROP CHECK chk_preq_status,
  ADD CONSTRAINT chk_preq_status CHECK (status IN
    ('draft','pending_approval','approved','rejected','partially_ordered','ordered','cancelled'));
