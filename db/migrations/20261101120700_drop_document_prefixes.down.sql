-- The column returns empty: the values it held are already on document_types and
-- there is no way to reconstruct what a company had typed before Phase 2.
ALTER TABLE company_settings
  ADD COLUMN document_prefixes JSON NULL AFTER number_format;
