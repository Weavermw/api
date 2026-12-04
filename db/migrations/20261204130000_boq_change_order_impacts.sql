-- +goose Up
ALTER TABLE boq_revisions
  ADD COLUMN cost_impact DECIMAL(18,2) NULL AFTER effective_date,
  ADD COLUMN schedule_impact_days INT NOT NULL DEFAULT 0 AFTER cost_impact,
  ADD CONSTRAINT chk_brev_schedule_impact
    CHECK (schedule_impact_days BETWEEN -3650 AND 3650);

-- +goose Down
ALTER TABLE boq_revisions
  DROP CHECK chk_brev_schedule_impact,
  DROP COLUMN schedule_impact_days,
  DROP COLUMN cost_impact;
