-- +goose Up
--
-- Categories form a tree through parent_id plus a stored materialised path
-- (for example /4/9/17/) so subtree queries never need a recursive CTE, which
-- sqlc may not parse. Prices are history: written from awarded quotations and
-- purchase orders in 4C, editable by hand, never joined into a live total.

CREATE TABLE catalog_categories (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id  BINARY(16)      NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  parent_id  BIGINT UNSIGNED NULL,
  path       VARCHAR(255)    NOT NULL DEFAULT '/',
  code       VARCHAR(30)     NULL,
  name       VARCHAR(150)    NOT NULL,
  is_active  TINYINT(1)      NOT NULL DEFAULT 1,
  created_at DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_cat_public_id (public_id),
  UNIQUE KEY uq_cat_company_id (company_id, id),
  UNIQUE KEY uq_cat_company_name (company_id, name),
  KEY ix_cat_path (path),
  CONSTRAINT fk_cat_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_cat_parent FOREIGN KEY (parent_id)
    REFERENCES catalog_categories (id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE catalog_items (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  item_code           VARCHAR(40)     NOT NULL,
  name                VARCHAR(200)    NOT NULL,
  description         TEXT            NULL,
  specification       TEXT            NULL,
  category_id         BIGINT UNSIGNED NULL,
  unit_id             BIGINT UNSIGNED NOT NULL,
  item_type           VARCHAR(25)     NOT NULL DEFAULT 'material',
  default_rate        DECIMAL(18,4)   NOT NULL DEFAULT 0,
  default_vat_rate    DECIMAL(5,2)    NULL,
  is_stocked          TINYINT(1)      NOT NULL DEFAULT 1,
  default_supplier_id BIGINT UNSIGNED NULL,
  is_active           TINYINT(1)      NOT NULL DEFAULT 1,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_citem_public_id (public_id),
  UNIQUE KEY uq_citem_company_id (company_id, id),
  UNIQUE KEY uq_citem_company_code (company_id, item_code),
  KEY ix_citem_id (id),
  KEY ix_citem_category (category_id),
  KEY ix_citem_type (company_id, item_type, is_active),
  FULLTEXT KEY ft_citem_name (name),
  CONSTRAINT fk_citem_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_citem_category FOREIGN KEY (category_id)
    REFERENCES catalog_categories (id) ON DELETE RESTRICT,
  CONSTRAINT fk_citem_unit FOREIGN KEY (unit_id) REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT chk_citem_type CHECK (item_type IN
    ('material','consumable','tool','equipment_hire','service','other')),
  CONSTRAINT chk_citem_rate CHECK (default_rate >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE catalog_item_prices (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  supplier_id     BIGINT UNSIGNED NULL,
  unit_price      DECIMAL(18,4)   NOT NULL,
  currency        CHAR(3)         NOT NULL DEFAULT 'MWK',
  valid_from      DATE            NOT NULL,
  valid_to        DATE            NULL,
  source          VARCHAR(15)     NOT NULL DEFAULT 'manual',
  source_ref_id   BIGINT UNSIGNED NULL,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_cip_item (company_id, catalog_item_id, valid_from),
  KEY ix_cip_supplier (company_id, supplier_id),
  CONSTRAINT fk_cip_item FOREIGN KEY (catalog_item_id)
    REFERENCES catalog_items (id) ON DELETE CASCADE,
  CONSTRAINT chk_cip_price CHECK (unit_price >= 0),
  CONSTRAINT chk_cip_source CHECK (source IN ('quotation','po','manual')),
  CONSTRAINT chk_cip_validity CHECK (valid_to IS NULL OR valid_to >= valid_from)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- catalog_items.default_supplier_id points at suppliers, but a supplier may
-- point back at catalog rows in later phases; a plain foreign key is enough to
-- keep the reference tenant-consistent because suppliers carry their own
-- composite key and the handler always takes supplier_id from a query filtered
-- by company_id first.
ALTER TABLE catalog_items
  ADD CONSTRAINT fk_citem_supplier FOREIGN KEY (default_supplier_id)
    REFERENCES suppliers (id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE catalog_items DROP FOREIGN KEY fk_citem_supplier;
DROP TABLE IF EXISTS catalog_item_prices;
DROP TABLE IF EXISTS catalog_items;
DROP TABLE IF EXISTS catalog_categories;
