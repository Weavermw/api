ALTER TABLE purchase_requisitions
  DROP CHECK chk_preq_site_project,
  DROP FOREIGN KEY fk_preq_site,
  DROP KEY ix_preq_site,
  DROP COLUMN site_id;
