ALTER TABLE subscription_payments
  DROP FOREIGN KEY fk_subscription_payments_plan_version,
  DROP KEY idx_subscription_payments_plan_version,
  DROP COLUMN pricing_version;
DROP TABLE plan_pricing_versions;
ALTER TABLE plans DROP COLUMN pricing_version;
