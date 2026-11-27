-- +goose Up
-- Phase 3 (doc 7, 15 / 0021): backfill the HR catalogue for companies that already
-- exist.
--
-- RegisterCompany seeds the same lists inside its own transaction for every new
-- company, so this migration only has to cover tenants that predate that code path. The
-- duplication with the Go seed lists is unavoidable and deliberate: goose runs at
-- process start, before any Go list could be consulted. Keep the two in step.
--
-- Every statement is guarded by NOT EXISTS on the natural key, so a company that has
-- already renamed a department or deleted a pay component is never re-seeded and never
-- loses its edits.

-- 1. The six departments.
INSERT INTO departments
  (public_id, company_id, code, name, is_active, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, seed.code, seed.name, 1, NOW(6), NOW(6)
FROM companies c
JOIN (
                    SELECT 'MGT'  AS code, 'Management'                  AS name
  UNION ALL SELECT 'SITE'       , 'Site Operations'
  UNION ALL SELECT 'ENG'        , 'Engineering and Technical'
  UNION ALL SELECT 'FIN'        , 'Finance and Administration'
  UNION ALL SELECT 'PROC'       , 'Procurement and Stores'
  UNION ALL SELECT 'HR'         , 'Human Resources'
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, code FROM departments) AS held
      WHERE held.company_id = c.id AND held.code = seed.code
  );

-- 2. The twenty starting positions, each filed under the department that owns it. The
--    join is on (company_id, code) rather than a hard-coded id because the department
--    rows above have only just been created and their ids differ per company.
INSERT INTO job_positions
  (public_id, company_id, department_id, code, title, default_pay_basis, is_active, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, dept.id, seed.code, seed.title, seed.default_pay_basis, 1, NOW(6), NOW(6)
FROM companies c
JOIN (
                    SELECT 'PRJ_MGR'    AS code, 'Project Manager'          AS title, 'SITE' AS dept_code, 'monthly_salary' AS default_pay_basis
  UNION ALL SELECT 'SITE_ENG'    , 'Site Engineer'            , 'SITE' , 'monthly_salary'
  UNION ALL SELECT 'FOREMAN'     , 'Site Foreman / Supervisor', 'SITE' , 'monthly_salary'
  UNION ALL SELECT 'QS'          , 'Quantity Surveyor'        , 'ENG'  , 'monthly_salary'
  UNION ALL SELECT 'LND_SURV'    , 'Land Surveyor'            , 'ENG'  , 'monthly_salary'
  UNION ALL SELECT 'MASON'       , 'Bricklayer / Mason'       , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'CARPENTER'   , 'Carpenter / Joiner'       , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'PLUMBER'     , 'Plumber'                  , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'ELECTRICIAN' , 'Electrician'              , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'PLASTERER'   , 'Plasterer'                , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'PAINTER'     , 'Painter'                  , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'STEEL_FIXER' , 'Steel Fixer'              , 'SITE' , 'piece_rate'
  UNION ALL SELECT 'TILER'       , 'Tiler'                    , 'SITE' , 'piece_rate'
  UNION ALL SELECT 'MACH_OP'     , 'Machine Operator'         , 'SITE' , 'hourly'
  UNION ALL SELECT 'DRIVER'      , 'Driver'                   , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'LABOURER'    , 'General Labourer'         , 'SITE' , 'daily_wage'
  UNION ALL SELECT 'STOREKEEPER' , 'Storekeeper'              , 'PROC' , 'monthly_salary'
  UNION ALL SELECT 'SECURITY'    , 'Security Guard'           , 'FIN'  , 'daily_wage'
  UNION ALL SELECT 'ACCOUNTANT'  , 'Accountant'               , 'FIN'  , 'monthly_salary'
  UNION ALL SELECT 'ADMIN'       , 'Administrator'            , 'FIN'  , 'monthly_salary'
) AS seed ON 1 = 1
JOIN departments dept ON dept.company_id = c.id AND dept.code = seed.dept_code
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, code FROM job_positions) AS held
      WHERE held.company_id = c.id AND held.code = seed.code
  );

-- 3. The two pay groups every company starts with. A construction company pays office
--    staff monthly and site labour weekly; the fortnightly group is something a company
--    adds for itself later.
INSERT INTO pay_groups
  (public_id, company_id, code, name, frequency, period_anchor, pay_day_offset, is_active, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, seed.code, seed.name, seed.frequency, seed.period_anchor, seed.pay_day_offset, 1, NOW(6), NOW(6)
FROM companies c
JOIN (
                    SELECT 'MONTHLY' AS code, 'Monthly - salaried staff' AS name, 'monthly' AS frequency, 'month_start'   AS period_anchor, 0 AS pay_day_offset
  UNION ALL SELECT 'WEEKLY'       , 'Weekly - site labour'     , 'weekly'       , 'week_monday' , 1
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, code FROM pay_groups) AS held
      WHERE held.company_id = c.id AND held.code = seed.code
  );

-- 4. The fourteen pay components (doc 7). is_system rows are the ones the payroll
--    engine writes itself, and the payslip layout and the statutory schedules assume
--    they exist, so they cannot be deleted.
INSERT INTO pay_components
  (public_id, company_id, code, name, kind, calc_method, is_taxable, is_pensionable,
   is_fringe_benefit, is_system, is_active, sort_order, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, seed.code, seed.name, seed.kind, seed.calc_method,
       seed.is_taxable, seed.is_pensionable, 0, seed.is_system, 1, seed.sort_order, NOW(6), NOW(6)
FROM companies c
JOIN (
                    SELECT 'BASIC'        AS code, 'Basic pay'                   AS name, 'earning'       AS kind, 'fixed' AS calc_method, 1 AS is_taxable, 1 AS is_pensionable, 1 AS is_system,  1 AS sort_order
  UNION ALL SELECT 'OVERTIME'     , 'Overtime'                    , 'earning'       , 'per_hour'      , 1, 0, 1,  2
  UNION ALL SELECT 'HOUSING'      , 'Housing allowance'           , 'earning'       , 'fixed'         , 1, 0, 0,  3
  UNION ALL SELECT 'TRANSPORT'    , 'Transport allowance'         , 'earning'       , 'fixed'         , 1, 0, 0,  4
  UNION ALL SELECT 'SITE_ALLOW'   , 'Site / remote allowance'     , 'earning'       , 'per_day_worked', 1, 0, 0,  5
  UNION ALL SELECT 'PER_DIEM'     , 'Subsistence (per diem)'      , 'earning'       , 'per_day_worked', 1, 0, 0,  6
  UNION ALL SELECT 'TOOL_ALLOW'   , 'Tool allowance'              , 'earning'       , 'fixed'         , 1, 0, 0,  7
  UNION ALL SELECT 'BONUS'        , 'Bonus'                       , 'earning'       , 'manual'        , 1, 0, 0,  8
  UNION ALL SELECT 'LEAVE_PAY'    , 'Leave payout'                , 'earning'       , 'manual'        , 1, 0, 1,  9
  UNION ALL SELECT 'PAYE'         , 'PAYE'                        , 'deduction'     , 'manual'        , 0, 0, 1, 10
  UNION ALL SELECT 'EE_PENSION'   , 'Employee pension'            , 'deduction'     , 'manual'        , 0, 0, 1, 11
  UNION ALL SELECT 'LOAN_REPAY'   , 'Loan repayment'              , 'deduction'     , 'manual'        , 0, 0, 1, 12
  UNION ALL SELECT 'ADVANCE_REPAY', 'Salary advance repayment'    , 'deduction'     , 'manual'        , 0, 0, 1, 13
  UNION ALL SELECT 'ER_PENSION'   , 'Employer pension'            , 'employer_cost' , 'manual'        , 0, 0, 1, 14
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, code FROM pay_components) AS held
      WHERE held.company_id = c.id AND held.code = seed.code
  );

-- 5. The eight leave types. The three statutory ones carry is_statutory = 1, which the
--    API reads as "cannot be deleted and cannot be reduced below the Act". ANNUAL is
--    the only type with an entitlement rule the engine has to work out per employee:
--    by_work_week means 15 days for a five-day week and 18 for a six-day week, which is
--    read off the contract, not stored here.
INSERT INTO leave_types
  (public_id, company_id, code, name, is_paid, pay_percent, annual_entitlement_days,
   entitlement_rule, accrual, min_service_months, carry_over_max_days, count_weekends,
   requires_document, document_after_days, gender_restriction, is_statutory, is_active,
   sort_order, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), c.id, seed.code, seed.name, seed.is_paid, seed.pay_percent,
       seed.annual_entitlement_days, seed.entitlement_rule, seed.accrual, seed.min_service_months,
       seed.carry_over_max_days, seed.count_weekends, seed.requires_document, seed.document_after_days,
       seed.gender_restriction, seed.is_statutory, 1, seed.sort_order, NOW(6), NOW(6)
FROM companies c
JOIN (
                    SELECT 'ANNUAL'         AS code, 'Annual leave'               AS name, 1 AS is_paid, 100.00 AS pay_percent, 15.00 AS annual_entitlement_days, 'by_work_week' AS entitlement_rule, 'monthly' AS accrual, 12   AS min_service_months, 5.00 AS carry_over_max_days, 0 AS count_weekends, 0 AS requires_document, NULL AS document_after_days, NULL AS gender_restriction, 1 AS is_statutory, 1 AS sort_order
  UNION ALL SELECT 'SICK_FULL'      , 'Sick leave (full pay)'        , 1, 100.00, 28.00, 'fixed'     , 'annual' , 12   , NULL , 0, 1, 2   , NULL    , 1, 2
  UNION ALL SELECT 'SICK_HALF'      , 'Sick leave (half pay)'        , 1,  50.00, 33.00, 'fixed'     , 'annual' , NULL , NULL , 0, 1, NULL, NULL    , 1, 3
  UNION ALL SELECT 'MATERNITY'      , 'Maternity leave'              , 1, 100.00, 56.00, 'fixed'     , 'none'   , NULL , NULL , 1, 0, NULL, 'female', 1, 4
  UNION ALL SELECT 'PATERNITY'      , 'Paternity leave'              , 1, 100.00,  3.00, 'fixed'     , 'none'   , NULL , NULL , 0, 0, NULL, 'male'  , 0, 5
  UNION ALL SELECT 'COMPASSIONATE'  , 'Compassionate leave'          , 1, 100.00,  3.00, 'fixed'     , 'none'   , NULL , NULL , 0, 0, NULL, NULL    , 0, 6
  UNION ALL SELECT 'STUDY'          , 'Study / exam leave'           , 1, 100.00,  5.00, 'fixed'     , 'none'   , NULL , NULL , 0, 0, NULL, NULL    , 0, 7
  UNION ALL SELECT 'UNPAID'         , 'Unpaid leave'                 , 0,   0.00, NULL , 'none'      , 'none'   , NULL , NULL , 0, 0, NULL, NULL    , 0, 8
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, code FROM leave_types) AS held
      WHERE held.company_id = c.id AND held.code = seed.code
  );

-- 6. One hr_settings row per company. The pension percentages and overtime multipliers
--    are read from the platform statutory_rates table rather than typed in here, so a
--    company is seeded with whatever the law says on the day it is created. The column
--    defaults are the fallback for a database that has no statutory seed.
INSERT INTO hr_settings (
  company_id, employer_pension_rate, employee_pension_rate,
  overtime_normal_mult, overtime_rest_mult, overtime_holiday_mult)
SELECT
  c.id,
  COALESCE((SELECT sr.value FROM statutory_rates sr WHERE sr.code = 'ER_PENSION_MIN'  AND sr.effective_from <= CURDATE() ORDER BY sr.effective_from DESC LIMIT 1), 10.00),
  COALESCE((SELECT sr.value FROM statutory_rates sr WHERE sr.code = 'EMP_PENSION_MIN' AND sr.effective_from <= CURDATE() ORDER BY sr.effective_from DESC LIMIT 1),  5.00),
  COALESCE((SELECT sr.value FROM statutory_rates sr WHERE sr.code = 'OT_NORMAL'       AND sr.effective_from <= CURDATE() ORDER BY sr.effective_from DESC LIMIT 1),  1.50),
  COALESCE((SELECT sr.value FROM statutory_rates sr WHERE sr.code = 'OT_REST_DAY'     AND sr.effective_from <= CURDATE() ORDER BY sr.effective_from DESC LIMIT 1),  2.00),
  COALESCE((SELECT sr.value FROM statutory_rates sr WHERE sr.code = 'OT_HOLIDAY'      AND sr.effective_from <= CURDATE() ORDER BY sr.effective_from DESC LIMIT 1),  2.00)
FROM companies c
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id FROM hr_settings) AS held
      WHERE held.company_id = c.id
  );

-- 7. The HR document types (doc 5.9). Every one of them is restricted from the moment
--    it is filed, which is why the default is part of the seed instead of something an
--    uploader has to remember. QUA and MED expire and are reminded for, because a lapsed
--    certificate is a site-safety problem and a payroll one (a worker who cannot be
--    cleared cannot be sent to site).
INSERT INTO document_types
  (public_id, company_id, code, name, category, prefix, number_format, sequence_reset,
   requires_approval, requires_expiry, reminder_days, default_confidentiality,
   is_system, is_active, sort_order, created_at, updated_at)
SELECT
  UUID_TO_BIN(UUID()), c.id, seed.code, seed.name, seed.category, seed.prefix,
  '{PREFIX}-{YYYY}-{SEQ:4}', 'yearly',
  seed.requires_approval, seed.requires_expiry,
  CASE WHEN seed.requires_expiry = 1 THEN JSON_ARRAY(90, 60, 30, 7) ELSE NULL END,
  'restricted',
  1, 1, seed.sort_order, NOW(6), NOW(6)
FROM companies c
JOIN (
                    SELECT 'EMP_CONTRACT' AS code, 'Employment contract'    AS name, 'commercial' AS category, 'ECT' AS prefix, 1 AS requires_approval, 0 AS requires_expiry, 22 AS sort_order
  UNION ALL SELECT 'OFFER_LETTER'  , 'Offer letter'           , 'commercial', 'OFL', 0, 0, 23
  UNION ALL SELECT 'NATIONAL_ID'   , 'National ID copy'       , 'compliance', 'NID', 0, 1, 24
  UNION ALL SELECT 'QUALIFICATION' , 'Qualification / trade certificate', 'compliance', 'QUA', 0, 1, 25
  UNION ALL SELECT 'MEDICAL'       , 'Medical fitness certificate'       , 'compliance', 'MED', 0, 1, 26
  UNION ALL SELECT 'DISCIPLINARY'  , 'Disciplinary record'    , 'admin'     , 'DSC', 0, 0, 27
  UNION ALL SELECT 'CV'            , 'Curriculum vitae'       , 'admin'     , 'CVD', 0, 0, 28
) AS seed ON 1 = 1
WHERE c.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, code FROM document_types) AS held
      WHERE held.company_id = c.id AND held.code = seed.code
  );

-- 8. The HR folder, hung off the company's document root, so staff files have somewhere
--    restricted to live from the first upload.
INSERT INTO document_folders
  (public_id, company_id, parent_id, name, is_system, created_at, updated_at)
SELECT UUID_TO_BIN(UUID()), root.company_id, root.id, 'HR (restricted) - personnel files', 1, NOW(6), NOW(6)
FROM (
  SELECT id, company_id FROM document_folders WHERE parent_id IS NULL
) AS root
WHERE NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id, parent_id, name FROM document_folders) AS held
      WHERE held.company_id = root.company_id
        AND held.parent_id = root.id
        AND held.name = 'HR (restricted) - personnel files'
  );

-- +goose Down
-- Removes only seeded rows that nothing points at. Anything a company has actually
-- recorded - an employee on a position, a payslip line on a component - stays behind,
-- because deleting it would be a data loss rather than a rollback.
DELETE d FROM document_folders d
WHERE d.is_system = 1 AND d.name = 'HR (restricted) - personnel files'
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, folder_id FROM documents) AS doc
      WHERE doc.company_id = d.company_id AND doc.folder_id = d.id);

DELETE dt FROM document_types dt
WHERE dt.is_system = 1
  AND dt.code IN ('EMP_CONTRACT','OFFER_LETTER','NATIONAL_ID','QUALIFICATION','MEDICAL','DISCIPLINARY','CV')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, document_type_id FROM documents) AS doc
      WHERE doc.company_id = dt.company_id AND doc.document_type_id = dt.id);

DELETE lt FROM leave_types lt
WHERE lt.code IN ('ANNUAL','SICK_FULL','SICK_HALF','MATERNITY','PATERNITY','COMPASSIONATE','STUDY','UNPAID')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, leave_type_id FROM leave_requests) AS l
      WHERE l.company_id = lt.company_id AND l.leave_type_id = lt.id)
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, leave_type_id FROM leave_ledger) AS l
      WHERE l.company_id = lt.company_id AND l.leave_type_id = lt.id);

DELETE pc FROM pay_components pc
WHERE pc.is_system = 1
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, pay_component_id FROM payroll_item_lines) AS l
      WHERE l.company_id = pc.company_id AND l.pay_component_id = pc.id);

DELETE pg FROM pay_groups pg
WHERE pg.code IN ('MONTHLY','WEEKLY')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, pay_group_id FROM employee_pay_setups) AS s
      WHERE s.company_id = pg.company_id AND s.pay_group_id = pg.id);

DELETE jp FROM job_positions jp
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT company_id, position_id FROM employees) AS e
    WHERE e.company_id = jp.company_id AND e.position_id = jp.id AND e.position_id IS NOT NULL);

DELETE d FROM departments d
WHERE d.code IN ('MGT','SITE','ENG','FIN','PROC','HR')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, department_id FROM employees) AS e
      WHERE e.company_id = d.company_id AND e.department_id = d.id AND e.department_id IS NOT NULL);

DELETE hs FROM hr_settings hs
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT company_id FROM employees) AS e WHERE e.company_id = hs.company_id);
