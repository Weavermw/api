-- Companies, settings, plans and subscriptions.

-- name: GetCompanyByID :one
SELECT * FROM companies WHERE id = ? AND deleted_at IS NULL;

-- name: GetCompanyByPublicID :one
SELECT * FROM companies WHERE public_id = ? AND deleted_at IS NULL;

-- name: GetCompanyBySlug :one
SELECT * FROM companies WHERE slug = ? AND deleted_at IS NULL;

-- name: SlugExists :one
SELECT COUNT(*) AS total FROM companies WHERE slug = ?;

-- name: CreateCompany :execresult
INSERT INTO companies (
  public_id, name, legal_name, slug, registration_number, tpin,
  ncic_registration_number, ncic_category, vat_registered, vat_number,
  email, phone, website, address_line, city, district, region,
  country_code, currency, timezone, status, created_by_user_id
) VALUES (
  ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?,
  'MW', 'MWK', 'Africa/Blantyre', 'pending_verification', ?
);

-- name: UpdateCompany :exec
UPDATE companies
SET name = COALESCE(sqlc.narg('name'), name),
    legal_name = COALESCE(sqlc.narg('legal_name'), legal_name),
    registration_number = COALESCE(sqlc.narg('registration_number'), registration_number),
    tpin = COALESCE(sqlc.narg('tpin'), tpin),
    ncic_registration_number = COALESCE(sqlc.narg('ncic_registration_number'), ncic_registration_number),
    ncic_category = COALESCE(sqlc.narg('ncic_category'), ncic_category),
    vat_registered = COALESCE(sqlc.narg('vat_registered'), vat_registered),
    vat_number = COALESCE(sqlc.narg('vat_number'), vat_number),
    email = COALESCE(sqlc.narg('email'), email),
    phone = COALESCE(sqlc.narg('phone'), phone),
    website = COALESCE(sqlc.narg('website'), website),
    address_line = COALESCE(sqlc.narg('address_line'), address_line),
    city = COALESCE(sqlc.narg('city'), city),
    district = COALESCE(sqlc.narg('district'), district),
    region = COALESCE(sqlc.narg('region'), region),
    logo_url = COALESCE(sqlc.narg('logo_url'), logo_url),
    updated_at = NOW(6)
WHERE id = sqlc.arg('id');

-- name: SetCompanyStatus :exec
UPDATE companies SET status = ?, updated_at = NOW(6) WHERE id = ?;

-- name: SoftDeleteCompany :exec
UPDATE companies SET status = 'closed', deleted_at = NOW(6), updated_at = NOW(6) WHERE id = ?;

-- name: ListCompanies :many
SELECT c.public_id, c.name, c.slug, c.status, c.city, c.created_at,
       COUNT(cm.id) AS member_count
FROM companies c
LEFT JOIN company_members cm ON cm.company_id = c.id AND cm.status = 'active'
WHERE c.deleted_at IS NULL
GROUP BY c.id, c.public_id, c.name, c.slug, c.status, c.city, c.created_at
ORDER BY c.name
LIMIT ? OFFSET ?;

-- name: CountCompanies :one
SELECT COUNT(*) AS total FROM companies WHERE deleted_at IS NULL;

-- Company settings (one row per company) -------------------------------------

-- name: CreateCompanySetting :exec
INSERT INTO company_settings (company_id, vat_rate, fiscal_year_start_month, date_format, number_format, company_code)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GetCompanySetting :one
SELECT company_id, vat_rate, fiscal_year_start_month, date_format, number_format,
       company_code, created_at, updated_at
FROM company_settings WHERE company_id = ?;

-- name: UpdateCompanySetting :exec
UPDATE company_settings
SET vat_rate = COALESCE(sqlc.narg('vat_rate'), vat_rate),
    fiscal_year_start_month = COALESCE(sqlc.narg('fiscal_year_start_month'), fiscal_year_start_month),
    date_format = COALESCE(sqlc.narg('date_format'), date_format),
    number_format = COALESCE(sqlc.narg('number_format'), number_format),
    company_code = COALESCE(sqlc.narg('company_code'), company_code),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id');

-- Companies the user belongs to ----------------------------------------------

-- name: ListUserCompanies :many
SELECT c.id, c.public_id, c.name, c.slug, c.status, cm.role_id, r.code AS role_code, r.name AS role_name
FROM company_members cm
JOIN companies c ON c.id = cm.company_id
JOIN roles r ON r.id = cm.role_id
WHERE cm.user_id = ? AND cm.status = 'active' AND c.deleted_at IS NULL
ORDER BY c.name;

-- name: ListUserCompaniesPaged :many
SELECT c.id, c.public_id, c.name, c.slug, c.status, cm.role_id, r.code AS role_code, r.name AS role_name
FROM company_members cm
JOIN companies c ON c.id = cm.company_id
JOIN roles r ON r.id = cm.role_id
WHERE cm.user_id = sqlc.arg('user_id') AND cm.status = 'active' AND c.deleted_at IS NULL
ORDER BY c.name
LIMIT ? OFFSET ?;

-- name: CountUserCompanies :one
SELECT COUNT(*) AS total
FROM company_members cm
JOIN companies c ON c.id = cm.company_id
WHERE cm.user_id = ? AND cm.status = 'active' AND c.deleted_at IS NULL;

-- Plans and subscriptions ----------------------------------------------------

-- name: GetPlanByCode :one
SELECT * FROM plans WHERE code = ?;

-- name: GetPlanByCodeForUpdate :one
SELECT * FROM plans WHERE code = ? FOR UPDATE;

-- name: GetPlanByID :one
SELECT * FROM plans WHERE id = ?;

-- name: ListPlans :many
SELECT * FROM plans
WHERE is_active = 1
ORDER BY price_mwk
LIMIT ? OFFSET ?;

-- name: CountPlans :one
SELECT COUNT(*) AS total FROM plans WHERE is_active = 1;

-- The plan limits travel with the subscription so the desktop app can state them
-- and the API can enforce them on upload without a second lookup (doc 10).
-- name: GetSubscriptionByCompany :one
SELECT s.*, p.public_id AS plan_public_id, p.code AS plan_code, p.name AS plan_name,
       p.price_mwk AS plan_price_mwk, p.billing_interval AS plan_billing_interval,
       p.max_users AS plan_max_users, p.max_projects AS plan_max_projects,
       p.max_storage_mb AS plan_max_storage_mb, p.max_file_size_mb AS plan_max_file_size_mb,
       p.features AS plan_features, p.prepaid_discounts AS plan_prepaid_discounts,
       p.pricing_version AS plan_pricing_version,
       c.max_users_override AS company_max_users_override,
       c.max_projects_override AS company_max_projects_override
FROM subscriptions s
JOIN plans p ON p.id = s.plan_id
JOIN companies c ON c.id = s.company_id
WHERE s.company_id = ?;

-- name: CreateSubscription :execresult
INSERT INTO subscriptions (public_id, company_id, plan_id, status, trial_ends_at, current_period_start, current_period_end)
VALUES (?, ?, ?, 'trialing', ?, ?, ?);

-- name: UpdateSubscriptionPlan :exec
UPDATE subscriptions
SET plan_id = ?, status = ?, paid_until = ?, payment_term_months = ?, cancelled_at = NULL
WHERE id = ?;

-- name: ExpireSubscription :exec
UPDATE subscriptions SET status = 'expired' WHERE id = ? AND status IN ('trialing','active','past_due');

-- name: CancelSubscription :exec
UPDATE subscriptions SET status = 'cancelled', cancelled_at = NOW(6) WHERE id = ? AND status != 'cancelled';

-- Subscription payments -------------------------------------------------------

-- name: CreateSubscriptionPayment :execresult
INSERT INTO subscription_payments
  (public_id, company_id, subscription_id, plan_id, pricing_version, term_months,
   gross_mwk, discount_mwk, credit_mwk, amount_mwk, status, period_start, period_end, recorded_by, notes)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?);

-- name: GetSubscriptionPayment :one
SELECT * FROM subscription_payments WHERE public_id = ?;

-- name: GetSubscriptionPaymentByID :one
SELECT * FROM subscription_payments WHERE id = ?;

-- name: ListSubscriptionPayments :many
SELECT sp.*, p.code AS plan_code, p.name AS plan_name,
       COALESCE(si.invoice_number, '') AS invoice_number,
       COALESCE(BIN_TO_UUID(si.public_id), '') AS invoice_public_id
FROM subscription_payments sp
JOIN plans p ON p.id = sp.plan_id
LEFT JOIN subscription_invoices si ON si.subscription_payment_id = sp.id
WHERE sp.company_id = ?
ORDER BY sp.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountSubscriptionPayments :one
SELECT COUNT(*) AS total FROM subscription_payments WHERE company_id = ?;

-- name: CountPendingSubscriptionPayments :one
SELECT COUNT(*) AS total FROM subscription_payments WHERE company_id = ? AND status = 'pending';

-- name: SubmitSubscriptionPaymentDetails :execresult
UPDATE subscription_payments
SET method = ?, reference = ?, notes = COALESCE(?, notes), updated_at = NOW(6)
WHERE id = ? AND company_id = ? AND status = 'pending';

-- name: ConfirmSubscriptionPayment :execresult
UPDATE subscription_payments
SET status = 'confirmed', method = ?, reference = ?, proof_document_id = ?,
    confirmed_by = ?, confirmed_at = NOW(6), notes = COALESCE(?, notes)
WHERE id = ? AND status = 'pending';

-- name: FailSubscriptionPayment :exec
UPDATE subscription_payments SET status = 'failed' WHERE id = ? AND status = 'pending';

-- name: CancelSubscriptionPayment :execresult
UPDATE subscription_payments SET status = 'cancelled' WHERE id = ? AND status = 'pending';

-- name: SetSubscriptionCredit :exec
UPDATE subscriptions SET credit_mwk = ? WHERE id = ?;

-- Subscription events ---------------------------------------------------------

-- name: InsertSubscriptionEvent :exec
INSERT INTO subscription_events
  (public_id, company_id, subscription_id, event, from_plan_id, to_plan_id, actor_user_id, metadata)
VALUES (?, ?, ?, ?, ?, ?, ?, ?);

-- Platform admin: all tenants -------------------------------------------------

-- name: ListAllCompanies :many
SELECT c.id, c.public_id, c.name, c.legal_name, c.slug, c.status, c.created_at,
       p.name AS plan_name, s.status AS sub_status, s.paid_until, s.trial_ends_at, s.payment_term_months
FROM companies c
LEFT JOIN subscriptions s ON s.company_id = c.id
LEFT JOIN plans p ON p.id = s.plan_id
WHERE c.deleted_at IS NULL
ORDER BY c.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountAllCompanies :one
SELECT COUNT(*) AS total FROM companies WHERE deleted_at IS NULL;

-- Platform settings (admin console) -------------------------------------------

-- name: GetPlatformSetting :one
SELECT `value` FROM platform_settings WHERE `key` = ?;

-- name: UpsertPlatformSetting :exec
INSERT INTO platform_settings (`key`, `value`, updated_by)
VALUES (?, ?, ?)
ON DUPLICATE KEY UPDATE `value` = VALUES(`value`), updated_by = VALUES(updated_by);

-- name: UpdatePlanPricing :exec
UPDATE plans
SET price_mwk = ?, prepaid_discounts = ?, pricing_version = ?, is_active = ?
WHERE code = ?;

-- Plan capacity caps enforced at invite/project create. 0 means unlimited.
-- name: UpdatePlanLimits :exec
UPDATE plans
SET max_users = ?, max_projects = ?
WHERE code = ?;

-- name: SetCompanyLogo :exec
UPDATE companies SET logo_url = ? WHERE id = ?;

-- Per-company cap overrides: NULL inherits the plan, 0 means unlimited.
-- name: UpdateCompanyPlanLimits :exec
UPDATE companies
SET max_users_override = ?, max_projects_override = ?
WHERE id = ?;

-- name: CreatePlanPricingVersion :exec
INSERT INTO plan_pricing_versions
  (plan_id, version_no, price_mwk, prepaid_discounts, effective_at, created_by)
VALUES (?, ?, ?, ?, NOW(6), ?);

-- name: ListPlanPricingVersions :many
SELECT ppv.version_no, ppv.price_mwk, ppv.prepaid_discounts, ppv.effective_at,
       ppv.created_by, ppv.created_at
FROM plan_pricing_versions ppv
JOIN plans p ON p.id = ppv.plan_id
WHERE p.code = ?
ORDER BY ppv.version_no DESC;

-- name: CreatePlan :execresult
INSERT INTO plans (public_id, code, name, description, price_mwk, billing_interval,
                   max_users, max_projects, max_storage_mb, max_file_size_mb,
                   features, prepaid_discounts, is_active, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, 'monthly', ?, ?, 5120, 50, ?, ?, 1, NOW(6), NOW(6));

-- name: SetSubscriptionPaymentGateway :exec
UPDATE subscription_payments
SET method = 'gateway', reference = ?, gateway_ref = ?, checkout_url = ?
WHERE id = ? AND status = 'pending';

-- name: GetSubscriptionPaymentByGatewayRef :one
SELECT * FROM subscription_payments WHERE gateway_ref = ?;

-- name: ListAllSubscriptionPayments :many
SELECT sp.public_id, sp.pricing_version, sp.term_months, sp.gross_mwk, sp.discount_mwk, sp.amount_mwk,
       sp.currency, sp.status, sp.method, sp.reference, sp.period_start, sp.period_end,
       sp.created_at, sp.confirmed_at,
       c.name AS company_name, c.public_id AS company_public_id,
       p.name AS plan_name, p.code AS plan_code,
       inv.invoice_number, inv.public_id AS invoice_public_id
FROM subscription_payments sp
JOIN companies c ON c.id = sp.company_id
JOIN plans p ON p.id = sp.plan_id
LEFT JOIN subscription_invoices inv ON inv.subscription_payment_id = sp.id
ORDER BY sp.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountAllSubscriptionPayments :one
SELECT COUNT(*) FROM subscription_payments;

-- name: ListPendingCompanies :many
SELECT c.public_id, c.name, c.legal_name, c.slug, c.email, c.phone, c.tpin,
       c.registration_number, c.region, c.city, c.status, c.created_at,
       p.name AS plan_name, s.status AS sub_status
FROM companies c
LEFT JOIN subscriptions s ON s.company_id = c.id
LEFT JOIN plans p ON p.id = s.plan_id
WHERE c.status = 'pending_verification'
ORDER BY c.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountPendingCompanies :one
SELECT COUNT(*) FROM companies WHERE status = 'pending_verification';

-- name: GetSubscriptionPaymentByPublicID :one
SELECT * FROM subscription_payments WHERE public_id = ?;

-- name: ListAllSubscriptions :many
SELECT s.public_id, s.status, s.paid_until, s.trial_ends_at, s.payment_term_months,
       s.current_period_start, s.current_period_end, s.created_at,
       c.name AS company_name, c.public_id AS company_public_id,
       c.max_users_override, c.max_projects_override,
       p.name AS plan_name, p.code AS plan_code, p.price_mwk,
       p.max_users AS plan_max_users, p.max_projects AS plan_max_projects
FROM subscriptions s
JOIN companies c ON c.id = s.company_id
JOIN plans p ON p.id = s.plan_id
ORDER BY s.created_at DESC
LIMIT ? OFFSET ?;

-- name: CountAllSubscriptions :one
SELECT COUNT(*) FROM subscriptions;

-- name: GetPlanIDByCode :one
SELECT id FROM plans WHERE code = ?;

-- Subscription invoices --------------------------------------------------------

-- name: CountCompanySubscriptionInvoices :one
SELECT COUNT(*) FROM subscription_invoices WHERE company_id = ?;

-- name: CreateSubscriptionInvoice :execresult
INSERT INTO subscription_invoices
  (public_id, company_id, subscription_payment_id, invoice_number, plan_name,
   term_months, gross_mwk, discount_mwk, credit_mwk, amount_mwk, currency,
   period_start, period_end, method, reference, issued_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NOW(6));

-- name: GetSubscriptionInvoiceByPayment :one
SELECT * FROM subscription_invoices WHERE subscription_payment_id = ?;

-- name: GetSubscriptionInvoiceByPublicID :one
SELECT * FROM subscription_invoices
WHERE public_id = ? AND company_id = ?;

-- name: ListSubscriptionInvoices :many
SELECT * FROM subscription_invoices
WHERE company_id = ?
ORDER BY issued_at DESC
LIMIT ? OFFSET ?;

-- name: CountSubscriptionInvoices :one
SELECT COUNT(*) FROM subscription_invoices WHERE company_id = ?;
