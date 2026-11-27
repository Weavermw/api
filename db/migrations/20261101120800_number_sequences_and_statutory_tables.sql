-- +goose Up
-- Generic numbering table for employee numbers, contract numbers, payroll runs
CREATE TABLE number_sequences (
  company_id BIGINT UNSIGNED NOT NULL,
  series_code VARCHAR(50) NOT NULL,
  period_key VARCHAR(20) NOT NULL DEFAULT 'DEFAULT',
  current_value BIGINT UNSIGNED NOT NULL DEFAULT 0,
  PRIMARY KEY (company_id, series_code, period_key),
  KEY ix_ns_code (company_id, series_code)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Platform-managed tax tables (global, no company_id)
CREATE TABLE tax_tables (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  code VARCHAR(50) NOT NULL,
  name VARCHAR(200) NOT NULL,
  effective_from DATE NOT NULL,
  effective_to DATE NULL,
  source_note TEXT NULL,
  status VARCHAR(20) NOT NULL DEFAULT 'active',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_tt_code_effective (code, effective_from),
  KEY ix_tt_status (status, effective_from),
  CONSTRAINT chk_tt_status CHECK (status IN ('draft','active','superseded','archived'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE tax_table_bands (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  tax_table_id BIGINT UNSIGNED NOT NULL,
  band_order INT UNSIGNED NOT NULL,
  from_amount DECIMAL(18,2) NOT NULL,
  to_amount DECIMAL(18,2) NULL,
  rate DECIMAL(6,4) NOT NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_ttb_table (tax_table_id, band_order),
  CONSTRAINT fk_ttb_table FOREIGN KEY (tax_table_id) REFERENCES tax_tables (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Statutory rates (effective-dated single values)
CREATE TABLE statutory_rates (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  code VARCHAR(50) NOT NULL,
  value DECIMAL(12,6) NOT NULL,
  unit VARCHAR(20) NULL,
  effective_from DATE NOT NULL,
  effective_to DATE NULL,
  notes TEXT NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sr_code_effective (code, effective_from),
  KEY ix_sr_code (code, effective_from)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Minimum wage rates (gazetted)
CREATE TABLE minimum_wage_rates (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  sector VARCHAR(100) NOT NULL,
  area VARCHAR(50) NOT NULL,
  period VARCHAR(20) NOT NULL,
  amount DECIMAL(18,2) NOT NULL,
  effective_from DATE NOT NULL,
  effective_to DATE NULL,
  gazette_ref VARCHAR(255) NULL,
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_mwr_effective (effective_from, effective_to)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Public holidays
CREATE TABLE public_holidays (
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

-- Seed 2026 PAYE tax table (Malawi)
INSERT INTO tax_tables (code, name, effective_from, effective_to, source_note, status) VALUES
('MW-PAYE-2026-01', 'Malawi PAYE Schedule 2026-01-01', '2026-01-01', NULL, 'Taxation (Amendment) Act 2025, effective 1 Jan 2026', 'active');

-- Seed PAYE bands (0% on first 170,000, 30% on 170,001-1,570,000, 35% on 1,570,001-10,000,000, 40% above 10,000,000)
INSERT INTO tax_table_bands (tax_table_id, band_order, from_amount, to_amount, rate)
SELECT id, 1, 0, 170000, 0 FROM tax_tables WHERE code = 'MW-PAYE-2026-01'
UNION ALL
SELECT id, 2, 170000.01, 1570000, 0.30 FROM tax_tables WHERE code = 'MW-PAYE-2026-01'
UNION ALL
SELECT id, 3, 1570000.01, 10000000, 0.35 FROM tax_tables WHERE code = 'MW-PAYE-2026-01'
UNION ALL
SELECT id, 4, 10000000.01, NULL, 0.40 FROM tax_tables WHERE code = 'MW-PAYE-2026-01';

-- Seed statutory rates (Malawi defaults, section 1 of spec)
INSERT INTO statutory_rates (code, value, unit, effective_from, notes) VALUES
('EMP_PENSION_MIN', 5, 'percent', '2026-01-01', 'Minimum employee pension contribution'),
('ER_PENSION_MIN', 10, 'percent', '2026-01-01', 'Minimum employer pension contribution'),
('TEVET_RATE', 1, 'percent', '2026-01-01', 'TEVET levy - 1% of previous year basic payroll'),
('OT_NORMAL', 1.5, 'multiplier', '2026-01-01', 'Overtime multiplier on normal working day'),
('OT_REST_DAY', 2.0, 'multiplier', '2026-01-01', 'Overtime multiplier on rest day'),
('OT_HOLIDAY', 2.0, 'multiplier', '2026-01-01', 'Overtime multiplier on public holiday'),
('WEEKLY_HOURS_MAX', 48, 'hours', '2026-01-01', 'Maximum normal working hours per week'),
('FBT_RATE', 30, 'percent', '2026-01-01', 'Fringe benefit tax rate');

-- Seed minimum wage (construction sector, urban - example from June 2026 gazette)
INSERT INTO minimum_wage_rates (sector, area, period, amount, effective_from, gazette_ref) VALUES
('Construction', 'Urban', 'monthly', 150000, '2026-06-01', 'Gazette revision effective 1 June 2026'),
('Construction', 'Urban', 'daily', 5000, '2026-06-01', 'Gazette revision effective 1 June 2026'),
('Construction', 'Rural', 'monthly', 120000, '2026-06-01', 'Gazette revision effective 1 June 2026'),
('Construction', 'Rural', 'daily', 4000, '2026-06-01', 'Gazette revision effective 1 June 2026');

-- Seed public holidays for 2026 (Malawi)
INSERT INTO public_holidays (country_code, holiday_date, name) VALUES
('MW', '2026-01-01', 'New Year''s Day'),
('MW', '2026-01-15', 'John Chilembwe Day'),
('MW', '2026-03-03', 'Martyrs'' Day'),
('MW', '2026-04-10', 'Good Friday'),
('MW', '2026-04-13', 'Easter Monday'),
('MW', '2026-05-01', 'Labour Day'),
('MW', '2026-05-14', 'Kamuzu Banda Day'),
('MW', '2026-07-06', 'Independence Day'),
('MW', '2026-10-15', 'Mother''s Day'),
('MW', '2026-12-25', 'Christmas Day'),
('MW', '2026-12-26', 'Boxing Day');

-- +goose Down
DROP TABLE public_holidays;
DROP TABLE minimum_wage_rates;
DROP TABLE statutory_rates;
DROP TABLE tax_table_bands;
DROP TABLE tax_tables;
DROP TABLE number_sequences;
