-- Site reports are submitted directly: filing a report marks it 'submitted'
-- (sent to head office) instead of opening an approval request, so the
-- approval-gated 'pending' state is no longer produced for new reports.
-- 'pending' stays allowed for rows created before this change that are still
-- sitting in the approval engine.
ALTER TABLE site_reports
  DROP CHECK chk_srep_status,
  ADD CONSTRAINT chk_srep_status CHECK (status IN ('draft','pending','submitted','approved','rejected','returned'));
