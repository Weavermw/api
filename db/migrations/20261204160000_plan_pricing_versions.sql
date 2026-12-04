-- +goose Up
-- Keep an immutable record for each plan price/discount configuration. New
-- subscription payments retain the version that was used to calculate them.
ALTER TABLE plans
  ADD COLUMN pricing_version INT UNSIGNED NOT NULL DEFAULT 1 AFTER prepaid_discounts;

CREATE TABLE plan_pricing_versions (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  plan_id            BIGINT UNSIGNED NOT NULL,
  version_no         INT UNSIGNED    NOT NULL,
  price_mwk          DECIMAL(18,2)   NOT NULL,
  prepaid_discounts  JSON            NULL,
  effective_at       DATETIME(6)     NOT NULL,
  created_by         BIGINT UNSIGNED NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_plan_pricing_versions_plan_version (plan_id, version_no),
  KEY idx_plan_pricing_versions_created_by (created_by),
  CONSTRAINT fk_plan_pricing_versions_plan
    FOREIGN KEY (plan_id) REFERENCES plans(id) ON DELETE RESTRICT,
  CONSTRAINT fk_plan_pricing_versions_created_by
    FOREIGN KEY (created_by) REFERENCES users(id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO plan_pricing_versions
  (plan_id, version_no, price_mwk, prepaid_discounts, effective_at)
SELECT id, pricing_version, price_mwk, prepaid_discounts, updated_at
FROM plans;

ALTER TABLE subscription_payments
  ADD COLUMN pricing_version INT UNSIGNED NULL AFTER plan_id,
  ADD KEY idx_subscription_payments_plan_version (plan_id, pricing_version),
  ADD CONSTRAINT fk_subscription_payments_plan_version
    FOREIGN KEY (plan_id, pricing_version)
    REFERENCES plan_pricing_versions(plan_id, version_no);

-- +goose Down
ALTER TABLE subscription_payments
  DROP FOREIGN KEY fk_subscription_payments_plan_version,
  DROP KEY idx_subscription_payments_plan_version,
  DROP COLUMN pricing_version;
DROP TABLE plan_pricing_versions;
ALTER TABLE plans DROP COLUMN pricing_version;
