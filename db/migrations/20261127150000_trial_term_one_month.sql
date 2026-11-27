-- +goose Up
-- The trial is a one-month evaluation: record it as a 1-month term so billing
-- views and enforcement treat it consistently with paid monthly plans.
UPDATE subscriptions SET payment_term_months = 1 WHERE payment_term_months IS NULL;
UPDATE subscriptions s JOIN plans p ON p.id = s.plan_id
SET s.payment_term_months = 1 WHERE p.code = 'trial' AND s.payment_term_months IS NULL;

-- +goose Down
UPDATE subscriptions SET payment_term_months = NULL WHERE payment_term_months = 1;
