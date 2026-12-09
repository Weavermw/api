-- Prices are restored to the seeded values with their own version rows.
INSERT INTO plan_pricing_versions
  (plan_id, version_no, price_mwk, prepaid_discounts, effective_at)
SELECT id, pricing_version + 1, 35000.00, prepaid_discounts, NOW(6)
FROM plans
WHERE code = 'business' AND price_mwk <> 35000.00;

UPDATE plans
SET price_mwk = 35000.00, pricing_version = pricing_version + 1
WHERE code = 'business' AND price_mwk <> 35000.00;

INSERT INTO plan_pricing_versions
  (plan_id, version_no, price_mwk, prepaid_discounts, effective_at)
SELECT id, pricing_version + 1, 75000.00, prepaid_discounts, NOW(6)
FROM plans
WHERE code = 'enterprise' AND price_mwk <> 75000.00;

UPDATE plans
SET price_mwk = 75000.00, pricing_version = pricing_version + 1
WHERE code = 'enterprise' AND price_mwk <> 75000.00;
