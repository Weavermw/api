ALTER TABLE goods_receipts
  DROP FOREIGN KEY fk_grn_po_site_project,
  DROP FOREIGN KEY fk_grn_site_project,
  DROP CHECK chk_grn_site_requires_project,
  ADD CONSTRAINT fk_grn_site FOREIGN KEY (site_id)
    REFERENCES project_sites (id) ON DELETE CASCADE;

ALTER TABLE purchase_orders
  DROP FOREIGN KEY fk_po_delivery_site_project,
  DROP CHECK chk_po_site_requires_project,
  DROP INDEX uq_po_site_project_ref,
  ADD CONSTRAINT fk_po_site FOREIGN KEY (delivery_site_id)
    REFERENCES project_sites (id) ON DELETE CASCADE;

ALTER TABLE rfqs
  DROP FOREIGN KEY fk_rfq_delivery_site_project,
  DROP CHECK chk_rfq_site_requires_project,
  ADD CONSTRAINT fk_rfq_site FOREIGN KEY (delivery_site_id)
    REFERENCES project_sites (id) ON DELETE CASCADE;

-- Keep seeded approval rules on rollback: the table has no migration marker,
-- so deleting by rule attributes could remove a company administrator's rule.
