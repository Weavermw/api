-- +goose Up

-- Phase 2 (doc 4.12): finish moving prefixes out of company_settings.
--
-- Phase 1 stored prefixes in a loose JSON blob keyed by finance document names:
-- invoice, quotation, purchase_order, delivery_note, payment_receipt. Only one of
-- those keys has a counterpart in the Phase 2 catalogue - `quotation`, which is
-- document type QUOTE - so that is the only value carried over. The others belong
-- to invoicing and procurement, which are later phases; when those modules get
-- their own document types, a company that set a prefix today will have to set it
-- again. That is a deliberate loss of one configuration field, not of any document.

-- Carry the legacy quotation prefix onto the company's QUOTE type, but only when
-- the value is a usable prefix (2 to 6 characters) and no other type in the same
-- company already claims it - uq_dt_company_prefix would reject the row otherwise
-- and fail the whole migration.
UPDATE document_types dt
JOIN company_settings cs ON cs.company_id = dt.company_id
SET dt.prefix = UPPER(TRIM(
      JSON_UNQUOTE(JSON_EXTRACT(cs.document_prefixes, '$.quotation')))),
    dt.updated_at = NOW(6)
WHERE dt.code = 'QUOTE'
  AND dt.is_system = 1
  AND cs.document_prefixes IS NOT NULL
  AND JSON_VALID(cs.document_prefixes)
  AND JSON_CONTAINS_PATH(cs.document_prefixes, 'one', '$.quotation')
  AND JSON_UNQUOTE(JSON_EXTRACT(cs.document_prefixes, '$.quotation'))
      REGEXP '^[A-Za-z]{2,6}$'
  -- Skip when another type in THIS company already holds the prefix. Leaving the
  -- default QUO in place is better than failing the migration over one tenant's
  -- cosmetic choice.
  AND NOT EXISTS (
      SELECT 1
      FROM (SELECT company_id, code, prefix FROM document_types) AS other
      WHERE other.company_id = dt.company_id
        AND other.code <> dt.code
        AND other.prefix = UPPER(TRIM(JSON_UNQUOTE(JSON_EXTRACT(cs.document_prefixes, '$.quotation'))))
  );

ALTER TABLE company_settings DROP COLUMN document_prefixes;

-- +goose Down
-- The column returns empty: the values it held are already on document_types and
-- there is no way to reconstruct what a company had typed before Phase 2.
ALTER TABLE company_settings
  ADD COLUMN document_prefixes JSON NULL AFTER number_format;
