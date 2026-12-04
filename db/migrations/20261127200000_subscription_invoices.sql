-- +goose Up
-- Subscription invoices: one invoice per confirmed subscription payment.
CREATE TABLE subscription_invoices (
  id                      BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id               BINARY(16)      NOT NULL,
  company_id              BIGINT UNSIGNED NOT NULL,
  subscription_payment_id BIGINT UNSIGNED NOT NULL,
  invoice_number          VARCHAR(40)     NOT NULL,
  plan_name               VARCHAR(120)    NOT NULL,
  term_months             INT UNSIGNED    NOT NULL,
  gross_mwk               DECIMAL(14,2)   NOT NULL,
  discount_mwk            DECIMAL(14,2)   NOT NULL,
  amount_mwk              DECIMAL(14,2)   NOT NULL,
  currency                VARCHAR(8)      NOT NULL DEFAULT 'MWK',
  period_start            DATE            NULL,
  period_end              DATE            NULL,
  method                  VARCHAR(40)     NULL,
  reference               VARCHAR(191)    NULL,
  issued_at               DATETIME(6)     NOT NULL,
  created_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at              DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sub_inv_public (public_id),
  UNIQUE KEY uq_sub_inv_payment (subscription_payment_id),
  UNIQUE KEY uq_sub_inv_number (company_id, invoice_number),
  CONSTRAINT fk_sub_inv_company FOREIGN KEY (company_id) REFERENCES companies(id),
  CONSTRAINT fk_sub_inv_payment FOREIGN KEY (subscription_payment_id) REFERENCES subscription_payments(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

-- +goose Down
DROP TABLE subscription_invoices;
