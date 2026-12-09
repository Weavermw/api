DROP TABLE IF EXISTS boq_item_resources;
DROP TABLE IF EXISTS boq_items;
DROP TABLE IF EXISTS boq_sections;
ALTER TABLE boqs DROP FOREIGN KEY fk_boq_current_revision;
DROP TABLE IF EXISTS boq_revisions;
DROP TABLE IF EXISTS boqs;
