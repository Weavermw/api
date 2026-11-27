package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hrsec"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4A: suppliers (doc 5.2).
//
// A new supplier is born pending and enters the approval engine with amount 0:
// registration is approved by whoever the supplier_registration rule names, and
// a company that deletes the rule approves instantly through the same path.
// Bank and mobile numbers are sealed with the HR field cipher, the same tool
// the national ID uses, because a payment number pasted into a spreadsheet
// travels further than any HR file does.

var supplierKinds = map[string]bool{
	"material_supplier": true, "service_provider": true, "subcontractor": true,
	"equipment_hire": true, "other": true,
}

var whtCategories = map[string]bool{"none": true, "goods": true, "contractor": true, "service": true}

var paymentMethods = map[string]bool{"bank": true, "airtel_money": true, "tnm_mpamba": true}

type supplierView struct {
	PublicID           string `json:"public_id"`
	SupplierCode       string `json:"supplier_code"`
	Name               string `json:"name"`
	TradingName        any    `json:"trading_name"`
	SupplierKind       string `json:"supplier_kind"`
	Tpin               any    `json:"tpin"`
	VatRegistered      bool   `json:"vat_registered"`
	VatNumber          any    `json:"vat_number"`
	RegistrationNumber any    `json:"registration_number"`
	Email              any    `json:"email"`
	Phone              any    `json:"phone"`
	AddressLine        any    `json:"address_line"`
	City               any    `json:"city"`
	District           any    `json:"district"`
	PaymentTermsDays   int32  `json:"payment_terms_days"`
	WhtCategory        string `json:"wht_category"`
	WhtRateOverride    any    `json:"wht_rate_override"`
	Status             string `json:"status"`
	StatusReason       any    `json:"status_reason"`
	RatingAvg          any    `json:"rating_avg"`
	Notes              any    `json:"notes"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

func supplierToView(s db.Supplier) supplierView {
	return supplierView{
		PublicID:           publicID(s.PublicID),
		SupplierCode:       s.SupplierCode,
		Name:               s.Name,
		TradingName:        nullStr(s.TradingName),
		SupplierKind:       s.SupplierKind,
		Tpin:               nullStr(s.Tpin),
		VatRegistered:      s.VatRegistered,
		VatNumber:          nullStr(s.VatNumber),
		RegistrationNumber: nullStr(s.RegistrationNumber),
		Email:              nullStr(s.Email),
		Phone:              nullStr(s.Phone),
		AddressLine:        nullStr(s.AddressLine),
		City:               nullStr(s.City),
		District:           nullStr(s.District),
		PaymentTermsDays:   s.PaymentTermsDays,
		WhtCategory:        s.WhtCategory,
		WhtRateOverride:    nullStr(s.WhtRateOverride),
		Status:             s.Status,
		StatusReason:       nullStr(s.StatusReason),
		RatingAvg:          nullStr(s.RatingAvg),
		Notes:              nullStr(s.Notes),
		CreatedAt:          timeRFC3339(s.CreatedAt),
		UpdatedAt:          timeRFC3339(s.UpdatedAt),
	}
}

// ListSuppliers GET /v1/suppliers
func (h *ProjectsHandler) ListSuppliers(w http.ResponseWriter, r *http.Request) {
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

	var status sql.NullString
	switch raw := first(r.URL.Query(), "status"); raw {
	case "", "all":
	case "pending", "approved", "suspended", "blacklisted":
		status = sql.NullString{String: raw, Valid: true}
	default:
		httpx.WriteBadRequest(w, "status must be pending, approved, suspended, blacklisted or all")
		return
	}

	var kind sql.NullString
	if raw := strings.TrimSpace(first(r.URL.Query(), "kind")); raw != "" {
		if !supplierKinds[raw] {
			httpx.WriteBadRequest(w, "unknown supplier kind")
			return
		}
		kind = sql.NullString{String: raw, Valid: true}
	}

	var categoryID sql.NullInt64
	if raw := strings.TrimSpace(first(r.URL.Query(), "category")); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		category, err := h.q.GetSupplierCategoryByPublicID(ctx, db.GetSupplierCategoryByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "supplier category")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		categoryID = sql.NullInt64{Int64: int64(category.ID), Valid: true}
	}

	var search any
	if term := strings.TrimSpace(first(r.URL.Query(), "search")); term != "" {
		search = term
	}

	rows, err := h.q.ListSuppliers(ctx, db.ListSuppliersParams{
		CompanyID:    scope.CompanyID,
		Status:       status,
		SupplierKind: kind,
		CategoryID:   categoryID,
		Search:       search,
		Limit:        int32(page.Limit),
		Offset:       int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list suppliers: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSuppliers(ctx, db.CountSuppliersParams{
		CompanyID:    scope.CompanyID,
		Status:       status,
		SupplierKind: kind,
		CategoryID:   categoryID,
		Search:       search,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list suppliers: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]supplierView, 0, len(rows))
	for _, row := range rows {
		views = append(views, supplierToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"suppliers": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

type supplierRequest struct {
	Name               string `json:"name"`
	TradingName        string `json:"trading_name"`
	SupplierKind       string `json:"supplier_kind"`
	Tpin               string `json:"tpin"`
	VatRegistered      *bool  `json:"vat_registered"`
	VatNumber          string `json:"vat_number"`
	RegistrationNumber string `json:"registration_number"`
	Email              string `json:"email"`
	Phone              string `json:"phone"`
	AddressLine        string `json:"address_line"`
	City               string `json:"city"`
	District           string `json:"district"`
	PaymentTermsDays   *int32 `json:"payment_terms_days"`
	WhtCategory        string `json:"wht_category"`
	WhtRateOverride    string `json:"wht_rate_override"`
	Notes              string `json:"notes"`
}

func (req *supplierRequest) validate() (db.CreateSupplierParams, string) {
	var p db.CreateSupplierParams
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 200 {
		return p, "name is required, 200 characters at most"
	}
	p.Name = req.Name
	p.TradingName = nullIfBlank(strings.TrimSpace(req.TradingName))

	kind := strings.TrimSpace(req.SupplierKind)
	if kind == "" {
		kind = "material_supplier"
	}
	if !supplierKinds[kind] {
		return p, "supplier_kind must be material_supplier, service_provider, subcontractor, equipment_hire or other"
	}
	p.SupplierKind = kind

	p.Tpin = nullIfBlank(strings.ToUpper(strings.TrimSpace(req.Tpin)))
	p.VatRegistered = req.VatRegistered != nil && *req.VatRegistered
	p.VatNumber = nullIfBlank(strings.TrimSpace(req.VatNumber))
	p.RegistrationNumber = nullIfBlank(strings.TrimSpace(req.RegistrationNumber))
	p.Email = nullIfBlank(strings.ToLower(strings.TrimSpace(req.Email)))
	p.Phone = nullIfBlank(strings.TrimSpace(req.Phone))
	p.AddressLine = nullIfBlank(strings.TrimSpace(req.AddressLine))
	p.City = nullIfBlank(strings.TrimSpace(req.City))
	p.District = nullIfBlank(strings.TrimSpace(req.District))

	terms := int32(30)
	if req.PaymentTermsDays != nil {
		terms = *req.PaymentTermsDays
	}
	if terms < 0 || terms > 365 {
		return p, "payment_terms_days must be between 0 and 365"
	}
	p.PaymentTermsDays = terms

	wht := strings.TrimSpace(req.WhtCategory)
	if wht == "" {
		wht = "goods"
	}
	if !whtCategories[wht] {
		return p, "wht_category must be none, goods, contractor or service"
	}
	p.WhtCategory = wht
	if raw := strings.TrimSpace(req.WhtRateOverride); raw != "" {
		if !approvalAmountPattern.MatchString(raw) {
			return p, "wht_rate_override must be a number"
		}
		p.WhtRateOverride = sql.NullString{String: raw, Valid: true}
	}
	p.Notes = nullIfBlank(strings.TrimSpace(req.Notes))
	p.Status = "pending"
	return p, ""
}

// CreateSupplier POST /v1/suppliers
//
// The register row and its approval request are one transaction: a supplier
// that exists but was never submitted could sit pending forever with nobody
// knowing it should have been reviewed.
func (h *ProjectsHandler) CreateSupplier(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}

	var req supplierRequest
	if !decodeBody(w, r, &req) {
		return
	}
	params, problem := req.validate()
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	if params.Tpin.Valid {
		existing, err := h.q.GetSupplierByTPIN(ctx, db.GetSupplierByTPINParams{
			CompanyID: scope.CompanyID,
			Tpin:      params.Tpin,
		})
		if err == nil && existing.ID > 0 {
			httpx.WriteError(w, http.StatusConflict, "a supplier with that TPIN already exists")
			return
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "create supplier: TPIN check failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}

	var created db.Supplier
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		code, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesSupplier, "")
		if err != nil {
			return err
		}
		buf, _ := db.NewPublicID()
		params.PublicID = buf
		params.CompanyID = scope.CompanyID
		params.SupplierCode = code

		result, err := q.CreateSupplier(ctx, params)
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		// Registration approval is about trust, not money, so the banded amount
		// is a constant and only the approver identity varies by company.
		if _, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntitySupplier, uint64(id), sql.NullInt64{}, "0"); err != nil {
			return err
		}
		created, err = q.GetSupplierByID(ctx, db.GetSupplierByIDParams{CompanyID: scope.CompanyID, ID: uint64(id)})
		return err
	})
	if err != nil {
		if writeApprovalRuleError(w, err) {
			return
		}
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a supplier with that TPIN already exists")
			return
		}
		slog.ErrorContext(ctx, "create supplier: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionSupplierCreate, EntitySupplier, publicID(created.PublicID),
		map[string]interface{}{"supplier_code": created.SupplierCode})
	httpx.WriteSuccess(w, http.StatusCreated, supplierToView(created))
}

func (h *ProjectsHandler) loadSupplier(ctx context.Context, w http.ResponseWriter, companyID uint64, idBytes []byte) (db.Supplier, bool) {
	supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{CompanyID: companyID, PublicID: idBytes})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "supplier")
			return db.Supplier{}, false
		}
		slog.ErrorContext(ctx, "load supplier: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.Supplier{}, false
	}
	return supplier, true
}

// paymentAccountView hides the sealed numbers by default: what every list
// caller sees is the bank, the name on it and the last four digits, which is
// enough to recognise an account and not enough to pay into the wrong one.
type paymentAccountView struct {
	PublicID      string `json:"public_id"`
	Method        string `json:"method"`
	BankName      any    `json:"bank_name"`
	Branch        any    `json:"branch"`
	AccountName   any    `json:"account_name"`
	AccountNumber any    `json:"account_number,omitempty"`
	AccountLast4  any    `json:"account_last4"`
	MobileNumber  any    `json:"mobile_number,omitempty"`
	MobileLast4   any    `json:"mobile_last4"`
	IsPrimary     bool   `json:"is_primary"`
	IsActive      bool   `json:"is_active"`
}

func paymentAccountToView(a db.SupplierPaymentAccount, openNumber, openMobile string, reveal bool) paymentAccountView {
	view := paymentAccountView{
		PublicID:    publicID(a.PublicID),
		Method:      a.Method,
		BankName:    nullStr(a.BankName),
		Branch:      nullStr(a.Branch),
		AccountName: nullStr(a.AccountName),
		IsPrimary:   a.IsPrimary,
		IsActive:    a.IsActive,
	}
	if a.AccountLast4.Valid {
		view.AccountLast4 = "••••" + a.AccountLast4.String
	}
	if reveal {
		if openNumber != "" {
			view.AccountNumber = openNumber
		}
		if openMobile != "" {
			view.MobileNumber = openMobile
			view.MobileLast4 = "••••" + hrsec.Last4(openMobile)
		}
	}
	return view
}

// GetSupplier GET /v1/suppliers/{public_id}
//
// Full bank and mobile numbers are returned only to a caller holding
// suppliers.view_bank, and every such read is audited - the same rule as a
// national ID on an employee record.
func (h *ProjectsHandler) GetSupplier(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	reveal := h.callerHas(ctx, rbac.SuppliersViewBank)

	contacts, err := h.q.ListSupplierContacts(ctx, db.ListSupplierContactsParams{
		CompanyID: scope.CompanyID, SupplierID: supplier.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	accounts, err := h.q.ListSupplierPaymentAccounts(ctx, db.ListSupplierPaymentAccountsParams{
		CompanyID: scope.CompanyID, SupplierID: supplier.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	categories, err := h.q.ListSupplierCategoryLinks(ctx, db.ListSupplierCategoryLinksParams{
		CompanyID: scope.CompanyID, SupplierID: supplier.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	contactViews := make([]supplierContactView, 0, len(contacts))
	for _, c := range contacts {
		contactViews = append(contactViews, supplierContactToView(c))
	}

	accountViews := make([]paymentAccountView, 0, len(accounts))
	for _, a := range accounts {
		var openNumber, openMobile string
		if reveal {
			if a.AccountNumberEnc.Valid {
				opened, err := h.hrFields.Open(a.AccountNumberEnc.String)
				if err != nil {
					slog.ErrorContext(ctx, "supplier bank number unreadable", "account", publicID(a.PublicID), "error", err)
				} else {
					openNumber = opened
				}
			}
			if a.MobileNumberEnc.Valid {
				opened, err := h.hrFields.Open(a.MobileNumberEnc.String)
				if err != nil {
					slog.ErrorContext(ctx, "supplier mobile number unreadable", "account", publicID(a.PublicID), "error", err)
				} else {
					openMobile = opened
				}
			}
		}
		accountViews = append(accountViews, paymentAccountToView(a, openNumber, openMobile, reveal))
	}
	if reveal {
		h.auditOf(r, scope, ActionSupplierBankUpdate, EntitySupplier, publicID(supplier.PublicID),
			map[string]interface{}{"read": true})
	}

	approval, err := h.q.GetLatestApprovalRequestForEntity(ctx, db.GetLatestApprovalRequestForEntityParams{
		CompanyID:  scope.CompanyID,
		EntityType: sql.NullString{String: ApprovalEntitySupplier, Valid: true},
		EntityID:   supplier.ID,
	})
	approvalStatus := any(nil)
	if err == nil {
		approvalStatus = approval.Status
	} else if !errors.Is(err, sql.ErrNoRows) {
		slog.ErrorContext(ctx, "supplier approval state: read failed", "error", err)
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"supplier":         supplierToView(supplier),
		"contacts":         contactViews,
		"payment_accounts": accountViews,
		"category_ids":     categories,
		"approval_status":  approvalStatus,
	})
}

type updateSupplierRequest struct {
	supplierRequest
	Status *string `json:"status"`
}

// UpdateSupplier PATCH /v1/suppliers/{public_id}
func (h *ProjectsHandler) UpdateSupplier(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	var req updateSupplierRequest
	if !decodeBody(w, r, &req) {
		return
	}
	params, problem := req.validate()
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	if err := h.q.UpdateSupplier(ctx, db.UpdateSupplierParams{
		Name:               params.Name,
		TradingName:        params.TradingName,
		SupplierKind:       params.SupplierKind,
		Tpin:               params.Tpin,
		VatRegistered:      params.VatRegistered,
		VatNumber:          params.VatNumber,
		RegistrationNumber: params.RegistrationNumber,
		Email:              params.Email,
		Phone:              params.Phone,
		AddressLine:        params.AddressLine,
		City:               params.City,
		District:           params.District,
		PaymentTermsDays:   params.PaymentTermsDays,
		WhtCategory:        params.WhtCategory,
		WhtRateOverride:    params.WhtRateOverride,
		Notes:              params.Notes,
		CompanyID:          scope.CompanyID,
		ID:                 supplier.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update supplier: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSupplierUpdate, EntitySupplier, publicID(supplier.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

type supplierStatusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// SetSupplierStatus POST /v1/suppliers/{public_id}/status
//
// Only the states a person decides directly are reachable here: suspending,
// blacklisting and bringing somebody back. Moving pending to approved is the
// approval engine's job and is rejected, so a register entry cannot skip the
// review its rule was written for.
func (h *ProjectsHandler) SetSupplierStatus(w http.ResponseWriter, r *http.Request) {
	h.setSupplierStatus(w, r, "")
}

func (h *ProjectsHandler) ApproveSupplier(w http.ResponseWriter, r *http.Request) {
	h.setSupplierStatus(w, r, "approved")
}

func (h *ProjectsHandler) SuspendSupplier(w http.ResponseWriter, r *http.Request) {
	h.setSupplierStatus(w, r, "suspended")
}

func (h *ProjectsHandler) BlacklistSupplier(w http.ResponseWriter, r *http.Request) {
	h.setSupplierStatus(w, r, "blacklisted")
}

func (h *ProjectsHandler) setSupplierStatus(w http.ResponseWriter, r *http.Request, actionStatus string) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersApprove) {
		httpx.WriteForbidden(w, rbac.SuppliersApprove)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	var req supplierStatusRequest
	if !decodeBody(w, r, &req) {
		return
	}
	next := strings.TrimSpace(req.Status)
	if actionStatus != "" {
		if next != "" && next != actionStatus {
			httpx.WriteBadRequest(w, "status does not match the requested action")
			return
		}
		next = actionStatus
	}
	switch next {
	case "suspended", "blacklisted":
		if strings.TrimSpace(req.Reason) == "" {
			httpx.WriteBadRequest(w, "a suspension or blacklist needs a reason")
			return
		}
	case "approved":
		if supplier.Status == "pending" {
			httpx.WriteError(w, http.StatusConflict, "a pending supplier is approved through the approvals inbox")
			return
		}
	case "pending":
		// Re-submitting a rejected register entry restarts the review.
	default:
		httpx.WriteBadRequest(w, "status must be approved, suspended, blacklisted or pending")
		return
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpdateSupplierStatus(ctx, db.UpdateSupplierStatusParams{
			Status:           next,
			StatusReason:     nullIfBlank(strings.TrimSpace(req.Reason)),
			ApprovedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			ApprovedAt:       sql.NullTime{Time: tenantNow(), Valid: true},
			CompanyID:        scope.CompanyID,
			ID:               supplier.ID,
		}); err != nil {
			return err
		}
		// A re-submission from pending re-opens an approval request the same way
		// a fresh registration does; from every other state the register just
		// moves and no new review is created.
		if next == "pending" && supplier.Status != "pending" {
			if _, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
				ApprovalEntitySupplier, supplier.ID, sql.NullInt64{}, "0"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if writeApprovalRuleError(w, err) {
			return
		}
		slog.ErrorContext(ctx, "supplier status: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionSupplierStatus, EntitySupplier, publicID(supplier.PublicID),
		map[string]interface{}{"from": supplier.Status, "to": next, "reason": strings.TrimSpace(req.Reason)})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": next})
}

// --- Supplier contacts ---------------------------------------------------------

type supplierContactView struct {
	PublicID  string `json:"public_id"`
	Name      string `json:"name"`
	JobTitle  any    `json:"job_title"`
	Phone     any    `json:"phone"`
	Email     any    `json:"email"`
	IsPrimary bool   `json:"is_primary"`
}

func supplierContactToView(c db.SupplierContact) supplierContactView {
	return supplierContactView{
		PublicID:  publicID(c.PublicID),
		Name:      c.Name,
		JobTitle:  nullStr(c.JobTitle),
		Phone:     nullStr(c.Phone),
		Email:     nullStr(c.Email),
		IsPrimary: c.IsPrimary,
	}
}

type supplierContactRequest struct {
	Name      string `json:"name"`
	JobTitle  string `json:"job_title"`
	Phone     string `json:"phone"`
	Email     string `json:"email"`
	IsPrimary bool   `json:"is_primary"`
}

// AddSupplierContact POST /v1/suppliers/{public_id}/contacts
func (h *ProjectsHandler) AddSupplierContact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	var req supplierContactRequest
	if !decodeBody(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 150 {
		httpx.WriteBadRequest(w, "name is required, 150 characters at most")
		return
	}

	buf, _ := db.NewPublicID()
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if req.IsPrimary {
			if err := q.ClearPrimarySupplierContact(ctx, db.ClearPrimarySupplierContactParams{
				CompanyID: scope.CompanyID, SupplierID: supplier.ID}); err != nil {
				return err
			}
		}
		_, err := q.CreateSupplierContact(ctx, db.CreateSupplierContactParams{
			PublicID:   buf,
			CompanyID:  scope.CompanyID,
			SupplierID: supplier.ID,
			Name:       req.Name,
			JobTitle:   nullIfBlank(strings.TrimSpace(req.JobTitle)),
			Phone:      nullIfBlank(strings.TrimSpace(req.Phone)),
			Email:      nullIfBlank(strings.ToLower(strings.TrimSpace(req.Email))),
			IsPrimary:  req.IsPrimary,
		})
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "add supplier contact: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateSupplierContact PATCH /v1/suppliers/{public_id}/contacts/{contact_public_id}
func (h *ProjectsHandler) UpdateSupplierContact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}
	contactBytes, ok := parsePublicID(w, r.PathValue("contact_public_id"))
	if !ok {
		return
	}
	contact, err := h.q.GetSupplierContactByPublicID(ctx, db.GetSupplierContactByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: contactBytes})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "contact")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if contact.SupplierID != supplier.ID {
		httpx.WriteNotFound(w, "contact")
		return
	}

	var req struct {
		Name      string `json:"name"`
		JobTitle  string `json:"job_title"`
		Phone     string `json:"phone"`
		Email     string `json:"email"`
		IsPrimary *bool  `json:"is_primary"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 150 {
		httpx.WriteBadRequest(w, "name is required, 150 characters at most")
		return
	}
	isPrimary := contact.IsPrimary
	if req.IsPrimary != nil {
		isPrimary = *req.IsPrimary
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if isPrimary && !contact.IsPrimary {
			if err := q.ClearPrimarySupplierContact(ctx, db.ClearPrimarySupplierContactParams{
				CompanyID: scope.CompanyID, SupplierID: supplier.ID}); err != nil {
				return err
			}
		}
		return q.UpdateSupplierContact(ctx, db.UpdateSupplierContactParams{
			Name:      req.Name,
			JobTitle:  nullIfBlank(strings.TrimSpace(req.JobTitle)),
			Phone:     nullIfBlank(strings.TrimSpace(req.Phone)),
			Email:     nullIfBlank(strings.ToLower(strings.TrimSpace(req.Email))),
			IsPrimary: isPrimary,
			CompanyID: scope.CompanyID,
			ID:        contact.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "update supplier contact: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteSupplierContact DELETE /v1/suppliers/{public_id}/contacts/{contact_public_id}
func (h *ProjectsHandler) DeleteSupplierContact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}
	contactBytes, ok := parsePublicID(w, r.PathValue("contact_public_id"))
	if !ok {
		return
	}
	contact, err := h.q.GetSupplierContactByPublicID(ctx, db.GetSupplierContactByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: contactBytes})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "contact")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if contact.SupplierID != supplier.ID {
		httpx.WriteNotFound(w, "contact")
		return
	}

	if err := h.q.DeleteSupplierContact(ctx, db.DeleteSupplierContactParams{
		CompanyID: scope.CompanyID, ID: contact.ID}); err != nil {
		slog.ErrorContext(ctx, "delete supplier contact: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Payment accounts -----------------------------------------------------------

type paymentAccountRequest struct {
	Method        string `json:"method"`
	BankName      string `json:"bank_name"`
	Branch        string `json:"branch"`
	AccountName   string `json:"account_name"`
	AccountNumber string `json:"account_number"`
	MobileNumber  string `json:"mobile_number"`
	IsPrimary     bool   `json:"is_primary"`
	IsActive      *bool  `json:"is_active"`
}

func (req *paymentAccountRequest) validate() string {
	req.Method = strings.TrimSpace(req.Method)
	if req.Method == "" {
		req.Method = "bank"
	}
	if !paymentMethods[req.Method] {
		return "method must be bank, airtel_money or tnm_mpamba"
	}
	if req.Method == "bank" {
		if strings.TrimSpace(req.BankName) == "" {
			return "a bank account needs a bank_name"
		}
		if strings.TrimSpace(req.AccountNumber) == "" {
			return "a bank account needs an account_number"
		}
	} else if strings.TrimSpace(req.MobileNumber) == "" {
		return "a mobile money account needs a mobile_number"
	}
	return ""
}

// sealPaymentAccount turns the wire form into the three stored column sets.
// The number a person must never see again in plaintext (account or mobile) is
// sealed, hashed for the duplicate key, and reduced to its last four for the
// view every other caller reads.
func (h *ProjectsHandler) sealPaymentAccount(req paymentAccountRequest) (
	bank, branch, holder, numberEnc, numberHash, last4, mobileEnc, mobileHash sql.NullString,
	problem string) {

	bank = nullIfBlank(strings.TrimSpace(req.BankName))
	branch = nullIfBlank(strings.TrimSpace(req.Branch))
	holder = nullIfBlank(strings.TrimSpace(req.AccountName))

	if number := strings.TrimSpace(req.AccountNumber); number != "" {
		sealed, err := h.hrFields.Seal(number)
		if err != nil {
			return bank, branch, holder, numberEnc, numberHash, last4, mobileEnc, mobileHash,
				"account number could not be encrypted"
		}
		numberEnc = sql.NullString{String: sealed, Valid: true}
		numberHash = sql.NullString{String: h.hrFields.Hash(number), Valid: true}
		last4 = nullIfBlank(hrsec.Last4(number))
	}
	if mobile := strings.TrimSpace(req.MobileNumber); mobile != "" {
		sealed, err := h.hrFields.Seal(mobile)
		if err != nil {
			return bank, branch, holder, numberEnc, numberHash, last4, mobileEnc, mobileHash,
				"mobile number could not be encrypted"
		}
		mobileEnc = sql.NullString{String: sealed, Valid: true}
		mobileHash = sql.NullString{String: h.hrFields.Hash(mobile), Valid: true}
	}
	return bank, branch, holder, numberEnc, numberHash, last4, mobileEnc, mobileHash, ""
}

// PutPaymentAccount POST /v1/suppliers/{public_id}/payment-accounts
func (h *ProjectsHandler) PutPaymentAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	var req paymentAccountRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if problem := req.validate(); problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	bank, branch, holder, numberEnc, numberHash, last4, mobileEnc, mobileHash, problem := h.sealPaymentAccount(req)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	buf, _ := db.NewPublicID()
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if req.IsPrimary {
			if err := q.ClearPrimarySupplierPaymentAccount(ctx, db.ClearPrimarySupplierPaymentAccountParams{
				CompanyID: scope.CompanyID, SupplierID: supplier.ID}); err != nil {
				return err
			}
		}
		_, err := q.CreateSupplierPaymentAccount(ctx, db.CreateSupplierPaymentAccountParams{
			PublicID:          buf,
			CompanyID:         scope.CompanyID,
			SupplierID:        supplier.ID,
			Method:            req.Method,
			BankName:          bank,
			Branch:            branch,
			AccountName:       holder,
			AccountNumberEnc:  numberEnc,
			AccountNumberHash: numberHash,
			AccountLast4:      last4,
			MobileNumberEnc:   mobileEnc,
			MobileNumberHash:  mobileHash,
			IsPrimary:         req.IsPrimary,
			IsActive:          true,
		})
		return err
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "that account is already saved for this supplier")
			return
		}
		slog.ErrorContext(ctx, "payment account: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionSupplierBankUpdate, EntitySupplier, publicID(supplier.PublicID),
		map[string]interface{}{"account_added": true})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdatePaymentAccount PATCH /v1/suppliers/{public_id}/payment-accounts/{account_public_id}
//
// A payment number is not edited in place: a new one is a new trust decision,
// so sending account_number again re-seals it and re-runs the duplicate check.
func (h *ProjectsHandler) UpdatePaymentAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}
	accountBytes, ok := parsePublicID(w, r.PathValue("account_public_id"))
	if !ok {
		return
	}
	account, err := h.q.GetSupplierPaymentAccountByPublicID(ctx, db.GetSupplierPaymentAccountByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: accountBytes})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "payment account")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if account.SupplierID != supplier.ID {
		httpx.WriteNotFound(w, "payment account")
		return
	}

	var req paymentAccountRequest
	if !decodeBody(w, r, &req) {
		return
	}
	method := strings.TrimSpace(req.Method)
	if method == "" {
		method = account.Method
	}
	req.Method = method
	if problem := req.validate(); problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	bank, branch, holder, numberEnc, numberHash, last4, mobileEnc, mobileHash, problem := h.sealPaymentAccount(req)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	// An omitted number keeps the sealed one; supplying it replaces it.
	if !numberEnc.Valid {
		numberEnc, numberHash, last4 = account.AccountNumberEnc, account.AccountNumberHash, account.AccountLast4
	}
	if !mobileEnc.Valid {
		mobileEnc, mobileHash = account.MobileNumberEnc, account.MobileNumberHash
	}
	isActive := account.IsActive
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if req.IsPrimary && !account.IsPrimary {
			if err := q.ClearPrimarySupplierPaymentAccount(ctx, db.ClearPrimarySupplierPaymentAccountParams{
				CompanyID: scope.CompanyID, SupplierID: supplier.ID}); err != nil {
				return err
			}
		}
		return q.UpdateSupplierPaymentAccount(ctx, db.UpdateSupplierPaymentAccountParams{
			Method:            req.Method,
			BankName:          bank,
			Branch:            branch,
			AccountName:       holder,
			AccountNumberEnc:  numberEnc,
			AccountNumberHash: numberHash,
			AccountLast4:      last4,
			MobileNumberEnc:   mobileEnc,
			MobileNumberHash:  mobileHash,
			IsPrimary:         req.IsPrimary || account.IsPrimary,
			IsActive:          isActive,
			CompanyID:         scope.CompanyID,
			ID:                account.ID,
		})
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "that account is already saved for this supplier")
			return
		}
		slog.ErrorContext(ctx, "payment account: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSupplierBankUpdate, EntitySupplier, publicID(supplier.PublicID),
		map[string]interface{}{"account_updated": true})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeletePaymentAccount DELETE /v1/suppliers/{public_id}/payment-accounts/{account_public_id}
func (h *ProjectsHandler) DeletePaymentAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}
	accountBytes, ok := parsePublicID(w, r.PathValue("account_public_id"))
	if !ok {
		return
	}
	account, err := h.q.GetSupplierPaymentAccountByPublicID(ctx, db.GetSupplierPaymentAccountByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: accountBytes})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "payment account")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if account.SupplierID != supplier.ID {
		httpx.WriteNotFound(w, "payment account")
		return
	}

	if err := h.q.DeleteSupplierPaymentAccount(ctx, db.DeleteSupplierPaymentAccountParams{
		CompanyID: scope.CompanyID, ID: account.ID}); err != nil {
		slog.ErrorContext(ctx, "payment account: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSupplierBankUpdate, EntitySupplier, publicID(supplier.PublicID),
		map[string]interface{}{"account_removed": true})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Supplier categories ----------------------------------------------------------

// ListSupplierCategories GET /v1/supplier-categories
func (h *ProjectsHandler) ListSupplierCategories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListSupplierCategories(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "supplier categories: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type categoryView struct {
		PublicID string `json:"public_id"`
		Name     string `json:"name"`
	}
	out := make([]categoryView, 0, len(rows))
	for _, c := range rows {
		out = append(out, categoryView{PublicID: publicID(c.PublicID), Name: c.Name})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"categories": out})
}

// CreateSupplierCategory POST /v1/supplier-categories
func (h *ProjectsHandler) CreateSupplierCategory(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProcurementSettings) {
		httpx.WriteForbidden(w, rbac.ProcurementSettings)
		return
	}

	var req struct {
		Name string `json:"name"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 100 {
		httpx.WriteBadRequest(w, "name is required, 100 characters at most")
		return
	}

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateSupplierCategory(ctx, db.CreateSupplierCategoryParams{
		PublicID:  buf,
		CompanyID: scope.CompanyID,
		Name:      name,
	}); err != nil {
		slog.ErrorContext(ctx, "supplier category: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// SetSupplierCategories PUT /v1/suppliers/{public_id}/categories
// The link set is replaced, not patched: a register entry either carries the
// procurement team's current view of what it supplies or it does not.
func (h *ProjectsHandler) SetSupplierCategories(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SuppliersManage) {
		httpx.WriteForbidden(w, rbac.SuppliersManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	var req struct {
		CategoryPublicIDs []string `json:"category_public_ids"`
	}
	if !decodeBody(w, r, &req) {
		return
	}

	ids := make([]uint64, 0, len(req.CategoryPublicIDs))
	for _, raw := range req.CategoryPublicIDs {
		catBytes, err := db.UUIDBytes(strings.TrimSpace(raw))
		if err != nil {
			httpx.WriteBadRequest(w, "category_public_ids contains an invalid public id")
			return
		}
		category, err := h.q.GetSupplierCategoryByPublicID(ctx, db.GetSupplierCategoryByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: catBytes})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteBadRequest(w, "category is not a category of this company")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		ids = append(ids, category.ID)
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UnlinkAllSupplierCategories(ctx, db.UnlinkAllSupplierCategoriesParams{
			CompanyID: scope.CompanyID, SupplierID: supplier.ID}); err != nil {
			return err
		}
		for _, id := range ids {
			if err := q.LinkSupplierCategory(ctx, db.LinkSupplierCategoryParams{
				CompanyID: scope.CompanyID, SupplierID: supplier.ID, CategoryID: id}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "supplier categories: replace failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}
