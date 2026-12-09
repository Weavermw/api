ALTER TABLE boq_revisions
  ADD COLUMN cost_impact DECIMAL(18,2) NULL AFTER effective_date,
  ADD COLUMN schedule_impact_days INT NOT NULL DEFAULT 0 AFTER cost_impact,
  ADD CONSTRAINT chk_brev_schedule_impact
    CHECK (schedule_impact_days BETWEEN -3650 AND 3650);
