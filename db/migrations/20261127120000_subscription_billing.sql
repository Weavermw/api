-- +goose Up
-- Subscription billing: prepaid terms with discounts, payment records and a
-- subscription event audit trail. Manual payment confirmation first; the schema
-- leaves room for a gateway later (method is a free VARCHAR, proof links to
-- documents).
--
-- These columns are new to every database, so plain ALTERs are safe here — and
-- sqlc can only see statically declared DDL, not the PREPARE-guarded style used
-- for columns that might already exist on a developer database.

-- plans.prepaid_discounts: {"6":{"type":"percent","value":5}, ...}
-- key = months prepaid (6|12|24), type = percent|flat (flat = total MWK off).
ALTER TABLE plans
  ADD COLUMN prepaid_discounts JSON NULL AFTER features;

-- subscriptions.paid_until is the authoritative "access paid through" date for
-- prepaid terms; current_period_end stays for monthly-view compatibility.
ALTER TABLE subscriptions
  ADD COLUMN paid_until DATETIME(6) NULL AFTER current_period_end,
  ADD COLUMN payment_term_months INT UNSIGNED NULL AFTER paid_until;

CREATE TABLE IF NOT EXISTS subscription_payments (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id          BINARY(16)      NOT NULL,
  company_id         BIGINT UNSIGNED NOT NULL,
  subscription_id    BIGINT UNSIGNED NOT NULL,
  plan_id            BIGINT UNSIGNED NOT NULL,
  term_months        INT UNSIGNED    NOT NULL,
  gross_mwk          DECIMAL(18,2)   NOT NULL,
  discount_mwk       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  amount_mwk         DECIMAL(18,2)   NOT NULL,
  currency           CHAR(3)         NOT NULL DEFAULT 'MWK',
  status             VARCHAR(20)     NOT NULL DEFAULT 'pending',
  method             VARCHAR(30)     NULL,
  reference          VARCHAR(100)    NULL,
  proof_document_id  BIGINT UNSIGNED NULL,
  period_start       DATETIME(6)     NULL,
  period_end         DATETIME(6)     NULL,
  recorded_by        BIGINT UNSIGNED NULL,
  confirmed_by       BIGINT UNSIGNED NULL,
  confirmed_at       DATETIME(6)     NULL,
  notes              TEXT            NULL,
  created_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at         DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_subscription_payments_public_id (public_id),
  KEY idx_subscription_payments_company (company_id, status),
  KEY idx_subscription_payments_subscription (subscription_id),
  CONSTRAINT fk_subscription_payments_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_subscription_payments_subscription FOREIGN KEY (subscription_id) REFERENCES subscriptions(id) ON DELETE CASCADE,
  CONSTRAINT fk_subscription_payments_plan FOREIGN KEY (plan_id) REFERENCES plans(id),
  CONSTRAINT chk_subscription_payments_status CHECK (status IN ('pending','confirmed','failed','refunded')),
  CONSTRAINT chk_subscription_payments_term CHECK (term_months IN (1,6,12,24))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE IF NOT EXISTS subscription_events (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id       BINARY(16)      NOT NULL,
  company_id      BIGINT UNSIGNED NOT NULL,
  subscription_id BIGINT UNSIGNED NULL,
  event           VARCHAR(40)     NOT NULL,
  from_plan_id    BIGINT UNSIGNED NULL,
  to_plan_id      BIGINT UNSIGNED NULL,
  actor_user_id   BIGINT UNSIGNED NULL,
  metadata        JSON            NULL,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_subscription_events_public_id (public_id),
  KEY idx_subscription_events_company (company_id, created_at),
  CONSTRAINT fk_subscription_events_company FOREIGN KEY (company_id) REFERENCES companies(id) ON DELETE CASCADE,
  CONSTRAINT fk_subscription_events_subscription FOREIGN KEY (subscription_id) REFERENCES subscriptions(id) ON DELETE SET NULL,
  CONSTRAINT fk_subscription_events_from_plan FOREIGN KEY (from_plan_id) REFERENCES plans(id),
  CONSTRAINT fk_subscription_events_to_plan FOREIGN KEY (to_plan_id) REFERENCES plans(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Paid tiers. price_mwk is the MONTHLY price; prepaid_discounts applies to
-- 6/12/24-month prepayment (percent of gross, or flat MWK off the total).
INSERT INTO plans (public_id, code, name, description, price_mwk, billing_interval,
                   max_users, max_projects, max_employees, max_storage_mb, max_file_size_mb,
                   features, prepaid_discounts, is_active, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), 'starter', 'Starter',
       'For small contractors getting organised',
       15000.00, 'monthly', 15, 10, 50, 10240, 50,
       '{"projects": true, "boq": true, "procurement": true, "inventory": true, "payroll": true, "finance": true}',
       '{"6":{"type":"percent","value":5},"12":{"type":"percent","value":10},"24":{"type":"percent","value":15}}',
       1, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM plans WHERE code = 'starter');

INSERT INTO plans (public_id, code, name, description, price_mwk, billing_interval,
                   max_users, max_projects, max_employees, max_storage_mb, max_file_size_mb,
                   features, prepaid_discounts, is_active, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), 'business', 'Business',
       'For growing firms running several sites',
       35000.00, 'monthly', 50, 50, 200, 51200, 100,
       '{"projects": true, "boq": true, "procurement": true, "inventory": true, "payroll": true, "finance": true}',
       '{"6":{"type":"percent","value":5},"12":{"type":"percent","value":10},"24":{"type":"percent","value":15}}',
       1, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM plans WHERE code = 'business');

INSERT INTO plans (public_id, code, name, description, price_mwk, billing_interval,
                   max_users, max_projects, max_employees, max_storage_mb, max_file_size_mb,
                   features, prepaid_discounts, is_active, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), 'enterprise', 'Enterprise',
       'For larger contractors and multi-branch operations',
       75000.00, 'monthly', 200, 200, 1000, 204800, 250,
       '{"projects": true, "boq": true, "procurement": true, "inventory": true, "payroll": true, "finance": true}',
       '{"6":{"type":"flat","value":20000},"12":{"type":"flat","value":50000},"24":{"type":"flat","value":120000}}',
       1, NOW(6), NOW(6)
WHERE NOT EXISTS (SELECT 1 FROM plans WHERE code = 'enterprise');

-- +goose Down
DROP TABLE IF EXISTS subscription_events;
DROP TABLE IF EXISTS subscription_payments;
DELETE FROM plans WHERE code IN ('starter','business','enterprise');
ALTER TABLE subscriptions DROP COLUMN payment_term_months;
ALTER TABLE subscriptions DROP COLUMN paid_until;
ALTER TABLE plans DROP COLUMN prepaid_discounts;
