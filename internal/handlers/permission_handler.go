package handlers

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// PermissionHandler exposes the read-only permission catalogue. Tenants never
// create permissions; a later phase's migration adds them (doc 7.2).
type PermissionHandler struct {
	store
}

// NewPermissionHandler wires the permission handler to its dependencies.
func NewPermissionHandler(s store) *PermissionHandler {
	return &PermissionHandler{store: s}
}

// PermissionView is one catalogue entry. The numeric id is not exposed; the code
// is the external key used by every role endpoint.
type PermissionView struct {
	Code        string `json:"code"`
	Module      string `json:"module"`
	Description any    `json:"description"`
}

// ModuleView summarises one module for the "grouped by module" view the desktop
// app renders (doc 8).
type ModuleView struct {
	Module          string           `json:"module"`
	PermissionCount int64            `json:"permission_count"`
	Permissions     []PermissionView `json:"permissions"`
}

// ListPermissions GET /v1/permissions?module=&limit=&offset=
//
// Pagination applies to the flat list. The grouped view is derived from the
// same page, so "limit, offset, total" always describe what the client got.
func (h *PermissionHandler) ListPermissions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if _, ok := h.resolveScope(w, r); !ok {
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	module := strings.TrimSpace(r.URL.Query().Get("module"))
	filter := toNullString(module)

	rows, err := h.q.ListAllPermissions(ctx, db.ListAllPermissionsParams{
		Module: filter,
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list permissions: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountPermissions(ctx, db.CountPermissionsParams{Module: filter})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	permissions := make([]PermissionView, 0, len(rows))
	grouped := make(map[string][]PermissionView)
	groupNames := make([]string, 0)
	for _, row := range rows {
		view := PermissionView{
			Code:        row.Code,
			Module:      row.Module,
			Description: nullStr(row.Description),
		}
		permissions = append(permissions, view)
		if _, seen := grouped[row.Module]; !seen {
			groupNames = append(groupNames, row.Module)
		}
		grouped[row.Module] = append(grouped[row.Module], view)
	}

	modules := make([]ModuleView, 0, len(groupNames))
	for _, name := range groupNames {
		modules = append(modules, ModuleView{
			Module:          name,
			PermissionCount: int64(len(grouped[name])),
			Permissions:     grouped[name],
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{
		"permissions": permissions,
		"modules":     modules,
	}, httpx.NewPagination(page.Limit, page.Offset, total))
}

// ListModules GET /v1/permissions/modules is the unpaginated sidebar data.
func (h *PermissionHandler) ListModules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if _, ok := h.resolveScope(w, r); !ok {
		return
	}

	rows, err := h.q.ListPermissionModules(ctx)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	modules := make([]ModuleView, 0, len(rows))
	for _, row := range rows {
		modules = append(modules, ModuleView{
			Module:          row.Module,
			PermissionCount: row.PermissionCount,
			Permissions:     []PermissionView{},
		})
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{"modules": modules})
}
