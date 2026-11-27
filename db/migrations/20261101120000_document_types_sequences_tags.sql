-- +goose Up

-- Phase 2 (doc 4.1, 4.2, 4.9): the per-company document catalogue, its numbering
-- counters, and the tag vocabulary.
--
-- document_types is where a prefix actually lives. Phase 1 kept prefixes in a
-- loose company_settings.document_prefixes JSON blob, which could not carry a
-- number format, a reset period, an approval rule or an expiry policy, so this
-- table replaces it and migration 20261101120700 drops the column after copying
-- whatever was stored there.

CREATE TABLE document_types (
  id                        BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id                 BINARY(16)      NOT NULL,
  company_id                BIGINT UNSIGNED NOT NULL,
  code                      VARCHAR(40)     NOT NULL,
  name                      VARCHAR(120)    NOT NULL,
  category                  VARCHAR(20)     NOT NULL,
  prefix                    VARCHAR(6)      NOT NULL,
  number_format             VARCHAR(100)    NOT NULL DEFAULT '{PREFIX}-{YYYY}-{SEQ:4}',
  sequence_reset            VARCHAR(10)     NOT NULL DEFAULT 'yearly',
  requires_approval         TINYINT(1)      NOT NULL DEFAULT 0,
  requires_expiry           TINYINT(1)      NOT NULL DEFAULT 0,
  reminder_days             JSON            NULL,
  default_confidentiality   VARCHAR(12)     NOT NULL DEFAULT 'internal',
  is_system                 TINYINT(1)      NOT NULL DEFAULT 0,
  is_active                 TINYINT(1)      NOT NULL DEFAULT 1,
  sort_order                INT             NOT NULL DEFAULT 0,
  created_at                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_dt_public_id (public_id),
  UNIQUE KEY uq_dt_company_code (company_id, code),
  -- A second company with the same prefix is normal; a second type inside one
  -- company with it is not, because the generated numbers would collide.
  UNIQUE KEY uq_dt_company_prefix (company_id, prefix),
  -- Required by the composite foreign keys that point at a document type: a
  -- tenant can never reference another tenant's row.
  UNIQUE KEY uq_dt_company_id (company_id, id),
  KEY ix_dt_company_category (company_id, category),
  CONSTRAINT fk_dt_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_dt_category CHECK (category IN ('compliance', 'commercial', 'technical', 'admin')),
  CONSTRAINT chk_dt_reset CHECK (sequence_reset IN ('never', 'yearly', 'monthly')),
  CONSTRAINT chk_dt_conf CHECK (default_confidentiality IN ('internal', 'restricted'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The counters. One row per (company, type, period), so a yearly sequence is
-- independent per year and the UPDATE that bumps it is what serialises two
-- people creating a contract at the same moment (doc 5.3).
--
-- Doc 5.3 calls this column last_value. That is a reserved word in MySQL 8 (the
-- LAST_VALUE window function) and the CREATE TABLE fails with error 1064 on it,
-- so the counter is seq_value here and in every query.
CREATE TABLE document_sequences (
  company_id        BIGINT UNSIGNED   NOT NULL,
  document_type_id  BIGINT UNSIGNED   NOT NULL,
  period_key        VARCHAR(10)       NOT NULL,
  seq_value         BIGINT UNSIGNED   NOT NULL DEFAULT 0,
  updated_at        DATETIME(6)       NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (company_id, document_type_id, period_key),
  CONSTRAINT fk_ds_type FOREIGN KEY (company_id, document_type_id)
    REFERENCES document_types (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE tags (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id   BINARY(16)      NOT NULL,
  company_id  BIGINT UNSIGNED NOT NULL,
  name        VARCHAR(60)     NOT NULL,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_tags_public_id (public_id),
  UNIQUE KEY uq_tags_company_name (company_id, name),
  CONSTRAINT fk_tags_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS tags;
DROP TABLE IF EXISTS document_sequences;
DROP TABLE IF EXISTS document_types;
