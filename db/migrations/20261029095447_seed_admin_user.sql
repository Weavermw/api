-- +goose Up
-- Seed admin user and demo company

-- Create demo company
INSERT INTO companies (public_id, name, legal_name, slug, country_code, currency, timezone, status, created_at, updated_at)
VALUES (
    UUID_TO_BIN(UUID()),
    'BuildFlow Demo',
    'BuildFlow Demo Company',
    'buildflow-demo',
    'MW',
    'MWK',
    'Africa/Blantyre',
    'active',
    NOW(6),
    NOW(6)
);

-- Get the company ID (we'll use LAST_INSERT_ID after inserting)
SET @company_id = LAST_INSERT_ID();

-- Create company settings
INSERT INTO company_settings (company_id, vat_rate, fiscal_year_start_month, date_format, number_format, created_at, updated_at)
VALUES (
    @company_id,
    '16.50',
    7,
    'YYYY-MM-DD',
    '#,##0.00',
    NOW(6),
    NOW(6)
);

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

-- Create subscription for the company
INSERT INTO subscriptions (public_id, company_id, plan_id, status, trial_ends_at, current_period_start, current_period_end, created_at, updated_at)
VALUES (
    UUID_TO_BIN(UUID()),
    @company_id,
    (SELECT id FROM plans WHERE code = 'trial'),
    'trialing',
    DATE_ADD(NOW(), INTERVAL 30 DAY),
    NOW(),
    DATE_ADD(NOW(), INTERVAL 30 DAY),
    NOW(6),
    NOW(6)
);

-- Create admin user
INSERT INTO users (public_id, email, phone, password_hash, first_name, last_name, status, is_platform_admin, created_at, updated_at)
VALUES (
    UUID_TO_BIN(UUID()),
    'admin@buildflow.com',
    '+265999123456',
    '$argon2id$v=19$m=65536,t=3,p=4$kQa9ocPLo4Nlm9UIO8iKaQ$XFU/m7hpv8tly9OmUp8tD60d047hFBY7OlFPGop0rXw',
    'Admin',
    'User',
    'active',
    1,
    NOW(6),
    NOW(6)
);

SET @user_id = LAST_INSERT_ID();

-- Get the system owner role ID
SET @system_owner_role_id = (SELECT id FROM roles WHERE code = 'owner' AND company_id IS NULL);

-- Create a custom owner role for this company (clone of system owner role)
INSERT INTO roles (public_id, company_id, based_on_role_id, code, name, description, is_system, created_at, updated_at)
VALUES (
    UUID_TO_BIN(UUID()),
    @company_id,
    @system_owner_role_id,
    'owner',
    'Owner',
    'Full access to company resources',
    0,
    NOW(6),
    NOW(6)
);

SET @custom_owner_role_id = LAST_INSERT_ID();

-- Copy all permissions from system owner role to custom owner role
INSERT INTO role_permissions (role_id, permission_id)
SELECT @custom_owner_role_id, permission_id
FROM role_permissions
WHERE role_id = @system_owner_role_id;

-- Add admin as owner of the company using the custom role
INSERT INTO company_members (public_id, company_id, user_id, role_id, job_title, status, joined_at, created_at, updated_at)
VALUES (
    UUID_TO_BIN(UUID()),
    @company_id,
    @user_id,
    @custom_owner_role_id,
    'System Administrator',
    'active',
    NOW(6),
    NOW(6),
    NOW(6)
);

-- +goose Down
-- Remove admin user and demo company
DELETE FROM company_members WHERE user_id = (SELECT id FROM users WHERE email = 'admin@buildflow.com');
DELETE FROM company_members WHERE company_id = (SELECT id FROM companies WHERE slug = 'buildflow-demo');
DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE company_id = (SELECT id FROM companies WHERE slug = 'buildflow-demo'));
DELETE FROM roles WHERE company_id = (SELECT id FROM companies WHERE slug = 'buildflow-demo');
DELETE FROM users WHERE email = 'admin@buildflow.com';
DELETE FROM subscriptions WHERE company_id = (SELECT id FROM companies WHERE slug = 'buildflow-demo');
DELETE FROM company_settings WHERE company_id = (SELECT id FROM companies WHERE slug = 'buildflow-demo');
DELETE FROM companies WHERE slug = 'buildflow-demo';
DELETE FROM plans WHERE code = 'trial';
