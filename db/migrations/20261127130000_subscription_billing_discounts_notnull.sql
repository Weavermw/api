-- +goose Up
-- plans seeded before prepaid_discounts existed hold NULL, and sqlc's JSON scan
-- cannot store NULL into jsontext.Value — every GetPlanByCode / plan listing
-- failed with a scan error. Backfill an empty object and make the column
-- NOT NULL so the invariant holds for good.
UPDATE plans SET prepaid_discounts = JSON_OBJECT() WHERE prepaid_discounts IS NULL;
ALTER TABLE plans MODIFY COLUMN prepaid_discounts JSON NOT NULL;

-- +goose Down
ALTER TABLE plans MODIFY COLUMN prepaid_discounts JSON NULL;
