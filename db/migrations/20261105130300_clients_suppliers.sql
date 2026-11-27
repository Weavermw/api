-- +goose Up
-- (doc 5.1, 5.2): clients and suppliers.
--
-- Supplier TPIN uniqueness is enforced in code, not by a unique index: MySQL
-- unique keys allow many NULLs and most small suppliers have no TPIN at all,
-- so a plain index plus a pre-insert check is the honest shape (doc 5.2).
-- Bank and mobile-money account numbers are sealed with the field
-- cipher and only readable with suppliers.view_bank.

CREATE TABLE clients (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  client_code         VARCHAR(30)     NOT NULL,
  name                VARCHAR(200)    NOT NULL,
  client_type         VARCHAR(15)     NOT NULL DEFAULT 'private',
  tpin                VARCHAR(30)     NULL,
  vat_number          VARCHAR(30)     NULL,
  registration_number VARCHAR(50)     NULL,
  email               VARCHAR(255)    NULL,
  phone               VARCHAR(30)     NULL,
  address_line        VARCHAR(255)    NULL,
  city                VARCHAR(80)     NULL,
  district            VARCHAR(80)     NULL,
  payment_terms_days  INT             NOT NULL DEFAULT 30,
  status              VARCHAR(10)     NOT NULL DEFAULT 'active',
  notes               TEXT            NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at          DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_cli_public_id (public_id),
  UNIQUE KEY uq_cli_company_id (company_id, id),
  UNIQUE KEY uq_cli_company_code (company_id, client_code),
  KEY ix_cli_status (company_id, status),
  KEY ix_cli_tpin (company_id, tpin),
  FULLTEXT KEY ft_cli_name (name),
  CONSTRAINT fk_cli_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT chk_cli_type CHECK (client_type IN ('government','ngo','private','individual','other')),
  CONSTRAINT chk_cli_status CHECK (status IN ('active','inactive'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE client_contacts (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id  BINARY(16)      NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  client_id  BIGINT UNSIGNED NOT NULL,
  name       VARCHAR(150)    NOT NULL,
  job_title  VARCHAR(100)    NULL,
  phone      VARCHAR(30)     NULL,
  email      VARCHAR(255)    NULL,
  is_primary TINYINT(1)      NOT NULL DEFAULT 0,
  created_at DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_cc_public_id (public_id),
  KEY ix_cc_client (company_id, client_id),
  CONSTRAINT fk_cc_client FOREIGN KEY (company_id, client_id)
    REFERENCES clients (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE suppliers (
  id                   BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id            BINARY(16)      NOT NULL,
  company_id           BIGINT UNSIGNED NOT NULL,
  supplier_code        VARCHAR(30)     NOT NULL,
  name                 VARCHAR(200)    NOT NULL,
  trading_name         VARCHAR(200)    NULL,
  supplier_kind        VARCHAR(25)     NOT NULL DEFAULT 'material_supplier',
  tpin                 VARCHAR(30)     NULL,
  vat_registered       TINYINT(1)      NOT NULL DEFAULT 0,
  vat_number           VARCHAR(30)     NULL,
  registration_number  VARCHAR(50)     NULL,
  email                VARCHAR(255)    NULL,
  phone                VARCHAR(30)     NULL,
  address_line         VARCHAR(255)    NULL,
  city                 VARCHAR(80)     NULL,
  district             VARCHAR(80)     NULL,
  payment_terms_days   INT             NOT NULL DEFAULT 30,
  wht_category         VARCHAR(12)     NOT NULL DEFAULT 'none',
  wht_rate_override    DECIMAL(5,2)    NULL,
  status               VARCHAR(15)     NOT NULL DEFAULT 'pending',
  status_reason        VARCHAR(255)    NULL,
  approved_by_user_id  BIGINT UNSIGNED NULL,
  approved_at          DATETIME(6)     NULL,
  rating_avg           DECIMAL(3,2)    NULL,
  notes                TEXT            NULL,
  created_at           DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at           DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  deleted_at           DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_sup_public_id (public_id),
  UNIQUE KEY uq_sup_company_id (company_id, id),
  UNIQUE KEY uq_sup_company_code (company_id, supplier_code),
  KEY ix_sup_status (company_id, status),
  KEY ix_sup_tpin (company_id, tpin),
  KEY ix_sup_kind (company_id, supplier_kind),
  FULLTEXT KEY ft_sup_name (name, trading_name),
  CONSTRAINT fk_sup_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_sup_approver FOREIGN KEY (approved_by_user_id) REFERENCES users (id) ON DELETE SET NULL,
  CONSTRAINT chk_sup_kind CHECK (supplier_kind IN
    ('material_supplier','service_provider','subcontractor','equipment_hire','other')),
  CONSTRAINT chk_sup_wht CHECK (wht_category IN ('none','goods','contractor','service')),
  CONSTRAINT chk_sup_status CHECK (status IN ('pending','approved','suspended','blacklisted'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE supplier_contacts (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id   BINARY(16)      NOT NULL,
  company_id  BIGINT UNSIGNED NOT NULL,
  supplier_id BIGINT UNSIGNED NOT NULL,
  name        VARCHAR(150)    NOT NULL,
  job_title   VARCHAR(100)    NULL,
  phone       VARCHAR(30)     NULL,
  email       VARCHAR(255)    NULL,
  is_primary  TINYINT(1)      NOT NULL DEFAULT 0,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_sc_public_id (public_id),
  KEY ix_sc_supplier (company_id, supplier_id),
  CONSTRAINT fk_sc_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE supplier_payment_accounts (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  supplier_id         BIGINT UNSIGNED NOT NULL,
  method              VARCHAR(15)     NOT NULL,
  bank_name           VARCHAR(120)    NULL,
  branch              VARCHAR(120)    NULL,
  account_name        VARCHAR(150)    NULL,
  account_number_enc  VARBINARY(512)  NULL,
  account_number_hash CHAR(64)        NULL,
  account_last4       CHAR(4)         NULL,
  mobile_number_enc   VARBINARY(512)  NULL,
  mobile_number_hash  CHAR(64)        NULL,
  is_primary          TINYINT(1)      NOT NULL DEFAULT 0,
  is_active           TINYINT(1)      NOT NULL DEFAULT 1,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_spa_public_id (public_id),
  UNIQUE KEY uq_spa_company_id (company_id, id),
  UNIQUE KEY uq_spa_supplier_account (company_id, supplier_id, account_number_hash),
  KEY ix_spa_supplier (company_id, supplier_id, is_active),
  CONSTRAINT fk_spa_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_spa_method CHECK (method IN ('bank','airtel_money','tnm_mpamba'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE supplier_categories (
  id         BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id  BINARY(16)      NOT NULL,
  company_id BIGINT UNSIGNED NOT NULL,
  name       VARCHAR(100)    NOT NULL,
  created_at DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_spcat_public_id (public_id),
  UNIQUE KEY uq_spcat_company_id (company_id, id),
  UNIQUE KEY uq_spcat_company_name (company_id, name),
  CONSTRAINT fk_spcat_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

CREATE TABLE supplier_category_links (
  company_id  BIGINT UNSIGNED NOT NULL,
  supplier_id BIGINT UNSIGNED NOT NULL,
  category_id BIGINT UNSIGNED NOT NULL,
  PRIMARY KEY (supplier_id, category_id),
  KEY ix_scl_category (company_id, category_id),
  CONSTRAINT fk_scl_supplier FOREIGN KEY (company_id, supplier_id)
    REFERENCES suppliers (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_scl_category FOREIGN KEY (company_id, category_id)
    REFERENCES supplier_categories (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS supplier_category_links;
DROP TABLE IF EXISTS supplier_categories;
DROP TABLE IF EXISTS supplier_payment_accounts;
DROP TABLE IF EXISTS supplier_contacts;
DROP TABLE IF EXISTS suppliers;
DROP TABLE IF EXISTS client_contacts;
DROP TABLE IF EXISTS clients;
