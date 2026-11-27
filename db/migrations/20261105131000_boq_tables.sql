-- +goose Up
-- the BOQ tables.
--
-- A revision is a full copy-on-write snapshot, so history never changes and
-- two revisions can always be compared. section_key / item_key / resource_key
-- survive the snapshot clone and are the join keys for that comparison; they
-- are the API's identity for these rows (they travel as hex strings) because
-- a snapshot has no reason to leak numeric ids.
--
-- amount is stored, not derived at read time: the CHECK keeps it honest
-- against quantity x rate, and every writer recomputes it in Go with decimal
-- rounding before the insert (doc 22.2).

CREATE TABLE boqs (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  project_id          BIGINT UNSIGNED NULL,
  name                VARCHAR(200)    NOT NULL,
  boq_type            VARCHAR(12)     NOT NULL DEFAULT 'contract',
  is_template         TINYINT(1)      NOT NULL DEFAULT 0,
  template_category   VARCHAR(60)     NULL,
  currency            CHAR(3)         NOT NULL DEFAULT 'MWK',
  status              VARCHAR(10)     NOT NULL DEFAULT 'draft',
  current_revision_id BIGINT UNSIGNED NULL,
  created_by_user_id  BIGINT UNSIGNED NOT NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_boq_public_id (public_id),
  UNIQUE KEY uq_boq_company_id (company_id, id),
  KEY ix_boq_project (company_id, project_id),
  KEY ix_boq_template (company_id, is_template),
  CONSTRAINT fk_boq_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_boq_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_boq_type CHECK (boq_type IN ('tender','contract','budget')),
  CONSTRAINT chk_boq_status CHECK (status IN ('draft','active','closed'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE boq_revisions (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  boq_id              BIGINT UNSIGNED NOT NULL,
  revision_number     INT             NOT NULL,
  status              VARCHAR(20)     NOT NULL DEFAULT 'draft',
  reason              VARCHAR(255)    NULL,
  variation_reference VARCHAR(80)     NULL,
  effective_date      DATE            NULL,
  subtotal            DECIMAL(18,2)   NOT NULL DEFAULT 0,
  markup_percent      DECIMAL(5,2)    NOT NULL DEFAULT 0,
  markup_amount       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  contingency_percent DECIMAL(5,2)    NOT NULL DEFAULT 0,
  contingency_amount  DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_excl_vat      DECIMAL(18,2)   NOT NULL DEFAULT 0,
  vat_percent         DECIMAL(5,2)    NOT NULL DEFAULT 0,
  vat_amount          DECIMAL(18,2)   NOT NULL DEFAULT 0,
  total_incl_vat      DECIMAL(18,2)   NOT NULL DEFAULT 0,
  approval_request_id BIGINT UNSIGNED NULL,
  approved_by_user_id BIGINT UNSIGNED NULL,
  approved_at         DATETIME(6)     NULL,
  created_by_user_id  BIGINT UNSIGNED NOT NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_brev_public_id (public_id),
  UNIQUE KEY uq_brev_company_id (company_id, id),
  UNIQUE KEY uq_brev_number (boq_id, revision_number),
  KEY ix_brev_boq_status (company_id, boq_id, status),
  CONSTRAINT fk_brev_boq FOREIGN KEY (company_id, boq_id)
    REFERENCES boqs (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_brev_number CHECK (revision_number >= 0),
  CONSTRAINT chk_brev_status CHECK (status IN
    ('draft','pending_approval','approved','superseded','rejected'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

ALTER TABLE boqs
  ADD CONSTRAINT fk_boq_current_revision FOREIGN KEY (current_revision_id)
    REFERENCES boq_revisions (id) ON DELETE CASCADE;

CREATE TABLE boq_sections (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id        BIGINT UNSIGNED NOT NULL,
  revision_id       BIGINT UNSIGNED NOT NULL,
  section_key       BINARY(16)      NOT NULL,
  parent_section_id BIGINT UNSIGNED NULL,
  path              VARCHAR(255)    NOT NULL DEFAULT '/',
  code              VARCHAR(30)     NULL,
  title             VARCHAR(200)    NOT NULL,
  sort_order        INT             NOT NULL DEFAULT 0,
  subtotal          DECIMAL(18,2)   NOT NULL DEFAULT 0,
  PRIMARY KEY (id),
  UNIQUE KEY uq_bsec_company_id (company_id, id),
  UNIQUE KEY uq_bsec_key (revision_id, section_key),
  KEY ix_bsec_revision (company_id, revision_id, sort_order),
  CONSTRAINT fk_bsec_revision FOREIGN KEY (company_id, revision_id)
    REFERENCES boq_revisions (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_bsec_parent FOREIGN KEY (parent_section_id)
    REFERENCES boq_sections (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE boq_items (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id       BINARY(16)      NOT NULL,
  company_id      BIGINT UNSIGNED NOT NULL,
  revision_id     BIGINT UNSIGNED NOT NULL,
  section_id      BIGINT UNSIGNED NULL,
  item_key        BINARY(16)      NOT NULL,
  item_number     VARCHAR(30)     NOT NULL,
  description     TEXT            NOT NULL,
  item_kind       VARCHAR(20)     NOT NULL DEFAULT 'measured',
  unit_id         BIGINT UNSIGNED NULL,
  quantity        DECIMAL(18,3)   NULL,
  rate            DECIMAL(18,4)   NULL,
  amount          DECIMAL(18,2)   NOT NULL DEFAULT 0,
  catalog_item_id BIGINT UNSIGNED NULL,
  cost_rate       DECIMAL(18,4)   NULL,
  cost_amount     DECIMAL(18,2)   NULL,
  sort_order      INT             NOT NULL DEFAULT 0,
  remarks         VARCHAR(500)    NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_bitem_public_id (public_id),
  UNIQUE KEY uq_bitem_company_id (company_id, id),
  UNIQUE KEY uq_bitem_key (revision_id, item_key),
  KEY ix_bitem_tree (company_id, revision_id, section_id, sort_order),
  CONSTRAINT fk_bitem_revision FOREIGN KEY (company_id, revision_id)
    REFERENCES boq_revisions (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_bitem_section FOREIGN KEY (company_id, section_id)
    REFERENCES boq_sections (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_bitem_unit FOREIGN KEY (unit_id)
    REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT fk_bitem_catalog FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_bitem_kind CHECK (item_kind IN
    ('measured','lump_sum','provisional_sum','prime_cost_sum',
     'daywork','provisional_qty','heading','note')),
  CONSTRAINT chk_bitem_qty CHECK (quantity IS NULL OR quantity >= 0),
  CONSTRAINT chk_bitem_rate CHECK (rate IS NULL OR rate >= 0),
  CONSTRAINT chk_bitem_amount CHECK (amount = ROUND(COALESCE(quantity, 0) * COALESCE(rate, 0), 2))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE boq_item_resources (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  item_id         BIGINT UNSIGNED NOT NULL,
  resource_key    BINARY(16)      NOT NULL,
  resource_type   VARCHAR(12)     NOT NULL,
  catalog_item_id BIGINT UNSIGNED NULL,
  description     VARCHAR(255)    NOT NULL,
  unit_id         BIGINT UNSIGNED NULL,
  coefficient     DECIMAL(18,6)   NOT NULL DEFAULT 0,
  wastage_percent DECIMAL(6,2)    NOT NULL DEFAULT 0,
  unit_cost       DECIMAL(18,4)   NOT NULL DEFAULT 0,
  is_procurable   TINYINT(1)      NOT NULL DEFAULT 1,
  PRIMARY KEY (id),
  UNIQUE KEY uq_bres_company_id (company_id, id),
  UNIQUE KEY uq_bres_key (item_id, resource_key),
  KEY ix_bres_item (company_id, item_id),
  CONSTRAINT fk_bres_item FOREIGN KEY (company_id, item_id)
    REFERENCES boq_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_bres_unit FOREIGN KEY (unit_id)
    REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT fk_bres_catalog FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_bres_type CHECK (resource_type IN
    ('material','labour','plant','subcontract','other')),
  CONSTRAINT chk_bres_coef CHECK (coefficient >= 0),
  CONSTRAINT chk_bres_wastage CHECK (wastage_percent >= 0),
  CONSTRAINT chk_bres_cost CHECK (unit_cost >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS boq_item_resources;
DROP TABLE IF EXISTS boq_items;
DROP TABLE IF EXISTS boq_sections;
ALTER TABLE boqs DROP FOREIGN KEY fk_boq_current_revision;
DROP TABLE IF EXISTS boq_revisions;
DROP TABLE IF EXISTS boqs;
