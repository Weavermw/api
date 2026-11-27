package handlers

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Phase 4C (doc 7.7): the company's buying rules - the VAT rate a document
// falls back to, what happens when a line goes over budget, and the policy
// bands that decide how many quotations a purchase needs. Nothing in the
// buying chain reads a hard-coded number; every one of them comes from here or
// from the built-in defaults in projects_procurement_common.go.

// --- settings ------------------------------------------------------------------

type procurementSettingsView struct {
	DefaultVatRate                           string `json:"default_vat_rate"`
	DefaultPaymentTermsDays                  any    `json:"default_payment_terms_days"`
	OverBudgetAction                         string `json:"over_budget_action"`
	BlockUnapprovedSuppliers                 bool   `json:"block_unapproved_suppliers"`
	ExpiredSupplierDocsAction                string `json:"expired_supplier_docs_action"`
	GrnOverDeliveryTolerancePercent          string `json:"grn_over_delivery_tolerance_percent"`
	InvoicePriceTolerancePercent             string `json:"invoice_price_tolerance_percent"`
	InvoiceQtyTolerancePercent               string `json:"invoice_qty_tolerance_percent"`
	RequireSeparateGrnAndPoUsers             bool   `json:"require_separate_grn_and_po_users"`
	RequireSeparateInvoiceCaptureAndApproval bool   `json:"require_separate_invoice_capture_and_approval"`
	AutoClosePoOnFullReceipt                 bool   `json:"auto_close_po_on_full_receipt"`
	AllowUnmatchedInvoices                   bool   `json:"allow_unmatched_invoices"`
}

func procurementSettingsToView(s db.ProcurementSetting) procurementSettingsView {
	return procurementSettingsView{
		DefaultVatRate:                           s.DefaultVatRate,
		DefaultPaymentTermsDays:                  nullInt32(s.DefaultPaymentTermsDays),
		OverBudgetAction:                         s.OverBudgetAction,
		BlockUnapprovedSuppliers:                 s.BlockUnapprovedSuppliers,
		ExpiredSupplierDocsAction:                s.ExpiredSupplierDocsAction,
		GrnOverDeliveryTolerancePercent:          s.GrnOverDeliveryTolerancePercent,
		InvoicePriceTolerancePercent:             s.InvoicePriceTolerancePercent,
		InvoiceQtyTolerancePercent:               s.InvoiceQtyTolerancePercent,
		RequireSeparateGrnAndPoUsers:             s.RequireSeparateGrnAndPoUsers,
		RequireSeparateInvoiceCaptureAndApproval: s.RequireSeparateInvoiceCaptureAndApproval,
		AutoClosePoOnFullReceipt:                 s.AutoClosePoOnFullReceipt,
		AllowUnmatchedInvoices:                   s.AllowUnmatchedInvoices,
	}
}

// GetProcurementSettings GET /v1/procurement/settings
//
// A company that never opened the screen has no row. It is shown the defaults
// rather than an empty form, because that is exactly what the buying chain is
// already applying to its documents.
func (h *ProjectsHandler) GetProcurementSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK,
		procurementSettingsToView(h.procurementSettings(ctx, h.q, scope.CompanyID)))
}

type procurementSettingsRequest struct {
	DefaultVatRate                           *string `json:"default_vat_rate"`
	DefaultPaymentTermsDays                  *int32  `json:"default_payment_terms_days"`
	OverBudgetAction                         *string `json:"over_budget_action"`
	BlockUnapprovedSuppliers                 *bool   `json:"block_unapproved_suppliers"`
	ExpiredSupplierDocsAction                *string `json:"expired_supplier_docs_action"`
	GrnOverDeliveryTolerancePercent          *string `json:"grn_over_delivery_tolerance_percent"`
	InvoicePriceTolerancePercent             *string `json:"invoice_price_tolerance_percent"`
	InvoiceQtyTolerancePercent               *string `json:"invoice_qty_tolerance_percent"`
	RequireSeparateGrnAndPoUsers             *bool   `json:"require_separate_grn_and_po_users"`
	RequireSeparateInvoiceCaptureAndApproval *bool   `json:"require_separate_invoice_capture_and_approval"`
	AutoClosePoOnFullReceipt                 *bool   `json:"auto_close_po_on_full_receipt"`
	AllowUnmatchedInvoices                   *bool   `json:"allow_unmatched_invoices"`
}

// keepString / keepBool overlay one PATCH field onto the stored value: absent
// means "leave it as it is", which is what a partial update must mean here.
func keepString(current string, next *string) string {
	if next == nil {
		return current
	}
	return strings.TrimSpace(*next)
}

func keepBool(current bool, next *bool) bool {
	if next == nil {
		return current
	}
	return *next
}

var overBudgetActions = map[string]bool{"warn": true, "extra_approval": true, "block": true}
var expiredDocsActions = map[string]bool{"warn": true, "block": true}

// percentSetting reads a tolerance or rate field into the DECIMAL(5,2) text the
// column stores. An absent field carries the current value forward.
func percentSetting(field string, current string, next *string) (string, error) {
	if next == nil {
		return current, nil
	}
	d, err := parsePercent(field, *next)
	if err != nil {
		return "", err
	}
	return moneyStr(d), nil
}

// UpdateProcurementSettings PATCH /v1/procurement/settings
func (h *ProjectsHandler) UpdateProcurementSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req procurementSettingsRequest
	if !decodeBody(w, r, &req) {
		return
	}

	current := h.procurementSettings(ctx, h.q, scope.CompanyID)

	overBudget := keepString(current.OverBudgetAction, req.OverBudgetAction)
	if !overBudgetActions[overBudget] {
		httpx.WriteBadRequest(w, "over_budget_action must be warn, extra_approval or block")
		return
	}
	expiredDocs := keepString(current.ExpiredSupplierDocsAction, req.ExpiredSupplierDocsAction)
	if !expiredDocsActions[expiredDocs] {
		httpx.WriteBadRequest(w, "expired_supplier_docs_action must be warn or block")
		return
	}

	vat, err := percentSetting("default_vat_rate", current.DefaultVatRate, req.DefaultVatRate)
	if err != nil {
		writeSettingError(w, err)
		return
	}
	grnTolerance, err := percentSetting("grn_over_delivery_tolerance_percent",
		current.GrnOverDeliveryTolerancePercent, req.GrnOverDeliveryTolerancePercent)
	if err != nil {
		writeSettingError(w, err)
		return
	}
	priceTolerance, err := percentSetting("invoice_price_tolerance_percent",
		current.InvoicePriceTolerancePercent, req.InvoicePriceTolerancePercent)
	if err != nil {
		writeSettingError(w, err)
		return
	}
	qtyTolerance, err := percentSetting("invoice_qty_tolerance_percent",
		current.InvoiceQtyTolerancePercent, req.InvoiceQtyTolerancePercent)
	if err != nil {
		writeSettingError(w, err)
		return
	}
	if req.DefaultPaymentTermsDays != nil && (*req.DefaultPaymentTermsDays < 0 || *req.DefaultPaymentTermsDays > 365) {
		httpx.WriteBadRequest(w, "default_payment_terms_days must be between 0 and 365")
		return
	}

	updated := db.ProcurementSetting{
		CompanyID:                                scope.CompanyID,
		DefaultVatRate:                           vat,
		OverBudgetAction:                         overBudget,
		ExpiredSupplierDocsAction:                expiredDocs,
		GrnOverDeliveryTolerancePercent:          grnTolerance,
		InvoicePriceTolerancePercent:             priceTolerance,
		InvoiceQtyTolerancePercent:               qtyTolerance,
		BlockUnapprovedSuppliers:                 keepBool(current.BlockUnapprovedSuppliers, req.BlockUnapprovedSuppliers),
		RequireSeparateGrnAndPoUsers:             keepBool(current.RequireSeparateGrnAndPoUsers, req.RequireSeparateGrnAndPoUsers),
		RequireSeparateInvoiceCaptureAndApproval: keepBool(current.RequireSeparateInvoiceCaptureAndApproval, req.RequireSeparateInvoiceCaptureAndApproval),
		AutoClosePoOnFullReceipt:                 keepBool(current.AutoClosePoOnFullReceipt, req.AutoClosePoOnFullReceipt),
		AllowUnmatchedInvoices:                   keepBool(current.AllowUnmatchedInvoices, req.AllowUnmatchedInvoices),
	}
	if req.DefaultPaymentTermsDays == nil {
		updated.DefaultPaymentTermsDays = current.DefaultPaymentTermsDays
	} else {
		updated.DefaultPaymentTermsDays = nullInt32IfPresent(req.DefaultPaymentTermsDays)
	}

	if err := h.q.UpsertProcurementSettings(ctx, db.UpsertProcurementSettingsParams{
		CompanyID:                                updated.CompanyID,
		DefaultVatRate:                           updated.DefaultVatRate,
		DefaultPaymentTermsDays:                  updated.DefaultPaymentTermsDays,
		OverBudgetAction:                         updated.OverBudgetAction,
		BlockUnapprovedSuppliers:                 updated.BlockUnapprovedSuppliers,
		ExpiredSupplierDocsAction:                updated.ExpiredSupplierDocsAction,
		GrnOverDeliveryTolerancePercent:          updated.GrnOverDeliveryTolerancePercent,
		InvoicePriceTolerancePercent:             updated.InvoicePriceTolerancePercent,
		InvoiceQtyTolerancePercent:               updated.InvoiceQtyTolerancePercent,
		RequireSeparateGrnAndPoUsers:             updated.RequireSeparateGrnAndPoUsers,
		RequireSeparateInvoiceCaptureAndApproval: updated.RequireSeparateInvoiceCaptureAndApproval,
		AutoClosePoOnFullReceipt:                 updated.AutoClosePoOnFullReceipt,
		AllowUnmatchedInvoices:                   updated.AllowUnmatchedInvoices,
	}); err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionProcurementSettings, EntityProcurementSettings, "",
		map[string]interface{}{"over_budget_action": overBudget, "default_vat_rate": vat})
	httpx.WriteSuccess(w, http.StatusOK, procurementSettingsToView(updated))
}

// writeSettingError reports a parse failure the same way the buying documents
// do: the field name is the message, because the screen highlights that input.
func writeSettingError(w http.ResponseWriter, err error) {
	var ue *boqUserError
	if errors.As(err, &ue) {
		httpx.WriteBadRequest(w, ue.Error())
		return
	}
	httpx.WriteInternalError(w)
}

// --- policy rules ---------------------------------------------------------------

type policyRuleView struct {
	PublicID                        string `json:"public_id"`
	AmountFrom                      string `json:"amount_from"`
	AmountTo                        any    `json:"amount_to"`
	Method                          string `json:"method"`
	MinQuotes                       int32  `json:"min_quotes"`
	RequireJustificationIfNotLowest bool   `json:"require_justification_if_not_lowest"`
	IsActive                        bool   `json:"is_active"`
}

func policyRuleToView(rule db.ProcurementPolicyRule) policyRuleView {
	return policyRuleView{
		PublicID:                        publicID(rule.PublicID),
		AmountFrom:                      rule.AmountFrom,
		AmountTo:                        nullStr(rule.AmountTo),
		Method:                          rule.Method,
		MinQuotes:                       rule.MinQuotes,
		RequireJustificationIfNotLowest: rule.RequireJustificationIfNotLowest,
		IsActive:                        rule.IsActive,
	}
}

// ListPolicyRules GET /v1/procurement/policy-rules
func (h *ProjectsHandler) ListPolicyRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListProcurementPolicyRules(ctx, scope.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	out := make([]policyRuleView, 0, len(rows))
	for _, rule := range rows {
		out = append(out, policyRuleToView(rule))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"rules": out})
}

type policyRuleRequest struct {
	AmountFrom                      string `json:"amount_from"`
	AmountTo                        string `json:"amount_to"`
	Method                          string `json:"method"`
	MinQuotes                       *int32 `json:"min_quotes"`
	RequireJustificationIfNotLowest *bool  `json:"require_justification_if_not_lowest"`
	IsActive                        *bool  `json:"is_active"`
}

var policyMethods = map[string]bool{"single_quote": true, "min_quotes": true, "formal_tender": true}

// resolve validates the rule and reports the first problem. Ranges are half
// open - [amount_from, amount_to) - because that is how
// MatchProcurementPolicyRule reads them, and two active rules that overlap
// would make the method for an amount depend on which row the query happened
// to pick.
func (req *policyRuleRequest) resolve(current db.ProcurementPolicyRule) (
	amountFrom, method string, amountTo sql.NullString, minQuotes int32,
	justIfNotLowest, active bool, problem string) {

	amountFrom = strings.TrimSpace(req.AmountFrom)
	if amountFrom == "" {
		amountFrom = current.AmountFrom
	}
	from, err := parseDecimalField("amount_from", amountFrom)
	if err != nil {
		return "", "", amountTo, 0, false, false, "amount_from must be a number of 0 or more"
	}
	amountFrom = moneyStr(from)

	rawTo := strings.TrimSpace(req.AmountTo)
	if rawTo == "" && current.ID != 0 && !current.AmountTo.Valid {
		// An update that leaves amount_to blank means "still open-ended".
		rawTo = " "
	} else if rawTo == "" && current.AmountTo.Valid {
		rawTo = current.AmountTo.String
	}
	if rawTo != "" && rawTo != " " {
		to, err := parseDecimalField("amount_to", rawTo)
		if err != nil {
			return "", "", amountTo, 0, false, false, "amount_to must be a number"
		}
		if to.LessThanOrEqual(from) {
			return "", "", amountTo, 0, false, false, "amount_to must be greater than amount_from"
		}
		amountTo = sql.NullString{String: moneyStr(to), Valid: true}
	}

	method = strings.TrimSpace(req.Method)
	if method == "" {
		method = current.Method
	}
	if !policyMethods[method] {
		return "", "", amountTo, 0, false, false, "method must be single_quote, min_quotes or formal_tender"
	}

	minQuotes = current.MinQuotes
	if req.MinQuotes != nil {
		minQuotes = *req.MinQuotes
	} else if current.ID == 0 {
		minQuotes = 1
	}
	// A single-quote band is the one that says "one offer is enough"; letting it
	// carry min_quotes 3 would make the award check contradict the method name.
	if method == "single_quote" {
		minQuotes = 1
	}
	if minQuotes < 1 || minQuotes > 20 {
		return "", "", amountTo, 0, false, false, "min_quotes must be between 1 and 20"
	}

	justIfNotLowest = current.RequireJustificationIfNotLowest
	if req.RequireJustificationIfNotLowest != nil {
		justIfNotLowest = *req.RequireJustificationIfNotLowest
	} else if current.ID == 0 {
		justIfNotLowest = true
	}

	active = current.IsActive
	if req.IsActive != nil {
		active = *req.IsActive
	} else if current.ID == 0 {
		active = true
	}

	return amountFrom, method, amountTo, minQuotes, justIfNotLowest, active, ""
}

// CreatePolicyRule POST /v1/procurement/policy-rules
func (h *ProjectsHandler) CreatePolicyRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req policyRuleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	amountFrom, method, amountTo, minQuotes, justIfNotLowest, active, problem := req.resolve(db.ProcurementPolicyRule{})
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	if active {
		if problem := h.policyBandFree(ctx, scope.CompanyID, amountFrom, amountTo, ""); problem != "" {
			httpx.WriteBadRequest(w, problem)
			return
		}
	}

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateProcurementPolicyRule(ctx, db.CreateProcurementPolicyRuleParams{
		PublicID:                        buf,
		CompanyID:                       scope.CompanyID,
		AmountFrom:                      amountFrom,
		AmountTo:                        amountTo,
		Method:                          method,
		MinQuotes:                       minQuotes,
		RequireJustificationIfNotLowest: justIfNotLowest,
		IsActive:                        active,
	}); err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionProcurementPolicy, EntityPolicyRule, publicID(buf),
		map[string]interface{}{"method": method, "amount_from": amountFrom})
	rule, err := h.q.GetProcurementPolicyRuleByPublicID(ctx, db.GetProcurementPolicyRuleByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: buf,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, policyRuleToView(rule))
}

// UpdatePolicyRule PATCH /v1/procurement/policy-rules/{public_id}
func (h *ProjectsHandler) UpdatePolicyRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	rule, err := h.q.GetProcurementPolicyRuleByPublicID(ctx, db.GetProcurementPolicyRuleByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "policy rule")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	var req policyRuleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	amountFrom, method, amountTo, minQuotes, justIfNotLowest, active, problem := req.resolve(rule)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	if active {
		if problem := h.policyBandFree(ctx, scope.CompanyID, amountFrom, amountTo, publicID(idBytes)); problem != "" {
			httpx.WriteBadRequest(w, problem)
			return
		}
	}

	if err := h.q.UpdateProcurementPolicyRule(ctx, db.UpdateProcurementPolicyRuleParams{
		AmountFrom:                      amountFrom,
		AmountTo:                        amountTo,
		Method:                          method,
		MinQuotes:                       minQuotes,
		RequireJustificationIfNotLowest: justIfNotLowest,
		IsActive:                        active,
		CompanyID:                       scope.CompanyID,
		ID:                              rule.ID,
	}); err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionProcurementPolicy, EntityPolicyRule, publicID(rule.PublicID),
		map[string]interface{}{"method": method, "updated": true})
	stored, err := h.q.GetProcurementPolicyRule(ctx, db.GetProcurementPolicyRuleParams{
		CompanyID: scope.CompanyID, ID: rule.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, policyRuleToView(stored))
}

// DeletePolicyRule DELETE /v1/procurement/policy-rules/{public_id}
func (h *ProjectsHandler) DeletePolicyRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	rule, err := h.q.GetProcurementPolicyRuleByPublicID(ctx, db.GetProcurementPolicyRuleByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "policy rule")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if err := h.q.DeleteProcurementPolicyRule(ctx, db.DeleteProcurementPolicyRuleParams{
		CompanyID: scope.CompanyID, ID: rule.ID,
	}); err != nil {
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionProcurementPolicy, EntityPolicyRule, publicID(rule.PublicID),
		map[string]interface{}{"deleted": true, "amount_from": rule.AmountFrom})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "policy rule removed"})
}

// policyBandFree checks that no other active rule covers this range. exclude is
// the rule being updated, by public id, or "" for a create.
func (h *ProjectsHandler) policyBandFree(ctx context.Context, companyID uint64,
	amountFrom string, amountTo sql.NullString, exclude string) string {

	rules, err := h.q.ListProcurementPolicyRules(ctx, companyID)
	if err != nil {
		return ""
	}
	from := decVal(amountFrom)
	to := from
	openEnded := !amountTo.Valid
	if !openEnded {
		to = decVal(amountTo.String)
	}
	for _, other := range rules {
		if !other.IsActive || publicID(other.PublicID) == exclude {
			continue
		}
		otherFrom := decVal(other.AmountFrom)
		otherOpen := !other.AmountTo.Valid
		otherTo := otherFrom
		if !otherOpen {
			otherTo = decVal(other.AmountTo.String)
		}
		// Half-open bands overlap when each starts before the other ends. An
		// open-ended band has no end, so only the other start bounds it.
		if !openEnded && !otherOpen {
			if from.LessThan(otherTo) && otherFrom.LessThan(to) {
				return "this amount range overlaps the rule from " + other.AmountFrom + " to " + other.AmountTo.String
			}
			continue
		}
		if openEnded && otherFrom.GreaterThanOrEqual(from) {
			return "this amount range overlaps the rule from " + other.AmountFrom
		}
		if !openEnded && otherOpen && to.GreaterThan(otherFrom) {
			return "this amount range overlaps the open-ended rule from " + other.AmountFrom
		}
	}
	return ""
}
