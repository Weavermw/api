-- +goose Up
-- Common aliases used in construction BOQs. Keep these as system units so BOQ
-- edits, Excel imports and procurement can resolve the same unit vocabulary.
INSERT INTO units_of_measure (public_id, company_id, code, name, dimension)
SELECT UUID_TO_BIN(UUID()), NULL, seed.code, seed.name, seed.dimension
FROM (
                    SELECT 'ea'    AS code, 'Each'             AS name, 'count' AS dimension
  UNION ALL SELECT 'each'  , 'Each'             , 'count'
  UNION ALL SELECT 'set'   , 'Set'              , 'count'
  UNION ALL SELECT 'lot'   , 'Lot'              , 'count'
  UNION ALL SELECT 'pack'  , 'Pack'             , 'count'
  UNION ALL SELECT 'box'   , 'Box'              , 'count'
  UNION ALL SELECT 'pallet', 'Pallet'           , 'count'
  UNION ALL SELECT 'pair'  , 'Pair'             , 'count'
  UNION ALL SELECT 'dozen' , 'Dozen'            , 'count'
  UNION ALL SELECT 'hr'    , 'Hour'             , 'time'
  UNION ALL SELECT 'hrs'   , 'Hour'             , 'time'
  UNION ALL SELECT 'min'   , 'Minute'           , 'time'
  UNION ALL SELECT 'km'    , 'Kilometre'        , 'length'
  UNION ALL SELECT 'cm'    , 'Centimetre'       , 'length'
  UNION ALL SELECT 'mm'    , 'Millimetre'       , 'length'
  UNION ALL SELECT 'ft'    , 'Foot'             , 'length'
  UNION ALL SELECT 'in'    , 'Inch'             , 'length'
  UNION ALL SELECT 'yd'    , 'Yard'             , 'length'
  UNION ALL SELECT 'ft2'   , 'Square foot'      , 'area'
  UNION ALL SELECT 'ft3'   , 'Cubic foot'       , 'volume'
  UNION ALL SELECT 'acre'  , 'Acre'             , 'area'
  UNION ALL SELECT 'ha'    , 'Hectare'          , 'area'
  UNION ALL SELECT 'lb'    , 'Pound'            , 'mass'
  UNION ALL SELECT 'oz'    , 'Ounce'            , 'mass'
  UNION ALL SELECT 'gal'   , 'Gallon'           , 'volume'
  UNION ALL SELECT 'ml'    , 'Millilitre'       , 'volume'
) AS seed
WHERE NOT EXISTS (
  SELECT 1
  FROM units_of_measure existing
  WHERE existing.company_id IS NULL
    AND LOWER(existing.code) = LOWER(seed.code)
);

-- +goose Down
-- Keep seeded units: BOQ, catalogue and procurement records may reference them.
