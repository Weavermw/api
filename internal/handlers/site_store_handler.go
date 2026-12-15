package handlers

import (
	"database/sql"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Site store: a per-site stock ledger. The clerk records stock-in (deliveries
// into the site store) and stock-out (issues to gangs/work fronts); balances
// are derived from the ledger, never stored.
//
// Reads need sites.view; stock movements use sites.store.manage.

func (h *ProjectsHandler) siteStoreRecorder(w http.ResponseWriter, r *http.Request) bool {
	if h.callerHas(r.Context(), rbac.SitesStoreManage) {
		return true
	}
	httpx.WriteForbidden(w, rbac.SitesStoreManage)
	return false
}

func sqlDecimal(v any) string {
	switch t := v.(type) {
	case nil:
		return "0"
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

func sqlDateString(v any) string {
	if t, ok := v.(time.Time); ok {
		return t.Format("2006-01-02")
	}
	return sqlDecimal(v)
}

// CreateSiteStoreMovement POST /v1/projects/{pid}/site-store/movements
// {"site_public_id","direction":"in"|"out","item","quantity","unit"?,"note"?,"movement_date"?}
func (h *ProjectsHandler) CreateSiteStoreMovement(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok || !h.siteStoreRecorder(w, r) {
		return
	}
	var body struct {
		SitePublicID       string  `json:"site_public_id"`
		Direction          string  `json:"direction"`
		Item               string  `json:"item"`
		CatalogItemPublicID string `json:"catalog_item_public_id"`
		Quantity           float64 `json:"quantity"`
		Unit               string  `json:"unit"`
		Note               string  `json:"note"`
		MovementDate       string  `json:"movement_date"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	body.Direction = strings.ToLower(strings.TrimSpace(body.Direction))
	if body.Direction != "in" && body.Direction != "out" {
		httpx.WriteBadRequest(w, "direction must be 'in' or 'out'")
		return
	}
	body.Item = strings.TrimSpace(body.Item)
	var catalogItemID sql.NullInt64
	if raw := strings.TrimSpace(body.CatalogItemPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "catalog item is not known")
			return
		}
		catalogItemID = sql.NullInt64{Int64: int64(item.ID), Valid: true}
		if body.Item == "" {
			body.Item = item.Name
		}
	}
	if body.Item == "" {
		httpx.WriteBadRequest(w, "item is required")
		return
	}
	if body.Quantity <= 0 {
		httpx.WriteBadRequest(w, "quantity must be greater than zero")
		return
	}
	movementDate := time.Now()
	if d := strings.TrimSpace(body.MovementDate); d != "" {
		parsed, err := time.ParseInLocation("2006-01-02", d, time.UTC)
		if err != nil {
			httpx.WriteBadRequest(w, "movement_date must be YYYY-MM-DD")
			return
		}
		movementDate = parsed
	}
	site, ok := h.loadAttendanceSite(ctx, w, scope, project, body.SitePublicID)
	if !ok || !h.requireSiteScope(ctx, w, scope, project, site.ID) {
		return
	}

	buf, _ := db.NewPublicID()
	result, err := h.q.CreateSiteStoreMovement(ctx, db.CreateSiteStoreMovementParams{
		PublicID: buf, CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: site.ID,
		MovementDate: movementDate, Direction: body.Direction, Item: body.Item,
		CatalogItemID:      catalogItemID,
		Quantity:           sqlDecimalString(body.Quantity),
		Unit:             sql.NullString{String: strings.TrimSpace(body.Unit), Valid: strings.TrimSpace(body.Unit) != ""},
		Note:             sql.NullString{String: strings.TrimSpace(body.Note), Valid: strings.TrimSpace(body.Note) != ""},
		RecordedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "site store: create movement failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	id, _ := result.LastInsertId()
	_ = id
	h.auditOf(r, scope, ActionSiteStoreMovement, EntitySiteRequest, publicID(project.PublicID),
		map[string]interface{}{"direction": body.Direction, "item": body.Item, "site_public_id": publicID(site.PublicID)})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "recorded"})
}

func sqlDecimalString(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// ListSiteStoreMovements GET .../site-store/movements?site=&direction=&from=&to=
func (h *ProjectsHandler) ListSiteStoreMovements(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	var siteFilter sql.NullInt64
	if raw := strings.TrimSpace(q.Get("site")); raw != "" {
		site, found := h.loadAttendanceSite(ctx, w, scope, project, raw)
		if !found {
			return
		}
		siteFilter = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	var dirFilter sql.NullString
	if d := strings.ToLower(strings.TrimSpace(q.Get("direction"))); d == "in" || d == "out" {
		dirFilter = sql.NullString{String: d, Valid: true}
	}
	var fromDate, toDate sql.NullTime
	if d := strings.TrimSpace(q.Get("from")); d != "" {
		parsed, err := time.ParseInLocation("2006-01-02", d, time.UTC)
		if err != nil {
			httpx.WriteBadRequest(w, "from must be YYYY-MM-DD")
			return
		}
		fromDate = sql.NullTime{Time: parsed, Valid: true}
	}
	if d := strings.TrimSpace(q.Get("to")); d != "" {
		parsed, err := time.ParseInLocation("2006-01-02", d, time.UTC)
		if err != nil {
			httpx.WriteBadRequest(w, "to must be YYYY-MM-DD")
			return
		}
		toDate = sql.NullTime{Time: parsed, Valid: true}
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	scopeUID, _, ok := h.siteScope(ctx, w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListSiteStoreMovements(ctx, db.ListSiteStoreMovementsParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID,
		SiteID: siteFilter, Direction: dirFilter, FromDate: fromDate, ToDate: toDate,
		ScopeUserID: scopeUID, ScopeProjectID: project.ID,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "site store: list movements failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type movementView struct {
		PublicID       string `json:"public_id"`
		MovementDate   string `json:"movement_date"`
		Direction      string `json:"direction"`
		Item           string `json:"item"`
		Quantity       string `json:"quantity"`
		Unit           any    `json:"unit"`
		Note           any    `json:"note"`
		SitePublicID   string `json:"site_public_id"`
		SiteName       string `json:"site_name"`
		CatalogItemID  string `json:"catalog_item_public_id"`
		RecordedByName string `json:"recorded_by_name"`
	}
	out := make([]movementView, 0, len(rows))
	for _, row := range rows {
		out = append(out, movementView{
			PublicID:       publicID(row.PublicID),
			MovementDate:   row.MovementDate.Format("2006-01-02"),
			Direction:      row.Direction,
			Item:           row.Item,
			Quantity:       row.Quantity,
			Unit:           row.Unit,
			Note:           nullStr(row.Note),
			SitePublicID:   row.SitePublicID,
			SiteName:       row.SiteName,
			CatalogItemID:  row.CatalogItemPublicID,
			RecordedByName: row.RecordedByName,
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"movements": out},
		httpx.NewPagination(page.Limit, page.Offset, int64(len(out))))
}

// ListSiteStoreStock GET .../site-store/stock?site=
func (h *ProjectsHandler) ListSiteStoreStock(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok {
		return
	}
	var siteFilter sql.NullInt64
	if raw := strings.TrimSpace(r.URL.Query().Get("site")); raw != "" {
		site, found := h.loadAttendanceSite(ctx, w, scope, project, raw)
		if !found {
			return
		}
		siteFilter = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	scopeUID, _, ok := h.siteScope(ctx, w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListSiteStoreStock(ctx, db.ListSiteStoreStockParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: siteFilter,
		ScopeUserID: scopeUID, ScopeProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "site store: stock query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type stockView struct {
		SitePublicID string `json:"site_public_id"`
		SiteName     string `json:"site_name"`
		Item         string `json:"item"`
		Unit         any    `json:"unit"`
		QtyIn        string `json:"qty_in"`
		QtyOut       string `json:"qty_out"`
		Balance      string `json:"balance"`
		LastMovement string `json:"last_movement"`
	}
	out := make([]stockView, 0, len(rows))
	for _, row := range rows {
		out = append(out, stockView{
			SitePublicID: publicID(row.SitePublicID),
			SiteName:     row.SiteName,
			Item:         row.Item,
			Unit:         row.Unit,
			QtyIn:        sqlDecimal(row.QtyIn),
			QtyOut:       sqlDecimal(row.QtyOut),
			Balance:      sqlDecimal(row.Balance),
			LastMovement: sqlDateString(row.LastMovement),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"stock": out})
}

// DeleteSiteStoreMovement DELETE .../site-store/movements/{public_id}
// Corrections delete the ledger row; there is no edit because the ledger is
// the audit trail.
func (h *ProjectsHandler) DeleteSiteStoreMovement(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok || !h.siteStoreRecorder(w, r) {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("movement_public_id"))
	if !ok {
		return
	}
	movement, err := h.q.GetSiteStoreMovement(ctx, db.GetSiteStoreMovementParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil || movement.ProjectID != project.ID {
		httpx.WriteNotFound(w, "movement")
		return
	}
	if !h.requireSiteScope(ctx, w, scope, project, movement.SiteID) {
		return
	}
	if err := h.q.DeleteSiteStoreMovement(ctx, db.DeleteSiteStoreMovementParams{
		CompanyID: scope.CompanyID, ID: movement.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "site store: delete movement failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteStoreMovementDelete, EntitySiteRequest, publicID(project.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}
