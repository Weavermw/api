-- +goose Up
-- Employee biometric templates (fingerprint / face) captured on the Site Weaver
-- mobile app. Templates are stored encrypted; the app never sees raw templates
-- back — verification happens on-device and the server only records that an
-- enrolled template exists for clock-in gating.
CREATE TABLE employee_biometric_templates (
  id                 BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id          BINARY(16)      NOT NULL,
  company_id         BIGINT UNSIGNED NOT NULL,
  employee_id        BIGINT UNSIGNED NOT NULL,
  finger_index       TINYINT UNSIGNED NOT NULL,
  biometric_type     ENUM('fingerprint','face') NOT NULL DEFAULT 'fingerprint',
  template_encrypted MEDIUMBLOB      NOT NULL,
  template_format    VARCHAR(30)     NOT NULL,
  key_version        TINYINT UNSIGNED NOT NULL DEFAULT 1,
  quality_score      TINYINT UNSIGNED NULL,
  created_at         DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at         DATETIME(3)     NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  deleted_at         DATETIME(3)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_biometric_public_id (public_id),
  UNIQUE KEY uq_biometric_company_id (company_id, id),
  KEY ix_biometric_employee (company_id, employee_id, biometric_type),
  CONSTRAINT fk_biometric_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_biometric_employee FOREIGN KEY (company_id, employee_id) REFERENCES employees (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE employee_biometric_templates;
