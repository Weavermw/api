ALTER TABLE payroll_runs
  ADD CONSTRAINT chk_pr_not_self_approved CHECK (approved_by_user_id IS NULL
    OR calculated_by_user_id IS NULL OR approved_by_user_id <> calculated_by_user_id);
