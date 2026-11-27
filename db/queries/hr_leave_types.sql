-- Phase 3 leave types (doc 5.6, 11). The rules behind a leave balance live here,
-- so a company's entitlements are data an HR manager can change rather than
-- constants in the payroll engine.
--
-- The four types the Act sets a floor for (ANNUAL, SICK_FULL, SICK_HALF, MATERNITY)
-- carry is_statutory = 1, which the API reads as "cannot be deleted and cannot be
-- set below what the Act gives". ANNUAL is the one type whose entitlement the engine
-- works out per employee: by_work_week means 15 days for a five-day week and 18 for
-- a six-day week, read off the contract, so the seeded 15.00 here is the floor and
-- not the answer.

-- name: ListLeaveTypes :many
SELECT lt.id, lt.public_id, lt.code, lt.name, lt.is_paid, lt.pay_percent,
       lt.annual_entitlement_days, lt.entitlement_rule, lt.accrual,
       lt.min_service_months, lt.carry_over_max_days, lt.count_weekends,
       lt.requires_document, lt.document_after_days, lt.gender_restriction,
       lt.is_statutory, lt.is_active, lt.sort_order, lt.created_at, lt.updated_at,
       (SELECT COUNT(*) FROM leave_requests lr
          WHERE lr.company_id = lt.company_id AND lr.leave_type_id = lt.id
            AND lr.status = 'approved') AS approved_requests
FROM leave_types lt
WHERE lt.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND lt.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND lt.is_active = 0))
ORDER BY lt.sort_order, lt.name
LIMIT ? OFFSET ?;

-- name: CountLeaveTypes :one
SELECT COUNT(*) AS total
FROM leave_types lt
WHERE lt.company_id = sqlc.arg('company_id')
  AND (sqlc.narg('status') IS NULL
       OR (sqlc.narg('status') = 'active' AND lt.is_active = 1)
       OR (sqlc.narg('status') = 'inactive' AND lt.is_active = 0));

-- name: GetLeaveType :one
SELECT * FROM leave_types
WHERE company_id = sqlc.arg('company_id') AND public_id = sqlc.arg('public_id');

-- name: GetLeaveTypeByID :one
SELECT * FROM leave_types
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- name: InsertLeaveType :execresult
INSERT INTO leave_types (
  public_id, company_id, code, name, is_paid, pay_percent,
  annual_entitlement_days, entitlement_rule, accrual, min_service_months,
  carry_over_max_days, count_weekends, requires_document, document_after_days,
  gender_restriction, is_statutory, is_active, sort_order)
VALUES (
  sqlc.arg('public_id'), sqlc.arg('company_id'), sqlc.arg('code'), sqlc.arg('name'),
  sqlc.arg('is_paid'), sqlc.arg('pay_percent'),
  sqlc.narg('annual_entitlement_days'), sqlc.arg('entitlement_rule'), sqlc.arg('accrual'),
  sqlc.narg('min_service_months'), sqlc.narg('carry_over_max_days'),
  sqlc.arg('count_weekends'), sqlc.arg('requires_document'), sqlc.narg('document_after_days'),
  sqlc.narg('gender_restriction'), sqlc.arg('is_statutory'), sqlc.arg('is_active'),
  sqlc.arg('sort_order'));

-- name: UpdateLeaveType :exec
UPDATE leave_types
SET code = sqlc.arg('code'),
    name = sqlc.arg('name'),
    is_paid = sqlc.arg('is_paid'),
    pay_percent = sqlc.arg('pay_percent'),
    annual_entitlement_days = sqlc.narg('annual_entitlement_days'),
    entitlement_rule = sqlc.arg('entitlement_rule'),
    accrual = sqlc.arg('accrual'),
    min_service_months = sqlc.narg('min_service_months'),
    carry_over_max_days = sqlc.narg('carry_over_max_days'),
    count_weekends = sqlc.arg('count_weekends'),
    requires_document = sqlc.arg('requires_document'),
    document_after_days = sqlc.narg('document_after_days'),
    gender_restriction = sqlc.narg('gender_restriction'),
    is_active = sqlc.arg('is_active'),
    sort_order = sqlc.arg('sort_order'),
    updated_at = NOW(6)
WHERE company_id = sqlc.arg('company_id') AND id = sqlc.arg('id');

-- Statutory types are retired rather than deleted, and a type somebody has already
-- applied for must survive so their ledger keeps making sense.
-- name: CountLeaveTypeRequests :one
SELECT COUNT(*) AS total FROM leave_requests
WHERE company_id = sqlc.arg('company_id') AND leave_type_id = sqlc.arg('leave_type_id');

-- name: CountLeaveTypesNamedCode :one
SELECT COUNT(*) AS total FROM leave_types
WHERE company_id = sqlc.arg('company_id') AND code = sqlc.arg('code');

-- The same figure the list carries inline, for a single row read on its own. It is a
-- separate statement rather than a re-used subquery so a detail screen and the list can
-- never disagree about what "in use" means.
-- name: CountLeaveTypeApprovedRequests :one
SELECT COUNT(*) AS total FROM leave_requests
WHERE company_id = sqlc.arg('company_id') AND leave_type_id = sqlc.arg('leave_type_id')
  AND status = 'approved';
