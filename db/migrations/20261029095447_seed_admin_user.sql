-- +goose Up
-- Seed the trial plan. Platform administrators must be provisioned securely
-- outside migrations; never create a shared demo tenant or default admin here.

-- Create default plan (trial)
INSERT INTO plans (public_id, code, name, description, price_mwk, billing_interval, max_users, max_projects, features, is_active, created_at, updated_at)
VALUES (
    UUID_TO_BIN(UUID()),
    'trial',
    'Trial Plan',
    '30-day trial plan with all features',
    0.00,
    'monthly',
    10,
    5,
    '{"projects": true, "boq": true, "procurement": true, "inventory": true, "payroll": true, "finance": true}',
    1,
    NOW(6),
    NOW(6)
);

-- +goose Down
DELETE FROM plans WHERE code = 'trial';
