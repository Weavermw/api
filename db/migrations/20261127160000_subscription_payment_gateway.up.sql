-- Gateway payment tracking on subscription_payments: the PayChangu tx_ref and
-- the hosted checkout URL issued for a pending payment.
ALTER TABLE subscription_payments
  ADD COLUMN gateway_ref  VARCHAR(100) NULL AFTER reference,
  ADD COLUMN checkout_url TEXT         NULL AFTER gateway_ref;
