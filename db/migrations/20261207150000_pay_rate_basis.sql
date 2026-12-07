-- +goose Up
-- A pay setup's base_rate can now be read two ways: 'gross' (the rate is what the
-- employee earns before deductions, and net is what remains) or 'net' (the rate is
-- the take-home target, and payroll grosses it up so PAYE and pension come out of
-- the difference). Piece-rate and task-based setups carry no standing rate, so the
-- flag only means something on the three time-based bases; the service refuses
-- 'net' there rather than the CHECK, because the rule reads better as a sentence.
ALTER TABLE employee_pay_setups
  ADD COLUMN rate_basis VARCHAR(10) NOT NULL DEFAULT 'gross' AFTER base_rate,
  ADD CONSTRAINT chk_ps_rate_basis CHECK (rate_basis IN ('gross','net'));

-- +goose Down
ALTER TABLE employee_pay_setups
  DROP CHECK chk_ps_rate_basis,
  DROP COLUMN rate_basis;
