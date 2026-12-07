-- +goose Up
-- Inventory phase 6B/6C completion: stock transfers, stocktakes, and a
-- catalog-item link on the site store ledger so site stock reconciles with
-- the central inventory.

-- Transfers move stock between two stores of the same company. Dispatch is a
-- status change only; the ledger legs (transfer_out at source, transfer_in at
-- destination) post together when the transfer is received, so stock stays on
-- the source books until it actually lands. A received quantity below the
-- sent quantity is the recorded variance.
CREATE TABLE stock_transfers (
  id                     BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id              BINARY(16)      NOT NULL,
  company_id             BIGINT UNSIGNED NOT NULL,
  transfer_number        VARCHAR(40)     NOT NULL,
  from_store_id          BIGINT UNSIGNED NOT NULL,
  to_store_id            BIGINT UNSIGNED NOT NULL,
  status                 VARCHAR(15)     NOT NULL DEFAULT 'draft',
  transfer_date          DATE            NOT NULL,
  dispatched_at          DATETIME(6)     NULL,
  received_at            DATETIME(6)     NULL,
  dispatched_by_user_id  BIGINT UNSIGNED NULL,
  received_by_user_id    BIGINT UNSIGNED NULL,
  notes                  TEXT            NULL,
  created_at             DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at             DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_st_public (public_id),
  UNIQUE KEY uq_st_number (company_id, transfer_number),
  UNIQUE KEY uq_st_company_id (company_id, id),
  KEY ix_st_status (company_id, status),
  CONSTRAINT fk_st_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_st_from_store FOREIGN KEY (company_id, from_store_id)
    REFERENCES stores (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_st_to_store FOREIGN KEY (company_id, to_store_id)
    REFERENCES stores (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_st_dispatcher FOREIGN KEY (dispatched_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_st_receiver FOREIGN KEY (received_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_st_status CHECK (status IN ('draft','in_transit','received','cancelled')),
  CONSTRAINT chk_st_stores CHECK (from_store_id <> to_store_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE stock_transfer_lines (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  transfer_id     BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  quantity        DECIMAL(18,3) NOT NULL,
  unit_id         BIGINT UNSIGNED NOT NULL,
  qty_received    DECIMAL(18,3) NULL,
  note            VARCHAR(255)  NULL,
  PRIMARY KEY (id),
  KEY ix_stl_transfer (transfer_id),
  CONSTRAINT fk_stl_transfer FOREIGN KEY (company_id, transfer_id)
    REFERENCES stock_transfers (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_stl_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_stl_unit FOREIGN KEY (company_id, unit_id)
    REFERENCES units_of_measure (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_stl_qty CHECK (quantity > 0),
  CONSTRAINT chk_stl_received CHECK (qty_received IS NULL OR (qty_received >= 0 AND qty_received <= quantity))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Stocktakes snapshot system quantities, accept counted quantities, then post
-- the variances as adjustments.
CREATE TABLE stocktakes (
  id                BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id         BINARY(16)      NOT NULL,
  company_id        BIGINT UNSIGNED NOT NULL,
  stocktake_number  VARCHAR(40)     NOT NULL,
  store_id          BIGINT UNSIGNED NOT NULL,
  status            VARCHAR(15)     NOT NULL DEFAULT 'draft',
  planned_date      DATE            NOT NULL,
  counted_at        DATETIME(6)     NULL,
  posted_at         DATETIME(6)     NULL,
  counted_by_user_id BIGINT UNSIGNED NULL,
  posted_by_user_id  BIGINT UNSIGNED NULL,
  notes             TEXT            NULL,
  created_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at        DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_stk_public (public_id),
  UNIQUE KEY uq_stk_number (company_id, stocktake_number),
  UNIQUE KEY uq_stk_company_id (company_id, id),
  CONSTRAINT fk_stk_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_stk_store FOREIGN KEY (company_id, store_id)
    REFERENCES stores (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_stk_counter FOREIGN KEY (counted_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT fk_stk_poster FOREIGN KEY (posted_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_stk_status CHECK (status IN ('draft','counted','posted','cancelled'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE stocktake_lines (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  stocktake_id    BIGINT UNSIGNED NOT NULL,
  catalog_item_id BIGINT UNSIGNED NOT NULL,
  unit_id         BIGINT UNSIGNED NOT NULL,
  system_qty      DECIMAL(18,3) NOT NULL,
  counted_qty     DECIMAL(18,3) NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_stkl_item (stocktake_id, catalog_item_id),
  CONSTRAINT fk_stkl_stocktake FOREIGN KEY (company_id, stocktake_id)
    REFERENCES stocktakes (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_stkl_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT fk_stkl_unit FOREIGN KEY (company_id, unit_id)
    REFERENCES units_of_measure (company_id, id) ON DELETE RESTRICT,
  CONSTRAINT chk_stkl_system CHECK (system_qty >= 0),
  CONSTRAINT chk_stkl_counted CHECK (counted_qty IS NULL OR counted_qty >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Site store movements can now point at a catalog item. The free-text item
-- stays for legacy rows and quick entries; when a catalog item is linked the
-- stock view prefers the catalog name and unit.
ALTER TABLE site_store_movements
  ADD COLUMN catalog_item_id BIGINT UNSIGNED NULL AFTER item,
  ADD KEY ix_ssm_item (company_id, catalog_item_id),
  ADD CONSTRAINT fk_ssm_item FOREIGN KEY (company_id, catalog_item_id)
    REFERENCES catalog_items (company_id, id) ON DELETE RESTRICT;

-- +goose Down
ALTER TABLE site_store_movements
  DROP FOREIGN KEY fk_ssm_item,
  DROP KEY ix_ssm_item,
  DROP COLUMN catalog_item_id;
DROP TABLE IF EXISTS stocktake_lines;
DROP TABLE IF EXISTS stocktakes;
DROP TABLE IF EXISTS stock_transfer_lines;
DROP TABLE IF EXISTS stock_transfers;
