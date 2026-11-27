-- +goose Up
-- Tenders follow-ups: the awarded supplier is a real FK now that suppliers
-- carry (company_id, id) uniqueness, and existing companies get the same
-- starter numbering series and approval rule that seedProjectCatalogue writes
-- for new ones (migration 20261105130900 is the pattern this mirrors).

ALTER TABLE tenders
  ADD CONSTRAINT fk_tender_awarded_supplier
  FOREIGN KEY (company_id, awarded_supplier_id)
  REFERENCES suppliers (company_id, id);

-- Numbering series default for tender numbers (doc 4.2). Optional by design:
-- a missing row falls back to defaultNumberSeries in code.
INSERT INTO number_series_settings (company_id, series_code, prefix, number_format, sequence_reset)
SELECT c.id, 'TND', 'TND', '{PREFIX}-{PROJ}-{SEQ:4}', 'never'
FROM companies c
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM number_series_settings existing
      WHERE existing.company_id = c.id AND existing.series_code = 'TND'
    );

-- Starter approval rule: the project's manager signs off a tender before it
-- goes out, matching how material requests and BOQ revisions route.
INSERT INTO approval_rules
  (public_id, company_id, entity_type, amount_from, amount_to, step_order,
   approver_kind, approver_role_id, approver_user_id, approver_project_role,
   step_kind, min_approvals, chain_mode, is_active)
SELECT
  UUID_TO_BIN(UUID()),
  c.id,
  'tender',
  0,
  NULL,
  1,
  'project_role',
  NULL,
  NULL,
  'project_manager',
  'single',
  1,
  'cumulative',
  1
FROM companies c
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM approval_rules existing
      WHERE existing.company_id = c.id
        AND existing.entity_type = 'tender'
        AND existing.step_order = 1
        AND existing.amount_from = 0
        AND existing.amount_to IS NULL
    );

-- +goose Down
DELETE FROM approval_rules WHERE entity_type = 'tender';
DELETE FROM number_series_settings WHERE series_code = 'TND';
ALTER TABLE tenders DROP FOREIGN KEY fk_tender_awarded_supplier;
