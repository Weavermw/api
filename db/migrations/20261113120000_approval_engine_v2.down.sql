DROP TABLE IF EXISTS approval_snapshots;
DROP TABLE IF EXISTS approval_events;
DROP TABLE IF EXISTS approval_comments;
DROP TABLE IF EXISTS approval_delegations;
DROP TABLE IF EXISTS authority_limits;
DROP TABLE IF EXISTS approval_settings;

ALTER TABLE approval_requests
  DROP CHECK chk_areq_status,
  ADD CONSTRAINT chk_areq_status CHECK (status IN ('pending','approved','rejected','cancelled'));

ALTER TABLE approval_request_steps
  DROP FOREIGN KEY fk_ars_behalf,
  DROP CHECK chk_ars_step_kind,
  DROP COLUMN acted_on_behalf_of_user_id,
  DROP COLUMN escalated_at,
  DROP COLUMN sla_due_at,
  DROP COLUMN min_approvals,
  DROP COLUMN step_kind;

ALTER TABLE approval_rules
  DROP FOREIGN KEY fk_ar_escalate_role,
  DROP CHECK chk_ar_min_approvals,
  DROP CHECK chk_ar_chain_mode,
  DROP CHECK chk_ar_step_kind,
  DROP COLUMN is_generated,
  DROP COLUMN chain_mode,
  DROP COLUMN escalate_to_role_id,
  DROP COLUMN escalate_after_hours,
  DROP COLUMN sla_hours,
  DROP COLUMN min_approvals,
  DROP COLUMN step_kind,
  DROP COLUMN condition_json;
