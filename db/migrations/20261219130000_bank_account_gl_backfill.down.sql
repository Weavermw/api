-- No-op: the up migration only fills NULL gl_account_id values, and there is
-- no way to distinguish an auto-linked default from one chosen explicitly, so
-- rolling back would risk clearing user configuration.
SELECT 1;
