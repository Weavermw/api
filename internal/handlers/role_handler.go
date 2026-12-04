package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/konzani/buildflow/internal/audit"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// RoleHandler serves the role catalogue and the company's custom roles.
//
// Every company owns a clone of each system role (company registration does
// that inside one transaction). The clones carry is_system = 1, so rule 3 of
// doc 7.6 - "system roles are immutable" - holds inside the tenant as well.
type RoleHandler struct {
	store
}

// NewRoleHandler wires the role handler to its dependencies.
func NewRoleHandler(s store) *RoleHandler {
	return &RoleHandler{store: s}
}

// RoleView is one role as the API exposes it.
type RoleView struct {
	PublicID        string   `json:"public_id"`
	Code            string   `json:"code"`
	Name            string   `json:"name"`
	Description     any      `json:"description"`
	IsSystem        bool     `json:"is_system"`
	Permissions     []string `json:"permissions"`
	PermissionCount int64    `json:"permission_count"`
	MemberCount     int64    `json:"member_count"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

// SystemRoleView is a catalogue entry from the global role templates.
type SystemRoleView struct {
	PublicID        string `json:"public_id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	Description     any    `json:"description"`
	PermissionCount int64  `json:"permission_count"`
}

// ListRoles returns the company's assignable roles. GET /v1/roles
func (h *RoleHandler) ListRoles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	search := nilIfEmpty(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("search"))))

	rows, err := h.q.ListCompanyRoles(ctx, db.ListCompanyRolesParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		Search:    search,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list roles: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountCompanyRoles(ctx, db.CountCompanyRolesParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		Search:    search,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list roles: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	roles := make([]RoleView, 0, len(rows))
	for _, row := range rows {
		roles = append(roles, RoleView{
			PublicID:        publicID(row.PublicID),
			Code:            row.Code,
			Name:            row.Name,
			Description:     nullStr(row.Description),
			IsSystem:        row.IsSystem,
			Permissions:     h.rolePermissionCodes(ctx, scope, row.PublicID),
			PermissionCount: row.PermissionCount,
			MemberCount:     row.MemberCount,
			CreatedAt:       timeRFC3339(row.CreatedAt),
			UpdatedAt:       timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"roles": roles},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// rolePermissionCodes reads the grants for a listed role. The role belongs to
// the caller's company by construction, because the list was company-scoped.
func (h *RoleHandler) rolePermissionCodes(ctx context.Context, scope Scope, rolePublicID []byte) []string {
	role, err := h.q.GetCompanyRole(ctx, db.GetCompanyRoleParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		PublicID:  rolePublicID,
	})
	if err != nil {
		return []string{}
	}

	codes, err := h.q.ListRolePermissionCodes(ctx, role.ID)
	if err != nil {
		return []string{}
	}
	sort.Strings(codes)
	return codes
}

// ListSystemRoles returns the global catalogue companies clone from.
// GET /v1/system-roles
func (h *RoleHandler) ListSystemRoles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if _, ok := h.resolveScope(w, r); !ok {
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	rows, err := h.q.ListSystemRoles(ctx, db.ListSystemRolesParams{
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list system roles: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountSystemRoles(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list system roles: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	roles := make([]SystemRoleView, 0, len(rows))
	for _, row := range rows {
		roles = append(roles, SystemRoleView{
			PublicID:        publicID(row.PublicID),
			Code:            row.Code,
			Name:            row.Name,
			Description:     nullStr(row.Description),
			PermissionCount: row.PermissionCount,
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"system_roles": roles},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetRole returns one company role with its permissions and member count.
// GET /v1/roles/{public_id}
func (h *RoleHandler) GetRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	role, ok := h.loadRole(w, ctx, scope, r.PathValue("public_id"))
	if !ok {
		return
	}

	permissions, err := h.q.ListRolePermissionCodes(ctx, role.ID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	sort.Strings(permissions)

	members, err := h.q.CountActiveMembersInRole(ctx, db.CountActiveMembersInRoleParams{
		CompanyID: scope.CompanyID,
		RoleID:    role.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, RoleView{
		PublicID:        publicID(role.PublicID),
		Code:            role.Code,
		Name:            role.Name,
		Description:     nullStr(role.Description),
		IsSystem:        role.IsSystem,
		Permissions:     permissions,
		PermissionCount: int64(len(permissions)),
		MemberCount:     members,
		CreatedAt:       timeRFC3339(role.CreatedAt),
		UpdatedAt:       timeRFC3339(role.UpdatedAt),
	})
}

// CreateRoleRequest describes a new custom role.
type CreateRoleRequest struct {
	Code          string   `json:"code"`
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Permissions   []string `json:"permissions,omitempty"`
	BasedOnRoleID string   `json:"based_on_role_id,omitempty"`
}

// CreateRole POST /v1/roles. A brand new role is only ever as powerful as the
// person creating it (doc 7.6 rule 1).
func (h *RoleHandler) CreateRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreateRoleRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code := strings.ToLower(strings.TrimSpace(req.Code))
	name := strings.TrimSpace(req.Name)
	if code == "" || name == "" {
		httpx.WriteBadRequest(w, "code and name are required")
		return
	}
	if !roleCodePattern.MatchString(code) {
		httpx.WriteBadRequest(w, "code may contain only lowercase letters, digits and underscores")
		return
	}

	permissions := normalizeCodes(req.Permissions)

	basedOn, ok := h.resolveSourceRole(w, ctx, scope, req.BasedOnRoleID)
	if !ok {
		return
	}
	if basedOn.Valid && len(permissions) > 0 {
		httpx.WriteBadRequest(w, "choose either a role to copy or an explicit permission list")
		return
	}
	if basedOn.Valid {
		if permissions, ok = h.sourceRoleCodes(w, ctx, basedOn.Int64); !ok {
			return
		}
	}

	if err := h.checkNoEscalation(ctx, scope, permissions); err != nil {
		httpx.WriteError(w, http.StatusForbidden, err.Error())
		return
	}

	if err := h.requireFreeRoleCode(ctx, scope, code); err != nil {
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	}

	granted, err := h.q.ListPermissionsByCodes(ctx, permissions)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if len(granted) != len(permissions) {
		httpx.WriteBadRequest(w, "unknown permission code in list")
		return
	}

	rolePublicID, roleIDStr := db.NewPublicID()
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateRole(ctx, db.CreateRoleParams{
			PublicID:      rolePublicID,
			CompanyID:     nullCompanyID(scope.CompanyID),
			BasedOnRoleID: basedOn,
			Code:          code,
			Name:          name,
			Description:   nullIfBlank(strings.TrimSpace(req.Description)),
			IsSystem:      false,
		})
		if err != nil {
			return err
		}
		roleID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		for _, permission := range granted {
			if err := q.InsertRolePermission(ctx, db.InsertRolePermissionParams{
				RoleID:       uint64(roleID),
				PermissionID: permission.ID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "create role: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionRoleCreate, "role", roleIDStr, map[string]interface{}{
		"code":        code,
		"permissions": permissions,
	})

	httpx.WriteSuccess(w, http.StatusCreated, map[string]interface{}{
		"public_id":   roleIDStr,
		"code":        code,
		"name":        name,
		"is_system":   false,
		"permissions": permissions,
	})
}

// UpdateRoleRequest renames a custom role.
type UpdateRoleRequest struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// UpdateRole PATCH /v1/roles/{public_id}. System roles are immutable (doc 7.6
// rule 3); the UI must duplicate them instead.
func (h *RoleHandler) UpdateRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	role, ok := h.loadRole(w, ctx, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if role.IsSystem {
		httpx.WriteError(w, http.StatusConflict, "system roles cannot be edited. Duplicate the role to make a custom one")
		return
	}

	var req UpdateRoleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Name == "" && req.Description == "" {
		httpx.WriteBadRequest(w, "nothing to update")
		return
	}

	if err := h.q.UpdateRole(ctx, db.UpdateRoleParams{
		Name:        nullIfBlank(strings.TrimSpace(req.Name)),
		Description: nullIfBlank(strings.TrimSpace(req.Description)),
		CompanyID:   nullCompanyID(scope.CompanyID),
		ID:          role.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update role: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionRoleUpdate, "role", publicID(role.PublicID), map[string]interface{}{
		"name": strings.TrimSpace(req.Name),
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "role updated"})
}

// DeleteRole DELETE /v1/roles/{public_id} refuses while members still hold the
// role (doc 7.6 rule 4).
func (h *RoleHandler) DeleteRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	role, ok := h.loadRole(w, ctx, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if role.IsSystem || role.Code == "owner" {
		httpx.WriteError(w, http.StatusConflict, "this role is part of the system catalogue and cannot be deleted")
		return
	}

	members, err := h.q.CountActiveMembersInRole(ctx, db.CountActiveMembersInRoleParams{
		CompanyID: scope.CompanyID,
		RoleID:    role.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if members > 0 {
		httpx.WriteError(w, http.StatusConflict, "members still hold this role; reassign them first")
		return
	}

	if err := h.q.DeleteRole(ctx, db.DeleteRoleParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		ID:        role.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "delete role: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// The role is gone, so nothing may still claim it grants anything.
	h.rbac.InvalidateCompany(scope.CompanyPublicID)

	h.auditOf(r, scope, audit.ActionRoleDelete, "role", publicID(role.PublicID), map[string]interface{}{"code": role.Code})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "role deleted"})
}

// ReplacePermissionsRequest is the new complete permission list.
type ReplacePermissionsRequest struct {
	Permissions []string `json:"permissions"`
}

// ReplacePermissions PUT /v1/roles/{public_id}/permissions. Replacing rather
// than patching keeps the audit row unambiguous: the role's power before and
// after is fully recorded.
func (h *RoleHandler) ReplacePermissions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	role, ok := h.loadRole(w, ctx, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	// The owner role's own grants are locked: stripping them would lock the
	// company out of role management entirely.
	if role.Code == "owner" {
		httpx.WriteError(w, http.StatusConflict, "the owner role's permissions cannot be changed")
		return
	}
	// Owners may retune any role, including system clones; everyone else can
	// only touch custom roles.
	if role.IsSystem && !scope.isOwnerRole() && !scope.IsPlatformAdmin {
		httpx.WriteError(w, http.StatusConflict, "system roles cannot be edited. Duplicate the role to make a custom one")
		return
	}

	var req ReplacePermissionsRequest
	if !decodeBody(w, r, &req) {
		return
	}

	permissions := normalizeCodes(req.Permissions)
	if err := h.checkNoEscalation(ctx, scope, permissions); err != nil {
		httpx.WriteError(w, http.StatusForbidden, err.Error())
		return
	}

	granted, err := h.q.ListPermissionsByCodes(ctx, permissions)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if len(granted) != len(permissions) {
		httpx.WriteBadRequest(w, "unknown permission code in list")
		return
	}

	before, err := h.q.ListRolePermissionCodes(ctx, role.ID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.DeleteRolePermissions(ctx, role.ID); err != nil {
			return err
		}
		for _, permission := range granted {
			if err := q.InsertRolePermission(ctx, db.InsertRolePermissionParams{
				RoleID:       role.ID,
				PermissionID: permission.ID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "replace permissions: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// Everyone holding this role just changed power, so no cached permission set
	// may survive. Company-wide invalidation is the safe option (doc 7.7).
	h.rbac.InvalidateCompany(scope.CompanyPublicID)

	h.auditOf(r, scope, "role.permissions_updated", "role", publicID(role.PublicID), map[string]interface{}{
		"before": before,
		"after":  permissions,
	})

	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"public_id":   publicID(role.PublicID),
		"permissions": permissions,
	})
}

// DuplicateRoleRequest names the copy.
type DuplicateRoleRequest struct {
	Code        string `json:"code"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// DuplicateRole POST /v1/roles/{public_id}/duplicate clones a system or custom
// role into a custom one - the sanctioned way to "edit" a system role.
func (h *RoleHandler) DuplicateRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	source, ok := h.loadRole(w, ctx, scope, r.PathValue("public_id"))
	if !ok {
		return
	}

	var req DuplicateRoleRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code := strings.ToLower(strings.TrimSpace(req.Code))
	if code == "" {
		httpx.WriteBadRequest(w, "code is required")
		return
	}
	if !roleCodePattern.MatchString(code) {
		httpx.WriteBadRequest(w, "code may contain only lowercase letters, digits and underscores")
		return
	}

	permissions, err := h.q.ListRolePermissionCodes(ctx, source.ID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	permissions = normalizeCodes(permissions)
	if err := h.checkNoEscalation(ctx, scope, permissions); err != nil {
		httpx.WriteError(w, http.StatusForbidden, err.Error())
		return
	}

	if err := h.requireFreeRoleCode(ctx, scope, code); err != nil {
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = source.Name + " (copy)"
	}

	description := strings.TrimSpace(req.Description)
	if description == "" {
		description = source.Description.String
	}

	rolePublicID, roleIDStr := db.NewPublicID()
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateRole(ctx, db.CreateRoleParams{
			PublicID:      rolePublicID,
			CompanyID:     nullCompanyID(scope.CompanyID),
			BasedOnRoleID: sql.NullInt64{Int64: int64(source.ID), Valid: true},
			Code:          code,
			Name:          name,
			Description:   nullIfBlank(description),
			IsSystem:      false,
		})
		if err != nil {
			return err
		}
		targetID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		return q.CopyRolePermissions(ctx, db.CopyRolePermissionsParams{
			TargetRoleID: uint64(targetID),
			SourceRoleID: source.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "duplicate role: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionRoleCreate, "role", roleIDStr, map[string]interface{}{
		"code":            code,
		"duplicated_from": publicID(source.PublicID),
		"permissions":     permissions,
	})

	httpx.WriteSuccess(w, http.StatusCreated, map[string]interface{}{
		"public_id":   roleIDStr,
		"code":        code,
		"name":        name,
		"is_system":   false,
		"permissions": permissions,
	})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// roleCodePattern is deliberately strict: codes end up in audit rows and
// permission checks, so nothing that needs quoting is allowed.
var roleCodePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,49}$`)

// loadRole resolves a public_id inside the caller's company only. A role from
// another tenant is a 404, never a 403, so the API cannot be used to probe for
// other companies (doc 9, tenant isolation).
func (h *RoleHandler) loadRole(w http.ResponseWriter, ctx context.Context, scope Scope, raw string) (db.Role, bool) {
	publicIDBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.Role{}, false
	}

	role, err := h.q.GetCompanyRole(ctx, db.GetCompanyRoleParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		PublicID:  publicIDBytes,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "role")
		return db.Role{}, false
	}
	if err != nil {
		slog.ErrorContext(ctx, "load role: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return db.Role{}, false
	}
	return role, true
}

// resolveSourceRole validates the optional "copy these permissions from"
// reference when creating a role.
func (h *RoleHandler) resolveSourceRole(w http.ResponseWriter, ctx context.Context, scope Scope, raw string) (sql.NullInt64, bool) {
	if raw == "" {
		return sql.NullInt64{}, true
	}

	publicIDBytes, ok := parsePublicID(w, raw)
	if !ok {
		return sql.NullInt64{}, false
	}

	role, err := h.q.GetCompanyRole(ctx, db.GetCompanyRoleParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		PublicID:  publicIDBytes,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "role")
		return sql.NullInt64{}, false
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return sql.NullInt64{}, false
	}

	return sql.NullInt64{Int64: int64(role.ID), Valid: true}, true
}

// sourceRoleCodes reads the permission list of the role being copied.
func (h *RoleHandler) sourceRoleCodes(w http.ResponseWriter, ctx context.Context, roleID int64) ([]string, bool) {
	codes, err := h.q.ListRolePermissionCodes(ctx, uint64(roleID))
	if err != nil {
		httpx.WriteInternalError(w)
		return nil, false
	}
	return normalizeCodes(codes), true
}

// checkNoEscalation prevents ordinary members from granting permissions they
// do not hold. Owners and platform admins can grant any permission in the
// tenant's catalogue.
func (h *RoleHandler) checkNoEscalation(ctx context.Context, scope Scope, codes []string) error {
	if len(codes) == 0 {
		return nil
	}
	if scope.IsPlatformAdmin || scope.RoleCode == "owner" {
		return nil
	}

	granted, err := h.rbac.Permissions(ctx, scope.UserPublicID, scope.CompanyPublicID)
	if err != nil {
		return err
	}

	for _, code := range codes {
		if !granted.Has(code) {
			return errors.New("you cannot grant " + code + " because you do not hold it")
		}
	}
	return nil
}

// requireFreeRoleCode keeps role codes unique inside a company, which the
// (company_id, code) unique index also enforces.
func (h *RoleHandler) requireFreeRoleCode(ctx context.Context, scope Scope, code string) error {
	_, err := h.q.GetCompanyRoleByCode(ctx, db.GetCompanyRoleByCodeParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		Code:      code,
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil
	case err != nil:
		return err
	default:
		return errors.New("a role with that code already exists in this company")
	}
}

// normalizeCodes de-duplicates and drops blanks, so the length comparison
// against ListPermissionsByCodes is a real "unknown code" check.
func normalizeCodes(codes []string) []string {
	seen := make(map[string]struct{}, len(codes))
	unique := make([]string, 0, len(codes))
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if _, duplicate := seen[code]; duplicate {
			continue
		}
		seen[code] = struct{}{}
		unique = append(unique, code)
	}
	sort.Strings(unique)
	return unique
}

// nullCompanyID exists because the generated role queries take a nullable
// company_id - the same table holds the global catalogue.
func nullCompanyID(companyID uint64) sql.NullInt64 {
	return sql.NullInt64{Int64: int64(companyID), Valid: true}
}
