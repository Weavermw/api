DELETE FROM approval_rules WHERE entity_type = 'tender';
DELETE FROM number_series_settings WHERE series_code = 'TND';
ALTER TABLE tenders DROP FOREIGN KEY fk_tender_awarded_supplier;
