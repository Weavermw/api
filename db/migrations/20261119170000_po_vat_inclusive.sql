-- +goose Up
-- Quotation prices are often VAT-inclusive (the supplier's price already
-- contains VAT). vat_inclusive tells the totals engine to extract VAT from
-- the gross instead of adding it on top.

ALTER TABLE purchase_orders
  ADD COLUMN vat_inclusive TINYINT(1) NOT NULL DEFAULT 0 AFTER vat_amount;

-- +goose Down
ALTER TABLE purchase_orders
  DROP COLUMN vat_inclusive;
