-- +goose Up
-- Proration credits: unused paid time converts to a credit balance (MWK) that
-- is applied to the next subscription payment. Payments/invoices record how
-- much credit was applied for auditability.
ALTER TABLE subscriptions
  ADD COLUMN credit_mwk DECIMAL(12,2) NOT NULL DEFAULT 0 AFTER paid_until;

ALTER TABLE subscription_payments
  ADD COLUMN credit_mwk DECIMAL(12,2) NOT NULL DEFAULT 0 AFTER discount_mwk;

ALTER TABLE subscription_invoices
  ADD COLUMN credit_mwk DECIMAL(12,2) NOT NULL DEFAULT 0 AFTER discount_mwk;

-- +goose Down
ALTER TABLE subscription_invoices DROP COLUMN credit_mwk;
ALTER TABLE subscription_payments DROP COLUMN credit_mwk;
ALTER TABLE subscriptions DROP COLUMN credit_mwk;
