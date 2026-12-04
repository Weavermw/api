package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
	"github.com/shopspring/decimal"
)

// Inventory endpoints (Phase 6A/6B, doc section 4). Stores are company-level;
// stock quantities, the ledger and issues carry project scope where the
// document does.

// --- Stores -----------------------------------------------------------------

type storeView struct {
	PublicID      string `json:"public_id"`
	StoreCode     string `json:"store_code"`
	Name          string `json:"name"`
	StoreType     string `json:"store_type"`
	ProjectID     any    `json:"project_id"`
	SiteID        any    `json:"site_id"`
	CustodianName string `json:"custodian_name"`
	Address       any    `json:"address"`
	Status        string `json:"status"`
	CreatedAt     string `json:"created_at"`
}

func storeRowToView(s db.ListStoresRow) storeView {
	return storeView{
		PublicID: publicID(s.PublicID), StoreCode: s.StoreCode, Name: s.Name,
		StoreType: s.StoreType, ProjectID: nullInt(s.ProjectID), SiteID: nullInt(s.SiteID),
		CustodianName: textOrEmpty(s.CustodianName), Address: nullStr(s.Address),
		Status: s.Status, CreatedAt: timeRFC3339(s.CreatedAt),
	}
}

// ListStores GET /v1/stores
func (h *ProjectsHandler) ListStores(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListStores(ctx, db.ListStoresParams{
		CompanyID: scope.CompanyID,
		Status:    first(r.URL.Query(), "status"),
		StoreType: first(r.URL.Query(), "store_type"),
	})
	if err != nil {
		slog.ErrorContext(ctx, "stores: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]storeView, 0, len(rows))
	for _, s := range rows {
		out = append(out, storeRowToView(s))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"stores": out})
}

type storeRequest struct {
	StoreCode       string `json:"store_code"`
	Name            string `json:"name"`
	StoreType       string `json:"store_type"`
	ProjectID       string `json:"project_id"`
	SiteID          string `json:"site_id"`
	CustodianUserID string `json:"custodian_user_public_id"`
	Address         string `json:"address"`
	Status          string `json:"status"`
}

func (h *ProjectsHandler) resolveStoreRefs(ctx context.Context, scope Scope, req *storeRequest) (
	projectID, siteID, custodian sql.NullInt64, problem string) {

	if raw := strings.TrimSpace(req.ProjectID); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			return projectID, siteID, custodian, "project_id is not a public id"
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			return projectID, siteID, custodian, "project is not known"
		}
		projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	if raw := strings.TrimSpace(req.SiteID); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			return projectID, siteID, custodian, "site_id is not a public id"
		}
		site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			return projectID, siteID, custodian, "site is not known"
		}
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	if raw := strings.TrimSpace(req.CustodianUserID); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			return projectID, siteID, custodian, "custodian_user_public_id is not a public id"
		}
		user, err := h.q.GetUserByPublicID(ctx, idBytes)
		if err != nil {
			return projectID, siteID, custodian, "custodian is not a known user"
		}
		custodian = sql.NullInt64{Int64: int64(user.ID), Valid: true}
	}
	return projectID, siteID, custodian, ""
}

func validStoreType(t string) bool {
	switch t {
	case "central", "site", "yard", "container":
		return true
	}
	return false
}

// CreateStore POST /v1/stores
func (h *ProjectsHandler) CreateStore(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req storeRequest
	if !decodeBody(w, r, &req) {
		return
	}
	code := strings.TrimSpace(req.StoreCode)
	name := strings.TrimSpace(req.Name)
	if code == "" || name == "" {
		httpx.WriteBadRequest(w, "store_code and name are required")
		return
	}
	storeType := req.StoreType
	if storeType == "" {
		storeType = "central"
	}
	if !validStoreType(storeType) {
		httpx.WriteBadRequest(w, "store_type must be central, site, yard or container")
		return
	}
	status := req.Status
	if status == "" {
		status = "active"
	}
	if status != "active" && status != "inactive" {
		httpx.WriteBadRequest(w, "status must be active or inactive")
		return
	}
	projectID, siteID, custodian, problem := h.resolveStoreRefs(ctx, scope, &req)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateStore(ctx, db.CreateStoreParams{
		PublicID: buf, CompanyID: scope.CompanyID, StoreCode: code, Name: name,
		StoreType: storeType, ProjectID: projectID, SiteID: siteID,
		CustodianUserID: custodian, CustodianEmployeeID: sql.NullInt64{},
		Address: ns(req.Address), Status: status,
	}); err != nil {
		slog.ErrorContext(ctx, "store: create failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "a store with that code already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateStore PATCH /v1/stores/{public_id}
func (h *ProjectsHandler) UpdateStore(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	stored, err := h.q.GetStoreByPublicID(ctx, db.GetStoreByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "store")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	var req storeRequest
	if !decodeBody(w, r, &req) {
		return
	}
	storeType := stored.StoreType
	if req.StoreType != "" {
		storeType = req.StoreType
	}
	if !validStoreType(storeType) {
		httpx.WriteBadRequest(w, "store_type must be central, site, yard or container")
		return
	}
	status := stored.Status
	if req.Status != "" {
		status = req.Status
	}
	if status != "active" && status != "inactive" {
		httpx.WriteBadRequest(w, "status must be active or inactive")
		return
	}
	projectID, siteID, custodian, problem := h.resolveStoreRefs(ctx, scope, &req)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	code := stored.StoreCode
	if strings.TrimSpace(req.StoreCode) != "" {
		code = strings.TrimSpace(req.StoreCode)
	}
	name := stored.Name
	if strings.TrimSpace(req.Name) != "" {
		name = strings.TrimSpace(req.Name)
	}
	address := stored.Address
	if strings.TrimSpace(req.Address) != "" {
		address = ns(req.Address)
	}
	if err := h.q.UpdateStore(ctx, db.UpdateStoreParams{
		StoreCode: code, Name: name, StoreType: storeType,
		ProjectID: projectID, SiteID: siteID,
		CustodianUserID: custodian, CustodianEmployeeID: stored.CustodianEmployeeID,
		Address: address, Status: status,
		CompanyID: scope.CompanyID, ID: stored.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "store: update failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "a store with that code already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// --- Stock ------------------------------------------------------------------

func (h *ProjectsHandler) resolveStoreFilter(ctx context.Context, scope Scope, raw string) (uint64, string) {
	if strings.TrimSpace(raw) == "" {
		return 0, ""
	}
	idBytes, ok := parsePublicIDValue(raw)
	if !ok {
		return 0, "store_id is not a public id"
	}
	store, err := h.q.GetStoreByPublicID(ctx, db.GetStoreByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		return 0, "store is not known"
	}
	return store.ID, ""
}

func (h *ProjectsHandler) resolveStoreByPublic(ctx context.Context, scope Scope, raw string) (db.Store, string) {
	idBytes, ok := parsePublicIDValue(raw)
	if !ok {
		return db.Store{}, "store_public_id is not a public id"
	}
	store, err := h.q.GetStoreByPublicID(ctx, db.GetStoreByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		return db.Store{}, "store is not known"
	}
	return store, ""
}

func (h *ProjectsHandler) resolveItemFilter(ctx context.Context, scope Scope, raw string) (uint64, string) {
	if strings.TrimSpace(raw) == "" {
		return 0, ""
	}
	idBytes, ok := parsePublicIDValue(raw)
	if !ok {
		return 0, "item_id is not a public id"
	}
	item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		return 0, "item is not known"
	}
	return item.ID, ""
}

// ListStock GET /v1/stock?store_id=&item_id=&search=
func (h *ProjectsHandler) ListStock(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	storeID, problem := h.resolveStoreFilter(ctx, scope, first(r.URL.Query(), "store_id"))
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	itemID, problem := h.resolveItemFilter(ctx, scope, first(r.URL.Query(), "item_id"))
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	canSeeCost := h.callerHas(ctx, rbac.InventoryViewCost)
	rows, err := h.q.ListStockBalances(ctx, db.ListStockBalancesParams{
		CompanyID: scope.CompanyID, StoreID: storeID, CatalogItemID: itemID,
		Search: first(r.URL.Query(), "search"),
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		StoreCode    string `json:"store_code"`
		StoreName    string `json:"store_name"`
		ItemCode     string `json:"item_code"`
		ItemName     string `json:"item_name"`
		UnitCode     string `json:"unit_code"`
		QtyOnHand    string `json:"qty_on_hand"`
		QtyReserved  string `json:"qty_reserved"`
		StockValue   any    `json:"stock_value"`
		AvgCost      any    `json:"avg_cost"`
		ReorderLevel any    `json:"reorder_level"`
		IsStocked    bool   `json:"is_stocked"`
		IsControlled bool   `json:"is_controlled"`
		ReceiptMode  string `json:"receipt_mode"`
	}
	out := make([]row, 0, len(rows))
	for _, b := range rows {
		v := row{
			StoreCode: b.StoreCode, StoreName: b.StoreName, ItemCode: b.ItemCode,
			ItemName: b.ItemName, UnitCode: b.UnitCode.String,
			QtyOnHand: b.QtyOnHand, QtyReserved: b.QtyReserved,
			ReorderLevel: nullStr(b.ReorderLevel),
			IsStocked:    b.IsStocked.Bool, IsControlled: b.IsControlled.Bool,
			ReceiptMode: b.ReceiptMode.String,
		}
		if canSeeCost {
			v.StockValue = b.StockValue
			v.AvgCost = b.AvgCost
		}
		out = append(out, v)
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"stock": out})
}

// ListStockLedger GET /v1/stock/ledger?store_id=&item_id=&movement_type=
func (h *ProjectsHandler) ListStockLedger(w http.ResponseWriter, r *http.Request) {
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
	storeID, problem := h.resolveStoreFilter(ctx, scope, first(r.URL.Query(), "store_id"))
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	itemID, problem := h.resolveItemFilter(ctx, scope, first(r.URL.Query(), "item_id"))
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	movementType := first(r.URL.Query(), "movement_type")
	canSeeCost := h.callerHas(ctx, rbac.InventoryViewCost)
	params := db.ListStockLedgerParams{
		CompanyID: scope.CompanyID, StoreID: storeID, CatalogItemID: itemID,
		MovementType: movementType,
		Limit:        int32(page.Limit), Offset: int32(page.Offset),
	}
	rows, err := h.q.ListStockLedger(ctx, params)
	if err != nil {
		slog.ErrorContext(ctx, "stock ledger: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountStockLedger(ctx, db.CountStockLedgerParams{
		CompanyID: scope.CompanyID, StoreID: storeID, CatalogItemID: itemID,
		MovementType: movementType,
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock ledger: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		ID           uint64 `json:"id"`
		PostedAt     string `json:"posted_at"`
		StoreCode    string `json:"store_code"`
		ItemCode     string `json:"item_code"`
		ItemName     string `json:"item_name"`
		UnitCode     string `json:"unit_code"`
		MovementType string `json:"movement_type"`
		Quantity     string `json:"quantity"`
		QtyAfter     string `json:"qty_after"`
		UnitCost     any    `json:"unit_cost"`
		TotalCost    any    `json:"total_cost"`
		SourceType   string `json:"source_type"`
		Reference    any    `json:"reference"`
		PostedByName string `json:"posted_by_name"`
	}
	out := make([]row, 0, len(rows))
	for _, l := range rows {
		v := row{
			ID: l.ID, PostedAt: timeRFC3339(l.PostedAt),
			StoreCode: l.StoreCode, ItemCode: l.ItemCode, ItemName: l.ItemName,
			UnitCode: l.UnitCode, MovementType: l.MovementType,
			Quantity: l.Quantity, QtyAfter: l.QtyAfter,
			SourceType: l.SourceType, Reference: nullStr(l.Reference),
			PostedByName: strings.TrimSpace(l.PostedByName),
		}
		if canSeeCost {
			v.UnitCost = l.UnitCost
			v.TotalCost = l.TotalCost
		}
		out = append(out, v)
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, total))
}

// --- Stock issues -----------------------------------------------------------

type stockIssueLineInput struct {
	ItemID       string `json:"catalog_item_public_id"`
	Quantity     string `json:"quantity"`
	UnitID       string `json:"unit_public_id"`
	BudgetLineID string `json:"budget_line_public_id"`
	IsUnbudgeted bool   `json:"is_unbudgeted"`
}

type stockIssueRequest struct {
	StoreID      string                `json:"store_public_id"`
	ProjectID    string                `json:"project_public_id"`
	SiteID       string                `json:"site_public_id"`
	IssueDate    string                `json:"issue_date"`
	IssuedToType string                `json:"issued_to_type"`
	IssuedToName string                `json:"issued_to_name"`
	Purpose      string                `json:"purpose"`
	Notes        string                `json:"notes"`
	Lines        []stockIssueLineInput `json:"lines"`
}

type resolvedIssueLine struct {
	itemID       uint64
	quantity     decimal.Decimal
	unitID       uint64
	budgetLineID sql.NullInt64
	isUnbudgeted bool
}

func (h *ProjectsHandler) resolveIssueLines(ctx context.Context, scope Scope,
	inputs []stockIssueLineInput) ([]resolvedIssueLine, string) {

	out := make([]resolvedIssueLine, 0, len(inputs))
	for i, in := range inputs {
		itemBytes, ok := parsePublicIDValue(in.ItemID)
		if !ok {
			return nil, "line " + itoa(i+1) + ": catalog_item_public_id is not a public id"
		}
		item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: itemBytes,
		})
		if err != nil {
			return nil, "line " + itoa(i+1) + ": item is not known"
		}
		qty := decVal(in.Quantity)
		if !qty.IsPositive() {
			return nil, "line " + itoa(i+1) + ": quantity must be positive"
		}
		var unitID uint64
		if raw := strings.TrimSpace(in.UnitID); raw != "" {
			unitBytes, ok := parsePublicIDValue(raw)
			if !ok {
				return nil, "line " + itoa(i+1) + ": unit_public_id is not a public id"
			}
			unit, err := h.q.GetUnitByPublicID(ctx, unitBytes)
			if err != nil {
				return nil, "line " + itoa(i+1) + ": unit is not known"
			}
			unitID = unit.ID
		} else {
			unitID = item.UnitID
		}
		var budgetLineID sql.NullInt64
		if raw := strings.TrimSpace(in.BudgetLineID); raw != "" {
			blBytes, ok := parsePublicIDValue(raw)
			if !ok {
				return nil, "line " + itoa(i+1) + ": budget_line_public_id is not a public id"
			}
			bl, err := h.q.GetBudgetLineByPublicID(ctx, db.GetBudgetLineByPublicIDParams{
				CompanyID: scope.CompanyID, PublicID: blBytes,
			})
			if err != nil {
				return nil, "line " + itoa(i+1) + ": budget line is not known"
			}
			budgetLineID = sql.NullInt64{Int64: int64(bl.ID), Valid: true}
		}
		out = append(out, resolvedIssueLine{
			itemID: item.ID, quantity: qty, unitID: unitID,
			budgetLineID: budgetLineID, isUnbudgeted: in.IsUnbudgeted,
		})
	}
	return out, ""
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [8]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

// ListStockIssues GET /v1/stock/issues
func (h *ProjectsHandler) ListStockIssues(w http.ResponseWriter, r *http.Request) {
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
	var projectID uint64
	if raw := strings.TrimSpace(first(r.URL.Query(), "project_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "project_id is not a public id")
			return
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "project is not known")
			return
		}
		projectID = project.ID
	}
	params := db.ListStockIssuesParams{
		CompanyID: scope.CompanyID,
		Status:    first(r.URL.Query(), "status"),
		ProjectID: projectID,
		Search:    first(r.URL.Query(), "search"),
		Limit:     int32(page.Limit), Offset: int32(page.Offset),
	}
	rows, err := h.q.ListStockIssues(ctx, params)
	if err != nil {
		slog.ErrorContext(ctx, "stock issues: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountStockIssues(ctx, db.CountStockIssuesParams{
		CompanyID: scope.CompanyID, Status: params.Status,
		ProjectID: projectID, Search: params.Search,
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock issues: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		PublicID     string `json:"public_id"`
		IssueNumber  string `json:"issue_number"`
		StoreCode    string `json:"store_code"`
		StoreName    string `json:"store_name"`
		ProjectName  string `json:"project_name"`
		IssueDate    string `json:"issue_date"`
		IssuedToType string `json:"issued_to_type"`
		IssuedToName string `json:"issued_to_name"`
		Status       string `json:"status"`
		LineCount    int64  `json:"line_count"`
		IssuedByName string `json:"issued_by_name"`
		CreatedAt    string `json:"created_at"`
	}
	out := make([]row, 0, len(rows))
	for _, si := range rows {
		out = append(out, row{
			PublicID: publicID(si.PublicID), IssueNumber: si.IssueNumber,
			StoreCode: si.StoreCode, StoreName: si.StoreName,
			ProjectName: si.ProjectName, IssueDate: si.IssueDate.Format("2006-01-02"),
			IssuedToType: si.IssuedToType,
			IssuedToName: nullStrText(si.IssuedToName),
			Status:       si.Status, LineCount: si.LineCount,
			IssuedByName: strings.TrimSpace(si.IssuedByName),
			CreatedAt:    timeRFC3339(si.CreatedAt),
		})
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetStockIssue GET /v1/stock/issues/{public_id}
func (h *ProjectsHandler) GetStockIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	issue, ok := h.loadStockIssue(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	lines, err := h.q.ListStockIssueLines(ctx, db.ListStockIssueLinesParams{
		CompanyID: scope.CompanyID, IssueID: issue.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type line struct {
		ItemCode     string `json:"item_code"`
		ItemName     string `json:"item_name"`
		UnitCode     string `json:"unit_code"`
		Quantity     string `json:"quantity"`
		IsUnbudgeted bool   `json:"is_unbudgeted"`
	}
	lineViews := make([]line, 0, len(lines))
	for _, l := range lines {
		lineViews = append(lineViews, line{
			ItemCode: l.ItemCode, ItemName: l.ItemName, UnitCode: l.UnitCode,
			Quantity: l.Quantity, IsUnbudgeted: l.IsUnbudgeted,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"public_id":      publicID(issue.PublicID),
		"issue_number":   issue.IssueNumber,
		"store_id":       issue.StoreID,
		"project_id":     issue.ProjectID,
		"issue_date":     issue.IssueDate,
		"issued_to_type": issue.IssuedToType,
		"status":         issue.Status,
		"lines":          lineViews,
	})
}

func (h *ProjectsHandler) loadStockIssue(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.StockIssue, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.StockIssue{}, false
	}
	issue, err := h.q.GetStockIssueByPublicID(ctx, db.GetStockIssueByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "stock issue")
			return db.StockIssue{}, false
		}
		httpx.WriteInternalError(w)
		return db.StockIssue{}, false
	}
	return issue, true
}

// CreateStockIssue POST /v1/stock/issues
func (h *ProjectsHandler) CreateStockIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req stockIssueRequest
	if !decodeBody(w, r, &req) {
		return
	}
	store, problem := h.resolveStoreByPublic(ctx, scope, req.StoreID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	projectBytes, ok := parsePublicIDValue(req.ProjectID)
	if !ok {
		httpx.WriteBadRequest(w, "project_public_id is required")
		return
	}
	project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: projectBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "project is not known")
		return
	}
	var siteID sql.NullInt64
	if raw := strings.TrimSpace(req.SiteID); raw != "" {
		siteBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "site_public_id is not a public id")
			return
		}
		site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: siteBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "site is not known")
			return
		}
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	issueDateRaw := strings.TrimSpace(req.IssueDate)
	if issueDateRaw == "" {
		issueDateRaw = time.Now().UTC().Format("2006-01-02")
	}
	issueDate, err := time.Parse("2006-01-02", issueDateRaw)
	if err != nil {
		httpx.WriteBadRequest(w, "issue_date must be YYYY-MM-DD")
		return
	}
	toType := req.IssuedToType
	if toType == "" {
		toType = "project"
	}
	switch toType {
	case "project", "employee", "subcontractor", "crew", "task":
	default:
		httpx.WriteBadRequest(w, "issued_to_type is not recognised")
		return
	}
	if len(req.Lines) == 0 {
		httpx.WriteBadRequest(w, "at least one line is required")
		return
	}
	lines, problem := h.resolveIssueLines(ctx, scope, req.Lines)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	buf, _ := db.NewPublicID()
	issueNumber := ""
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		var err error
		issueNumber, err = h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesSI, "")
		if err != nil {
			return err
		}
		result, err := q.CreateStockIssue(ctx, db.CreateStockIssueParams{
			PublicID: buf, CompanyID: scope.CompanyID, IssueNumber: issueNumber,
			StoreID: store.ID, ProjectID: project.ID, SiteID: siteID,
			IssueDate: issueDate, IssuedToType: toType,
			IssuedToName:   ns(req.IssuedToName),
			Purpose:        ns(req.Purpose),
			Status:         "draft",
			IssuedByUserID: scope.UserID,
			Notes:          ns(req.Notes),
		})
		if err != nil {
			return err
		}
		issueID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		for _, l := range lines {
			if _, err := q.AddStockIssueLine(ctx, db.AddStockIssueLineParams{
				CompanyID: scope.CompanyID, IssueID: uint64(issueID),
				CatalogItemID: l.itemID, BatchID: sql.NullInt64{},
				Quantity: qtyStr(l.quantity),
				UnitID:   l.unitID, BudgetLineID: l.budgetLineID,
				TaskID: sql.NullInt64{}, UnitCost: sql.NullString{},
				IsUnbudgeted: l.isUnbudgeted,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock issue: create failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "could not create the issue")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{
		"public_id": publicID(buf), "issue_number": issueNumber,
	})
}

// PostStockIssue POST /v1/stock/issues/{public_id}/post
// Moves every line out of the store through the ledger. Controlled items
// need inventory.issue_approve on top of inventory.issue (doc 4.7).
func (h *ProjectsHandler) PostStockIssue(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	issue, ok := h.loadStockIssue(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if issue.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft issue can be posted")
		return
	}
	lines, err := h.q.ListStockIssueLines(ctx, db.ListStockIssueLinesParams{
		CompanyID: scope.CompanyID, IssueID: issue.ID,
	})
	if err != nil || len(lines) == 0 {
		httpx.WriteError(w, http.StatusConflict, "the issue has no lines")
		return
	}
	// Controlled items need the approve permission.
	for _, l := range lines {
		setting, serr := h.q.GetItemStockSetting(ctx, db.GetItemStockSettingParams{
			CompanyID: scope.CompanyID, CatalogItemID: l.CatalogItemID, StoreID: sql.NullInt64{},
		})
		if serr == nil && setting.IsControlled && !h.callerHas(ctx, rbac.InventoryIssueApprove) {
			httpx.WriteForbidden(w, "controlled stock issues need the issue approve permission")
			return
		}
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		for _, l := range lines {
			qty := decVal(l.Quantity)
			if err := postStockMovement(ctx, q, scope.CompanyID, stockMovement{
				storeID: issue.StoreID, itemID: l.CatalogItemID,
				movementType: "issue", quantity: qty.Neg(),
				unitID:    l.UnitID,
				projectID: sql.NullInt64{Int64: int64(issue.ProjectID), Valid: true},
				siteID:    issue.SiteID, budgetLineID: l.BudgetLineID,
				sourceType: "stock_issue", sourceID: issue.ID,
				reference:      sql.NullString{String: issue.IssueNumber, Valid: true},
				postedByUserID: scope.UserID,
			}); err != nil {
				return err
			}
		}
		stockValue, err := stockLedgerSourceValue(ctx, q, scope.CompanyID, "stock_issue", issue.ID)
		if err != nil {
			return err
		}
		if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "inventory_issue",
			"stock_issue", issue.ID, stockValue, tenantNow(),
			"Stock issue "+issue.IssueNumber, scope.UserID, issue.ProjectID, 0, 0); err != nil {
			return err
		}
		return q.UpdateStockIssueStatus(ctx, db.UpdateStockIssueStatusParams{
			Status: "issued", ApprovalRequestID: issue.ApprovalRequestID,
			CompanyID: scope.CompanyID, ID: issue.ID,
		})
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "stock issue: post failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "issued"})
}

// --- Stock returns ----------------------------------------------------------

type stockReturnLineInput struct {
	ItemID    string `json:"catalog_item_public_id"`
	Quantity  string `json:"quantity"`
	UnitID    string `json:"unit_public_id"`
	Condition string `json:"condition"`
	Note      string `json:"note"`
}

type stockReturnRequest struct {
	StoreID    string                 `json:"store_public_id"`
	ProjectID  string                 `json:"project_public_id"`
	SiteID     string                 `json:"site_public_id"`
	ReturnDate string                 `json:"return_date"`
	Reason     string                 `json:"reason"`
	Notes      string                 `json:"notes"`
	Lines      []stockReturnLineInput `json:"lines"`
}

// ListStockReturns GET /v1/stock/returns
func (h *ProjectsHandler) ListStockReturns(w http.ResponseWriter, r *http.Request) {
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
	var projectID uint64
	if raw := strings.TrimSpace(first(r.URL.Query(), "project_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "project_id is not a public id")
			return
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "project is not known")
			return
		}
		projectID = project.ID
	}
	params := db.ListStockReturnsParams{
		CompanyID: scope.CompanyID, Status: first(r.URL.Query(), "status"),
		ProjectID: projectID, Limit: int32(page.Limit), Offset: int32(page.Offset),
	}
	rows, err := h.q.ListStockReturns(ctx, params)
	if err != nil {
		slog.ErrorContext(ctx, "stock returns: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, _ := h.q.CountStockReturns(ctx, db.CountStockReturnsParams{
		CompanyID: scope.CompanyID, Status: params.Status, ProjectID: projectID,
	})
	type row struct {
		PublicID       string `json:"public_id"`
		ReturnNumber   string `json:"return_number"`
		StoreCode      string `json:"store_code"`
		ProjectName    string `json:"project_name"`
		ReturnDate     string `json:"return_date"`
		Reason         any    `json:"reason"`
		Status         string `json:"status"`
		ReturnedByName string `json:"returned_by_name"`
		CreatedAt      string `json:"created_at"`
	}
	out := make([]row, 0, len(rows))
	for _, sr := range rows {
		out = append(out, row{
			PublicID: publicID(sr.PublicID), ReturnNumber: sr.ReturnNumber,
			StoreCode: sr.StoreCode, ProjectName: sr.ProjectName,
			ReturnDate: sr.ReturnDate.Format("2006-01-02"), Reason: nullStr(sr.Reason),
			Status: sr.Status, ReturnedByName: strings.TrimSpace(sr.ReturnedByName),
			CreatedAt: timeRFC3339(sr.CreatedAt),
		})
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreateStockReturn POST /v1/stock/returns
func (h *ProjectsHandler) CreateStockReturn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req stockReturnRequest
	if !decodeBody(w, r, &req) {
		return
	}
	store, problem := h.resolveStoreByPublic(ctx, scope, req.StoreID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	projectBytes, ok := parsePublicIDValue(req.ProjectID)
	if !ok {
		httpx.WriteBadRequest(w, "project_public_id is required")
		return
	}
	project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: projectBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "project is not known")
		return
	}
	var siteID sql.NullInt64
	if raw := strings.TrimSpace(req.SiteID); raw != "" {
		siteBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "site_public_id is not a public id")
			return
		}
		site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: siteBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "site is not known")
			return
		}
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	returnDateRaw := strings.TrimSpace(req.ReturnDate)
	if returnDateRaw == "" {
		returnDateRaw = time.Now().UTC().Format("2006-01-02")
	}
	returnDate, err := time.Parse("2006-01-02", returnDateRaw)
	if err != nil {
		httpx.WriteBadRequest(w, "return_date must be YYYY-MM-DD")
		return
	}
	if len(req.Lines) == 0 {
		httpx.WriteBadRequest(w, "at least one line is required")
		return
	}

	buf, _ := db.NewPublicID()
	returnNumber := ""
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		var err error
		returnNumber, err = h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesSR, "")
		if err != nil {
			return err
		}
		result, err := q.CreateStockReturn(ctx, db.CreateStockReturnParams{
			PublicID: buf, CompanyID: scope.CompanyID, ReturnNumber: returnNumber,
			StoreID: store.ID, ProjectID: project.ID, SiteID: siteID,
			ReturnDate: returnDate, Reason: ns(req.Reason),
			Status: "draft", ReturnedByUserID: scope.UserID,
			Notes: ns(req.Notes),
		})
		if err != nil {
			return err
		}
		returnID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		for i, in := range req.Lines {
			itemBytes, ok := parsePublicIDValue(in.ItemID)
			if !ok {
				return errf("line %d: catalog_item_public_id is not a public id", i+1)
			}
			item, err := q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
				CompanyID: scope.CompanyID, PublicID: itemBytes,
			})
			if err != nil {
				return errf("line %d: item is not known", i+1)
			}
			qty := decVal(in.Quantity)
			if !qty.IsPositive() {
				return errf("line %d: quantity must be positive", i+1)
			}
			unitID := item.UnitID
			if raw := strings.TrimSpace(in.UnitID); raw != "" {
				unitBytes, ok := parsePublicIDValue(raw)
				if !ok {
					return errf("line %d: unit_public_id is not a public id", i+1)
				}
				unit, err := q.GetUnitByPublicID(ctx, unitBytes)
				if err != nil {
					return errf("line %d: unit is not known", i+1)
				}
				unitID = unit.ID
			}
			condition := in.Condition
			if condition == "" {
				condition = "good"
			}
			if condition != "good" && condition != "damaged" {
				return errf("line %d: condition must be good or damaged", i+1)
			}
			if _, err := q.AddStockReturnLine(ctx, db.AddStockReturnLineParams{
				CompanyID: scope.CompanyID, ReturnID: uint64(returnID),
				CatalogItemID: item.ID, BatchID: sql.NullInt64{},
				Quantity: qtyStr(qty), UnitID: unitID, UnitCost: sql.NullString{},
				ItemCondition: condition, Note: ns(in.Note),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "stock return: create failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "could not create the return")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{
		"public_id": publicID(buf), "return_number": returnNumber,
	})
}

// PostStockReturn POST /v1/stock/returns/{public_id}/post
// Surplus material comes back into the store valued at the current average
// cost (returns of issued stock keep the issue cost where known; damaged
// stock still lands but flagged via the line condition).
func (h *ProjectsHandler) PostStockReturn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	ret, err := h.q.GetStockReturnByPublicID(ctx, db.GetStockReturnByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "stock return")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if ret.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft return can be posted")
		return
	}
	lines, err := h.q.ListStockReturnLines(ctx, db.ListStockReturnLinesParams{
		CompanyID: scope.CompanyID, ReturnID: ret.ID,
	})
	if err != nil || len(lines) == 0 {
		httpx.WriteError(w, http.StatusConflict, "the return has no lines")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		for _, l := range lines {
			qty := decVal(l.Quantity)
			// Prefer the recorded unit cost (the issue cost); fall back to
			// the store's current average inside postStockMovement.
			cost := decimal.Zero
			if l.UnitCost.Valid {
				cost = decVal(l.UnitCost.String)
			}
			movement := stockMovement{
				storeID: ret.StoreID, itemID: l.CatalogItemID,
				movementType: "return_in", quantity: qty,
				unitID: l.UnitID, unitCost: cost,
				projectID:  sql.NullInt64{Int64: int64(ret.ProjectID), Valid: true},
				siteID:     ret.SiteID,
				sourceType: "stock_return", sourceID: ret.ID,
				reference:      sql.NullString{String: ret.ReturnNumber, Valid: true},
				postedByUserID: scope.UserID,
			}
			if cost.IsZero() {
				// Zero cost would corrupt the weighted average; read the
				// current balance average first.
				bal, berr := q.GetStockBalance(ctx, db.GetStockBalanceParams{
					CompanyID: scope.CompanyID, StoreID: ret.StoreID,
					CatalogItemID: l.CatalogItemID, BatchID: 0,
				})
				if berr == nil {
					movement.unitCost = decVal(bal.AvgCost)
				}
			}
			if err := postStockMovement(ctx, q, scope.CompanyID, movement); err != nil {
				return err
			}
		}
		stockValue, err := stockLedgerSourceValue(ctx, q, scope.CompanyID, "stock_return", ret.ID)
		if err != nil {
			return err
		}
		if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "inventory_return",
			"stock_return", ret.ID, stockValue, tenantNow(),
			"Stock return "+ret.ReturnNumber, scope.UserID, ret.ProjectID, 0, 0); err != nil {
			return err
		}
		return q.UpdateStockReturnStatus(ctx, db.UpdateStockReturnStatusParams{
			Status: "posted", CompanyID: scope.CompanyID, ID: ret.ID,
		})
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "stock return: post failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "posted"})
}

// ns builds a sql.NullString from a possibly-empty string.
func ns(s string) sql.NullString {
	trimmed := strings.TrimSpace(s)
	return sql.NullString{String: trimmed, Valid: trimmed != ""}
}
