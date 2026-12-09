-- Reprice the paid tiers: Business MWK 89,000/mo, Enterprise MWK 200,000/mo.
-- Mirrors AdminUpdatePlanPricing: bump pricing_version and keep an immutable
-- plan_pricing_versions row so past subscription_payments stay attributable.
-- Each statement is guarded by the old price so re-running is a no-op.

INSERT INTO plan_pricing_versions
  (plan_id, version_no, price_mwk, prepaid_discounts, effective_at)
SELECT id, pricing_version + 1, 89000.00, prepaid_discounts, NOW(6)
FROM plans
WHERE code = 'business' AND price_mwk <> 89000.00;

UPDATE plans
SET price_mwk = 89000.00, pricing_version = pricing_version + 1
WHERE code = 'business' AND price_mwk <> 89000.00;

INSERT INTO plan_pricing_versions
  (plan_id, version_no, price_mwk, prepaid_discounts, effective_at)
SELECT id, pricing_version + 1, 200000.00, prepaid_discounts, NOW(6)
FROM plans
WHERE code = 'enterprise' AND price_mwk <> 200000.00;

UPDATE plans
SET price_mwk = 200000.00, pricing_version = pricing_version + 1
WHERE code = 'enterprise' AND price_mwk <> 200000.00;
