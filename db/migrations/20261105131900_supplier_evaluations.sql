-- +goose Up
--
-- A supplier's rating is not a field somebody types once; it is what the
-- procurement team records after an engagement, so the "supplier spend and
-- ranking" report (doc 15) has quality, delivery and price to average instead
-- of a single hand-maintained number. Each row belongs to one supplier inside
-- one company, and the evaluator's identity is stored - never taken from the
-- request body - so a rating can always be traced back to the person who made
-- the call.

CREATE TABLE supplier_evaluations (
  id                   BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id            BINARY(16)      NOT NULL,
  company_id           BIGINT UNSIGNED NOT NULL,
  supplier_id          BIGINT UNSIGNED NOT NULL,
  evaluated_by_user_id BIGINT UNSIGNED NOT NULL,
  evaluation_date      DATE            NOT NULL,
  period_from          DATE            NULL,
  period_to            DATE            NULL,
  quality_score        DECIMAL(5,2)    NOT NULL DEFAULT 0,
  delivery_score       DECIMAL(5,2)    NOT NULL DEFAULT 0,
  price_score          DECIMAL(5,2)    NOT NULL DEFAULT 0,
  service_score        DECIMAL(5,2)    NOT NULL DEFAULT 0,
  overall_score        DECIMAL(5,2)    NOT NULL DEFAULT 0,
  notes                VARCHAR(500)    NULL,
  created_at           DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at           DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_se_public_id (public_id),
  UNIQUE KEY uq_se_company_id (company_id, id),
  KEY ix_se_supplier (company_id, supplier_id, evaluation_date),
  CONSTRAINT fk_se_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_se_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_se_evaluator FOREIGN KEY (evaluated_by_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_se_quality CHECK (quality_score BETWEEN 0 AND 100),
  CONSTRAINT chk_se_delivery CHECK (delivery_score BETWEEN 0 AND 100),
  CONSTRAINT chk_se_price CHECK (price_score BETWEEN 0 AND 100),
  CONSTRAINT chk_se_service CHECK (service_score BETWEEN 0 AND 100),
  CONSTRAINT chk_se_overall CHECK (overall_score BETWEEN 0 AND 100)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS supplier_evaluations;
