-- +goose Up
CREATE TABLE IF NOT EXISTS demo_requests (
  id            BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY,
  company_name  VARCHAR(191)    NOT NULL,
  contact_name  VARCHAR(191)    NOT NULL,
  email         VARCHAR(191)    NOT NULL,
  phone         VARCHAR(50)     NULL,
  project_size  VARCHAR(50)     NULL,
  message       TEXT            NULL,
  status        VARCHAR(20)     NOT NULL DEFAULT 'new',
  created_at    DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at    DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  KEY idx_demo_email (email)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- +goose Down
DROP TABLE IF EXISTS demo_requests;
