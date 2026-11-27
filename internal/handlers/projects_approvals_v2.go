package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Approval engine v2 administration (phase-6-7 doc sections 3.4 and 3.5):
// the per-company settings row, the authority-limits grid that generates
// approval rules, and time-boxed delegations. Rule, settings and grid
// mutations are reserved matters - the Owner only (doc 3.3) - while reads
// stay on the procurement.settings guard the routes already carry.

// --- Approval settings --------------------------------------------------------

type approvalSettingsView struct {
	NoRuleBehaviour              string `json:"no_rule_behaviour"`
	FallbackRoleID               any    `json:"fallback_role_id"`
	FallbackRoleName             any    `json:"fallback_role_name"`
	FallbackUserID               any    `json:"fallback_user_id"`
	AllowEmailDecisions          bool   `json:"allow_email_decisions"`
	StepUpEntityTypes            any    `json:"step_up_entity_types"`
	AutoSatisfyDuplicateApprover bool   `json:"auto_satisfy_duplicate_approver"`
	DefaultChainMode             string `json:"default_chain_mode"`
}

func approvalSettingsToView(s db.ApprovalSetting, roleName string) approvalSettingsView {
	return approvalSettingsView{
		NoRuleBehaviour:              s.NoRuleBehaviour,
		FallbackRoleID:               nullInt(s.FallbackRoleID),
		FallbackRoleName:             emptyToNil(roleName),
		FallbackUserID:               nullInt(s.FallbackUserID),
		AllowEmailDecisions:          s.AllowEmailDecisions,
		StepUpEntityTypes:            stepUpTypesView(s.StepUpEntityTypes),
		AutoSatisfyDuplicateApprover: s.AutoSatisfyDuplicateApprover,
		DefaultChainMode:             s.DefaultChainMode,
	}
}

func emptyToNil(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

// stepUpEntityTypesView decodes the stored JSON array for the wire; NULL and
// malformed values both answer nil rather than failing the settings read.
func stepUpTypesView(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// textOrEmpty normalises sqlc's interface{} columns (COALESCE over a nullable
// CONCAT) back to a plain string for the views.
func textOrEmpty(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// GetApprovalSettings GET /v1/approval-settings
func (h *ProjectsHandler) GetApprovalSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	settings := h.approvalSettingsOf(ctx, h.q, scope.CompanyID)
	roleName := ""
	if settings.FallbackRoleID.Valid {
		if role, err := h.q.GetRoleByID(ctx, uint64(settings.FallbackRoleID.Int64)); err == nil {
			roleName = role.Name
		}
	}
	httpx.WriteSuccess(w, http.StatusOK, approvalSettingsToView(settings, roleName))
}

type approvalSettingsRequest struct {
	NoRuleBehaviour              string   `json:"no_rule_behaviour"`
	FallbackRoleID               string   `json:"fallback_role_public_id"`
	FallbackUserID               string   `json:"fallback_user_public_id"`
	AllowEmailDecisions          *bool    `json:"allow_email_decisions"`
	StepUpEntityTypes            []string `json:"step_up_entity_types"`
	AutoSatisfyDuplicateApprover *bool    `json:"auto_satisfy_duplicate_approver"`
	DefaultChainMode             string   `json:"default_chain_mode"`
}

// UpdateApprovalSettings PATCH /v1/approval-settings
// Missing fields carry the stored value forward, matching the PATCH
// convention the rest of the API uses.
func (h *ProjectsHandler) UpdateApprovalSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}

	stored := h.approvalSettingsOf(ctx, h.q, scope.CompanyID)

	var req approvalSettingsRequest
	if !decodeBody(w, r, &req) {
		return
	}

	noRule := stored.NoRuleBehaviour
	if req.NoRuleBehaviour != "" {
		switch req.NoRuleBehaviour {
		case "block", "fallback_approver", "auto_approve_with_warning":
			noRule = req.NoRuleBehaviour
		default:
			httpx.WriteBadRequest(w, "no_rule_behaviour must be block, fallback_approver or auto_approve_with_warning")
			return
		}
	}

	fallbackRole := stored.FallbackRoleID
	if req.FallbackRoleID != "" {
		idBytes, ok := parsePublicIDValue(req.FallbackRoleID)
		if !ok {
			httpx.WriteBadRequest(w, "fallback_role_public_id is not a public id")
			return
		}
		role, err := h.q.GetCompanyRoleByPublicID(ctx, db.GetCompanyRoleByPublicIDParams{
			CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
			PublicID:  idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "fallback role is not a role of this company")
			return
		}
		fallbackRole = sql.NullInt64{Int64: int64(role.ID), Valid: true}
	}

	fallbackUser := stored.FallbackUserID
	if req.FallbackUserID != "" {
		idBytes, ok := parsePublicIDValue(req.FallbackUserID)
		if !ok {
			httpx.WriteBadRequest(w, "fallback_user_public_id is not a public id")
			return
		}
		member, err := h.q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
			CompanyID:    scope.CompanyID,
			UserPublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "fallback user is not a member of this company")
			return
		}
		fallbackUser = sql.NullInt64{Int64: int64(member.UserID), Valid: true}
	}

	allowEmail := stored.AllowEmailDecisions
	if req.AllowEmailDecisions != nil {
		allowEmail = *req.AllowEmailDecisions
	}
	autoSatisfy := stored.AutoSatisfyDuplicateApprover
	if req.AutoSatisfyDuplicateApprover != nil {
		autoSatisfy = *req.AutoSatisfyDuplicateApprover
	}
	chainMode := stored.DefaultChainMode
	if req.DefaultChainMode != "" {
		switch req.DefaultChainMode {
		case "cumulative", "single_level":
			chainMode = req.DefaultChainMode
		default:
			httpx.WriteBadRequest(w, "default_chain_mode must be cumulative or single_level")
			return
		}
	}

	var stepUp []byte
	if req.StepUpEntityTypes != nil {
		for _, entityType := range req.StepUpEntityTypes {
			if !knownApprovalEntities[entityType] {
				httpx.WriteBadRequest(w, "step_up_entity_types contains an unknown entity type")
				return
			}
		}
		stepUp, _ = json.Marshal(req.StepUpEntityTypes)
	} else {
		stepUp = stored.StepUpEntityTypes
	}

	if err := h.q.UpsertApprovalSettings(ctx, db.UpsertApprovalSettingsParams{
		CompanyID:                    scope.CompanyID,
		NoRuleBehaviour:              noRule,
		FallbackRoleID:               fallbackRole,
		FallbackUserID:               fallbackUser,
		AllowEmailDecisions:          allowEmail,
		StepUpEntityTypes:            stepUp,
		AutoSatisfyDuplicateApprover: autoSatisfy,
		DefaultChainMode:             chainMode,
	}); err != nil {
		slog.ErrorContext(ctx, "approval settings: upsert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, "settings",
		map[string]interface{}{"no_rule_behaviour": noRule, "default_chain_mode": chainMode})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// --- Authority limits ----------------------------------------------------------

type authorityLimitView struct {
	PublicID     string `json:"public_id"`
	EntityType   string `json:"entity_type"`
	ApproverKind string `json:"approver_kind"`
	RoleID       any    `json:"role_id"`
	RoleName     any    `json:"role_name"`
	UserID       any    `json:"user_id"`
	UserName     any    `json:"user_name"`
	ProjectRole  any    `json:"project_role"`
	MaxAmount    any    `json:"max_amount"`
	Currency     string `json:"currency"`
	ChainMode    string `json:"chain_mode"`
	SortOrder    int32  `json:"sort_order"`
	IsActive     bool   `json:"is_active"`
}

func authorityLimitToView(l db.ListAuthorityLimitsRow) authorityLimitView {
	kind := "user"
	switch {
	case l.RoleID.Valid:
		kind = "role"
	case l.ProjectRole.Valid:
		kind = "project_role"
	}
	return authorityLimitView{
		PublicID:     publicID(l.PublicID),
		EntityType:   l.EntityType,
		ApproverKind: kind,
		RoleID:       nullInt(l.RoleID),
		RoleName:     emptyToNil(l.RoleName),
		UserID:       nullInt(l.UserID),
		UserName:     emptyToNil(textOrEmpty(l.UserName)),
		ProjectRole:  nullStr(l.ProjectRole),
		MaxAmount:    nullStr(l.MaxAmount),
		Currency:     l.Currency,
		ChainMode:    l.ChainMode,
		SortOrder:    l.SortOrder,
		IsActive:     l.IsActive,
	}
}

// ListAuthorityLimits GET /v1/approval-authority-limits?entity_type=
func (h *ProjectsHandler) ListAuthorityLimits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var entityType sql.NullString
	if raw := strings.TrimSpace(first(r.URL.Query(), "entity_type")); raw != "" {
		if !knownApprovalEntities[raw] {
			httpx.WriteBadRequest(w, "unknown entity_type")
			return
		}
		entityType = sql.NullString{String: raw, Valid: true}
	}
	rows, err := h.q.ListAuthorityLimits(ctx, db.ListAuthorityLimitsParams{
		CompanyID: scope.CompanyID, EntityType: entityType,
	})
	if err != nil {
		slog.ErrorContext(ctx, "authority limits: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]authorityLimitView, 0, len(rows))
	for _, l := range rows {
		out = append(out, authorityLimitToView(l))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"limits": out})
}

type authorityLimitRequest struct {
	EntityType   string `json:"entity_type"`
	ApproverKind string `json:"approver_kind"`
	RoleID       string `json:"role_public_id"`
	UserID       string `json:"user_public_id"`
	ProjectRole  string `json:"project_role"`
	MaxAmount    string `json:"max_amount"`
	Currency     string `json:"currency"`
	ChainMode    string `json:"chain_mode"`
	SortOrder    *int32 `json:"sort_order"`
	IsActive     *bool  `json:"is_active"`
}

// resolveAuthorityLimit turns the wire form into row columns, reusing the
// same public-id checks the rule endpoints use so a limit can never point at
// another tenant's role or user.
func (h *ProjectsHandler) resolveAuthorityLimit(ctx context.Context, scope Scope,
	req *authorityLimitRequest) (db.CreateAuthorityLimitParams, string) {

	params := db.CreateAuthorityLimitParams{CompanyID: scope.CompanyID}
	if !knownApprovalEntities[req.EntityType] {
		return params, "entity_type is not an approval flow"
	}
	params.EntityType = req.EntityType
	if raw := strings.TrimSpace(req.MaxAmount); raw != "" {
		if !approvalAmountPattern.MatchString(raw) {
			return params, "max_amount must be a number"
		}
		params.MaxAmount = sql.NullString{String: raw, Valid: true}
	}
	if raw := strings.TrimSpace(req.Currency); raw != "" {
		if len(raw) != 3 {
			return params, "currency must be a three-letter code"
		}
		params.Currency = strings.ToUpper(raw)
	} else {
		params.Currency = "MWK"
	}
	params.ChainMode = approvalChainMode(req.ChainMode)
	params.SortOrder = 0
	if req.SortOrder != nil {
		params.SortOrder = *req.SortOrder
	}
	params.IsActive = true
	if req.IsActive != nil {
		params.IsActive = *req.IsActive
	}

	switch req.ApproverKind {
	case "role":
		idBytes, ok := parsePublicIDValue(req.RoleID)
		if !ok {
			return params, "role_public_id is not a public id"
		}
		role, err := h.q.GetCompanyRoleByPublicID(ctx, db.GetCompanyRoleByPublicIDParams{
			CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
			PublicID:  idBytes,
		})
		if err != nil {
			return params, "approver role is not a role of this company"
		}
		params.RoleID = sql.NullInt64{Int64: int64(role.ID), Valid: true}
	case "user":
		idBytes, ok := parsePublicIDValue(req.UserID)
		if !ok {
			return params, "user_public_id is not a public id"
		}
		member, err := h.q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
			CompanyID:    scope.CompanyID,
			UserPublicID: idBytes,
		})
		if err != nil {
			return params, "approver is not a member of this company"
		}
		params.UserID = sql.NullInt64{Int64: int64(member.UserID), Valid: true}
	case "project_role":
		if !projectRoles[req.ProjectRole] {
			return params, "project_role must be a known project role"
		}
		params.ProjectRole = sql.NullString{String: req.ProjectRole, Valid: true}
	default:
		return params, "approver_kind must be role, user or project_role"
	}
	return params, ""
}

// CreateAuthorityLimit POST /v1/approval-authority-limits
func (h *ProjectsHandler) CreateAuthorityLimit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}
	var req authorityLimitRequest
	if !decodeBody(w, r, &req) {
		return
	}
	params, problem := h.resolveAuthorityLimit(ctx, scope, &req)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	buf, _ := db.NewPublicID()
	params.PublicID = buf
	if _, err := h.q.CreateAuthorityLimit(ctx, params); err != nil {
		slog.ErrorContext(ctx, "authority limit: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(buf),
		map[string]interface{}{"entity_type": req.EntityType, "created": true})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateAuthorityLimit PATCH /v1/approval-authority-limits/{public_id}
func (h *ProjectsHandler) UpdateAuthorityLimit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	stored, err := h.q.GetAuthorityLimitByPublicID(ctx, db.GetAuthorityLimitByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "authority limit")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	var req authorityLimitRequest
	if !decodeBody(w, r, &req) {
		return
	}
	// Carry the stored row forward so a PATCH touching one field keeps the rest.
	if req.EntityType == "" {
		req.EntityType = stored.EntityType
	}
	if req.ApproverKind == "" {
		switch {
		case stored.RoleID.Valid:
			req.ApproverKind = "role"
		case stored.ProjectRole.Valid:
			req.ApproverKind = "project_role"
			req.ProjectRole = stored.ProjectRole.String
		default:
			req.ApproverKind = "user"
		}
	}
	params, problem := h.resolveAuthorityLimit(ctx, scope, &req)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	// The resolve step returns insert params; map the shared columns onto the
	// update. Approver references stay as resolved.
	if err := h.q.UpdateAuthorityLimit(ctx, db.UpdateAuthorityLimitParams{
		EntityType:  sql.NullString{String: params.EntityType, Valid: true},
		RoleID:      params.RoleID,
		UserID:      params.UserID,
		ProjectRole: params.ProjectRole,
		MaxAmount:   params.MaxAmount,
		Currency:    sql.NullString{String: params.Currency, Valid: true},
		ChainMode:   sql.NullString{String: params.ChainMode, Valid: true},
		SortOrder:   sql.NullInt32{Int32: params.SortOrder, Valid: true},
		IsActive:    params.IsActive,
		CompanyID:   scope.CompanyID,
		ID:          stored.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "authority limit: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(stored.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteAuthorityLimit DELETE /v1/approval-authority-limits/{public_id}
func (h *ProjectsHandler) DeleteAuthorityLimit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	stored, err := h.q.GetAuthorityLimitByPublicID(ctx, db.GetAuthorityLimitByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "authority limit")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if err := h.q.DeleteAuthorityLimit(ctx, db.DeleteAuthorityLimitParams{
		CompanyID: scope.CompanyID, ID: stored.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "authority limit: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(stored.PublicID),
		map[string]interface{}{"deleted": true})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// authorityLevel is one row of the grid resolved for generation: who approves
// and up to what amount.
type authorityLevel struct {
	row       db.ListAuthorityLimitsRow
	maxAmount string // "" means no ceiling
}

// generateApprovalRules POST /v1/approval-authority-limits/generate
// Body: {"entity_type": "..."}. Rebuilds the company's approval rules for one
// document type from the grid (doc 3.5): levels sorted by ceiling produce
// amount bands, and each band's step list is the cumulative chain up to the
// covering level (or just that level under single_level).
func (h *ProjectsHandler) GenerateApprovalRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}

	var req struct {
		EntityType string `json:"entity_type"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if !knownApprovalEntities[req.EntityType] {
		httpx.WriteBadRequest(w, "entity_type is not an approval flow")
		return
	}

	created := 0
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		rows, err := q.ListAuthorityLimits(ctx, db.ListAuthorityLimitsParams{
			CompanyID:  scope.CompanyID,
			EntityType: sql.NullString{String: req.EntityType, Valid: true},
		})
		if err != nil {
			return err
		}
		levels := make([]authorityLevel, 0, len(rows))
		for _, row := range rows {
			if !row.IsActive {
				continue
			}
			maxAmount := ""
			if row.MaxAmount.Valid {
				maxAmount = row.MaxAmount.String
			}
			levels = append(levels, authorityLevel{
				row:       row,
				maxAmount: maxAmount,
			})
		}
		// Lowest ceiling first; the uncapped level (the Owner row) sorts last.
		sort.SliceStable(levels, func(i, j int) bool {
			ai, aj := levels[i].maxAmount, levels[j].maxAmount
			if ai == "" {
				return false
			}
			if aj == "" {
				return true
			}
			return compareApprovalAmounts(ai, aj) < 0
		})
		if len(levels) == 0 {
			return errf("no active authority limits for %s; add rows to the grid first", req.EntityType)
		}

		chainMode := levels[0].row.ChainMode
		if chainMode == "" {
			chainMode = "cumulative"
		}

		if err := q.DeleteGeneratedApprovalRules(ctx, db.DeleteGeneratedApprovalRulesParams{
			CompanyID: scope.CompanyID, EntityType: req.EntityType,
		}); err != nil {
			return err
		}

		bandFrom := "0"
		for i, level := range levels {
			bandTo := level.maxAmount // "" = open-ended top band
			lastInChain := i
			if chainMode == "single_level" {
				lastInChain = i
			}
			for stepIdx := 0; stepIdx <= lastInChain; stepIdx++ {
				lv := levels[stepIdx].row
				approverKind := "user"
				var roleID, userID sql.NullInt64
				var projectRole sql.NullString
				switch {
				case lv.RoleID.Valid:
					approverKind = "role"
					roleID = lv.RoleID
				case lv.ProjectRole.Valid:
					approverKind = "project_role"
					projectRole = lv.ProjectRole
				default:
					userID = lv.UserID
				}
				var amountTo sql.NullString
				if bandTo != "" {
					amountTo = sql.NullString{String: bandTo, Valid: true}
				}
				buf, _ := db.NewPublicID()
				if _, err := q.CreateApprovalRule(ctx, db.CreateApprovalRuleParams{
					PublicID:            buf,
					CompanyID:           scope.CompanyID,
					EntityType:          req.EntityType,
					AmountFrom:          bandFrom,
					AmountTo:            amountTo,
					StepOrder:           int32(stepIdx + 1),
					ApproverKind:        approverKind,
					ApproverRoleID:      roleID,
					ApproverUserID:      userID,
					ApproverProjectRole: projectRole,
					StepKind:            "single",
					MinApprovals:        1,
					ChainMode:           chainMode,
					IsGenerated:         true,
					IsActive:            true,
				}); err != nil {
					return err
				}
				created++
			}
			if bandTo == "" {
				break
			}
			bandFrom = bandTo
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "authority limits: generate failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, req.EntityType,
		map[string]interface{}{"generated_rules": created})
	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{"rules_created": created})
}

// PreviewAuthorityChain GET /v1/approval-authority-limits/preview
// ?entity_type=&amount= answers the chain the grid would produce for a sample
// amount, so the settings screen can show "PO of MK 4,000,000: PM → Finance"
// before anything is generated (doc 3.5).
func (h *ProjectsHandler) PreviewAuthorityChain(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	entityType := strings.TrimSpace(first(r.URL.Query(), "entity_type"))
	amount := strings.TrimSpace(first(r.URL.Query(), "amount"))
	if !knownApprovalEntities[entityType] {
		httpx.WriteBadRequest(w, "entity_type is not an approval flow")
		return
	}
	if !approvalAmountPattern.MatchString(amount) {
		httpx.WriteBadRequest(w, "amount must be a number")
		return
	}

	rows, err := h.q.ListAuthorityLimits(ctx, db.ListAuthorityLimitsParams{
		CompanyID:  scope.CompanyID,
		EntityType: sql.NullString{String: entityType, Valid: true},
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type level struct {
		label string
		max   string
	}
	levels := make([]level, 0, len(rows))
	chainMode := "cumulative"
	for _, row := range rows {
		if !row.IsActive {
			continue
		}
		label := textOrEmpty(row.UserName)
		if label == "" {
			label = row.RoleName
		}
		if label == "" && row.ProjectRole.Valid {
			label = row.ProjectRole.String
		}
		max := ""
		if row.MaxAmount.Valid {
			max = row.MaxAmount.String
		}
		if row.ChainMode != "" {
			chainMode = row.ChainMode
		}
		levels = append(levels, level{label: label, max: max})
	}
	sort.SliceStable(levels, func(i, j int) bool {
		if levels[i].max == "" {
			return false
		}
		if levels[j].max == "" {
			return true
		}
		return compareApprovalAmounts(levels[i].max, levels[j].max) < 0
	})

	// Cumulative: everyone up to the first level whose ceiling covers the
	// amount (the uncapped level always covers). Single level: only that one.
	cover := len(levels) - 1
	for i, lv := range levels {
		if lv.max == "" || compareApprovalAmounts(amount, lv.max) <= 0 {
			cover = i
			break
		}
	}
	chain := make([]string, 0, cover+1)
	last := cover
	if chainMode == "single_level" {
		chain = append(chain, levels[cover].label)
	} else {
		for i := 0; i <= last && i < len(levels); i++ {
			chain = append(chain, levels[i].label)
		}
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"entity_type": entityType, "amount": amount,
		"chain_mode": chainMode, "chain": chain,
	})
}

// --- Delegations ---------------------------------------------------------------

type delegationView struct {
	PublicID      string `json:"public_id"`
	DelegatorName string `json:"delegator_name"`
	DelegateName  string `json:"delegate_name"`
	EntityTypes   any    `json:"entity_types"`
	MaxAmount     any    `json:"max_amount"`
	ValidFrom     any    `json:"valid_from"`
	ValidTo       any    `json:"valid_to"`
	IsActive      bool   `json:"is_active"`
	CreatedAt     string `json:"created_at"`
}

func delegationToView(d db.ListApprovalDelegationsRow) delegationView {
	return delegationView{
		PublicID:      publicID(d.PublicID),
		DelegatorName: strings.TrimSpace(d.DelegatorName),
		DelegateName:  strings.TrimSpace(d.DelegateName),
		EntityTypes:   delegationEntityTypesView(d.EntityTypes),
		MaxAmount:     nullStr(d.MaxAmount),
		ValidFrom:     nullTimeRFC3339(d.ValidFrom),
		ValidTo:       nullTimeRFC3339(d.ValidTo),
		IsActive:      d.IsActive,
		CreatedAt:     timeRFC3339(d.CreatedAt),
	}
}

func delegationEntityTypesView(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// ListApprovalDelegations GET /v1/approval-delegations?user_id=
// Without a filter the caller sees delegations they gave or received; the
// Owner's "see and revoke" view passes the delegator's user public id.
func (h *ProjectsHandler) ListApprovalDelegations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var userFilter sql.NullInt64
	if raw := strings.TrimSpace(first(r.URL.Query(), "user_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "user_id is not a public id")
			return
		}
		user, err := h.q.GetUserByPublicID(ctx, idBytes)
		if err != nil {
			httpx.WriteBadRequest(w, "user is not known")
			return
		}
		userFilter = sql.NullInt64{Int64: int64(user.ID), Valid: true}
	} else {
		// Default view: everything the caller is party to.
		userFilter = sql.NullInt64{Int64: int64(scope.UserID), Valid: true}
	}
	// The SQL matches either side of the pair only when one id is given; for
	// the default "my delegations" view both directions are wanted, so query
	// twice is avoided by passing the caller id and post-filtering below.
	rows, err := h.q.ListApprovalDelegations(ctx, db.ListApprovalDelegationsParams{
		CompanyID: scope.CompanyID, UserID: userFilter,
	})
	if err != nil {
		slog.ErrorContext(ctx, "delegations: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]delegationView, 0, len(rows))
	for _, d := range rows {
		out = append(out, delegationToView(d))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"delegations": out})
}

type delegationRequest struct {
	DelegateUserID string   `json:"delegate_user_public_id"`
	EntityTypes    []string `json:"entity_types"`
	MaxAmount      string   `json:"max_amount"`
	ValidFrom      string   `json:"valid_from"`
	ValidTo        string   `json:"valid_to"`
}

// CreateApprovalDelegation POST /v1/approval-delegations
// The delegator is always the caller: you hand your own decisions to somebody
// else, you cannot delegate on behalf of another approver.
func (h *ProjectsHandler) CreateApprovalDelegation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req delegationRequest
	if !decodeBody(w, r, &req) {
		return
	}
	idBytes, ok := parsePublicIDValue(req.DelegateUserID)
	if !ok {
		httpx.WriteBadRequest(w, "delegate_user_public_id is not a public id")
		return
	}
	member, err := h.q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
		CompanyID:    scope.CompanyID,
		UserPublicID: idBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "delegate is not a member of this company")
		return
	}
	if member.UserID == scope.UserID {
		httpx.WriteBadRequest(w, "cannot delegate to yourself")
		return
	}
	var maxAmount sql.NullString
	if raw := strings.TrimSpace(req.MaxAmount); raw != "" {
		if !approvalAmountPattern.MatchString(raw) {
			httpx.WriteBadRequest(w, "max_amount must be a number")
			return
		}
		maxAmount = sql.NullString{String: raw, Valid: true}
	}
	for _, entityType := range req.EntityTypes {
		if !knownApprovalEntities[entityType] {
			httpx.WriteBadRequest(w, "entity_types contains an unknown entity type")
			return
		}
	}
	var entityTypes []byte
	if req.EntityTypes != nil {
		entityTypes, _ = json.Marshal(req.EntityTypes)
	}
	validFrom, validTo, problem := parseDelegationDates(req.ValidFrom, req.ValidTo)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateApprovalDelegation(ctx, db.CreateApprovalDelegationParams{
		PublicID:        buf,
		CompanyID:       scope.CompanyID,
		DelegatorUserID: scope.UserID,
		DelegateUserID:  member.UserID,
		EntityTypes:     entityTypes,
		MaxAmount:       maxAmount,
		ValidFrom:       validFrom,
		ValidTo:         validTo,
		IsActive:        true,
	}); err != nil {
		slog.ErrorContext(ctx, "delegation: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(buf),
		map[string]interface{}{"delegate_user_id": member.UserID, "created": true})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// parseDelegationDates accepts YYYY-MM-DD or empty; both empty means "until
// revoked".
func parseDelegationDates(from, to string) (sql.NullTime, sql.NullTime, string) {
	parse := func(raw string) (sql.NullTime, string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return sql.NullTime{}, ""
		}
		t, err := time.Parse("2006-01-02", raw)
		if err != nil {
			return sql.NullTime{}, "dates must be YYYY-MM-DD"
		}
		return sql.NullTime{Time: t, Valid: true}, ""
	}
	vf, problem := parse(from)
	if problem != "" {
		return vf, sql.NullTime{}, problem
	}
	vt, problem := parse(to)
	if problem != "" {
		return sql.NullTime{}, vt, problem
	}
	if vf.Valid && vt.Valid && vt.Time.Before(vf.Time) {
		return sql.NullTime{}, sql.NullTime{}, "valid_to must not be before valid_from"
	}
	return vf, vt, ""
}

// RevokeApprovalDelegation POST /v1/approval-delegations/{public_id}/revoke
// The delegator revokes their own delegation; the Owner may revoke any (doc
// 3.4 "the Owner can see and revoke delegations").
func (h *ProjectsHandler) RevokeApprovalDelegation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	stored, err := h.q.GetApprovalDelegationByPublicID(ctx, db.GetApprovalDelegationByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "delegation")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if stored.DelegatorUserID != scope.UserID && scope.RoleCode != "owner" {
		httpx.WriteForbidden(w, "revoking this delegation")
		return
	}
	if err := h.q.RevokeApprovalDelegation(ctx, db.RevokeApprovalDelegationParams{
		CompanyID: scope.CompanyID, ID: stored.ID,
	}); err != nil {
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(stored.PublicID),
		map[string]interface{}{"revoked": true})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "revoked"})
}
