-- +goose Up
-- Approval engine v2 (phase-6-7 doc, section 3.4/3.5/3.10 step 1): the schema
-- the richer engine needs, added without changing existing behaviour.
--
-- Every new column defaults to the old semantics: rules keep working, steps
-- are still single-approver, requests still end pending/approved/rejected/
-- cancelled, and a company with no approval_settings row behaves exactly as
-- before (missing rules block the submission).

-- Rules gain conditions, step kinds, SLA/escalation and the chain mode the
-- authority-limits generator writes. is_generated marks the rows the grid
-- produced so regeneration can replace them without touching hand-written
-- rules.
ALTER TABLE approval_rules
  ADD COLUMN condition_json          JSON          NULL AFTER approver_project_role,
  ADD COLUMN step_kind               VARCHAR(15)   NOT NULL DEFAULT 'single' AFTER condition_json,
  ADD COLUMN min_approvals           INT           NOT NULL DEFAULT 1 AFTER step_kind,
  ADD COLUMN sla_hours               INT           NULL AFTER min_approvals,
  ADD COLUMN escalate_after_hours    INT           NULL AFTER sla_hours,
  ADD COLUMN escalate_to_role_id     BIGINT UNSIGNED NULL AFTER escalate_after_hours,
  ADD COLUMN chain_mode              VARCHAR(15)   NOT NULL DEFAULT 'cumulative' AFTER escalate_to_role_id,
  ADD COLUMN is_generated            TINYINT(1)    NOT NULL DEFAULT 0 AFTER chain_mode,
  ADD CONSTRAINT fk_ar_escalate_role FOREIGN KEY (escalate_to_role_id) REFERENCES roles (id) ON DELETE RESTRICT,
  ADD CONSTRAINT chk_ar_step_kind CHECK (step_kind IN ('single','any_of','all_of','n_of')),
  ADD CONSTRAINT chk_ar_chain_mode CHECK (chain_mode IN ('cumulative','single_level')),
  ADD CONSTRAINT chk_ar_min_approvals CHECK (min_approvals >= 1);

-- Steps freeze the rule's kind/SLA at submission and record who a delegate
-- acted for. acted_on_behalf_of stays NULL for a direct decision.
ALTER TABLE approval_request_steps
  ADD COLUMN step_kind                    VARCHAR(15) NOT NULL DEFAULT 'single' AFTER comment,
  ADD COLUMN min_approvals                INT         NOT NULL DEFAULT 1 AFTER step_kind,
  ADD COLUMN sla_due_at                   DATETIME(6) NULL AFTER min_approvals,
  ADD COLUMN escalated_at                 DATETIME(6) NULL AFTER sla_due_at,
  ADD COLUMN acted_on_behalf_of_user_id   BIGINT UNSIGNED NULL AFTER acted_at,
  ADD CONSTRAINT fk_ars_behalf FOREIGN KEY (acted_on_behalf_of_user_id) REFERENCES users (id) ON DELETE SET NULL,
  ADD CONSTRAINT chk_ars_step_kind CHECK (step_kind IN ('single','any_of','all_of','n_of'));

-- 'returned' is the third decision (doc 3.4): the document goes back to the
-- requester and resubmission starts a fresh chain.
ALTER TABLE approval_requests
  DROP CHECK chk_areq_status,
  ADD CONSTRAINT chk_areq_status CHECK (status IN ('pending','approved','rejected','returned','cancelled'));

-- Per-company engine settings. One row per company; a missing row means the
-- defaults (block on missing rules, cumulative chains, duplicate approvers
-- auto-satisfied).
CREATE TABLE approval_settings (
  company_id                  BIGINT UNSIGNED NOT NULL,
  no_rule_behaviour           VARCHAR(25)     NOT NULL DEFAULT 'block',
  fallback_role_id            BIGINT UNSIGNED NULL,
  fallback_user_id            BIGINT UNSIGNED NULL,
  allow_email_decisions       TINYINT(1)      NOT NULL DEFAULT 0,
  step_up_entity_types        JSON            NULL,
  auto_satisfy_duplicate_approver TINYINT(1)  NOT NULL DEFAULT 1,
  default_chain_mode          VARCHAR(15)     NOT NULL DEFAULT 'cumulative',
  created_at                  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at                  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (company_id),
  CONSTRAINT fk_aps_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_aps_fallback_role FOREIGN KEY (fallback_role_id) REFERENCES roles (id) ON DELETE RESTRICT,
  CONSTRAINT fk_aps_fallback_user FOREIGN KEY (fallback_user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_aps_behaviour CHECK (no_rule_behaviour IN ('block','fallback_approver','auto_approve_with_warning')),
  CONSTRAINT chk_aps_chain_mode CHECK (default_chain_mode IN ('cumulative','single_level'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

INSERT INTO approval_settings (company_id)
SELECT c.id FROM companies c WHERE c.deleted_at IS NULL;

-- The authority-limits grid (doc 3.5). Each row is one level on one document
-- type: an approver (role, user or project role) and the largest amount that
-- level covers. max_amount NULL means the level has no ceiling - normally the
-- Owner row at the top of the grid.
CREATE TABLE authority_limits (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id       BINARY(16)      NOT NULL,
  company_id      BIGINT UNSIGNED NOT NULL,
  entity_type     VARCHAR(40)     NOT NULL,
  role_id         BIGINT UNSIGNED NULL,
  user_id         BIGINT UNSIGNED NULL,
  project_role    VARCHAR(30)     NULL,
  max_amount      DECIMAL(18,2)   NULL,
  currency        CHAR(3)         NOT NULL DEFAULT 'MWK',
  chain_mode      VARCHAR(15)     NOT NULL DEFAULT 'cumulative',
  sort_order      INT             NOT NULL DEFAULT 0,
  is_active       TINYINT(1)      NOT NULL DEFAULT 1,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  updated_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6) ON UPDATE CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_al_public_id (public_id),
  UNIQUE KEY uq_al_company_id (company_id, id),
  KEY ix_al_entity (company_id, entity_type, is_active, max_amount),
  CONSTRAINT fk_al_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_al_role FOREIGN KEY (role_id) REFERENCES roles (id) ON DELETE RESTRICT,
  CONSTRAINT fk_al_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT,
  CONSTRAINT chk_al_approver CHECK (role_id IS NOT NULL OR user_id IS NOT NULL OR project_role IS NOT NULL),
  CONSTRAINT chk_al_amount CHECK (max_amount IS NULL OR max_amount >= 0),
  CONSTRAINT chk_al_chain_mode CHECK (chain_mode IN ('cumulative','single_level'))
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Time-boxed delegation (doc 3.4): an approver hands their decisions to
-- another user for a window. entity_types NULL means every type; max_amount
-- NULL means no ceiling.
CREATE TABLE approval_delegations (
  id                  BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  public_id           BINARY(16)      NOT NULL,
  company_id          BIGINT UNSIGNED NOT NULL,
  delegator_user_id   BIGINT UNSIGNED NOT NULL,
  delegate_user_id    BIGINT UNSIGNED NOT NULL,
  entity_types        JSON            NULL,
  max_amount          DECIMAL(18,2)   NULL,
  valid_from          DATE            NULL,
  valid_to            DATE            NULL,
  is_active           TINYINT(1)      NOT NULL DEFAULT 1,
  created_at          DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  revoked_at          DATETIME(6)     NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uq_ad_public_id (public_id),
  KEY ix_ad_delegate (company_id, delegate_user_id, is_active),
  KEY ix_ad_delegator (company_id, delegator_user_id, is_active),
  CONSTRAINT fk_ad_company FOREIGN KEY (company_id) REFERENCES companies (id) ON DELETE CASCADE,
  CONSTRAINT fk_ad_delegator FOREIGN KEY (delegator_user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT fk_ad_delegate FOREIGN KEY (delegate_user_id) REFERENCES users (id) ON DELETE CASCADE,
  CONSTRAINT chk_ad_not_self CHECK (delegator_user_id <> delegate_user_id),
  CONSTRAINT chk_ad_dates CHECK (valid_from IS NULL OR valid_to IS NULL OR valid_to >= valid_from)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The discussion thread on a request: decision comments are copied here so the
-- timeline survives step edits, and participants can add context comments.
CREATE TABLE approval_comments (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id  BIGINT UNSIGNED NOT NULL,
  request_id  BIGINT UNSIGNED NOT NULL,
  step_id     BIGINT UNSIGNED NULL,
  user_id     BIGINT UNSIGNED NOT NULL,
  body        TEXT            NOT NULL,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_ac_request (company_id, request_id, created_at),
  CONSTRAINT fk_ac_request FOREIGN KEY (company_id, request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ac_user FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- Append-only engine log (doc 3.4): every lifecycle event lands here and is
-- never updated, so the override and bottleneck reports have a trustworthy
-- source.
CREATE TABLE approval_events (
  id              BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id      BIGINT UNSIGNED NOT NULL,
  request_id      BIGINT UNSIGNED NOT NULL,
  event_type      VARCHAR(40)     NOT NULL,
  actor_user_id   BIGINT UNSIGNED NULL,
  payload         JSON            NULL,
  created_at      DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  KEY ix_ae_request (company_id, request_id, created_at),
  KEY ix_ae_type (company_id, event_type, created_at),
  CONSTRAINT fk_ae_request FOREIGN KEY (company_id, request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE CASCADE,
  CONSTRAINT fk_ae_actor FOREIGN KEY (actor_user_id) REFERENCES users (id) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- The immutable packet (doc 3.4): the decision context frozen at submission.
-- The business document stays the system of record; this snapshot pins the
-- amount, project and requester the chain was built for, with a sha256 so a
-- later reader can prove nothing moved underneath the approvers.
CREATE TABLE approval_snapshots (
  id          BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  company_id  BIGINT UNSIGNED NOT NULL,
  request_id  BIGINT UNSIGNED NOT NULL,
  entity_type VARCHAR(40)     NOT NULL,
  entity_id   BIGINT UNSIGNED NOT NULL,
  snapshot    JSON            NOT NULL,
  sha256      CHAR(64)        NOT NULL,
  created_at  DATETIME(6)     NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
  PRIMARY KEY (id),
  UNIQUE KEY uq_as_request (request_id),
  CONSTRAINT fk_as_request FOREIGN KEY (company_id, request_id)
    REFERENCES approval_requests (company_id, id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;

-- +goose Down
DROP TABLE IF EXISTS approval_snapshots;
DROP TABLE IF EXISTS approval_events;
DROP TABLE IF EXISTS approval_comments;
DROP TABLE IF EXISTS approval_delegations;
DROP TABLE IF EXISTS authority_limits;
DROP TABLE IF EXISTS approval_settings;

ALTER TABLE approval_requests
  DROP CHECK chk_areq_status,
  ADD CONSTRAINT chk_areq_status CHECK (status IN ('pending','approved','rejected','cancelled'));

ALTER TABLE approval_request_steps
  DROP FOREIGN KEY fk_ars_behalf,
  DROP CHECK chk_ars_step_kind,
  DROP COLUMN acted_on_behalf_of_user_id,
  DROP COLUMN escalated_at,
  DROP COLUMN sla_due_at,
  DROP COLUMN min_approvals,
  DROP COLUMN step_kind;

ALTER TABLE approval_rules
  DROP FOREIGN KEY fk_ar_escalate_role,
  DROP CHECK chk_ar_min_approvals,
  DROP CHECK chk_ar_chain_mode,
  DROP CHECK chk_ar_step_kind,
  DROP COLUMN is_generated,
  DROP COLUMN chain_mode,
  DROP COLUMN escalate_to_role_id,
  DROP COLUMN escalate_after_hours,
  DROP COLUMN sla_hours,
  DROP COLUMN min_approvals,
  DROP COLUMN step_kind,
  DROP COLUMN condition_json;
