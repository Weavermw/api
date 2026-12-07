-- +goose Up
-- Pension contributions can now be a fixed monthly amount per fund instead of a
-- percentage of pensionable pay. NULL keeps the legacy percentage behaviour, so
-- existing funds are untouched until a company enters amounts.
ALTER TABLE pension_funds
  ADD COLUMN employee_contribution_amount DECIMAL(18,2) NULL,
  ADD COLUMN employer_contribution_amount DECIMAL(18,2) NULL;

-- +goose Down
ALTER TABLE pension_funds
  DROP COLUMN employee_contribution_amount,
  DROP COLUMN employer_contribution_amount;
