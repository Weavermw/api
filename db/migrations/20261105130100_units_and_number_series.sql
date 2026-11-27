-- +goose Up
-- Phase 4A (doc 4.1, 4.2): units of measure and per-company numbering settings.
--
-- Units are shared rows (company_id NULL = system) so every tenant's BOQ lines
-- point at the same vocabulary; a company can add its own units on top. Code is
-- lower case by convention (m2, m3, bag) and matched case-insensitively by the
-- Excel importer in 4B.
--
-- number_series_settings gives every transactional document a company-controlled
-- prefix and format, the Phase 2 document-prefix idea generalised. A missing row
-- means "use the built-in default", so numbering keeps working even for a
-- company this migration somehow missed.

CREATE TABLE units_of_measure (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id   BINARY(16)      NOT NULL,
  company_id  BIGINT UNSIGNED NULL,
  code        VARCHAR(20)     NOT NULL,
  name        VARCHAR(80)     NOT NULL,
  dimension   VARCHAR(10)     NOT NULL DEFAULT 'other',
  is_active   TINYINT(1)      NOT NULL DEFAULT 1,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_uom_public_id (public_id),
  UNIQUE KEY uq_uom_company_id (company_id, id),
  UNIQUE KEY uq_uom_company_code (company_id, code),
  KEY ix_uom_active (company_id, is_active),
  CONSTRAINT fk_uom_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_uom_dimension CHECK (dimension IN ('length','area','volume','mass','count','time','other'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- System units (doc 4.1). sum is the lump-sum unit a BOQ heading line carries.
INSERT INTO units_of_measure (public_id, company_id, code, name, dimension)
SELECT UUID_TO_BIN(UUID()), NULL, seed.code, seed.name, seed.dimension
FROM (
                    SELECT 'm'     AS code, 'Metre'            AS name, 'length' AS dimension
  UNION ALL SELECT 'm2'    , 'Square metre'     , 'area'
  UNION ALL SELECT 'm3'    , 'Cubic metre'      , 'volume'
  UNION ALL SELECT 'kg'    , 'Kilogram'         , 'mass'
  UNION ALL SELECT 'tonne' , 'Tonne'            , 'mass'
  UNION ALL SELECT 'bag'   , 'Bag (50kg cement)', 'count'
  UNION ALL SELECT 'no'    , 'Number'           , 'count'
  UNION ALL SELECT 'pcs'   , 'Piece'            , 'count'
  UNION ALL SELECT 'l'     , 'Litre'            , 'volume'
  UNION ALL SELECT 'sum'   , 'Lump sum'         , 'count'
  UNION ALL SELECT 'day'   , 'Day'              , 'time'
  UNION ALL SELECT 'hour'  , 'Hour'             , 'time'
  UNION ALL SELECT 'week'  , 'Week'             , 'time'
  UNION ALL SELECT 'month' , 'Month'            , 'time'
  UNION ALL SELECT 'trip'  , 'Trip'             , 'count'
  UNION ALL SELECT 'roll'  , 'Roll'             , 'count'
  UNION ALL SELECT 'sheet' , 'Sheet'            , 'count'
  UNION ALL SELECT 'bundle', 'Bundle'           , 'count'
) AS seed
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT company_id, code FROM units_of_measure WHERE company_id IS NULL) AS held
    WHERE held.code = seed.code
  );

CREATE TABLE number_series_settings (
  company_id     BIGINT UNSIGNED NOT NULL,
  series_code    VARCHAR(20)     NOT NULL,
  prefix         VARCHAR(10)     NOT NULL,
  number_format  VARCHAR(100)    NOT NULL,
  sequence_reset VARCHAR(10)     NOT NULL DEFAULT 'yearly',
  created_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (company_id, series_code),
  CONSTRAINT fk_nss_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_nss_reset CHECK (sequence_reset IN ('never','yearly','monthly'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS number_series_settings;
DROP TABLE IF EXISTS units_of_measure;
