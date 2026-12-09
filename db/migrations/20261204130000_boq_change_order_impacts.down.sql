ALTER TABLE boq_revisions
  DROP CHECK chk_brev_schedule_impact,
  DROP COLUMN schedule_impact_days,
  DROP COLUMN cost_impact;
