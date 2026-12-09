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
