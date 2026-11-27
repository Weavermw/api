-- +goose Up
-- Itemized lines on site requests: what the site wants, product + quantity + unit.
-- Requests can also carry an attached document (handled via document_links).

CREATE TABLE site_request_items (
  id             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id     BIGINT UNSIGNED NOT NULL,
  request_id     BIGINT UNSIGNED NOT NULL,
  item_number    INT             NOT NULL DEFAULT 1,
  description    VARCHAR(500)    NOT NULL,
  quantity       DECIMAL(14,3)   NOT NULL,
  unit_code      VARCHAR(20)     NOT NULL,
  created_at     DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sritem_company_id (company_id, id),
  UNIQUE KEY uq_sritem_request_item (company_id, request_id, item_number),
  KEY ix_sritem_request (company_id, request_id),
  CONSTRAINT fk_sritem_request FOREIGN KEY (company_id, request_id)
    REFERENCES site_requests (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_sritem_qty CHECK (quantity > 0),
  CONSTRAINT chk_sritem_unit CHECK (unit_code <> '')
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS site_request_items;
