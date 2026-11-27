package handlers

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/numbering"
)

// Units of measure and numbering series settings (doc 4.1, 4.2).
// Reading units is open to anyone with catalog.view; writing needs
// catalog.manage. System units (company_id NULL) are read-only through the API.

type unitView struct {
	PublicID  string `json:"public_id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Dimension string `json:"dimension"`
	IsActive  bool   `json:"is_active"`
	IsSystem  bool   `json:"is_system"`
}

func unitToView(u db.UnitsOfMeasure) unitView {
	return unitView{
		PublicID:  publicID(u.PublicID),
		Code:      u.Code,
		Name:      u.Name,
		Dimension: u.Dimension,
		IsActive:  u.IsActive,
		IsSystem:  !u.CompanyID.Valid,
	}
}

func unitRowToView(u db.ListUnitsRow) unitView {
	return unitView{
		PublicID:  publicID(u.PublicID),
		Code:      u.Code,
		Name:      u.Name,
		Dimension: u.Dimension,
		IsActive:  u.IsActive,
		IsSystem:  !u.CompanyID.Valid,
	}
}

// ListUnits GET /v1/catalog/units
func (h *ProjectsHandler) ListUnits(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	rows, err := h.q.ListUnits(ctx, db.ListUnitsParams{
		CompanyID:  sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
		ActiveOnly: 1,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list units: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	out := make([]unitView, 0, len(rows))
	for _, u := range rows {
		out = append(out, unitRowToView(u))
	}
	httpx.WriteSuccess(w, http.StatusOK, out)
}

type createUnitRequest struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	Dimension string `json:"dimension"`
}

var unitDimensions = map[string]bool{
	"length": true, "area": true, "volume": true, "mass": true,
	"count": true, "time": true, "other": true,
}

// CreateUnit POST /v1/catalog/units
func (h *ProjectsHandler) CreateUnit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req createUnitRequest
	if !decodeBody(w, r, &req) {
		return
	}
	code := strings.ToLower(strings.TrimSpace(req.Code))
	name := strings.TrimSpace(req.Name)
	if code == "" || len(code) > 20 {
		httpx.WriteBadRequest(w, "code is required, 20 characters at most")
		return
	}
	if name == "" || len(name) > 80 {
		httpx.WriteBadRequest(w, "name is required, 80 characters at most")
		return
	}
	dimension := strings.TrimSpace(req.Dimension)
	if dimension == "" {
		dimension = "other"
	}
	if !unitDimensions[dimension] {
		httpx.WriteBadRequest(w, "dimension must be one of length, area, volume, mass, count, time, other")
		return
	}

	publicIDBuf, _ := db.NewPublicID()
	if _, err := h.q.CreateUnit(ctx, db.CreateUnitParams{
		PublicID:  publicIDBuf,
		CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
		Code:      code,
		Name:      name,
		Dimension: dimension,
		IsActive:  true,
	}); err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a unit with that code already exists")
			return
		}
		slog.ErrorContext(ctx, "create unit: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"code": code, "name": name})
}

type updateUnitRequest struct {
	Name     *string `json:"name"`
	IsActive *bool   `json:"is_active"`
}

// UpdateUnit PATCH /v1/catalog/units/{public_id}
func (h *ProjectsHandler) UpdateUnit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req updateUnitRequest
	if !decodeBody(w, r, &req) {
		return
	}

	unit, err := h.q.GetUnitByPublicID(ctx, idBytes)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "unit")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	// System units belong to everyone, so no single tenant may rename or retire
	// them; companies add their own units instead.
	if !unit.CompanyID.Valid || uint64(unit.CompanyID.Int64) != scope.CompanyID {
		httpx.WriteNotFound(w, "unit")
		return
	}

	name := unit.Name
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" || len(trimmed) > 80 {
			httpx.WriteBadRequest(w, "name must be 1 to 80 characters")
			return
		}
		name = trimmed
	}
	active := unit.IsActive
	if req.IsActive != nil {
		active = *req.IsActive
	}

	if err := h.q.UpdateUnit(ctx, db.UpdateUnitParams{
		Name:      name,
		Dimension: unit.Dimension,
		IsActive:  active,
		CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
		ID:        unit.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update unit: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	unit.Name = name
	unit.IsActive = active
	httpx.WriteSuccess(w, http.StatusOK, unitToView(unit))
}

// --- Numbering series settings ---------------------------------------------

type numberSeriesView struct {
	SeriesCode    string `json:"series_code"`
	Prefix        string `json:"prefix"`
	NumberFormat  string `json:"number_format"`
	SequenceReset string `json:"sequence_reset"`
	IsDefault     bool   `json:"is_default"`
}

// ListNumberSeries GET /v1/procurement/number-series
// Answers the merged view: every known series, overridden by the company rows.
func (h *ProjectsHandler) ListNumberSeries(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	rows, err := h.q.ListNumberSeriesSettings(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "list number series: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	stored := make(map[string]db.NumberSeriesSetting, len(rows))
	for _, row := range rows {
		stored[row.SeriesCode] = row
	}

	out := make([]numberSeriesView, 0, len(defaultNumberSeries))
	for code, def := range defaultNumberSeries {
		view := numberSeriesView{SeriesCode: code, Prefix: def.Prefix, NumberFormat: def.Format, SequenceReset: def.Reset, IsDefault: true}
		if row, ok := stored[code]; ok {
			view.Prefix = row.Prefix
			view.NumberFormat = row.NumberFormat
			view.SequenceReset = row.SequenceReset
			view.IsDefault = false
		}
		out = append(out, view)
	}
	httpx.WriteSuccess(w, http.StatusOK, out)
}

type putNumberSeriesRequest struct {
	SeriesCode    string `json:"series_code"`
	Prefix        string `json:"prefix"`
	NumberFormat  string `json:"number_format"`
	SequenceReset string `json:"sequence_reset"`
}

// PutNumberSeries PUT /v1/procurement/number-series
func (h *ProjectsHandler) PutNumberSeries(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req putNumberSeriesRequest
	if !decodeBody(w, r, &req) {
		return
	}

	def, known := defaultNumberSeries[req.SeriesCode]
	if !known {
		httpx.WriteBadRequest(w, "unknown series_code; expected one of PRJ, MR, PR, RFQ, PO, GRN, GRT, SIN, SUP, CLI")
		return
	}
	prefix := strings.ToUpper(strings.TrimSpace(req.Prefix))
	if prefix == "" {
		prefix = def.Prefix
	}
	format := strings.TrimSpace(req.NumberFormat)
	if format == "" {
		format = def.Format
	}
	reset := strings.TrimSpace(req.SequenceReset)
	if reset == "" {
		reset = def.Reset
	}
	if reset != "never" && reset != "yearly" && reset != "monthly" {
		httpx.WriteBadRequest(w, "sequence_reset must be never, yearly or monthly")
		return
	}
	if err := numbering.ValidateFormat(format, reset); err != nil {
		httpx.WriteBadRequest(w, "number_format: "+err.Error())
		return
	}

	if err := h.q.UpsertNumberSeriesSetting(ctx, db.UpsertNumberSeriesSettingParams{
		CompanyID:     scope.CompanyID,
		SeriesCode:    req.SeriesCode,
		Prefix:        prefix,
		NumberFormat:  format,
		SequenceReset: reset,
	}); err != nil {
		slog.ErrorContext(ctx, "put number series: upsert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, "projects.number_series.update", "projects_number_series", req.SeriesCode,
		map[string]interface{}{"prefix": prefix, "number_format": format, "sequence_reset": reset})
	httpx.WriteSuccess(w, http.StatusOK, numberSeriesView{
		SeriesCode: req.SeriesCode, Prefix: prefix, NumberFormat: format, SequenceReset: reset,
	})
}
