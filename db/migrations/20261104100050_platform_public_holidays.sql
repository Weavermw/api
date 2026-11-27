-- +goose Up
-- Phase 3, part 0b: the Malawi public-holiday calendar (doc 1.5, 15 / 0012).
--
-- This table belonged to the abandoned 20261101122000, which was an exact duplicate of
-- 20261101120800 except for these rows, and 122000 is removed with the rest of that
-- set. It lives here instead so the holiday list is one honest file rather than a
-- side effect of a table that otherwise already exists.
--
-- Public holidays are platform reference data with no company_id: an employee's paid
-- holiday depends on the country, not the tenant. The engine reads this table to decide
-- which days in a leave request are not counted, which attendance days are
-- public_holiday rather than absent, and which overtime is paid at the holiday
-- multiplier.
--
-- CREATE TABLE IF NOT EXISTS and a guarded insert because a developer database already
-- has the rows from the migration this file replaces; a fresh install gets them from
-- here. Either way the table ends up with exactly this content.
CREATE TABLE IF NOT EXISTS public_holidays (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  country_code CHAR(2) NOT NULL DEFAULT 'MW',
  holiday_date DATE NOT NULL,
  name VARCHAR(100) NOT NULL,
  is_active TINYINT(1) NOT NULL DEFAULT 1,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_ph_country_date (country_code, holiday_date),
  KEY ix_ph_date (holiday_date)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- 2026. Two dates are worth flagging for whoever maintains this list: Good Friday and
-- Easter Monday move every year, and Mother's Day is set by proclamation rather than a
-- fixed calendar rule. A new year is a data update, not a code change.
INSERT INTO public_holidays (country_code, holiday_date, name, is_active)
SELECT 'MW', seed.holiday_date, seed.name, 1
FROM (
                    SELECT '2026-01-01' AS holiday_date, 'New Year''s Day'      AS name
  UNION ALL SELECT '2026-01-15' , 'John Chilembwe Day'
  UNION ALL SELECT '2026-03-03' , 'Martyrs'' Day'
  UNION ALL SELECT '2026-04-10' , 'Good Friday'
  UNION ALL SELECT '2026-04-13' , 'Easter Monday'
  UNION ALL SELECT '2026-05-01' , 'Labour Day'
  UNION ALL SELECT '2026-05-14' , 'Kamuzu Banda Day'
  UNION ALL SELECT '2026-07-06' , 'Independence Day'
  UNION ALL SELECT '2026-10-15' , 'Mother''s Day'
  UNION ALL SELECT '2026-12-25' , 'Christmas Day'
  UNION ALL SELECT '2026-12-26' , 'Boxing Day'
) AS seed
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT country_code, holiday_date FROM public_holidays) AS held
    WHERE held.country_code = 'MW' AND held.holiday_date = seed.holiday_date
  );

-- +goose Down
DELETE FROM public_holidays WHERE country_code = 'MW' AND holiday_date >= '2026-01-01' AND holiday_date <= '2026-12-31';
