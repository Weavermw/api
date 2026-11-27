package handlers

import (
	"database/sql"
	"log/slog"
	"net/http"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4 (doc 13, 15): supplier evaluations.
//
// An evaluation is a nested resource of the supplier register, the same shape
// as contacts and payment accounts: it is resolved through the supplier's
// public_id inside the caller's company, so a supplier of another tenant
// reads as 404 and never leaks. The five score columns are what the
// spend-and-ranking report (doc 15) averages; the four component scores are
// required and the overall rating is derived from them when the client leaves
// it out, so a rating can never be invented by the wire.

// scoreStr renders a score for the DECIMAL(5,2) columns; averageStr confines
// the interface{} an AVG() aggregate comes back as to the same two decimals.
func scoreStr(d decimal.Decimal) string { return d.Round(2).StringFixed(2) }

func averageStr(v any) string { return decVal(numStr(v)).Round(2).StringFixed(2) }

// supplierEvaluationView is one evaluation of a supplier.
type supplierEvaluationView struct {
	PublicID          string `json:"public_id"`
	SupplierID        uint64 `json:"supplier_id"`
	EvaluatedByUserID uint64 `json:"evaluated_by_user_id"`
	EvaluatorName     any    `json:"evaluator_name"`
	EvaluationDate    string `json:"evaluation_date"`
	PeriodFrom        any    `json:"period_from"`
	PeriodTo          any    `json:"period_to"`
	QualityScore      string `json:"quality_score"`
	DeliveryScore     string `json:"delivery_score"`
	PriceScore        string `json:"price_score"`
	ServiceScore      string `json:"service_score"`
	OverallScore      string `json:"overall_score"`
	Notes             any    `json:"notes"`
	CreatedAt         string `json:"created_at"`
}

func supplierEvaluationToView(e db.SupplierEvaluation) supplierEvaluationView {
	return supplierEvaluationView{
		PublicID:          publicID(e.PublicID),
		SupplierID:        e.SupplierID,
		EvaluatedByUserID: e.EvaluatedByUserID,
		EvaluationDate:    e.EvaluationDate.Format("2006-01-02"),
		PeriodFrom:        nullDateOnly(e.PeriodFrom),
		PeriodTo:          nullDateOnly(e.PeriodTo),
		QualityScore:      e.QualityScore,
		DeliveryScore:     e.DeliveryScore,
		PriceScore:        e.PriceScore,
		ServiceScore:      e.ServiceScore,
		OverallScore:      e.OverallScore,
		Notes:             nullStr(e.Notes),
		CreatedAt:         e.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

func supplierEvaluationRowToView(row db.ListSupplierEvaluationsRow) supplierEvaluationView {
	return supplierEvaluationView{
		PublicID:          publicID(row.PublicID),
		SupplierID:        row.SupplierID,
		EvaluatedByUserID: row.EvaluatedByUserID,
		EvaluatorName:     row.EvaluatorName,
		EvaluationDate:    row.EvaluationDate.Format("2006-01-02"),
		PeriodFrom:        nullDateOnly(row.PeriodFrom),
		PeriodTo:          nullDateOnly(row.PeriodTo),
		QualityScore:      row.QualityScore,
		DeliveryScore:     row.DeliveryScore,
		PriceScore:        row.PriceScore,
		ServiceScore:      row.ServiceScore,
		OverallScore:      row.OverallScore,
		Notes:             nullStr(row.Notes),
		CreatedAt:         row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

// ListSupplierEvaluations GET /v1/suppliers/{public_id}/evaluations
//
// The supplier's evaluations newest first, alongside the average of each score
// so the caller has the ranking figure without a second call.
func (h *ProjectsHandler) ListSupplierEvaluations(w http.ResponseWriter, r *http.Request) {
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
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	rows, err := h.q.ListSupplierEvaluations(ctx, db.ListSupplierEvaluationsParams{
		CompanyID:  scope.CompanyID,
		SupplierID: supplier.ID,
		Limit:      int32(page.Limit),
		Offset:     int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list supplier evaluations: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSupplierEvaluations(ctx, db.CountSupplierEvaluationsParams{
		CompanyID:  scope.CompanyID,
		SupplierID: supplier.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list supplier evaluations: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	avgs, err := h.q.SupplierEvaluationAverages(ctx, db.SupplierEvaluationAveragesParams{
		CompanyID:  scope.CompanyID,
		SupplierID: supplier.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list supplier evaluations: averages failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	items := make([]supplierEvaluationView, 0, len(rows))
	for _, row := range rows {
		items = append(items, supplierEvaluationRowToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{
		"evaluations": items,
		"averages": map[string]string{
			"quality":  averageStr(avgs.AvgQuality),
			"delivery": averageStr(avgs.AvgDelivery),
			"price":    averageStr(avgs.AvgPrice),
			"service":  averageStr(avgs.AvgService),
			"overall":  averageStr(avgs.AvgOverall),
		},
	}, httpx.NewPagination(page.Limit, page.Offset, total))
}

type supplierEvaluationRequest struct {
	EvaluationDate string  `json:"evaluation_date"`
	PeriodFrom     string  `json:"period_from"`
	PeriodTo       string  `json:"period_to"`
	QualityScore   *string `json:"quality_score"`
	DeliveryScore  *string `json:"delivery_score"`
	PriceScore     *string `json:"price_score"`
	ServiceScore   *string `json:"service_score"`
	OverallScore   *string `json:"overall_score"`
	Notes          string  `json:"notes"`
}

type parsedSupplierEvaluation struct {
	EvaluationDate sql.NullTime
	PeriodFrom     sql.NullTime
	PeriodTo       sql.NullTime
	Quality        decimal.Decimal
	Delivery       decimal.Decimal
	Price          decimal.Decimal
	Service        decimal.Decimal
	Overall        decimal.Decimal
	Notes          sql.NullString
}

// scoreField reads one component score: present, a number, and no higher than
// 100. The name of the offending field is part of the message, so a fat-fingered
// request says which box it came from (doc 22.5 keeps percent-style scores as
// bare 0-100 numbers).
func scoreField(field string, raw *string) (decimal.Decimal, string) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return decimal.Zero, field + " is required"
	}
	d, err := parseDecimalField(field, *raw)
	if err != nil {
		return decimal.Zero, err.Error()
	}
	if d.GreaterThan(hundred) {
		return decimal.Zero, field + " must be between 0 and 100"
	}
	return d, ""
}

// parse validates the evaluation body. The four component scores are required;
// overall is optional and, when omitted or zero, is derived as the simple
// average of the components rounded to two decimals - so the stored rating
// always reflects the detail underneath it.
func (req *supplierEvaluationRequest) parse() (parsedSupplierEvaluation, string) {
	var p parsedSupplierEvaluation

	quality, problem := scoreField("quality_score", req.QualityScore)
	if problem != "" {
		return p, problem
	}
	delivery, problem := scoreField("delivery_score", req.DeliveryScore)
	if problem != "" {
		return p, problem
	}
	price, problem := scoreField("price_score", req.PriceScore)
	if problem != "" {
		return p, problem
	}
	service, problem := scoreField("service_score", req.ServiceScore)
	if problem != "" {
		return p, problem
	}
	p.Quality, p.Delivery, p.Price, p.Service = quality, delivery, price, service

	evaluationDate, err := parseDateField("evaluation_date", req.EvaluationDate)
	if err != nil {
		return p, err.Error()
	}
	if !evaluationDate.Valid {
		evaluationDate = sql.NullTime{Time: tenantNow(), Valid: true}
	}
	p.EvaluationDate = evaluationDate

	periodFrom, err := parseDateField("period_from", req.PeriodFrom)
	if err != nil {
		return p, err.Error()
	}
	periodTo, err := parseDateField("period_to", req.PeriodTo)
	if err != nil {
		return p, err.Error()
	}
	if periodFrom.Valid && periodTo.Valid && periodTo.Time.Before(periodFrom.Time) {
		return p, "period_to must be on or after period_from"
	}
	p.PeriodFrom, p.PeriodTo = periodFrom, periodTo

	if req.OverallScore != nil && strings.TrimSpace(*req.OverallScore) != "" {
		overall, err := parseDecimalField("overall_score", *req.OverallScore)
		if err != nil {
			return p, err.Error()
		}
		if overall.GreaterThan(hundred) {
			return p, "overall_score must be between 0 and 100"
		}
		p.Overall = overall
	}
	if p.Overall.IsZero() {
		p.Overall = quality.Add(delivery).Add(price).Add(service).
			Div(decimal.NewFromInt(4)).Round(2)
	}
	p.Notes = nullIfBlank(strings.TrimSpace(req.Notes))
	return p, ""
}

// CreateSupplierEvaluation POST /v1/suppliers/{public_id}/evaluations
//
// The evaluator is the authenticated caller, never the body: a rating is a
// statement somebody is accountable for.
func (h *ProjectsHandler) CreateSupplierEvaluation(w http.ResponseWriter, r *http.Request) {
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

	var req supplierEvaluationRequest
	if !decodeBody(w, r, &req) {
		return
	}
	parsed, problem := req.parse()
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateSupplierEvaluation(ctx, db.CreateSupplierEvaluationParams{
		PublicID:          buf,
		CompanyID:         scope.CompanyID,
		SupplierID:        supplier.ID,
		EvaluatedByUserID: scope.UserID,
		EvaluationDate:    parsed.EvaluationDate.Time,
		PeriodFrom:        parsed.PeriodFrom,
		PeriodTo:          parsed.PeriodTo,
		QualityScore:      scoreStr(parsed.Quality),
		DeliveryScore:     scoreStr(parsed.Delivery),
		PriceScore:        scoreStr(parsed.Price),
		ServiceScore:      scoreStr(parsed.Service),
		OverallScore:      scoreStr(parsed.Overall),
		Notes:             parsed.Notes,
	}); err != nil {
		slog.ErrorContext(ctx, "create supplier evaluation: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	created, err := h.q.GetSupplierEvaluationByPublicID(ctx, db.GetSupplierEvaluationByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  buf,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create supplier evaluation: read back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSupplierEvaluationCreate, EntitySupplierEvaluation, publicID(created.PublicID),
		map[string]interface{}{
			"supplier":      publicID(supplier.PublicID),
			"overall_score": created.OverallScore,
		})
	httpx.WriteSuccess(w, http.StatusCreated, supplierEvaluationToView(created))
}
