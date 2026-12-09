-- The reset cannot be reversed: dropping the old tables discards definitions that no
-- longer exist as SQL anywhere. Rolling back leaves the database without HR tables,
-- which the follow-up migrations recreate on the next run.
SELECT 1;
