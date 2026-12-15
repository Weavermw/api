-- Owner self-approval for payroll (doc 16 rule 4 exception): the owner role may
-- calculate, approve and pay their own payroll run because the owner holds every
-- privilege in the company. chk_pr_not_self_approved could not express that -
-- a CHECK constraint cannot see roles - so segregation now lives entirely in
-- the service layer, which is where the exception belongs anyway (the original
-- comment on the constraint said exactly this).

ALTER TABLE payroll_runs DROP CHECK chk_pr_not_self_approved;
