package handlers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/paychangu"
	"github.com/konzani/buildflow/internal/rbac"
)

// Subscription billing: prepaid terms (1/6/12/24 months) with per-plan
// discounts, manual payment confirmation, and plan switching on confirmation.
// See docs/SUBSCRIPTION-BILLING-PLAN.md.

// allowedTerms are the prepaid durations a payment can cover.
var allowedTerms = map[uint32]bool{1: true, 6: true, 12: true, 24: true}

// prepaidDiscount mirrors one entry of plans.prepaid_discounts.
type prepaidDiscount struct {
	Type  string  `json:"type"`  // "percent" | "flat"
	Value float64 `json:"value"` // percent of gross, or flat MWK off the total
}

// priceBreakdown is the computed price for a plan + term.
type priceBreakdown struct {
	TermMonths  uint32  `json:"term_months"`
	GrossMWK    float64 `json:"gross_mwk"`
	DiscountMWK float64 `json:"discount_mwk"`
	TotalMWK    float64 `json:"total_mwk"`
	MonthlyMWK  float64 `json:"monthly_mwk"`
}

// computePrice applies the plan's prepaid discount for the term. term=1 is a
// plain monthly price with no discount unless the plan defines a "1" key.
func computePrice(monthlyPrice float64, discountsJSON json.RawMessage, termMonths uint32) priceBreakdown {
	gross := monthlyPrice * float64(termMonths)
	b := priceBreakdown{
		TermMonths: termMonths,
		GrossMWK:   gross,
		TotalMWK:   gross,
	}
	if termMonths > 0 {
		b.MonthlyMWK = monthlyPrice
	}

	var discounts map[string]prepaidDiscount
	if len(discountsJSON) > 0 {
		_ = json.Unmarshal(discountsJSON, &discounts)
	}
	d, ok := discounts[strconv.FormatUint(uint64(termMonths), 10)]
	if !ok {
		return b
	}
	switch d.Type {
	case "percent":
		b.DiscountMWK = math.Round(gross*d.Value/100*100) / 100
	case "flat":
		b.DiscountMWK = math.Min(d.Value, gross)
	}
	b.TotalMWK = math.Round((gross-b.DiscountMWK)*100) / 100
	return b
}

// planMonthlyPrice parses the DECIMAL string sqlc returns for price_mwk.
func planMonthlyPrice(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// effectiveSubscriptionStatus folds the stored status and the clock into the
// status the UI and enforcement should act on.
func effectiveSubscriptionStatus(s db.GetSubscriptionByCompanyRow, now time.Time) string {
	switch s.Status {
	case "trialing":
		if s.TrialEndsAt.Valid && s.TrialEndsAt.Time.Before(now) {
			return "expired"
		}
	case "active":
		if s.PaidUntil.Valid && s.PaidUntil.Time.Before(now) {
			return "expired"
		}
	}
	return s.Status
}

// subscriptionAccessEnd is the last moment the company is entitled to write:
// paid_until for paid plans (including cancelled/past_due, which keep access
// until the window they paid for closes), trial_ends_at while trialing.
func subscriptionAccessEnd(s db.GetSubscriptionByCompanyRow) *time.Time {
	switch s.Status {
	case "trialing":
		if s.TrialEndsAt.Valid {
			return &s.TrialEndsAt.Time
		}
	case "active", "cancelled", "past_due":
		if s.PaidUntil.Valid {
			return &s.PaidUntil.Time
		}
	}
	return nil
}

// subscriptionWriteAllowed is the enforcement predicate used by resolveScope:
// expired subscriptions stop writes; cancelled/past_due keep access until the
// paid window closes; everything else writes freely.
func subscriptionWriteAllowed(s db.GetSubscriptionByCompanyRow, now time.Time) bool {
	if effectiveSubscriptionStatus(s, now) == "expired" {
		return false
	}
	if s.Status == "cancelled" || s.Status == "past_due" {
		if end := subscriptionAccessEnd(s); end != nil && end.After(now) {
			return true
		}
		return false
	}
	return true
}

// ---------------------------------------------------------------------------
// Views
// ---------------------------------------------------------------------------

// SubscriptionPaymentView is one payment row for the billing history list.
type SubscriptionPaymentView struct {
	PublicID       string `json:"public_id"`
	PlanCode       string `json:"plan_code"`
	PlanName       string `json:"plan_name"`
	TermMonths     uint32 `json:"term_months"`
	GrossMWK       string `json:"gross_mwk"`
	DiscountMWK    string `json:"discount_mwk"`
	AmountMWK      string `json:"amount_mwk"`
	Currency       string `json:"currency"`
	Status         string `json:"status"`
	Method         any    `json:"method"`
	Reference      any    `json:"reference"`
	ProofDocument  any    `json:"proof_document_id"`
	PeriodStart    any    `json:"period_start"`
	PeriodEnd      any    `json:"period_end"`
	ConfirmedAt    any    `json:"confirmed_at"`
	Notes          any    `json:"notes"`
	CreatedAt      string `json:"created_at"`
}

// PlanPricingView answers "what would this plan cost for this term".
type PlanPricingView struct {
	Plan         PlanView       `json:"plan"`
	Terms        []uint32       `json:"terms"`
	Breakdowns   []priceBreakdown `json:"breakdowns"`
}

// ---------------------------------------------------------------------------
// Endpoints
// ---------------------------------------------------------------------------

// GetPlanPricing returns the price breakdown for every allowed term.
// GET /v1/plans/{code}/pricing
func (h *CompanyHandler) GetPlanPricing(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, ok := h.resolveScope(w, r); !ok {
		return
	}

	code := r.PathValue("code")
	plan, err := h.q.GetPlanByCode(ctx, code)
	if err != nil {
		httpx.WriteNotFound(w, "plan")
		return
	}
	if !plan.IsActive {
		httpx.WriteNotFound(w, "plan")
		return
	}

	terms := []uint32{1, 6, 12, 24}
	breakdowns := make([]priceBreakdown, 0, len(terms))
	for _, t := range terms {
		breakdowns = append(breakdowns, computePrice(planMonthlyPrice(plan.PriceMwk), plan.PrepaidDiscounts, t))
	}

	httpx.WriteSuccess(w, http.StatusOK, PlanPricingView{
		Plan:       planView(plan),
		Terms:      terms,
		Breakdowns: breakdowns,
	})
}

// changePlanInput starts a pending payment for a plan + term.
type changePlanInput struct {
	PlanCode   string `json:"plan_code"`
	TermMonths uint32 `json:"term_months"`
	Notes      string `json:"notes,omitempty"`
}

// ChangePlan creates a pending subscription payment for the requested plan and
// term. The plan only switches when the payment is confirmed.
// POST /v1/subscription/change-plan
func (h *CompanyHandler) ChangePlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req changePlanInput
	if !decodeBody(w, r, &req) {
		return
	}
	if req.PlanCode == "" || !allowedTerms[req.TermMonths] {
		httpx.WriteBadRequest(w, "plan_code is required and term_months must be 1, 6, 12 or 24")
		return
	}

	subscription, err := h.q.GetSubscriptionByCompany(ctx, scope.CompanyID)
	if err != nil {
		httpx.WriteNotFound(w, "subscription")
		return
	}

	plan, err := h.q.GetPlanByCode(ctx, req.PlanCode)
	if err != nil || !plan.IsActive {
		httpx.WriteBadRequest(w, "unknown or inactive plan")
		return
	}
	if plan.ID == subscription.PlanID {
		httpx.WriteBadRequest(w, "already on this plan")
		return
	}

	price := computePrice(planMonthlyPrice(plan.PriceMwk), plan.PrepaidDiscounts, req.TermMonths)

	// The paid period stacks on whatever access the company still has.
	start := time.Now().UTC()
	if end := subscriptionAccessEnd(subscription); end != nil && end.After(start) {
		start = *end
	}
	end := start.AddDate(0, int(req.TermMonths), 0)

	paymentPublicID, paymentPublicIDStr := db.NewPublicID()
	res, err := h.q.CreateSubscriptionPayment(ctx, db.CreateSubscriptionPaymentParams{
		PublicID:       paymentPublicID,
		CompanyID:      scope.CompanyID,
		SubscriptionID: subscription.ID,
		PlanID:         plan.ID,
		TermMonths:     req.TermMonths,
		GrossMwk:       decimalString(price.GrossMWK),
		DiscountMwk:    decimalString(price.DiscountMWK),
		AmountMwk:      decimalString(price.TotalMWK),
		PeriodStart:    sql.NullTime{Time: start, Valid: true},
		PeriodEnd:      sql.NullTime{Time: end, Valid: true},
		RecordedBy:     sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
		Notes:          nullString(req.Notes),
	})
	if err != nil {
		slog.ErrorContext(ctx, "create subscription payment", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	paymentID, _ := res.LastInsertId()

	eventPublicID, _ := db.NewPublicID()
	metadata, _ := json.Marshal(map[string]any{
		"plan_code":    plan.Code,
		"term_months":  req.TermMonths,
		"amount_mwk":   price.TotalMWK,
		"payment_id":   paymentPublicIDStr,
	})
	if err := h.q.InsertSubscriptionEvent(ctx, db.InsertSubscriptionEventParams{
		PublicID:       eventPublicID,
		CompanyID:      scope.CompanyID,
		SubscriptionID: sql.NullInt64{Int64: int64(subscription.ID), Valid: true},
		Event:          "plan_change_requested",
		FromPlanID:     sql.NullInt64{Int64: int64(subscription.PlanID), Valid: true},
		ToPlanID:       sql.NullInt64{Int64: int64(plan.ID), Valid: true},
		ActorUserID:    sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
		Metadata:       metadata,
	}); err != nil {
		slog.WarnContext(ctx, "subscription event insert failed", "error", err)
	}

	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"payment_public_id": paymentPublicIDStr,
		"payment_id":        paymentID,
		"plan":              planView(plan),
		"breakdown":         price,
		"period_start":      start,
		"period_end":        end,
		"status":            "pending",
	})
}

// confirmPaymentInput records how the pending payment was settled.
type confirmPaymentInput struct {
	Method         string `json:"method"`
	Reference      string `json:"reference"`
	AmountMWK      string `json:"amount_mwk"`
	ProofDocumentID *int64 `json:"proof_document_id,omitempty"`
	Notes          string `json:"notes,omitempty"`
}

// ConfirmPayment marks a pending payment confirmed and applies the plan switch:
// subscription.plan_id moves, paid_until extends to the payment's period_end,
// status becomes active.
// POST /v1/subscription/payments/{public_id}/confirm
func (h *CompanyHandler) ConfirmPayment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	publicIDStr := r.PathValue("public_id")
	pid, ok := parsePublicID(w, publicIDStr)
	if !ok {
		return
	}
	payment, err := h.q.GetSubscriptionPayment(ctx, pid)
	if err != nil {
		httpx.WriteNotFound(w, "payment")
		return
	}
	if payment.CompanyID != scope.CompanyID {
		httpx.WriteForbidden(w, rbac.SubscriptionManage)
		return
	}
	if payment.Status != "pending" {
		httpx.WriteError(w, http.StatusConflict, "payment is not pending")
		return
	}

	var req confirmPaymentInput
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Method == "" {
		httpx.WriteBadRequest(w, "method is required (bank_deposit, mobile_money, cash)")
		return
	}

	res, err := h.q.ConfirmSubscriptionPayment(ctx, db.ConfirmSubscriptionPaymentParams{
		Method:          nullString(req.Method),
		Reference:       nullString(req.Reference),
		ProofDocumentID: sql.NullInt64{Int64: derefInt64(req.ProofDocumentID), Valid: req.ProofDocumentID != nil},
		ConfirmedBy:     sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
		Notes:           nullString(req.Notes),
		ID:              payment.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "confirm subscription payment", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		httpx.WriteError(w, http.StatusConflict, "payment is not pending")
		return
	}

	// Apply the plan switch + paid period.
	paidUntil := payment.PeriodEnd
	term := int32(payment.TermMonths)
	if err := h.q.UpdateSubscriptionPlan(ctx, db.UpdateSubscriptionPlanParams{
		PlanID:            payment.PlanID,
		Status:            "active",
		PaidUntil:         paidUntil,
		PaymentTermMonths: sql.NullInt32{Int32: term, Valid: true},
		ID:                payment.SubscriptionID,
	}); err != nil {
		slog.ErrorContext(ctx, "apply subscription plan", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	eventPublicID, _ := db.NewPublicID()
	metadata, _ := json.Marshal(map[string]any{
		"payment_id":   publicID(payment.PublicID),
		"plan_id":      payment.PlanID,
		"term_months":  payment.TermMonths,
		"amount_mwk":   payment.AmountMwk,
		"method":       req.Method,
		"reference":    req.Reference,
	})
	if err := h.q.InsertSubscriptionEvent(ctx, db.InsertSubscriptionEventParams{
		PublicID:       eventPublicID,
		CompanyID:      scope.CompanyID,
		SubscriptionID: sql.NullInt64{Int64: int64(payment.SubscriptionID), Valid: true},
		Event:          "payment_confirmed",
		ToPlanID:       sql.NullInt64{Int64: int64(payment.PlanID), Valid: true},
		ActorUserID:    sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
		Metadata:       metadata,
	}); err != nil {
		slog.WarnContext(ctx, "subscription event insert failed", "error", err)
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"status":      "confirmed",
		"paid_until":  nullTimeRFC3339(paidUntil),
		"plan_id":     payment.PlanID,
	})
}

// ListPayments returns the company's payment history.
// GET /v1/subscription/payments
func (h *CompanyHandler) ListPayments(w http.ResponseWriter, r *http.Request) {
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

	rows, err := h.q.ListSubscriptionPayments(ctx, db.ListSubscriptionPaymentsParams{
		CompanyID: scope.CompanyID,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list subscription payments", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSubscriptionPayments(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "count subscription payments", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	payments := make([]SubscriptionPaymentView, 0, len(rows))
	for _, p := range rows {
		payments = append(payments, SubscriptionPaymentView{
			PublicID:      publicID(p.PublicID),
			PlanCode:      p.PlanCode,
			PlanName:      p.PlanName,
			TermMonths:    p.TermMonths,
			GrossMWK:      p.GrossMwk,
			DiscountMWK:   p.DiscountMwk,
			AmountMWK:     p.AmountMwk,
			Currency:      p.Currency,
			Status:        p.Status,
			Method:        nullStr(p.Method),
			Reference:     nullStr(p.Reference),
			ProofDocument: p.ProofDocumentID,
			PeriodStart:   nullTimeRFC3339(p.PeriodStart),
			PeriodEnd:     nullTimeRFC3339(p.PeriodEnd),
			ConfirmedAt:   nullTimeRFC3339(p.ConfirmedAt),
			Notes:         nullStr(p.Notes),
			CreatedAt:     timeRFC3339(p.CreatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"payments": payments},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CancelSubscription marks the subscription cancelled; access continues until
// paid_until / trial end, then enforcement locks writes.
// POST /v1/subscription/cancel
func (h *CompanyHandler) CancelSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if scope.RoleCode != "owner" && !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, rbac.SubscriptionManage)
		return
	}

	subscription, err := h.q.GetSubscriptionByCompany(ctx, scope.CompanyID)
	if err != nil {
		httpx.WriteNotFound(w, "subscription")
		return
	}
	if subscription.Status == "cancelled" {
		httpx.WriteError(w, http.StatusConflict, "subscription already cancelled")
		return
	}

	// Cancel = stop renewing; keep access until the paid/trial period ends.
	if err := h.q.CancelSubscription(ctx, subscription.ID); err != nil {
		slog.ErrorContext(ctx, "cancel subscription", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	eventPublicID, _ := db.NewPublicID()
	metadata, _ := json.Marshal(map[string]any{"previous_status": subscription.Status})
	if err := h.q.InsertSubscriptionEvent(ctx, db.InsertSubscriptionEventParams{
		PublicID:       eventPublicID,
		CompanyID:      scope.CompanyID,
		SubscriptionID: sql.NullInt64{Int64: int64(subscription.ID), Valid: true},
		Event:          "subscription_cancelled",
		FromPlanID:     sql.NullInt64{Int64: int64(subscription.PlanID), Valid: true},
		ActorUserID:    sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
		Metadata:       metadata,
	}); err != nil {
		slog.WarnContext(ctx, "subscription event insert failed", "error", err)
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// decimalString formats a price for the DECIMAL(18,2) columns.
func decimalString(f float64) string {
	return strconv.FormatFloat(math.Round(f*100)/100, 'f', 2, 64)
}

// nullString converts an optional string into sql.NullString.
func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

// derefInt64 unwraps an optional int64 pointer for sql.NullInt64.
func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// ---------------------------------------------------------------------------
// Platform admin
// ---------------------------------------------------------------------------

// AdminCompanies lists every tenant with its subscription state.
// GET /v1/admin/companies — platform admins only.
func (h *CompanyHandler) AdminCompanies(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListAllCompanies(ctx, db.ListAllCompaniesParams{
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "admin list companies", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountAllCompanies(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "admin count companies", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	companies := make([]map[string]any, 0, len(rows))
	for _, c := range rows {
		companies = append(companies, map[string]any{
			"public_id":           publicID(c.PublicID),
			"name":                c.Name,
			"legal_name":          nullStr(c.LegalName),
			"slug":                c.Slug,
			"status":              c.Status,
			"plan_name":           nullStr(c.PlanName),
			"subscription_status": nullStr(c.SubStatus),
			"paid_until":          nullTimeRFC3339(c.PaidUntil),
			"trial_ends_at":       nullTimeRFC3339(c.TrialEndsAt),
			"payment_term_months": c.PaymentTermMonths.Int32,
			"created_at":          timeRFC3339(c.CreatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"companies": companies},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// AdminGetPaymentSettings returns the platform payment instructions shown on
// the website checkout. GET /v1/admin/payment-settings
func (h *CompanyHandler) AdminGetPaymentSettings(w http.ResponseWriter, r *http.Request) {
	if !h.requirePlatformAdmin(w, r) { return }
	val, err := h.q.GetPlatformSetting(r.Context(), "payment_instructions")
	if err != nil {
		httpx.WriteSuccess(w, http.StatusOK, map[string]any{"settings": nil})
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"settings": json.RawMessage(val)})
}

// AdminUpdatePaymentSettings replaces the payment instructions blob.
// PUT /v1/admin/payment-settings
func (h *CompanyHandler) AdminUpdatePaymentSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}
	var body json.RawMessage
	if !decodeBody(w, r, &body) { return }
	if err := h.q.UpsertPlatformSetting(ctx, db.UpsertPlatformSettingParams{
		Key: "payment_instructions", Value: body,
		UpdatedBy: sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
	}); err != nil {
		slog.ErrorContext(ctx, "update payment settings", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "saved"})
}

// AdminUpdatePlanPricing edits a plan's monthly price, prepaid discounts and
// active flag. PUT /v1/admin/plans/{code}
func (h *CompanyHandler) AdminUpdatePlanPricing(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}
	code := r.PathValue("code")
	var req struct {
		PriceMWK         string          `json:"price_mwk"`
		PrepaidDiscounts json.RawMessage `json:"prepaid_discounts"`
		IsActive         *bool           `json:"is_active"`
	}
	if !decodeBody(w, r, &req) { return }
	plan, err := h.q.GetPlanByCode(ctx, code)
	if err != nil {
		httpx.WriteNotFound(w, "plan")
		return
	}
	discounts := req.PrepaidDiscounts
	if len(discounts) == 0 { discounts = plan.PrepaidDiscounts }
	active := plan.IsActive
	if req.IsActive != nil { active = *req.IsActive }
	price := req.PriceMWK
	if price == "" { price = plan.PriceMwk }
	if err := h.q.UpdatePlanPricing(ctx, db.UpdatePlanPricingParams{
		PriceMwk: price, PrepaidDiscounts: discounts, IsActive: active, Code: code,
	}); err != nil {
		slog.ErrorContext(ctx, "update plan pricing", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "saved"})
}

// requirePlatformAdmin resolves scope and enforces is_platform_admin.
func (h *CompanyHandler) requirePlatformAdmin(w http.ResponseWriter, r *http.Request) bool {
	scope, ok := h.resolveScope(w, r)
	if !ok { return false }
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return false
	}
	return true
}

// PublicPlans serves the plan catalogue + payment instructions to the website
// without authentication. GET /v1/public/billing
func (h *CompanyHandler) PublicBilling(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	plans, err := h.q.ListPlans(ctx, db.ListPlansParams{Limit: 100, Offset: 0})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	out := make([]PlanView, 0, len(plans))
	for _, p := range plans {
		if p.Code == trialPlanCode { continue } // trial is not a sellable tier
		out = append(out, planView(p))
	}
	var settings json.RawMessage
	if v, err := h.q.GetPlatformSetting(ctx, "payment_instructions"); err == nil {
		settings = json.RawMessage(v)
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"plans": out,
		"payment_instructions": settings,
	})
}

// AdminCreatePlan adds a sellable plan to the catalogue.
// POST /v1/admin/plans
func (h *CompanyHandler) AdminCreatePlan(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}
	var req struct {
		Code             string          `json:"code"`
		Name             string          `json:"name"`
		Description      string          `json:"description"`
		PriceMWK         string          `json:"price_mwk"`
		MaxUsers         uint32          `json:"max_users"`
		MaxProjects      uint32          `json:"max_projects"`
		PrepaidDiscounts json.RawMessage `json:"prepaid_discounts"`
	}
	if !decodeBody(w, r, &req) { return }
	if req.Code == "" || req.Name == "" || req.PriceMWK == "" {
		httpx.WriteBadRequest(w, "code, name and price_mwk are required")
		return
	}
	pid, _ := db.NewPublicID()
	discounts := req.PrepaidDiscounts
	if len(discounts) == 0 { discounts = json.RawMessage(`{}`) }
	features := json.RawMessage(`{"projects":true,"boq":true,"procurement":true,"inventory":true,"payroll":true,"finance":true}`)
	_, err := h.q.CreatePlan(ctx, db.CreatePlanParams{
		PublicID: pid, Code: req.Code, Name: req.Name,
		Description: sql.NullString{String: req.Description, Valid: req.Description != ""},
		PriceMwk: req.PriceMWK, MaxUsers: req.MaxUsers, MaxProjects: req.MaxProjects,
		Features: features, PrepaidDiscounts: discounts,
	})
	if err != nil {
		slog.ErrorContext(ctx, "admin create plan", "error", err)
		httpx.WriteError(w, http.StatusConflict, "a plan with that code already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "created"})
}

// ---------------------------------------------------------------------------
// PayChangu gateway
// ---------------------------------------------------------------------------

// InitiateGatewayPayment creates a PayChangu hosted checkout session for a
// pending subscription payment and returns the checkout URL.
// POST /v1/subscription/payments/{public_id}/pay
func (h *CompanyHandler) InitiateGatewayPayment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pc := paychangu.New()
	if !pc.Enabled() {
		httpx.WriteError(w, http.StatusServiceUnavailable, "payment gateway is not configured")
		return
	}

	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	payment, err := h.q.GetSubscriptionPayment(ctx, pid)
	if err != nil {
		httpx.WriteNotFound(w, "payment")
		return
	}
	if payment.CompanyID != scope.CompanyID {
		httpx.WriteForbidden(w, rbac.SubscriptionManage)
		return
	}
	if payment.Status != "pending" {
		httpx.WriteError(w, http.StatusConflict, "payment is not pending")
		return
	}

	txRef := publicID(payment.PublicID)
	callbackBase := os.Getenv("PAYCHANGU_CALLBACK_BASE")
	if callbackBase == "" {
		callbackBase = "http://localhost:8000"
	}
	returnURL := appendPaymentParams(h.returnBase(), txRef, "")

	// Customer details for the PayChangu receipt — the user making the payment.
	firstName, lastName := "", ""
	if u, err := h.q.GetUserByID(ctx, scope.UserID); err == nil {
		firstName, lastName = u.FirstName, u.LastName
	}

	amount := payment.AmountMwk
	checkoutURL, err := pc.Initiate(ctx, paychangu.InitiateRequest{
		Amount:      amount,
		Currency:    payment.Currency,
		TxRef:       txRef,
		FirstName:   firstName,
		LastName:    lastName,
		Email:       scope.Email,
		CallbackURL: callbackBase + "/v1/subscription/payments/gateway/callback",
		ReturnURL:   returnURL,
		Meta:        []string{"subscription_payment:" + txRef},
		Title:       "Weaver360 subscription",
		Description: fmt.Sprintf("Plan payment — %s", payment.AmountMwk+" "+payment.Currency),
	})
	if err != nil {
		slog.ErrorContext(ctx, "paychangu initiate", "error", err)
		httpx.WriteError(w, http.StatusBadGateway, "could not start payment: "+err.Error())
		return
	}

	if err := h.q.SetSubscriptionPaymentGateway(ctx, db.SetSubscriptionPaymentGatewayParams{
		Reference:   sql.NullString{String: txRef, Valid: true},
		GatewayRef:  sql.NullString{String: txRef, Valid: true},
		CheckoutUrl: sql.NullString{String: checkoutURL, Valid: true},
		ID:          payment.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "store gateway info", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"checkout_url": checkoutURL,
		"tx_ref":       txRef,
	})
}

// GatewayCallback is the public IPN/return endpoint PayChangu redirects to
// after checkout. It verifies the transaction server-side and, on success,
// confirms the payment and applies the plan switch.
// GET /v1/subscription/payments/gateway/callback?tx_ref=...
func (h *CompanyHandler) GatewayCallback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	txRef := r.URL.Query().Get("tx_ref")
	if txRef == "" {
		httpx.WriteBadRequest(w, "tx_ref is required")
		return
	}

	pc := paychangu.New()
	if !pc.Enabled() {
		httpx.WriteError(w, http.StatusServiceUnavailable, "payment gateway is not configured")
		return
	}

	status, err := pc.Verify(ctx, txRef)
	if err != nil {
		slog.ErrorContext(ctx, "paychangu verify", "error", err)
		httpx.WriteError(w, http.StatusBadGateway, "could not verify payment")
		return
	}

	pid, err := db.UUIDBytes(txRef)
	if err != nil {
		httpx.WriteBadRequest(w, "invalid tx_ref")
		return
	}
	payment, err := h.q.GetSubscriptionPayment(ctx, pid)
	if err != nil {
		httpx.WriteNotFound(w, "payment")
		return
	}
	if payment.Status != "pending" {
		// Already processed — idempotent redirect.
		http.Redirect(w, r, appendPaymentParams(h.returnBase(), txRef, payment.Status), http.StatusFound)
		return
	}

	if status != "success" {
		httpx.WriteError(w, http.StatusPaymentRequired, "payment "+status)
		return
	}

	// Confirm + apply — same path as manual confirmation, actor is the system.
	res, err := h.q.ConfirmSubscriptionPayment(ctx, db.ConfirmSubscriptionPaymentParams{
		Method:          sql.NullString{String: "gateway", Valid: true},
		Reference:       sql.NullString{String: txRef, Valid: true},
		ConfirmedBy:     sql.NullInt64{},
		Notes:           sql.NullString{String: "confirmed via PayChangu", Valid: true},
		ID:              payment.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "confirm gateway payment", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		httpx.WriteError(w, http.StatusConflict, "payment is not pending")
		return
	}

	term := int32(payment.TermMonths)
	if err := h.q.UpdateSubscriptionPlan(ctx, db.UpdateSubscriptionPlanParams{
		PlanID:            payment.PlanID,
		Status:            "active",
		PaidUntil:         payment.PeriodEnd,
		PaymentTermMonths: sql.NullInt32{Int32: term, Valid: true},
		ID:                payment.SubscriptionID,
	}); err != nil {
		slog.ErrorContext(ctx, "apply gateway plan", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	eventPublicID, _ := db.NewPublicID()
	metadata, _ := json.Marshal(map[string]any{
		"payment_id": publicID(payment.PublicID),
		"tx_ref":     txRef,
		"gateway":    "paychangu",
	})
	_ = h.q.InsertSubscriptionEvent(ctx, db.InsertSubscriptionEventParams{
		PublicID:       eventPublicID,
		CompanyID:      payment.CompanyID,
		SubscriptionID: sql.NullInt64{Int64: int64(payment.SubscriptionID), Valid: true},
		Event:          "payment_confirmed",
		ToPlanID:       sql.NullInt64{Int64: int64(payment.PlanID), Valid: true},
		Metadata:       metadata,
	})

	http.Redirect(w, r, appendPaymentParams(h.returnBase(), txRef, "success"), http.StatusFound)
}

// returnBase is where the customer lands after gateway checkout.
func (h *CompanyHandler) returnBase() string {
	if v := os.Getenv("PAYMENT_RETURN_URL"); v != "" {
		return v
	}
	return "http://localhost:5173"
}

// appendPaymentParams adds payment/tx_ref/status query params to a return URL,
// preserving any existing query string or hash route (e.g. "https://site/#checkout").
func appendPaymentParams(base, txRef, status string) string {
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	u := base + sep + "payment=" + txRef
	if status != "" {
		u += "&status=" + status
	}
	return u
}

// AdminPayments lists every subscription payment across all tenants.
// GET /v1/admin/payments — platform admins only.
func (h *CompanyHandler) AdminPayments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListAllSubscriptionPayments(ctx, db.ListAllSubscriptionPaymentsParams{
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "admin list payments", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountAllSubscriptionPayments(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "admin count payments", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	payments := make([]map[string]any, 0, len(rows))
	for _, p := range rows {
		payments = append(payments, map[string]any{
			"public_id":      publicID(p.PublicID),
			"company_name":   p.CompanyName,
			"company_id":     publicID(p.CompanyPublicID),
			"plan_name":      p.PlanName,
			"plan_code":      p.PlanCode,
			"term_months":    p.TermMonths,
			"gross_mwk":      p.GrossMwk,
			"discount_mwk":   p.DiscountMwk,
			"amount_mwk":     p.AmountMwk,
			"currency":       p.Currency,
			"status":         p.Status,
			"method":         nullStr(p.Method),
			"reference":      nullStr(p.Reference),
			"period_start":   nullTimeRFC3339(p.PeriodStart),
			"period_end":     nullTimeRFC3339(p.PeriodEnd),
			"created_at":     timeRFC3339(p.CreatedAt),
			"confirmed_at":   nullTimeRFC3339(p.ConfirmedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"payments": payments},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// AdminPendingApprovals lists companies awaiting verification.
// GET /v1/admin/pending-approvals — platform admins only.
func (h *CompanyHandler) AdminPendingApprovals(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListPendingCompanies(ctx, db.ListPendingCompaniesParams{
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "admin list pending companies", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountPendingCompanies(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "admin count pending companies", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	companies := make([]map[string]any, 0, len(rows))
	for _, c := range rows {
		companies = append(companies, map[string]any{
			"public_id":              publicID(c.PublicID),
			"name":                   c.Name,
			"legal_name":             nullStr(c.LegalName),
			"slug":                   c.Slug,
			"email":                  nullStr(c.Email),
			"phone":                  nullStr(c.Phone),
			"tpin":                   nullStr(c.Tpin),
			"registration_number":    nullStr(c.RegistrationNumber),
			"region":                 nullStr(c.Region),
			"city":                   nullStr(c.City),
			"status":                 c.Status,
			"plan_name":              nullStr(c.PlanName),
			"subscription_status":    nullStr(c.SubStatus),
			"company_name":           c.Name,
			"request_type":           "company_verification",
			"title":                  "Company verification — " + c.Name,
			"created_at":             timeRFC3339(c.CreatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"approvals": companies, "companies": companies},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// AdminSetCompanyStatus approves or rejects a pending company.
// POST /v1/admin/companies/{public_id}/status  {"status":"active"|"suspended"}
func (h *CompanyHandler) AdminSetCompanyStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}

	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	company, err := h.q.GetCompanyByPublicID(ctx, pid)
	if err != nil {
		httpx.WriteNotFound(w, "company")
		return
	}

	var req struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.WriteBadRequest(w, "invalid request body")
		return
	}
	if req.Status != "active" && req.Status != "suspended" {
		httpx.WriteBadRequest(w, "status must be active or suspended")
		return
	}

	if err := h.q.SetCompanyStatus(ctx, db.SetCompanyStatusParams{
		Status: req.Status,
		ID:     company.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "admin set company status", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"message": "company " + req.Status,
		"status":  req.Status,
	})
}

// AdminSubscriptions lists every tenant subscription.
// GET /v1/admin/subscriptions — platform admins only.
func (h *CompanyHandler) AdminSubscriptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListAllSubscriptions(ctx, db.ListAllSubscriptionsParams{
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "admin list subscriptions", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountAllSubscriptions(ctx)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	subs := make([]map[string]any, 0, len(rows))
	for _, s := range rows {
		subs = append(subs, map[string]any{
			"public_id":            publicID(s.PublicID),
			"company_name":         s.CompanyName,
			"company_id":           publicID(s.CompanyPublicID),
			"plan_name":            s.PlanName,
			"plan_code":            s.PlanCode,
			"price_mwk":            s.PriceMwk,
			"status":               s.Status,
			"paid_until":           nullTimeRFC3339(s.PaidUntil),
			"trial_ends_at":        nullTimeRFC3339(s.TrialEndsAt),
			"payment_term_months":  s.PaymentTermMonths.Int32,
			"current_period_start": nullTimeRFC3339(s.CurrentPeriodStart),
			"current_period_end":   nullTimeRFC3339(s.CurrentPeriodEnd),
			"created_at":           timeRFC3339(s.CreatedAt),
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"subscriptions": subs},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// AdminConfirmPayment confirms a pending subscription payment and applies the
// plan switch — the platform-admin counterpart of ConfirmPayment.
// POST /v1/admin/payments/{public_id}/confirm  {"method"?,"reference"?,"notes"?}
func (h *CompanyHandler) AdminConfirmPayment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}

	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req struct {
		Method    string `json:"method"`
		Reference string `json:"reference"`
		Notes     string `json:"notes"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	method := req.Method
	if method == "" {
		method = "manual"
	}

	payment, err := h.q.GetSubscriptionPaymentByPublicID(ctx, pid)
	if err != nil {
		httpx.WriteNotFound(w, "payment")
		return
	}
	if payment.Status != "pending" {
		httpx.WriteError(w, http.StatusConflict, "payment is not pending")
		return
	}

	res, err := h.q.ConfirmSubscriptionPayment(ctx, db.ConfirmSubscriptionPaymentParams{
		Method:      sql.NullString{String: method, Valid: true},
		Reference:   sql.NullString{String: req.Reference, Valid: req.Reference != ""},
		ConfirmedBy: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		Notes:       sql.NullString{String: req.Notes, Valid: req.Notes != ""},
		ID:          payment.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "admin confirm payment", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		httpx.WriteError(w, http.StatusConflict, "payment is not pending")
		return
	}

	term := int32(payment.TermMonths)
	if err := h.q.UpdateSubscriptionPlan(ctx, db.UpdateSubscriptionPlanParams{
		PlanID:            payment.PlanID,
		Status:            "active",
		PaidUntil:         payment.PeriodEnd,
		PaymentTermMonths: sql.NullInt32{Int32: term, Valid: true},
		ID:                payment.SubscriptionID,
	}); err != nil {
		slog.ErrorContext(ctx, "admin apply plan", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	eventPublicID, _ := db.NewPublicID()
	metadata, _ := json.Marshal(map[string]any{
		"payment_id":     publicID(payment.PublicID),
		"confirmed_by":   "platform_admin",
		"admin_user_id":  scope.UserID,
	})
	_ = h.q.InsertSubscriptionEvent(ctx, db.InsertSubscriptionEventParams{
		PublicID:       eventPublicID,
		CompanyID:      payment.CompanyID,
		SubscriptionID: sql.NullInt64{Int64: int64(payment.SubscriptionID), Valid: true},
		Event:          "payment_confirmed",
		ToPlanID:       sql.NullInt64{Int64: int64(payment.PlanID), Valid: true},
		Metadata:       metadata,
	})

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"message": "payment confirmed"})
}

// AdminSwitchSubscription moves a company's subscription to a plan directly —
// no payment required (admin override / comped accounts).
// POST /v1/admin/companies/{public_id}/subscription  {"plan_code":"business"}
func (h *CompanyHandler) AdminSwitchSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, "platform admin")
		return
	}

	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	company, err := h.q.GetCompanyByPublicID(ctx, pid)
	if err != nil {
		httpx.WriteNotFound(w, "company")
		return
	}

	var req struct {
		PlanCode string `json:"plan_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PlanCode == "" {
		httpx.WriteBadRequest(w, "plan_code is required")
		return
	}
	plan, err := h.q.GetPlanByCode(ctx, req.PlanCode)
	if err != nil {
		httpx.WriteNotFound(w, "plan")
		return
	}

	// Upsert the subscription row: keep paid_until if still in the future.
	sub, err := h.q.GetSubscriptionByCompany(ctx, company.ID)
	if err != nil {
		// No subscription yet — create one on the chosen plan.
		subPublicID, _ := db.NewPublicID()
		periodEnd := sql.NullTime{Time: time.Now().AddDate(0, 1, 0), Valid: true}
		res, err := h.q.CreateSubscription(ctx, db.CreateSubscriptionParams{
			PublicID:           subPublicID,
			CompanyID:          company.ID,
			PlanID:             plan.ID,
			CurrentPeriodStart: sql.NullTime{Time: time.Now(), Valid: true},
			CurrentPeriodEnd:   periodEnd,
		})
		if err != nil {
			slog.ErrorContext(ctx, "admin create subscription", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		newID, _ := res.LastInsertId()
		if err := h.q.UpdateSubscriptionPlan(ctx, db.UpdateSubscriptionPlanParams{
			PlanID:            plan.ID,
			Status:            "active",
			PaidUntil:         periodEnd,
			PaymentTermMonths: sql.NullInt32{Int32: 1, Valid: true},
			ID:                uint64(newID),
		}); err != nil {
			slog.ErrorContext(ctx, "admin activate subscription", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	} else {
		if err := h.q.UpdateSubscriptionPlan(ctx, db.UpdateSubscriptionPlanParams{
			PlanID:            plan.ID,
			Status:            "active",
			PaidUntil:         sub.PaidUntil,
			PaymentTermMonths: sub.PaymentTermMonths,
			ID:                sub.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "admin switch plan", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"message":  "subscription switched to " + plan.Name,
		"plan":     plan.Name,
		"plan_code": plan.Code,
	})
}
