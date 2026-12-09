DELETE sc FROM supplier_categories sc
JOIN catalog_categories cc ON cc.company_id = sc.company_id AND cc.name = sc.name
WHERE cc.parent_id IS NULL AND cc.code IN
  ('CEM','AGR','BRK','STL','TMB','ROF','PLM','ELE','PNT','DWD','TIL','HDW','FRM','FUEL','PPE','TLS','PLANT','TRANS','PROF');

DELETE FROM catalog_categories WHERE parent_id IS NULL AND code IN
  ('CEM','AGR','BRK','STL','TMB','ROF','PLM','ELE','PNT','DWD','TIL','HDW','FRM','FUEL','PPE','TLS','PLANT','TRANS','PROF');

DELETE FROM approval_rules WHERE entity_type IN
  ('supplier','boq_revision','material_request','purchase_requisition','purchase_order','supplier_invoice');

DELETE FROM number_series_settings WHERE series_code IN
  ('PRJ','MR','PR','RFQ','PO','GRN','GRT','SIN','SUP','CLI');
