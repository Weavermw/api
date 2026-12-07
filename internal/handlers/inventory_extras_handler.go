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

// Inventory management surface (doc 4.3/4.5): item stock settings, store
// locations, unit conversions, batches, manual adjustments/opening stock,
// cancel for drafts, and the reorder/valuation reports.

func (h *ProjectsHandler) inventoryManager(w http.ResponseWriter, r *http.Request, perm string) bool {
	if h.callerHas(r.Context(), perm) {
		return true
	}
	httpx.WriteForbidden(w, perm)
	return false
}

// --- Item stock settings ----------------------------------------------------

// ListItemStockSettings GET /v1/stock/item-settings?store_id=
func (h *ProjectsHandler) ListItemStockSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var storeID uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("store_id")); raw != "" {
		store, problem := h.resolveStoreByPublic(ctx, scope, raw)
		if problem != "" {
			httpx.WriteBadRequest(w, problem)
			return
		}
		storeID = store.ID
	}
	rows, err := h.q.ListItemStockSettings(ctx, db.ListItemStockSettingsParams{
		CompanyID: scope.CompanyID,
		StoreID:   sql.NullInt64{Int64: int64(storeID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "item stock settings: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		CatalogItemID  string `json:"catalog_item_public_id"`
		ItemCode       string `json:"item_code"`
		ItemName       string `json:"item_name"`
		UnitCode       any    `json:"unit_code"`
		StoreID        any    `json:"store_public_id"`
		StoreCode      any    `json:"store_code"`
		ReorderLevel   any    `json:"reorder_level"`
		ReorderQty     any    `json:"reorder_quantity"`
		MaxLevel       any    `json:"max_level"`
		IsStocked      bool   `json:"is_stocked"`
		ReceiptMode    string `json:"receipt_mode"`
		IsControlled   bool   `json:"is_controlled"`
		BatchTracked   bool   `json:"batch_tracked"`
		ShelfLifeDays  any    `json:"shelf_life_days"`
	}
	out := make([]row, 0, len(rows))
	for _, s := range rows {
		var storePub any
		if s.StorePublicID.Valid {
			storePub = s.StorePublicID.String
		}
		out = append(out, row{
			CatalogItemID: publicID(s.ItemPublicID), ItemCode: s.ItemCode, ItemName: s.ItemName,
			UnitCode: s.UnitCode, StoreID: storePub, StoreCode: nullStr(s.StoreCode),
			ReorderLevel: nullStr(s.ReorderLevel), ReorderQty: nullStr(s.ReorderQuantity),
			MaxLevel: nullStr(s.MaxLevel), IsStocked: s.IsStocked,
			ReceiptMode: s.ReceiptMode, IsControlled: s.IsControlled,
			BatchTracked: s.BatchTracked, ShelfLifeDays: nullInt32(s.ShelfLifeDays),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"settings": out})
}

// UpsertItemStockSetting PUT /v1/stock/item-settings
// store_public_id omitted = company-wide default for the item.
func (h *ProjectsHandler) UpsertItemStockSetting(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.inventoryManager(w, r, rbac.InventoryManageStore) {
		return
	}
	var req struct {
		CatalogItemPublicID string  `json:"catalog_item_public_id"`
		StorePublicID       string  `json:"store_public_id"`
		ReorderLevel        *string `json:"reorder_level"`
		ReorderQuantity     *string `json:"reorder_quantity"`
		MaxLevel            *string `json:"max_level"`
		IsStocked           *bool   `json:"is_stocked"`
		ReceiptMode         string  `json:"receipt_mode"`
		IsControlled        *bool   `json:"is_controlled"`
		BatchTracked        *bool   `json:"batch_tracked"`
		ShelfLifeDays       *int32  `json:"shelf_life_days"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	itemBytes, ok := parsePublicIDValue(req.CatalogItemPublicID)
	if !ok {
		httpx.WriteBadRequest(w, "catalog_item_public_id is required")
		return
	}
	item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: itemBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "item is not known")
		return
	}
	var storeID sql.NullInt64
	if raw := strings.TrimSpace(req.StorePublicID); raw != "" {
		store, problem := h.resolveStoreByPublic(ctx, scope, raw)
		if problem != "" {
			httpx.WriteBadRequest(w, problem)
			return
		}
		storeID = sql.NullInt64{Int64: int64(store.ID), Valid: true}
	}
	if req.ReceiptMode != "" && req.ReceiptMode != "stock" && req.ReceiptMode != "direct_to_site" {
		httpx.WriteBadRequest(w, "receipt_mode must be stock or direct_to_site")
		return
	}
	for name, v := range map[string]*string{"reorder_level": req.ReorderLevel, "reorder_quantity": req.ReorderQuantity, "max_level": req.MaxLevel} {
		if v != nil && *v != "" {
			if _, err := decimal.NewFromString(*v); err != nil {
				httpx.WriteBadRequest(w, name+" must be a number")
				return
			}
		}
	}
	decOrNull := func(v *string) sql.NullString {
		if v == nil || strings.TrimSpace(*v) == "" {
			return sql.NullString{}
		}
		return sql.NullString{String: strings.TrimSpace(*v), Valid: true}
	}
	boolOr := func(v *bool, def bool) bool {
		if v == nil {
			return def
		}
		return *v
	}
	receiptMode := req.ReceiptMode

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		existing, err := q.GetItemStockSettingExact(ctx, db.GetItemStockSettingExactParams{
			CompanyID: scope.CompanyID, CatalogItemID: item.ID, StoreID: storeID,
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		isStocked := boolOr(req.IsStocked, item.IsStocked)
		isControlled := boolOr(req.IsControlled, false)
		batchTracked := boolOr(req.BatchTracked, false)
		if errors.Is(err, sql.ErrNoRows) {
			if receiptMode == "" {
				receiptMode = "stock"
			}
			_, err = q.InsertItemStockSetting(ctx, db.InsertItemStockSettingParams{
				CompanyID: scope.CompanyID, CatalogItemID: item.ID, StoreID: storeID,
				ReorderLevel: decOrNull(req.ReorderLevel), ReorderQuantity: decOrNull(req.ReorderQuantity),
				MaxLevel: decOrNull(req.MaxLevel), IsStocked: isStocked,
				ReceiptMode: receiptMode, IsControlled: isControlled,
				BatchTracked: batchTracked,
				ShelfLifeDays: sql.NullInt32{Int32: int32(derefInt32(req.ShelfLifeDays)), Valid: req.ShelfLifeDays != nil},
			})
			return err
		}
		mode := receiptMode
		if mode == "" {
			mode = existing.ReceiptMode
		}
		return q.UpdateItemStockSetting(ctx, db.UpdateItemStockSettingParams{
			ReorderLevel: decOrNull(req.ReorderLevel), ReorderQuantity: decOrNull(req.ReorderQuantity),
			MaxLevel: decOrNull(req.MaxLevel), IsStocked: isStocked,
			ReceiptMode: mode, IsControlled: isControlled,
			BatchTracked: batchTracked,
			ShelfLifeDays: sql.NullInt32{Int32: int32(derefInt32(req.ShelfLifeDays)), Valid: req.ShelfLifeDays != nil},
			CompanyID: scope.CompanyID, ID: existing.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "item stock setting: upsert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "saved"})
}

func derefInt32(v *int32) int32 {
	if v == nil {
		return 0
	}
	return *v
}

// --- Store locations ---------------------------------------------------------

// ListStoreLocations GET /v1/stores/{public_id}/locations
func (h *ProjectsHandler) ListStoreLocations(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	store, problem := h.resolveStoreByPublic(ctx, scope, r.PathValue("public_id"))
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	rows, err := h.q.ListStoreLocationsForStore(ctx, db.ListStoreLocationsForStoreParams{
		CompanyID: scope.CompanyID, StoreID: store.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "store locations: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	out := make([]row, 0, len(rows))
	for _, l := range rows {
		out = append(out, row{Code: l.Code, Name: l.Name})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"locations": out})
}

// CreateStoreLocation POST /v1/stores/{public_id}/locations {code,name}
func (h *ProjectsHandler) CreateStoreLocation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.inventoryManager(w, r, rbac.InventoryManageStore) {
		return
	}
	store, problem := h.resolveStoreByPublic(ctx, scope, r.PathValue("public_id"))
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	var req struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	req.Code = strings.TrimSpace(req.Code)
	req.Name = strings.TrimSpace(req.Name)
	if req.Code == "" || req.Name == "" {
		httpx.WriteBadRequest(w, "code and name are required")
		return
	}
	if _, err := h.q.CreateStoreLocationNamed(ctx, db.CreateStoreLocationNamedParams{
		CompanyID: scope.CompanyID, StoreID: store.ID, Code: req.Code, Name: req.Name,
	}); err != nil {
		httpx.WriteError(w, http.StatusConflict, "a location with that code already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "created"})
}

// DeleteStoreLocation DELETE /v1/stores/{public_id}/locations/{code}
func (h *ProjectsHandler) DeleteStoreLocation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.inventoryManager(w, r, rbac.InventoryManageStore) {
		return
	}
	store, problem := h.resolveStoreByPublic(ctx, scope, r.PathValue("public_id"))
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	code := strings.TrimSpace(r.PathValue("code"))
	if err := h.q.DeleteStoreLocation(ctx, db.DeleteStoreLocationParams{
		CompanyID: scope.CompanyID, StoreID: store.ID, Code: code,
	}); err != nil {
		slog.ErrorContext(ctx, "store location: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Unit conversions ---------------------------------------------------------

// ListUnitConversions GET /v1/catalog/items/{public_id}/unit-conversions
func (h *ProjectsHandler) ListUnitConversions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	item, ok := h.catalogItemByPublic(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	rows, err := h.q.ListUnitConversionsDetail(ctx, db.ListUnitConversionsDetailParams{
		CompanyID: scope.CompanyID, CatalogItemID: item.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "unit conversions: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		FromUnitCode string `json:"from_unit_code"`
		ToUnitCode   string `json:"to_unit_code"`
		Factor       string `json:"factor"`
	}
	out := make([]row, 0, len(rows))
	for _, c := range rows {
		out = append(out, row{FromUnitCode: c.FromUnitCode, ToUnitCode: c.ToUnitCode, Factor: c.Factor})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"conversions": out})
}

// CreateUnitConversion POST /v1/catalog/items/{public_id}/unit-conversions
// {from_unit_public_id, to_unit_public_id, factor} - factor converts FROM
// units into TO units (e.g. 1 box = 50 pieces -> from=BOX to=PCS factor=50).
func (h *ProjectsHandler) CreateUnitConversion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.inventoryManager(w, r, rbac.InventoryManageStore) {
		return
	}
	item, ok := h.catalogItemByPublic(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req struct {
		FromUnitPublicID string `json:"from_unit_public_id"`
		ToUnitPublicID   string `json:"to_unit_public_id"`
		Factor           string `json:"factor"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	fromBytes, ok1 := parsePublicIDValue(req.FromUnitPublicID)
	toBytes, ok2 := parsePublicIDValue(req.ToUnitPublicID)
	if !ok1 || !ok2 {
		httpx.WriteBadRequest(w, "from_unit_public_id and to_unit_public_id are required")
		return
	}
	fromUnit, err := h.q.GetUnitByPublicID(ctx, fromBytes)
	if err != nil {
		httpx.WriteBadRequest(w, "from unit is not known")
		return
	}
	toUnit, err := h.q.GetUnitByPublicID(ctx, toBytes)
	if err != nil {
		httpx.WriteBadRequest(w, "to unit is not known")
		return
	}
	factor := decVal(req.Factor)
	if !factor.IsPositive() {
		httpx.WriteBadRequest(w, "factor must be positive")
		return
	}
	if _, err := h.q.CreateUnitConversionRow(ctx, db.CreateUnitConversionRowParams{
		CompanyID: scope.CompanyID, CatalogItemID: item.ID,
		FromUnitID: fromUnit.ID, ToUnitID: toUnit.ID, Factor: qtyStr(factor),
	}); err != nil {
		httpx.WriteError(w, http.StatusConflict, "that conversion already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "created"})
}

// DeleteUnitConversion DELETE /v1/catalog/items/{public_id}/unit-conversions?from=&to=
func (h *ProjectsHandler) DeleteUnitConversion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.inventoryManager(w, r, rbac.InventoryManageStore) {
		return
	}
	item, ok := h.catalogItemByPublic(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	q := r.URL.Query()
	fromBytes, ok1 := parsePublicIDValue(q.Get("from"))
	toBytes, ok2 := parsePublicIDValue(q.Get("to"))
	if !ok1 || !ok2 {
		httpx.WriteBadRequest(w, "from and to unit public ids are required")
		return
	}
	fromUnit, err := h.q.GetUnitByPublicID(ctx, fromBytes)
	if err != nil {
		httpx.WriteBadRequest(w, "from unit is not known")
		return
	}
	toUnit, err := h.q.GetUnitByPublicID(ctx, toBytes)
	if err != nil {
		httpx.WriteBadRequest(w, "to unit is not known")
		return
	}
	if err := h.q.DeleteUnitConversionRow(ctx, db.DeleteUnitConversionRowParams{
		CompanyID: scope.CompanyID, CatalogItemID: item.ID,
		FromUnitID: fromUnit.ID, ToUnitID: toUnit.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "unit conversion: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (h *ProjectsHandler) catalogItemByPublic(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.CatalogItem, bool) {

	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.CatalogItem{}, false
	}
	item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "catalog item")
		} else {
			httpx.WriteInternalError(w)
		}
		return db.CatalogItem{}, false
	}
	return item, true
}

// --- Batches -----------------------------------------------------------------

// ListBatches GET /v1/stock/batches?item=
func (h *ProjectsHandler) ListBatches(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var itemID uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("item")); raw != "" {
		item, ok := h.catalogItemByPublic(ctx, w, scope, raw)
		if !ok {
			return
		}
		itemID = item.ID
	}
	rows, err := h.q.ListBatches(ctx, db.ListBatchesParams{
		CompanyID: scope.CompanyID, CatalogItemID: itemID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "batches: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		ItemCode   string  `json:"item_code"`
		BatchCode  string  `json:"batch_code"`
		ExpiryDate *string `json:"expiry_date"`
	}
	out := make([]row, 0, len(rows))
	for _, b := range rows {
		var exp *string
		if b.ExpiryDate.Valid {
			s := b.ExpiryDate.Time.Format("2006-01-02")
			exp = &s
		}
		out = append(out, row{ItemCode: b.ItemCode, BatchCode: b.BatchCode, ExpiryDate: exp})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"batches": out})
}

// CreateBatch POST /v1/stock/batches {catalog_item_public_id, batch_code, expiry_date?}
func (h *ProjectsHandler) CreateBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.inventoryManager(w, r, rbac.InventoryManageStore) {
		return
	}
	var req struct {
		CatalogItemPublicID string `json:"catalog_item_public_id"`
		BatchCode           string `json:"batch_code"`
		ExpiryDate          string `json:"expiry_date"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	item, ok := h.catalogItemByPublic(ctx, w, scope, req.CatalogItemPublicID)
	if !ok {
		return
	}
	req.BatchCode = strings.TrimSpace(req.BatchCode)
	if req.BatchCode == "" {
		httpx.WriteBadRequest(w, "batch_code is required")
		return
	}
	var expiry sql.NullTime
	if d := strings.TrimSpace(req.ExpiryDate); d != "" {
		parsed, err := time.Parse("2006-01-02", d)
		if err != nil {
			httpx.WriteBadRequest(w, "expiry_date must be YYYY-MM-DD")
			return
		}
		expiry = sql.NullTime{Time: parsed, Valid: true}
	}
	if _, err := h.q.CreateBatchRow(ctx, db.CreateBatchRowParams{
		CompanyID: scope.CompanyID, CatalogItemID: item.ID,
		BatchCode: req.BatchCode, ExpiryDate: expiry,
	}); err != nil {
		httpx.WriteError(w, http.StatusConflict, "a batch with that code already exists for this item")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "created"})
}

// --- Adjustments and opening stock --------------------------------------------

// PostStockAdjustment POST /v1/stock/adjustments
// {store_public_id, entry_type:"adjustment"|"opening", reason, lines:[{catalog_item_public_id, quantity, unit_cost?}]}
// quantity is signed for adjustments (+in/-out) and positive for opening.
// Posts straight to the ledger - adjustments are corrections, not documents.
func (h *ProjectsHandler) PostStockAdjustment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.inventoryManager(w, r, rbac.InventoryAdjust) {
		return
	}
	var req struct {
		StorePublicID string `json:"store_public_id"`
		EntryType     string `json:"entry_type"`
		Reason        string `json:"reason"`
		ProjectPublicID string `json:"project_public_id"`
		Lines         []struct {
			CatalogItemPublicID string `json:"catalog_item_public_id"`
			Quantity            string `json:"quantity"`
			UnitPublicID        string `json:"unit_public_id"`
			UnitCost            string `json:"unit_cost"`
		} `json:"lines"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	store, problem := h.resolveStoreByPublic(ctx, scope, req.StorePublicID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	entryType := strings.TrimSpace(req.EntryType)
	if entryType == "" {
		entryType = "adjustment"
	}
	if entryType != "adjustment" && entryType != "opening" {
		httpx.WriteBadRequest(w, "entry_type must be adjustment or opening")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		httpx.WriteBadRequest(w, "reason is required")
		return
	}
	if len(req.Lines) == 0 {
		httpx.WriteBadRequest(w, "at least one line is required")
		return
	}
	var projectID sql.NullInt64
	if raw := strings.TrimSpace(req.ProjectPublicID); raw != "" {
		pb, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "project_public_id is not a public id")
			return
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: pb,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "project is not known")
			return
		}
		projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}

	type resolved struct {
		itemID   uint64
		qty      decimal.Decimal
		unitID   uint64
		unitCost decimal.Decimal
	}
	lines := make([]resolved, 0, len(req.Lines))
	for i, in := range req.Lines {
		ib, ok := parsePublicIDValue(in.CatalogItemPublicID)
		if !ok {
			httpx.WriteBadRequest(w, "line "+itoa(i+1)+": catalog_item_public_id is required")
			return
		}
		item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: ib,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "line "+itoa(i+1)+": item is not known")
			return
		}
		qty := decVal(in.Quantity)
		if entryType == "opening" {
			if !qty.IsPositive() {
				httpx.WriteBadRequest(w, "line "+itoa(i+1)+": opening quantity must be positive")
				return
			}
		} else if qty.IsZero() {
			httpx.WriteBadRequest(w, "line "+itoa(i+1)+": quantity must not be zero")
			return
		}
		unitID := item.UnitID
		if raw := strings.TrimSpace(in.UnitPublicID); raw != "" {
			ub, ok := parsePublicIDValue(raw)
			if !ok {
				httpx.WriteBadRequest(w, "line "+itoa(i+1)+": unit_public_id is not a public id")
				return
			}
			unit, err := h.q.GetUnitByPublicID(ctx, ub)
			if err != nil {
				httpx.WriteBadRequest(w, "line "+itoa(i+1)+": unit is not known")
				return
			}
			unitID = unit.ID
		}
		unitCost := decVal(in.UnitCost)
		if entryType == "opening" && !unitCost.IsPositive() {
			httpx.WriteBadRequest(w, "line "+itoa(i+1)+": unit_cost is required for opening stock")
			return
		}
		lines = append(lines, resolved{itemID: item.ID, qty: qty, unitID: unitID, unitCost: unitCost})
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		for _, l := range lines {
			movementType := "adjustment_in"
			qty := l.qty
			if entryType == "opening" {
				movementType = "opening"
			} else if qty.IsNegative() {
				movementType = "adjustment_out"
			}
			if err := postStockMovement(ctx, q, scope.CompanyID, stockMovement{
				storeID: store.ID, itemID: l.itemID,
				movementType: movementType, quantity: qty,
				unitID: l.unitID, unitCost: l.unitCost,
				projectID: projectID,
				sourceType: "stock_adjustment", sourceID: 0,
				reference:      sql.NullString{String: reason, Valid: true},
				postedByUserID: scope.UserID,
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
		slog.ErrorContext(ctx, "stock adjustment: post failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "posted"})
}

// --- Cancel drafts ------------------------------------------------------------

// CancelStockIssue POST /v1/stock/issues/{public_id}/cancel
func (h *ProjectsHandler) CancelStockIssue(w http.ResponseWriter, r *http.Request) {
	h.cancelStockDoc(w, r, "issue")
}

// CancelStockReturn POST /v1/stock/returns/{public_id}/cancel
func (h *ProjectsHandler) CancelStockReturn(w http.ResponseWriter, r *http.Request) {
	h.cancelStockDoc(w, r, "return")
}

func (h *ProjectsHandler) cancelStockDoc(w http.ResponseWriter, r *http.Request, kind string) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	if kind == "issue" {
		issue, err := h.q.GetStockIssueByPublicID(ctx, db.GetStockIssueByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteNotFound(w, "stock issue")
			return
		}
		if issue.Status != "draft" {
			httpx.WriteError(w, http.StatusConflict, "only a draft issue can be cancelled")
			return
		}
		if err := h.q.UpdateStockIssueStatus(ctx, db.UpdateStockIssueStatusParams{
			Status: "cancelled", ApprovalRequestID: issue.ApprovalRequestID,
			CompanyID: scope.CompanyID, ID: issue.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "stock issue: cancel failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	} else {
		ret, err := h.q.GetStockReturnByPublicID(ctx, db.GetStockReturnByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteNotFound(w, "stock return")
			return
		}
		if ret.Status != "draft" {
			httpx.WriteError(w, http.StatusConflict, "only a draft return can be cancelled")
			return
		}
		if err := h.q.UpdateStockReturnStatus(ctx, db.UpdateStockReturnStatusParams{
			Status: "cancelled", CompanyID: scope.CompanyID, ID: ret.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "stock return: cancel failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// --- Reports -------------------------------------------------------------------

// ListReorderItems GET /v1/stock/reorder - balances at or below reorder level.
func (h *ProjectsHandler) ListReorderItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListReorderItems(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "reorder: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		StoreCode     string `json:"store_code"`
		StoreName     string `json:"store_name"`
		ItemCode      string `json:"item_code"`
		ItemName      string `json:"item_name"`
		UnitCode      any    `json:"unit_code"`
		QtyOnHand     string `json:"qty_on_hand"`
		ReorderLevel  string `json:"reorder_level"`
		ReorderQty    any    `json:"reorder_quantity"`
	}
	out := make([]row, 0, len(rows))
	for _, it := range rows {
		out = append(out, row{
			StoreCode: it.StoreCode, StoreName: it.StoreName,
			ItemCode: it.ItemCode, ItemName: it.ItemName,
			UnitCode: nullStr(it.UnitCode), QtyOnHand: it.QtyOnHand,
			ReorderLevel: nullStrStr(it.ReorderLevel), ReorderQty: nullStr(it.ReorderQuantity),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"items": out})
}

// StockValuation GET /v1/stock/valuation?store_id= - value per store.
func (h *ProjectsHandler) StockValuation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var storeID uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("store_id")); raw != "" {
		store, problem := h.resolveStoreByPublic(ctx, scope, raw)
		if problem != "" {
			httpx.WriteBadRequest(w, problem)
			return
		}
		storeID = store.ID
	}
	rows, err := h.q.ListStockValuation(ctx, db.ListStockValuationParams{
		CompanyID: scope.CompanyID, StoreID: storeID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "valuation: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		StoreCode  string `json:"store_code"`
		StoreName  string `json:"store_name"`
		QtyOnHand  string `json:"qty_on_hand"`
		StockValue string `json:"stock_value"`
		LineCount  int64  `json:"line_count"`
	}
	out := make([]row, 0, len(rows))
	total := decimal.Zero
	for _, v := range rows {
		value := sqlDecimal(v.StockValue)
		out = append(out, row{
			StoreCode: v.StoreCode, StoreName: v.StoreName,
			QtyOnHand: sqlDecimal(v.QtyOnHand), StockValue: value, LineCount: v.LineCount,
		})
		total = total.Add(decVal(value))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"stores": out, "total_value": moneyStr(total),
	})
}
