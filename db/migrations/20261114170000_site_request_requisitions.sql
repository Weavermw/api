-- +goose Up
-- Every approved site request becomes a draft purchase requisition so it
-- appears in Procurement. site_request_id links back; plain column + index,
-- no FK - the requisition must survive site-request cleanup and MySQL rejects
-- ON DELETE SET NULL on the NOT NULL company_id of a composite key anyway.
ALTER TABLE purchase_requisitions
  ADD COLUMN site_request_id BIGINT UNSIGNED NULL AFTER approval_request_id,
  ADD KEY ix_pr_site_request (company_id, site_request_id);

-- +goose Down
ALTER TABLE purchase_requisitions
  DROP KEY ix_pr_site_request,
  DROP COLUMN site_request_id;
