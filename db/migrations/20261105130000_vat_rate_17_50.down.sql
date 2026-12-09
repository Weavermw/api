-- Only the column default reverts. Rewriting rows on the way down would clobber a
-- company that set 17.50 on purpose after the rate change took effect.
ALTER TABLE company_settings
  MODIFY COLUMN vat_rate DECIMAL(5,2) NOT NULL DEFAULT 16.50;
