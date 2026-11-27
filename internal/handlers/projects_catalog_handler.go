package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4A: catalog categories, items and prices (doc 5.5).
//
// Categories are a materialised-path tree: the path is built from the numeric
// ids on create (a second statement inside the same transaction), and the item
// list filters a whole subtree with one LIKE. That is why deleting a category
// refuses to move its children silently - the path is the only parent pointer
// the subtree filter reads.

var itemTypes = map[string]bool{
	"material": true, "consumable": true, "tool": true,
	"equipment_hire": true, "service": true, "other": true,
}

type catalogCategoryView struct {
	PublicID   string `json:"public_id"`
	ParentID   any    `json:"parent_id"`
	Name       string `json:"name"`
	Code       any    `json:"code"`
	IsActive   bool   `json:"is_active"`
	ChildCount int64  `json:"child_count"`
}

// ListCatalogCategories GET /v1/catalog/categories
func (h *ProjectsHandler) ListCatalogCategories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	rows, err := h.q.ListCatalogCategories(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "catalog categories: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]catalogCategoryView, 0, len(rows))
	for _, c := range rows {
		out = append(out, catalogCategoryView{
			PublicID:   publicID(c.PublicID),
			ParentID:   nullInt(c.ParentID),
			Name:       c.Name,
			Code:       nullStr(c.Code),
			IsActive:   c.IsActive,
			ChildCount: c.ChildCount,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"categories": out})
}

type createCategoryRequest struct {
	ParentPublicID string `json:"parent_public_id"`
	Name           string `json:"name"`
	Code           string `json:"code"`
}

// CreateCatalogCategory POST /v1/catalog/categories
func (h *ProjectsHandler) CreateCatalogCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.CatalogManage) {
		httpx.WriteForbidden(w, rbac.CatalogManage)
		return
	}

	var req createCategoryRequest
	if !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 120 {
		httpx.WriteBadRequest(w, "name is required, 120 characters at most")
		return
	}

	var parent sql.NullInt64
	if raw := strings.TrimSpace(req.ParentPublicID); raw != "" {
		parentBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		found, err := h.q.GetCatalogCategoryByPublicID(ctx, db.GetCatalogCategoryByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  parentBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteBadRequest(w, "parent category is not a category of this company")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		parent = sql.NullInt64{Int64: int64(found.ID), Valid: true}
	}

	buf, _ := db.NewPublicID()
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateCatalogCategory(ctx, db.CreateCatalogCategoryParams{
			PublicID:  buf,
			CompanyID: scope.CompanyID,
			ParentID:  parent,
			Path:      "",
			Code:      nullIfBlank(strings.ToUpper(strings.TrimSpace(req.Code))),
			Name:      name,
			IsActive:  true,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		path := "/" + strconv.FormatInt(id, 10) + "/"
		if parent.Valid {
			parentRow, err := q.GetCatalogCategory(ctx, db.GetCatalogCategoryParams{
				CompanyID: scope.CompanyID,
				ID:        uint64(parent.Int64),
			})
			if err != nil {
				return err
			}
			path = parentRow.Path + path
		}
		return q.SetCatalogCategoryPath(ctx, db.SetCatalogCategoryPathParams{
			Path:      path,
			CompanyID: scope.CompanyID,
			ID:        uint64(id),
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "catalog category: create failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateCatalogCategory PATCH /v1/catalog/categories/{public_id}
// Rename and retire only: moving a subtree would rewrite every descendant's
// path and the item filters of each one, which the seeded 19-level standard
// tree makes a bigger decision than this endpoint should carry.
func (h *ProjectsHandler) UpdateCatalogCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.CatalogManage) {
		httpx.WriteForbidden(w, rbac.CatalogManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	category, err := h.q.GetCatalogCategoryByPublicID(ctx, db.GetCatalogCategoryByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "category")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	var req struct {
		Name     *string `json:"name"`
		Code     *string `json:"code"`
		IsActive *bool   `json:"is_active"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	name := category.Name
	if req.Name != nil {
		trimmed := strings.TrimSpace(*req.Name)
		if trimmed == "" || len(trimmed) > 120 {
			httpx.WriteBadRequest(w, "name must be 1 to 120 characters")
			return
		}
		name = trimmed
	}
	code := category.Code
	if req.Code != nil {
		code = nullIfBlank(strings.ToUpper(strings.TrimSpace(*req.Code)))
	}
	active := category.IsActive
	if req.IsActive != nil {
		active = *req.IsActive
	}

	if err := h.q.UpdateCatalogCategory(ctx, db.UpdateCatalogCategoryParams{
		Name:      name,
		Code:      code,
		IsActive:  active,
		CompanyID: scope.CompanyID,
		ID:        category.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "catalog category: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteCatalogCategory DELETE /v1/catalog/categories/{public_id}
func (h *ProjectsHandler) DeleteCatalogCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.CatalogManage) {
		httpx.WriteForbidden(w, rbac.CatalogManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	category, err := h.q.GetCatalogCategoryByPublicID(ctx, db.GetCatalogCategoryByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "category")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	children, err := h.q.CountItemsInCategory(ctx, db.CountItemsInCategoryParams{
		CompanyID:  scope.CompanyID,
		CategoryID: sql.NullInt64{Int64: int64(category.ID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "catalog category: child count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if children > 0 {
		httpx.WriteError(w, http.StatusConflict, "this category still holds items; retire it instead of deleting it")
		return
	}

	if err := h.q.DeleteCatalogCategory(ctx, db.DeleteCatalogCategoryParams{
		CompanyID: scope.CompanyID,
		ID:        category.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "catalog category: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Items ----------------------------------------------------------------------

type catalogItemView struct {
	PublicID          string `json:"public_id"`
	ItemCode          string `json:"item_code"`
	Name              string `json:"name"`
	Description       any    `json:"description"`
	Specification     any    `json:"specification"`
	CategoryID        any    `json:"category_id"`
	UnitID            uint64 `json:"unit_id"`
	ItemType          string `json:"item_type"`
	DefaultRate       string `json:"default_rate"`
	DefaultVatRate    any    `json:"default_vat_rate"`
	IsStocked         bool   `json:"is_stocked"`
	DefaultSupplierID any    `json:"default_supplier_id"`
	IsActive          bool   `json:"is_active"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

func itemToView(i db.CatalogItem) catalogItemView {
	return catalogItemView{
		PublicID:          publicID(i.PublicID),
		ItemCode:          i.ItemCode,
		Name:              i.Name,
		Description:       nullStr(i.Description),
		Specification:     nullStr(i.Specification),
		CategoryID:        nullInt(i.CategoryID),
		UnitID:            i.UnitID,
		ItemType:          i.ItemType,
		DefaultRate:       i.DefaultRate,
		DefaultVatRate:    nullStr(i.DefaultVatRate),
		IsStocked:         i.IsStocked,
		DefaultSupplierID: nullInt(i.DefaultSupplierID),
		IsActive:          i.IsActive,
		CreatedAt:         timeRFC3339(i.CreatedAt),
		UpdatedAt:         timeRFC3339(i.UpdatedAt),
	}
}

type catalogItemRequest struct {
	ItemCode             string `json:"item_code"`
	Name                 string `json:"name"`
	Description          string `json:"description"`
	Specification        string `json:"specification"`
	CategoryPublicID     string `json:"category_public_id"`
	UnitPublicID         string `json:"unit_public_id"`
	ItemType             string `json:"item_type"`
	DefaultRate          string `json:"default_rate"`
	DefaultVatRate       string `json:"default_vat_rate"`
	IsStocked            *bool  `json:"is_stocked"`
	DefaultSupplierPubID string `json:"default_supplier_public_id"`
}

// build resolves references and validates; the zero-value UnitID is left for
// the caller to reject when a create omits the unit.
func (req *catalogItemRequest) build(ctx context.Context, h *ProjectsHandler, companyID uint64) (
	name, description, specification string, categoryID sql.NullInt64, unitID uint64, itemType sql.NullString,
	defaultRate, defaultVat sql.NullString, stocked bool, supplierID sql.NullInt64, problem string) {

	name = strings.TrimSpace(req.Name)
	if name == "" || len(name) > 200 {
		return "", "", "", categoryID, 0, itemType, defaultRate, defaultVat, stocked, supplierID,
			"name is required, 200 characters at most"
	}
	description = strings.TrimSpace(req.Description)
	specification = strings.TrimSpace(req.Specification)

	if raw := strings.TrimSpace(req.CategoryPublicID); raw != "" {
		catBytes, err := db.UUIDBytes(raw)
		if err != nil {
			return name, description, specification, categoryID, 0, itemType, defaultRate, defaultVat, stocked, supplierID,
				"category_public_id is not a public id"
		}
		category, err := h.q.GetCatalogCategoryByPublicID(ctx, db.GetCatalogCategoryByPublicIDParams{
			CompanyID: companyID, PublicID: catBytes})
		if err != nil {
			return name, description, specification, categoryID, 0, itemType, defaultRate, defaultVat, stocked, supplierID,
				"category is not a category of this company"
		}
		categoryID = sql.NullInt64{Int64: int64(category.ID), Valid: true}
	}

	// The unit arrives as the short code a purchaser types (bag, m3), not the
	// public id: the seeded catalogue is shared language and codes are unique
	// per company.
	unitCode := strings.ToLower(strings.TrimSpace(req.UnitPublicID))
	if unitCode == "" {
		return name, description, specification, categoryID, 0, itemType, defaultRate, defaultVat, stocked, supplierID,
			"unit is required"
	}
	unit, err := h.q.GetUnitByCode(ctx, db.GetUnitByCodeParams{
		Code:      unitCode,
		CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
	})
	if err != nil {
		return name, description, specification, categoryID, 0, itemType, defaultRate, defaultVat, stocked, supplierID,
			"unit code is not a unit of this company"
	}
	unitID = unit.ID

	itemType = nullIfBlank(strings.TrimSpace(req.ItemType))
	if itemType.Valid && !itemTypes[itemType.String] {
		return name, description, specification, categoryID, unitID, itemType, defaultRate, defaultVat, stocked, supplierID,
			"item_type must be material, consumable, tool, equipment_hire, service or other"
	}

	rate := strings.TrimSpace(req.DefaultRate)
	if rate == "" {
		rate = "0"
	}
	if !approvalAmountPattern.MatchString(rate) {
		return name, description, specification, categoryID, unitID, itemType, defaultRate, defaultVat, stocked, supplierID,
			"default_rate must be a non-negative number"
	}
	defaultRate = sql.NullString{String: rate, Valid: true}

	if raw := strings.TrimSpace(req.DefaultVatRate); raw != "" {
		if !approvalAmountPattern.MatchString(raw) {
			return name, description, specification, categoryID, unitID, itemType, defaultRate, defaultVat, stocked, supplierID,
				"default_vat_rate must be a number"
		}
		defaultVat = sql.NullString{String: raw, Valid: true}
	}

	stocked = req.IsStocked != nil && *req.IsStocked

	if raw := strings.TrimSpace(req.DefaultSupplierPubID); raw != "" {
		supBytes, err := db.UUIDBytes(raw)
		if err != nil {
			return name, description, specification, categoryID, unitID, itemType, defaultRate, defaultVat, stocked, supplierID,
				"default_supplier_public_id is not a public id"
		}
		supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
			CompanyID: companyID, PublicID: supBytes})
		if err != nil {
			return name, description, specification, categoryID, unitID, itemType, defaultRate, defaultVat, stocked, supplierID,
				"supplier is not a supplier of this company"
		}
		supplierID = sql.NullInt64{Int64: int64(supplier.ID), Valid: true}
	}
	return name, description, specification, categoryID, unitID, itemType, defaultRate, defaultVat, stocked, supplierID, ""
}

// ListCatalogItems GET /v1/catalog/items
func (h *ProjectsHandler) ListCatalogItems(w http.ResponseWriter, r *http.Request) {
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

	var categoryPath any
	if raw := strings.TrimSpace(first(r.URL.Query(), "category")); raw != "" {
		catBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		category, err := h.q.GetCatalogCategoryByPublicID(ctx, db.GetCatalogCategoryByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  catBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "category")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		categoryPath = category.Path
	}

	var itemType sql.NullString
	if raw := strings.TrimSpace(first(r.URL.Query(), "type")); raw != "" {
		if !itemTypes[raw] {
			httpx.WriteBadRequest(w, "unknown item type")
			return
		}
		itemType = sql.NullString{String: raw, Valid: true}
	}

	activeOnly := int64(1)
	if first(r.URL.Query(), "status") == "all" {
		activeOnly = 0
	}

	var search any
	if term := strings.TrimSpace(first(r.URL.Query(), "search")); term != "" {
		search = term
	}

	listParams := db.ListCatalogItemsParams{
		CompanyID:    scope.CompanyID,
		CategoryPath: categoryPath,
		ItemType:     itemType,
		ActiveOnly:   activeOnly,
		Search:       search,
		Limit:        int32(page.Limit),
		Offset:       int32(page.Offset),
	}
	rows, err := h.q.ListCatalogItems(ctx, listParams)
	if err != nil {
		slog.ErrorContext(ctx, "catalog items: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountCatalogItems(ctx, db.CountCatalogItemsParams{
		CompanyID:    scope.CompanyID,
		CategoryPath: categoryPath,
		ItemType:     itemType,
		ActiveOnly:   activeOnly,
		Search:       search,
	})
	if err != nil {
		slog.ErrorContext(ctx, "catalog items: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]catalogItemView, 0, len(rows))
	for _, i := range rows {
		views = append(views, itemToView(i))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"items": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreateCatalogItem POST /v1/catalog/items
func (h *ProjectsHandler) CreateCatalogItem(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.CatalogManage) {
		httpx.WriteForbidden(w, rbac.CatalogManage)
		return
	}

	var req catalogItemRequest
	if !decodeBody(w, r, &req) {
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.ItemCode))
	if code == "" || len(code) > 40 {
		httpx.WriteBadRequest(w, "item_code is required, 40 characters at most")
		return
	}

	name, description, specification, categoryID, unitID, itemType,
		defaultRate, defaultVat, stocked, supplierID, problem := req.build(ctx, h, scope.CompanyID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	rate := "0"
	if defaultRate.Valid {
		rate = defaultRate.String
	}

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateCatalogItem(ctx, db.CreateCatalogItemParams{
		PublicID:          buf,
		CompanyID:         scope.CompanyID,
		ItemCode:          code,
		Name:              name,
		Description:       nullIfBlank(description),
		Specification:     nullIfBlank(specification),
		CategoryID:        categoryID,
		UnitID:            unitID,
		ItemType:          itemType,
		DefaultRate:       rate,
		DefaultVatRate:    defaultVat,
		IsStocked:         stocked,
		DefaultSupplierID: supplierID,
		IsActive:          true,
	}); err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "an item with that code already exists")
			return
		}
		slog.ErrorContext(ctx, "catalog item: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionCatalogItemCreate, EntityCatalogItem, publicID(buf),
		map[string]interface{}{"item_code": code})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// GetCatalogItem GET /v1/catalog/items/{public_id}
func (h *ProjectsHandler) GetCatalogItem(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "catalog item")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, itemToView(item))
}

// UpdateCatalogItem PATCH /v1/catalog/items/{public_id}
func (h *ProjectsHandler) UpdateCatalogItem(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.CatalogManage) {
		httpx.WriteForbidden(w, rbac.CatalogManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "catalog item")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	var req catalogItemRequest
	if !decodeBody(w, r, &req) {
		return
	}
	// Fill the untouched parts from the stored row so build() validates the
	// whole resulting state rather than a half-body.
	if req.Name == "" {
		req.Name = item.Name
	}
	if req.UnitPublicID == "" {
		unit, err := h.q.GetUnit(ctx, db.GetUnitParams{
			ID:        item.UnitID,
			CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
		})
		if err != nil {
			httpx.WriteBadRequest(w, "unit_public_id is required")
			return
		}
		req.UnitPublicID = unit.Code
	}
	if req.DefaultRate == "" {
		req.DefaultRate = item.DefaultRate
	}

	name, description, specification, categoryID, unitID, itemType,
		defaultRate, defaultVat, stocked, supplierID, problem := req.build(ctx, h, scope.CompanyID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	if req.CategoryPublicID == "" {
		categoryID = item.CategoryID
	}
	if req.ItemType == "" {
		itemType = sql.NullString{String: item.ItemType, Valid: item.ItemType != ""}
	}
	if req.IsStocked == nil {
		stocked = item.IsStocked
	}
	if req.DefaultSupplierPubID == "" {
		supplierID = item.DefaultSupplierID
	}
	if req.DefaultVatRate == "" {
		defaultVat = item.DefaultVatRate
	}

	rate := item.DefaultRate
	if defaultRate.Valid {
		rate = defaultRate.String
	}

	if err := h.q.UpdateCatalogItem(ctx, db.UpdateCatalogItemParams{
		Name:              name,
		Description:       nullIfBlank(description),
		Specification:     nullIfBlank(specification),
		CategoryID:        categoryID,
		UnitID:            unitID,
		ItemType:          itemType,
		DefaultRate:       rate,
		DefaultVatRate:    defaultVat,
		IsStocked:         stocked,
		DefaultSupplierID: supplierID,
		IsActive:          item.IsActive,
		CompanyID:         scope.CompanyID,
		ID:                item.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "catalog item: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionCatalogItemUpdate, EntityCatalogItem, publicID(item.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// --- Price history -----------------------------------------------------------------

type itemPriceView struct {
	PublicID     string `json:"public_id"`
	SupplierName any    `json:"supplier_name"`
	UnitPrice    string `json:"unit_price"`
	Currency     string `json:"currency"`
	ValidFrom    string `json:"valid_from"`
	ValidTo      any    `json:"valid_to"`
	Source       string `json:"source"`
}

// ListCatalogItemPrices GET /v1/catalog/items/{public_id}/prices
func (h *ProjectsHandler) ListCatalogItemPrices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "catalog item")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListCatalogItemPrices(ctx, db.ListCatalogItemPricesParams{
		CompanyID:     scope.CompanyID,
		CatalogItemID: item.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "item prices: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]itemPriceView, 0, len(rows))
	for _, p := range rows {
		out = append(out, itemPriceView{
			PublicID:     publicID(item.PublicID) + "-" + strconv.FormatUint(p.ID, 10),
			SupplierName: nullStr(p.SupplierName),
			UnitPrice:    p.UnitPrice,
			Currency:     p.Currency,
			ValidFrom:    dateOnly(p.ValidFrom),
			ValidTo:      nullDate(p.ValidTo),
			Source:       p.Source,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"prices": out})
}

type addItemPriceRequest struct {
	SupplierPublicID string `json:"supplier_public_id"`
	UnitPrice        string `json:"unit_price"`
	ValidFrom        string `json:"valid_from"`
	ValidTo          string `json:"valid_to"`
}

// AddCatalogItemPrice POST /v1/catalog/items/{public_id}/prices
// The manual source exists for the price a purchaser learned on a phone call;
// quotation and PO prices are written by their own flows in 4C.
func (h *ProjectsHandler) AddCatalogItemPrice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.CatalogManage) {
		httpx.WriteForbidden(w, rbac.CatalogManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "catalog item")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	var req addItemPriceRequest
	if !decodeBody(w, r, &req) {
		return
	}
	price := strings.TrimSpace(req.UnitPrice)
	if !approvalAmountPattern.MatchString(price) {
		httpx.WriteBadRequest(w, "unit_price must be a non-negative number")
		return
	}
	from, err := parseDateField("valid_from", req.ValidFrom)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !from.Valid {
		from = sql.NullTime{Time: tenantNow(), Valid: true}
	}
	to, err := parseDateField("valid_to", req.ValidTo)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	var supplierID sql.NullInt64
	if raw := strings.TrimSpace(req.SupplierPublicID); raw != "" {
		supBytes, err := db.UUIDBytes(raw)
		if err != nil {
			httpx.WriteBadRequest(w, "supplier_public_id is not a public id")
			return
		}
		supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  supBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteBadRequest(w, "supplier is not a supplier of this company")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		supplierID = sql.NullInt64{Int64: int64(supplier.ID), Valid: true}
	}

	if _, err := h.q.InsertCatalogItemPrice(ctx, db.InsertCatalogItemPriceParams{
		CompanyID:     scope.CompanyID,
		CatalogItemID: item.ID,
		SupplierID:    supplierID,
		UnitPrice:     price,
		Currency:      "MWK",
		ValidFrom:     from.Time,
		ValidTo:       to,
		Source:        "manual",
	}); err != nil {
		slog.ErrorContext(ctx, "item price: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "recorded"})
}

// --- Item import (doc 5.5) -------------------------------------------------------

const catalogImportMaxBytes = 20 << 20

type catalogImportError struct {
	Row     int    `json:"row"`
	Message string `json:"message"`
}

type catalogImportResult struct {
	Imported int                  `json:"imported"`
	Skipped  int                  `json:"skipped"`
	Errors   []catalogImportError `json:"errors"`
}

type catalogImportItem struct {
	code        string
	name        string
	description string
	categoryID  sql.NullInt64
	unitID      uint64
	rate        string
}

// ImportCatalogItems POST /v1/catalog/items/import (multipart)
//
// Purchasers keep their vocabulary in a spreadsheet, so the catalogue takes one
// back the way the BOQ importer does: every row is parsed, every problem is
// reported with its line number, and only the rows that pass are written - in
// one transaction, so a half-imported catalogue cannot exist. Unknown units and
// categories are reported, never minted: the seeded units are the company's
// shared language.
//
// Columns, in order: item code, name, category, unit, description, default rate.
// The category and rate columns are optional; the rest must resolve.
func (h *ProjectsHandler) ImportCatalogItems(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.CatalogManage) {
		httpx.WriteForbidden(w, rbac.CatalogManage)
		return
	}

	if err := r.ParseMultipartForm(catalogImportMaxBytes); err != nil {
		httpx.WriteBadRequest(w, "multipart upload could not be read: "+err.Error())
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	file, header, err := r.FormFile(uploadFormFile)
	if err != nil {
		httpx.WriteBadRequest(w, "a .csv or .xlsx file is required in the form field 'file'")
		return
	}
	defer file.Close()

	// The extension is the primary signal; the declared content type is the
	// fallback for a client that named the part unhelpfully.
	name := strings.ToLower(strings.TrimSpace(header.Filename))
	contentType := strings.ToLower(header.Header.Get("Content-Type"))
	isCSV := strings.HasSuffix(name, ".csv") || strings.Contains(contentType, "csv")
	isWorkbook := strings.HasSuffix(name, ".xlsx") || strings.HasSuffix(name, ".xlsm") ||
		strings.Contains(contentType, "spreadsheetml")
	if !isCSV && !isWorkbook {
		httpx.WriteBadRequest(w, "only .csv and .xlsx files are supported")
		return
	}

	buf := &bytes.Buffer{}
	n, err := io.Copy(buf, io.LimitReader(file, catalogImportMaxBytes+1))
	if err != nil || n > catalogImportMaxBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the file is larger than 20 MB")
		return
	}

	var rows [][]string
	if isWorkbook {
		f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
		if err != nil {
			httpx.WriteBadRequest(w, "the workbook could not be opened: "+err.Error())
			return
		}
		defer f.Close()
		sheets := f.GetSheetList()
		if len(sheets) == 0 {
			httpx.WriteBadRequest(w, "the workbook has no sheets")
			return
		}
		rows, err = f.GetRows(sheets[0])
		if err != nil {
			httpx.WriteBadRequest(w, "the workbook could not be read: "+err.Error())
			return
		}
	} else {
		reader := csv.NewReader(bytes.NewReader(buf.Bytes()))
		reader.FieldsPerRecord = -1
		reader.TrimLeadingSpace = true
		rows, err = reader.ReadAll()
		if err != nil {
			httpx.WriteBadRequest(w, "the CSV could not be read: "+err.Error())
			return
		}
	}

	units, err := buildUnitIndex(ctx, h.q, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "catalog import: unit index failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	categories, err := h.q.ListCatalogCategories(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "catalog import: categories failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	catID := make(map[string]uint64, len(categories)*2)
	for _, c := range categories {
		catID[strings.ToLower(strings.TrimSpace(c.Name))] = c.ID
		if c.Code.Valid {
			catID[strings.ToLower(strings.TrimSpace(c.Code.String))] = c.ID
		}
	}

	problems := make([]catalogImportError, 0)
	valid := make([]catalogImportItem, 0, len(rows))
	seen := make(map[string]bool, len(rows))

	for i, row := range rows {
		lineNo := i + 1
		if i == 0 && looksLikeCatalogHeader(row) {
			continue
		}
		if catalogRowBlank(row) {
			continue
		}
		code := strings.ToUpper(catalogCell(row, 0))
		name := catalogCell(row, 1)
		category := catalogCell(row, 2)
		unit := catalogCell(row, 3)
		description := catalogCell(row, 4)
		rateRaw := catalogCell(row, 5)

		if code == "" || len(code) > 40 {
			problems = append(problems, catalogImportError{Row: lineNo,
				Message: "item code is required, 40 characters at most"})
			continue
		}
		if name == "" || len(name) > 200 {
			problems = append(problems, catalogImportError{Row: lineNo,
				Message: "name is required, 200 characters at most"})
			continue
		}
		if seen[code] {
			problems = append(problems, catalogImportError{Row: lineNo,
				Message: "duplicate item code " + code + " in this file"})
			continue
		}
		if _, err := h.q.GetCatalogItemByCode(ctx, db.GetCatalogItemByCodeParams{
			CompanyID: scope.CompanyID, ItemCode: code,
		}); err == nil {
			problems = append(problems, catalogImportError{Row: lineNo,
				Message: "item code " + code + " already exists"})
			continue
		} else if !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "catalog import: code lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		seen[code] = true

		rate := "0"
		if rateRaw != "" {
			cleaned := strings.NewReplacer(",", "", " ", "", "\u00a0", "").Replace(rateRaw)
			amount, err := decimal.NewFromString(cleaned)
			if err != nil || amount.IsNegative() {
				problems = append(problems, catalogImportError{Row: lineNo,
					Message: "default rate '" + rateRaw + "' is not a non-negative number"})
				continue
			}
			rate = amount.String()
		}

		if unit == "" {
			problems = append(problems, catalogImportError{Row: lineNo, Message: "unit is required"})
			continue
		}
		unitID, ok := units.resolve(unit)
		if !ok {
			problems = append(problems, catalogImportError{Row: lineNo,
				Message: "unknown unit '" + unit + "' - map it to an existing unit or add it first"})
			continue
		}

		var categoryID sql.NullInt64
		if category != "" {
			id, ok := catID[strings.ToLower(category)]
			if !ok {
				problems = append(problems, catalogImportError{Row: lineNo,
					Message: "unknown category '" + category + "' - add it in the catalogue first"})
				continue
			}
			categoryID = sql.NullInt64{Int64: int64(id), Valid: true}
		}

		valid = append(valid, catalogImportItem{
			code: code, name: name, description: description,
			categoryID: categoryID, unitID: unitID, rate: rate,
		})
	}

	imported := 0
	if len(valid) > 0 {
		err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
			for _, it := range valid {
				pub, _ := db.NewPublicID()
				if _, err := q.CreateCatalogItem(ctx, db.CreateCatalogItemParams{
					PublicID:    pub,
					CompanyID:   scope.CompanyID,
					ItemCode:    it.code,
					Name:        it.name,
					Description: nullIfBlank(it.description),
					CategoryID:  it.categoryID,
					UnitID:      it.unitID,
					ItemType:    sql.NullString{String: "material", Valid: true},
					DefaultRate: it.rate,
					IsActive:    true,
				}); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			slog.ErrorContext(ctx, "catalog import: transaction failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		imported = len(valid)
	}

	h.auditOf(r, scope, ActionCatalogItemImport, EntityCatalogItem, "",
		map[string]interface{}{"imported": imported, "skipped": len(problems)})
	httpx.WriteSuccess(w, http.StatusOK, catalogImportResult{
		Imported: imported,
		Skipped:  len(problems),
		Errors:   problems,
	})
}

// catalogCell reads one field of an uploaded row, trimmed.
func catalogCell(row []string, idx int) string {
	if idx >= 0 && idx < len(row) {
		return strings.TrimSpace(row[idx])
	}
	return ""
}

// catalogRowBlank is true when every field is whitespace, so the spacer rows a
// sheet often carries do not become errors.
func catalogRowBlank(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// looksLikeCatalogHeader skips a captions row without treating it as data.
func looksLikeCatalogHeader(row []string) bool {
	first := strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.ToLower(catalogCell(row, 0)))
	if first == "itemcode" || first == "code" {
		return true
	}
	return strings.EqualFold(catalogCell(row, 1), "name")
}
