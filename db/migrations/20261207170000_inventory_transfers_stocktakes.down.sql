ALTER TABLE site_store_movements
  DROP FOREIGN KEY fk_ssm_item,
  DROP KEY ix_ssm_item,
  DROP COLUMN catalog_item_id;
DROP TABLE IF EXISTS stocktake_lines;
DROP TABLE IF EXISTS stocktakes;
DROP TABLE IF EXISTS stock_transfer_lines;
DROP TABLE IF EXISTS stock_transfers;
