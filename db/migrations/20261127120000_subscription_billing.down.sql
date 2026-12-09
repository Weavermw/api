DROP TABLE IF EXISTS subscription_events;
DROP TABLE IF EXISTS subscription_payments;
DELETE FROM plans WHERE code IN ('starter','business','enterprise');
ALTER TABLE subscriptions DROP COLUMN payment_term_months;
ALTER TABLE subscriptions DROP COLUMN paid_until;
ALTER TABLE plans DROP COLUMN prepaid_discounts;
