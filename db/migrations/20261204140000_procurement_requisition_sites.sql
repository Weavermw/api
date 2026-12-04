-- +goose Up
ALTER TABLE purchase_requisitions
  ADD COLUMN site_id BIGINT UNSIGNED NULL AFTER project_id,
  ADD KEY ix_preq_site (company_id, project_id, site_id),
  ADD CONSTRAINT fk_preq_site FOREIGN KEY (company_id, project_id, site_id)
    REFERENCES project_sites (company_id, project_id, id) ON DELETE RESTRICT,
  ADD CONSTRAINT chk_preq_site_project CHECK (site_id IS NULL OR project_id IS NOT NULL);

-- +goose Down
ALTER TABLE purchase_requisitions
  DROP CHECK chk_preq_site_project,
  DROP FOREIGN KEY fk_preq_site,
  DROP KEY ix_preq_site,
  DROP COLUMN site_id;
