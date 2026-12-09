ALTER TABLE purchase_requisitions
  DROP KEY ix_pr_site_request,
  DROP COLUMN site_request_id;
