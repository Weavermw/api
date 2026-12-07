-- +goose Up
-- Pension terms become effective-dated versions per fund, the same pattern the
-- tax tables use: a rate change publishes a new row and closes the previous
-- window, so payroll history always resolves the terms in force on its pay
-- date. Each version carries, per side, either a percentage of pensionable
-- pay or a fixed monthly amount - amount wins when both are set.
CREATE TABLE pension_fund_rates (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id BINARY(16) NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  pension_fund_id BIGINT UNSIGNED NOT NULL,
  effective_from DATE NOT NULL,
  effective_to DATE NULL,
  employee_rate DECIMAL(5,2) NULL,
  employer_rate DECIMAL(5,2) NULL,
  employee_amount DECIMAL(18,2) NULL,
  employer_amount DECIMAL(18,2) NULL,
  source_note VARCHAR(255) NULL,
  status VARCHAR(20) NOT NULL DEFAULT 'active',
  created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_pfr_public_id (public_id),
  UNIQUE KEY uq_pfr_company_id (company_id, id),
  UNIQUE KEY uq_pfr_fund_effective (company_id, pension_fund_id, effective_from),
  KEY ix_pfr_fund_effective (company_id, pension_fund_id, effective_from),
  CONSTRAINT fk_pfr_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_pfr_fund FOREIGN KEY (company_id, pension_fund_id) REFERENCES pension_funds (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_pfr_status CHECK (status IN ('draft','active','superseded','archived')),
  CONSTRAINT chk_pfr_employee_rate CHECK (employee_rate IS NULL OR (employee_rate >= 0 AND employee_rate <= 100)),
  CONSTRAINT chk_pfr_employer_rate CHECK (employer_rate IS NULL OR (employer_rate >= 0 AND employer_rate <= 100)),
  CONSTRAINT chk_pfr_employee_amount CHECK (employee_amount IS NULL OR employee_amount >= 0),
  CONSTRAINT chk_pfr_employer_amount CHECK (employer_amount IS NULL OR employer_amount >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Carry the fixed amounts added to pension_funds into the first rate version
-- of each fund that has them, so nothing already configured is lost.
INSERT INTO pension_fund_rates (
  public_id, company_id, pension_fund_id, effective_from,
  employee_amount, employer_amount, status)
SELECT UUID_TO_BIN(UUID()), company_id, id, '2026-01-01',
       employee_contribution_amount, employer_contribution_amount, 'active'
FROM pension_funds
WHERE employee_contribution_amount IS NOT NULL
   OR employer_contribution_amount IS NOT NULL;

-- The unversioned columns are superseded by pension_fund_rates.
ALTER TABLE pension_funds
  DROP COLUMN employee_contribution_amount,
  DROP COLUMN employer_contribution_amount;

-- +goose Down
ALTER TABLE pension_funds
  ADD COLUMN employee_contribution_amount DECIMAL(18,2) NULL,
  ADD COLUMN employer_contribution_amount DECIMAL(18,2) NULL;

UPDATE pension_funds pf
SET pf.employee_contribution_amount = (
      SELECT r.employee_amount FROM pension_fund_rates r
      WHERE r.company_id = pf.company_id AND r.pension_fund_id = pf.id
      ORDER BY r.effective_from DESC, r.id DESC LIMIT 1),
    pf.employer_contribution_amount = (
      SELECT r.employer_amount FROM pension_fund_rates r
      WHERE r.company_id = pf.company_id AND r.pension_fund_id = pf.id
      ORDER BY r.effective_from DESC, r.id DESC LIMIT 1);

DROP TABLE pension_fund_rates;
