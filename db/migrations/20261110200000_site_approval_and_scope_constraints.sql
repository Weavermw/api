-- +goose Up
-- Close two Phase 4 integration gaps without modifying earlier migrations:
-- site approvals need safe defaults, and procurement site references must be
-- constrained to the same company and project.

INSERT INTO approval_rules
  (public_id, company_id, entity_type, amount_from, amount_to, step_order,
   approver_kind, approver_role_id, approver_user_id, approver_project_role, is_active)
SELECT
  UUID_TO_BIN(UUID()),
  c.id,
  seed.entity_type,
  0,
  NULL,
  1,
  'project_role',
  NULL,
  NULL,
  'project_manager',
  1
FROM companies c
JOIN (
  SELECT 'site_request' AS entity_type
  UNION ALL SELECT 'site_report'
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
    SELECT 1
    FROM approval_rules existing
    WHERE existing.company_id = c.id
      AND existing.entity_type = seed.entity_type
  );

ALTER TABLE rfqs
  DROP FOREIGN KEY fk_rfq_site,
  ADD CONSTRAINT fk_rfq_delivery_site_project
    FOREIGN KEY (company_id, project_id, delivery_site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE RESTRICT,
  ADD CONSTRAINT chk_rfq_site_requires_project
    CHECK (delivery_site_id IS NULL OR project_id IS NOT NULL);

ALTER TABLE purchase_orders
  DROP FOREIGN KEY fk_po_site,
  ADD UNIQUE KEY uq_po_site_project_ref (company_id, id, project_id, delivery_site_id),
  ADD CONSTRAINT fk_po_delivery_site_project
    FOREIGN KEY (company_id, project_id, delivery_site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE RESTRICT,
  ADD CONSTRAINT chk_po_site_requires_project
    CHECK (delivery_site_id IS NULL OR project_id IS NOT NULL);

ALTER TABLE goods_receipts
  DROP FOREIGN KEY fk_grn_site,
  ADD CONSTRAINT fk_grn_site_project
    FOREIGN KEY (company_id, project_id, site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE RESTRICT,
  ADD CONSTRAINT fk_grn_po_site_project
    FOREIGN KEY (company_id, po_id, project_id, site_id)
    REFERENCES purchase_orders (company_id, id, project_id, delivery_site_id) ON DELETE RESTRICT,
  ADD CONSTRAINT chk_grn_site_requires_project
    CHECK (site_id IS NULL OR project_id IS NOT NULL);

-- +goose Down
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
