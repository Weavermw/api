-- +goose Up
CREATE TABLE IF NOT EXISTS platform_settings (
  `key`       VARCHAR(100) NOT NULL,
  `value`     JSON         NOT NULL,
  updated_at  DATETIME(6)  NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  updated_by  BIGINT UNSIGNED NULL,
  PRIMARY KEY (`key`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO platform_settings (`key`, `value`)
SELECT 'payment_instructions', JSON_OBJECT(
  'bank_name', 'National Bank of Malawi',
  'account_name', 'Weaver360 Ltd',
  'account_number', '',
  'branch', '',
  'mobile_money', JSON_ARRAY(
    JSON_OBJECT('provider','Airtel Money','number',''),
    JSON_OBJECT('provider','TNM Mpamba','number','')
  ),
  'notes', 'Payment reference = company name + invoice number'
)
WHERE NOT EXISTS (SELECT 1 FROM platform_settings WHERE `key` = 'payment_instructions');

-- +goose Down
DROP TABLE IF EXISTS platform_settings;
