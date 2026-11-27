-- +goose Up
-- Phase 1 update (doc 2, versions table): the Malawi standard VAT rate rose from
-- 16.5% to 17.5% on 1 Jan 2026. The Phase 1 draft seeded company_settings with
-- 16.50; this corrects both the column default and the rows that were never
-- touched. A company that deliberately changed its rate to some other value keeps
-- it - only the seeded default is rewritten.
--
-- Phase 4 section 2 restates the same correction, and keeps the rate itself
-- effective-dated in the database rather than hard-coded in Go.

ALTER TABLE company_settings
  MODIFY COLUMN vat_rate DECIMAL(5,2) NOT NULL DEFAULT 17.50;

UPDATE company_settings
SET vat_rate = 17.50
WHERE vat_rate = 16.50;

-- +goose Down
-- Only the column default reverts. Rewriting rows on the way down would clobber a
-- company that set 17.50 on purpose after the rate change took effect.
ALTER TABLE company_settings
  MODIFY COLUMN vat_rate DECIMAL(5,2) NOT NULL DEFAULT 16.50;
