-- +goose Up
-- budget_lines, the bridge between an approved BOQ
-- revision and procurement.
--
-- One row per procurable requirement of a BOQ (a supply item, or one of a
-- work item's procurable build-up resources), keyed by resource_key so the
-- sync can match lines across revisions. original_qty is written once and
-- never touched again - it is the record of what the first approved BOQ
-- asked for; budget_qty is what the current approved revision says.
-- last_revision_id doubles as the sync marker: after a revision rewrites
-- every line it still contains, the stragglers are the removed ones.

CREATE TABLE budget_lines (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  project_id          BIGINT UNSIGNED NOT NULL,
  boq_id              BIGINT UNSIGNED NOT NULL,
  resource_key        BINARY(16)      NOT NULL,
  source_item_key     BINARY(16)      NULL,
  source_item_number  VARCHAR(30)     NULL,
  catalog_item_id     BIGINT UNSIGNED NULL,
  description         VARCHAR(255)    NOT NULL,
  unit_id             BIGINT UNSIGNED NOT NULL,
  resource_type       VARCHAR(12)     NOT NULL,
  original_qty        DECIMAL(18,3)   NOT NULL,
  budget_qty          DECIMAL(18,3)   NOT NULL,
  budget_rate         DECIMAL(18,4)   NOT NULL DEFAULT 0,
  budget_amount       DECIMAL(18,2)   NOT NULL DEFAULT 0,
  status              VARCHAR(10)     NOT NULL DEFAULT 'active',
  last_revision_id    BIGINT UNSIGNED NOT NULL,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_bl_public_id (public_id),
  UNIQUE KEY uq_bl_company_id (company_id, id),
  UNIQUE KEY uq_bl_resource (company_id, project_id, boq_id, resource_key),
  KEY ix_bl_project (company_id, project_id, status),
  KEY ix_bl_id (id),
  CONSTRAINT fk_bl_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_bl_project FOREIGN KEY (company_id, project_id)
    REFERENCES projects (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_bl_boq FOREIGN KEY (company_id, boq_id)
    REFERENCES boqs (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_bl_unit FOREIGN KEY (unit_id)
    REFERENCES units_of_measure (id) ON DELETE RESTRICT,
  CONSTRAINT fk_bl_catalog FOREIGN KEY (catalog_item_id)
    REFERENCES catalog_items (id) ON DELETE CASCADE,
  CONSTRAINT fk_bl_revision FOREIGN KEY (company_id, last_revision_id)
    REFERENCES boq_revisions (company_id, id) ON DELETE CASCADE,
  CONSTRAINT chk_bl_status CHECK (status IN ('active','removed')),
  CONSTRAINT chk_bl_type CHECK (resource_type IN
    ('material','plant','subcontract','labour','other')),
  CONSTRAINT chk_bl_qty CHECK (original_qty >= 0 AND budget_qty >= 0),
  CONSTRAINT chk_bl_amount CHECK (budget_amount >= 0)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS budget_lines;
