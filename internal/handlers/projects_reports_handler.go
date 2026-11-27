package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4 sections 9.3 and 15: budget control and the report catalogue.
//
// Every report here is a read-only projection. It never writes, never audits,
// and never trusts the request for the tenant (company_id comes from the token)
// or for the data scope (project-linked reports carry the doc 11 predicate in
// SQL). Money and quantities arrive from SQL either as DECIMAL strings or as
// COALESCE'd aggregates (interface{}) and are rendered with decimal - never a
// float. Where a report exposes rates, amounts or costs, they are hidden from a
// caller without boq.view_rates, the same rule the BOQ readers follow (doc 22).

// procurementReportNames is the catalogue the dispatcher answers to. It is also
// what an unknown name is told to pick from, so the two can never drift apart.
var procurementReportNames = []string{
	"boq-vs-actual",
	"project-commitments",
	"unbudgeted-requests",
	"open-purchase-orders",
	"goods-received-register",
	"received-not-invoiced",
	"invoice-exceptions",
	"supplier-spend",
	"price-history",
	"quotation-comparison",
	"procurement-cycle-time",
	"purchase-register-vat",
	"supplier-compliance",
}

// reportFilters is the one filter shape the whole catalogue accepts (doc 15):
// project, supplier, and a date range, plus the shared pagination. A report
// reads only the parts it needs; the dispatcher parses them once.
type reportFilters struct {
	companyID  uint64
	page       httpx.Pagination
	projectID  sql.NullInt64
	supplierID sql.NullInt64
	from       sql.NullTime
	to         sql.NullTime
	viewAll    any
	memberID   sql.NullInt64
}

// ProcurementReport GET /v1/procurement/reports/{name}
//
// One route, thirteen reports. An unknown name answers 404 with the list of
// valid names rather than a silent fall-through.
func (h *ProjectsHandler) ProcurementReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	name := strings.TrimSpace(r.PathValue("name"))
	f, ok := h.parseReportFilters(ctx, w, scope, r)
	if !ok {
		return
	}
	switch name {
	case "boq-vs-actual":
		h.reportBoqVsActual(ctx, w, f)
	case "project-commitments":
		h.reportProjectCommitments(ctx, w, f)
	case "unbudgeted-requests":
		h.reportUnbudgetedRequests(ctx, w, f)
	case "open-purchase-orders":
		h.reportOpenPurchaseOrders(ctx, w, f)
	case "goods-received-register":
		h.reportGoodsReceivedRegister(ctx, w, f)
	case "received-not-invoiced":
		h.reportReceivedNotInvoiced(ctx, w, f)
	case "invoice-exceptions":
		h.reportInvoiceExceptions(ctx, w, f)
	case "supplier-spend":
		h.reportSupplierSpend(ctx, w, f)
	case "price-history":
		h.reportPriceHistory(ctx, w, f)
	case "quotation-comparison":
		h.reportQuotationComparison(ctx, w, r, scope)
	case "procurement-cycle-time":
		h.reportProcurementCycleTime(ctx, w, f)
	case "purchase-register-vat":
		h.reportPurchaseRegisterVat(ctx, w, f)
	case "supplier-compliance":
		h.reportSupplierCompliance(ctx, w, f)
	default:
		httpx.WriteJSON(w, http.StatusNotFound, httpx.Response{
			Success: false,
			Error:   "unknown report: " + name,
			Data:    map[string]any{"valid_reports": procurementReportNames},
		})
	}
}

// BoqVsActual GET /v1/projects/{public_id}/boq-vs-actual
//
// The project-scoped form of the boq-vs-actual report: each budget line's
// quantity chain (doc 9.1) beside its cost view (doc 9.3).
func (h *ProjectsHandler) BoqVsActual(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	projectIDBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, projectIDBytes)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	f := h.reportBase(ctx, scope, page)
	f.projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	h.reportBoqVsActual(ctx, w, f)
}

// --- filter parsing and shared plumbing -----------------------------------------

// reportBase seeds the parts of a filter that only depend on the caller.
func (h *ProjectsHandler) reportBase(ctx context.Context, scope Scope, page httpx.Pagination) reportFilters {
	f := reportFilters{companyID: scope.CompanyID, page: page, viewAll: 0,
		memberID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true}}
	if h.callerHas(ctx, rbac.ProjectsViewAll) {
		f.viewAll = 1
	}
	return f
}

// parseReportFilters resolves ?project_id=, ?supplier_id=, ?from= and ?to=
// against the caller's tenant. A project the caller cannot see is answered as
// not found, never as an empty page, so the filter cannot be used to probe.
func (h *ProjectsHandler) parseReportFilters(ctx context.Context, w http.ResponseWriter,
	scope Scope, r *http.Request) (reportFilters, bool) {
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return reportFilters{}, false
	}
	f := h.reportBase(ctx, scope, page)

	if raw := first(r.URL.Query(), "project_id"); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return reportFilters{}, false
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "project")
				return reportFilters{}, false
			}
			slog.ErrorContext(ctx, "report filter: project lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return reportFilters{}, false
		}
		if !h.canSeeProject(ctx, w, scope, project.ID) {
			return reportFilters{}, false
		}
		f.projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}

	if raw := first(r.URL.Query(), "supplier_id"); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return reportFilters{}, false
		}
		supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "supplier")
				return reportFilters{}, false
			}
			slog.ErrorContext(ctx, "report filter: supplier lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return reportFilters{}, false
		}
		f.supplierID = sql.NullInt64{Int64: int64(supplier.ID), Valid: true}
	}

	for _, key := range []string{"from", "to"} {
		raw := first(r.URL.Query(), key)
		if raw == "" {
			continue
		}
		value, err := parseDateField(key, raw)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return reportFilters{}, false
		}
		if key == "from" {
			f.from = value
		} else {
			f.to = value
		}
	}
	return f, true
}

// writeReport answers one report: the rows under their own key, beside the
// report name, plus the shared pagination envelope. The queries page in SQL but
// carry no paired COUNT, so total is the number of rows seen up to and including
// this page.
func writeReport(w http.ResponseWriter, name, key string, rows any, n int, page httpx.Pagination) {
	httpx.WriteList(w, http.StatusOK, map[string]any{"report": name, key: rows},
		httpx.NewPagination(page.Limit, page.Offset, page.Offset+int64(n)))
}

func reportQueryErr(ctx context.Context, w http.ResponseWriter, name string, err error) {
	slog.ErrorContext(ctx, "report query failed", "report", name, "error", err)
	httpx.WriteInternalError(w)
}

// reportMoney renders a DECIMAL column or a COALESCE'd aggregate as money.
func reportMoney(v any) string { return moneyStr(decVal(numStr(v))) }

// reportQty renders a quantity the same way, to three places.
func reportQty(v any) string { return qtyStr(decVal(numStr(v))) }

// reportScore renders an averaged score to two places.
func reportScore(v any) string { return decVal(numStr(v)).Round(2).StringFixed(2) }

// reportPublicID renders a BINARY(16) that may be absent (a NULL from a LEFT
// JOIN, or a UNION branch with no project) as JSON null, never a zero UUID.
func reportPublicID(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return db.UUIDString(b)
}

// reportDate renders a nullable DATE that sqlc could only type as interface{}.
func reportDate(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case time.Time:
		return dateOnly(t)
	case []byte:
		if len(t) == 0 {
			return nil
		}
		return string(t)
	case string:
		if t == "" {
			return nil
		}
		return t
	default:
		return fmt.Sprint(t)
	}
}

// --- 1. boq-vs-actual ------------------------------------------------------------

type boqVsActualView struct {
	BudgetLineID     string `json:"budget_line_id"`
	ProjectNumber    string `json:"project_number"`
	ProjectName      string `json:"project_name"`
	SourceItemNumber any    `json:"source_item_number"`
	Description      string `json:"description"`
	UnitCode         any    `json:"unit_code"`
	UnitName         any    `json:"unit_name"`
	OriginalQty      string `json:"original_qty"`
	BudgetQty        string `json:"budget_qty"`
	QtyRequested     string `json:"qty_requested"`
	QtyOrdered       string `json:"qty_ordered"`
	QtyReceived      string `json:"qty_received"`
	Remaining        string `json:"remaining"`
	BudgetRate       any    `json:"budget_rate"`
	BudgetCost       any    `json:"budget_cost"`
	CommittedCost    any    `json:"committed_cost"`
	ReceivedCost     any    `json:"received_cost"`
	InvoicedCost     any    `json:"invoiced_cost"`
	Variance         any    `json:"variance"`
	Status           string `json:"status"`
}

func (h *ProjectsHandler) reportBoqVsActual(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.BoqVsActualReport(ctx, db.BoqVsActualReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID,
		ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "boq-vs-actual", err)
		return
	}
	showRates := h.showBoqRates(ctx)
	views := make([]boqVsActualView, 0, len(rows))
	for _, row := range rows {
		qtyOrdered := decVal(numStr(row.QtyOrdered))
		v := boqVsActualView{
			BudgetLineID: publicID(row.PublicID), ProjectNumber: row.ProjectNumber,
			ProjectName: row.ProjectName, SourceItemNumber: nullStr(row.SourceItemNumber),
			Description: row.Description, UnitCode: nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
			OriginalQty:  reportQty(row.OriginalQty),
			BudgetQty:    reportQty(row.BudgetQty),
			QtyRequested: reportQty(row.QtyRequested),
			QtyOrdered:   reportQty(row.QtyOrdered),
			QtyReceived:  reportQty(row.QtyReceived),
			Remaining:    qtyStr(decVal(row.BudgetQty).Sub(qtyOrdered)),
			Status:       row.Status,
		}
		if showRates {
			budget := decVal(row.BudgetAmount)
			committed := decVal(numStr(row.CommittedCost))
			v.BudgetRate = rateStr(decVal(row.BudgetRate))
			v.BudgetCost = moneyStr(budget)
			v.CommittedCost = moneyStr(committed)
			v.ReceivedCost = reportMoney(row.ReceivedCost)
			v.InvoicedCost = reportMoney(row.InvoicedCost)
			v.Variance = moneyStr(budget.Sub(committed))
		}
		views = append(views, v)
	}
	writeReport(w, "boq-vs-actual", "lines", views, len(views), f.page)
}

// --- 2. project-commitments ------------------------------------------------------

type projectCommitmentView struct {
	ProjectPublicID  any    `json:"project_public_id"`
	ProjectNumber    any    `json:"project_number"`
	ProjectName      any    `json:"project_name"`
	SupplierPublicID string `json:"supplier_public_id"`
	SupplierCode     string `json:"supplier_code"`
	SupplierName     string `json:"supplier_name"`
	CategoryName     string `json:"category_name"`
	PoCount          int64  `json:"po_count"`
	OrderedQty       string `json:"ordered_qty"`
	CommittedNet     string `json:"committed_net"`
}

func (h *ProjectsHandler) reportProjectCommitments(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.ProjectCommitmentsReport(ctx, db.ProjectCommitmentsReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, SupplierID: f.supplierID,
		From: f.from, To: f.to, ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "project-commitments", err)
		return
	}
	showRates := h.showBoqRates(ctx)
	views := make([]projectCommitmentView, 0, len(rows))
	for _, row := range rows {
		v := projectCommitmentView{
			ProjectPublicID: nullPublicID(row.ProjectPublicID), ProjectNumber: nullStr(row.ProjectNumber),
			ProjectName: nullStr(row.ProjectName), SupplierPublicID: publicID(row.SupplierPublicID),
			SupplierCode: row.SupplierCode, SupplierName: row.SupplierName,
			CategoryName: row.CategoryName, PoCount: row.PoCount, OrderedQty: reportQty(row.OrderedQty),
		}
		if showRates {
			v.CommittedNet = reportMoney(row.CommittedNet)
		}
		views = append(views, v)
	}
	writeReport(w, "project-commitments", "rows", views, len(views), f.page)
}

// --- 3. unbudgeted-requests ------------------------------------------------------

type unbudgetedLineView struct {
	Kind            string `json:"kind"`
	ProjectPublicID any    `json:"project_public_id"`
	ProjectNumber   string `json:"project_number"`
	ProjectName     string `json:"project_name"`
	SupplierName    string `json:"supplier_name"`
	ReferenceNumber string `json:"reference_number"`
	Description     string `json:"description"`
	Quantity        string `json:"quantity"`
	Status          string `json:"status"`
}

func (h *ProjectsHandler) reportUnbudgetedRequests(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.UnbudgetedLinesReport(ctx, db.UnbudgetedLinesReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, From: f.from, To: f.to,
		ViewAll: f.viewAll, MemberUserID: f.memberID, SupplierID: f.supplierID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "unbudgeted-requests", err)
		return
	}
	views := make([]unbudgetedLineView, 0, len(rows))
	for _, row := range rows {
		views = append(views, unbudgetedLineView{
			Kind: row.Kind, ProjectPublicID: reportPublicID(row.ProjectPublicID),
			ProjectNumber: row.ProjectNumber, ProjectName: row.ProjectName,
			SupplierName: row.SupplierName, ReferenceNumber: row.ReferenceNumber,
			Description: row.Description, Quantity: reportQty(row.Quantity), Status: row.Status,
		})
	}
	writeReport(w, "unbudgeted-requests", "rows", views, len(views), f.page)
}

// --- 4. open-purchase-orders -----------------------------------------------------

type openPurchaseOrderView struct {
	PoPublicID       string `json:"po_public_id"`
	PoNumber         string `json:"po_number"`
	OrderDate        string `json:"order_date"`
	RequiredDate     any    `json:"required_date"`
	Status           string `json:"status"`
	SupplierPublicID string `json:"supplier_public_id"`
	SupplierCode     string `json:"supplier_code"`
	SupplierName     string `json:"supplier_name"`
	ProjectPublicID  any    `json:"project_public_id"`
	ProjectNumber    any    `json:"project_number"`
	ProjectName      any    `json:"project_name"`
	LineCount        int64  `json:"line_count"`
	OutstandingQty   string `json:"outstanding_qty"`
	OutstandingValue any    `json:"outstanding_value"`
}

func (h *ProjectsHandler) reportOpenPurchaseOrders(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.OpenPurchaseOrdersReport(ctx, db.OpenPurchaseOrdersReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, SupplierID: f.supplierID,
		From: f.from, To: f.to, ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "open-purchase-orders", err)
		return
	}
	showRates := h.showBoqRates(ctx)
	views := make([]openPurchaseOrderView, 0, len(rows))
	for _, row := range rows {
		v := openPurchaseOrderView{
			PoPublicID: publicID(row.PoPublicID), PoNumber: row.PoNumber,
			OrderDate: dateOnly(row.OrderDate), RequiredDate: nullDate(row.RequiredDate),
			Status: row.Status, SupplierPublicID: publicID(row.SupplierPublicID),
			SupplierCode: row.SupplierCode, SupplierName: row.SupplierName,
			ProjectPublicID: nullPublicID(row.ProjectPublicID), ProjectNumber: nullStr(row.ProjectNumber),
			ProjectName: nullStr(row.ProjectName), LineCount: row.LineCount,
			OutstandingQty: reportQty(row.OutstandingQty),
		}
		if showRates {
			v.OutstandingValue = reportMoney(row.OutstandingValue)
		}
		views = append(views, v)
	}
	writeReport(w, "open-purchase-orders", "rows", views, len(views), f.page)
}

// --- 5. goods-received-register --------------------------------------------------

type goodsReceivedView struct {
	GrnPublicID      string `json:"grn_public_id"`
	GrnNumber        string `json:"grn_number"`
	ReceivedDate     string `json:"received_date"`
	Status           string `json:"status"`
	SupplierPublicID string `json:"supplier_public_id"`
	SupplierCode     string `json:"supplier_code"`
	SupplierName     string `json:"supplier_name"`
	ProjectPublicID  any    `json:"project_public_id"`
	ProjectNumber    any    `json:"project_number"`
	ProjectName      any    `json:"project_name"`
	PoNumber         string `json:"po_number"`
	LineCount        int64  `json:"line_count"`
	TotalAcceptedQty string `json:"total_accepted_qty"`
}

func (h *ProjectsHandler) reportGoodsReceivedRegister(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.GoodsReceivedRegisterReport(ctx, db.GoodsReceivedRegisterReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, SupplierID: f.supplierID,
		From: f.from, To: f.to, ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "goods-received-register", err)
		return
	}
	views := make([]goodsReceivedView, 0, len(rows))
	for _, row := range rows {
		views = append(views, goodsReceivedView{
			GrnPublicID: publicID(row.GrnPublicID), GrnNumber: row.GrnNumber,
			ReceivedDate: dateOnly(row.ReceivedDate), Status: row.Status,
			SupplierPublicID: publicID(row.SupplierPublicID), SupplierCode: row.SupplierCode,
			SupplierName: row.SupplierName, ProjectPublicID: nullPublicID(row.ProjectPublicID),
			ProjectNumber: nullStr(row.ProjectNumber), ProjectName: nullStr(row.ProjectName),
			PoNumber: row.PoNumber, LineCount: row.LineCount,
			TotalAcceptedQty: reportQty(row.TotalAcceptedQty),
		})
	}
	writeReport(w, "goods-received-register", "rows", views, len(views), f.page)
}

// --- 6. received-not-invoiced ----------------------------------------------------

type receivedNotInvoicedView struct {
	GrnPublicID      string `json:"grn_public_id"`
	GrnNumber        string `json:"grn_number"`
	ReceivedDate     string `json:"received_date"`
	SupplierPublicID string `json:"supplier_public_id"`
	SupplierCode     string `json:"supplier_code"`
	SupplierName     string `json:"supplier_name"`
	ProjectPublicID  any    `json:"project_public_id"`
	ProjectNumber    any    `json:"project_number"`
	ProjectName      any    `json:"project_name"`
	PoNumber         string `json:"po_number"`
	Description      string `json:"description"`
	QuantityAccepted string `json:"quantity_accepted"`
	UnitPrice        any    `json:"unit_price"`
	ReceivedValue    any    `json:"received_value"`
	InvoicedQty      string `json:"invoiced_qty"`
	InvoicedValue    any    `json:"invoiced_value"`
	OutstandingValue any    `json:"outstanding_value"`
}

func (h *ProjectsHandler) reportReceivedNotInvoiced(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.ReceivedNotInvoicedReport(ctx, db.ReceivedNotInvoicedReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, SupplierID: f.supplierID,
		From: f.from, To: f.to, ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "received-not-invoiced", err)
		return
	}
	showRates := h.showBoqRates(ctx)
	views := make([]receivedNotInvoicedView, 0, len(rows))
	for _, row := range rows {
		received := decVal(numStr(row.ReceivedValue))
		invoiced := decVal(numStr(row.InvoicedValue))
		v := receivedNotInvoicedView{
			GrnPublicID: publicID(row.GrnPublicID), GrnNumber: row.GrnNumber,
			ReceivedDate: dateOnly(row.ReceivedDate), SupplierPublicID: publicID(row.SupplierPublicID),
			SupplierCode: row.SupplierCode, SupplierName: row.SupplierName,
			ProjectPublicID: nullPublicID(row.ProjectPublicID), ProjectNumber: nullStr(row.ProjectNumber),
			ProjectName: nullStr(row.ProjectName), PoNumber: row.PoNumber,
			Description: row.Description, QuantityAccepted: reportQty(row.QuantityAccepted),
			InvoicedQty: reportQty(row.InvoicedQty),
		}
		if showRates {
			v.UnitPrice = rateStr(decVal(row.UnitPrice))
			v.ReceivedValue = moneyStr(received)
			v.InvoicedValue = moneyStr(invoiced)
			v.OutstandingValue = moneyStr(received.Sub(invoiced))
		}
		views = append(views, v)
	}
	writeReport(w, "received-not-invoiced", "rows", views, len(views), f.page)
}

// --- 7. invoice-exceptions -------------------------------------------------------

type invoiceExceptionView struct {
	InvoicePublicID       string `json:"invoice_public_id"`
	InternalReference     string `json:"internal_reference"`
	SupplierInvoiceNumber string `json:"supplier_invoice_number"`
	InvoiceDate           string `json:"invoice_date"`
	Status                string `json:"status"`
	MatchStatus           string `json:"match_status"`
	VarianceReason        any    `json:"variance_reason"`
	SupplierPublicID      string `json:"supplier_public_id"`
	SupplierCode          string `json:"supplier_code"`
	SupplierName          string `json:"supplier_name"`
	ProjectPublicID       any    `json:"project_public_id"`
	ProjectNumber         any    `json:"project_number"`
	ProjectName           any    `json:"project_name"`
	PoNumber              any    `json:"po_number"`
	Description           string `json:"description"`
	Quantity              string `json:"quantity"`
	UnitPrice             string `json:"unit_price"`
	LineTotal             string `json:"line_total"`
	MatchedQuantity       string `json:"matched_quantity"`
	PriceVariance         string `json:"price_variance"`
	QuantityVariance      string `json:"quantity_variance"`
}

func (h *ProjectsHandler) reportInvoiceExceptions(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.InvoiceExceptionsReport(ctx, db.InvoiceExceptionsReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, SupplierID: f.supplierID,
		From: f.from, To: f.to, ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "invoice-exceptions", err)
		return
	}
	views := make([]invoiceExceptionView, 0, len(rows))
	for _, row := range rows {
		views = append(views, invoiceExceptionView{
			InvoicePublicID: publicID(row.InvoicePublicID), InternalReference: row.InternalReference,
			SupplierInvoiceNumber: row.SupplierInvoiceNumber, InvoiceDate: dateOnly(row.InvoiceDate),
			Status: row.Status, MatchStatus: row.MatchStatus, VarianceReason: nullStr(row.VarianceReason),
			SupplierPublicID: publicID(row.SupplierPublicID), SupplierCode: row.SupplierCode,
			SupplierName: row.SupplierName, ProjectPublicID: nullPublicID(row.ProjectPublicID),
			ProjectNumber: nullStr(row.ProjectNumber), ProjectName: nullStr(row.ProjectName),
			PoNumber: nullStr(row.PoNumber), Description: row.Description,
			Quantity: reportQty(row.Quantity), UnitPrice: rateStr(decVal(row.UnitPrice)),
			LineTotal: reportMoney(row.LineTotal), MatchedQuantity: reportQty(row.MatchedQuantity),
			PriceVariance: reportMoney(row.PriceVariance), QuantityVariance: reportQty(row.QuantityVariance),
		})
	}
	writeReport(w, "invoice-exceptions", "rows", views, len(views), f.page)
}

// --- 8. supplier-spend -----------------------------------------------------------

type supplierSpendView struct {
	SupplierPublicID string `json:"supplier_public_id"`
	SupplierCode     string `json:"supplier_code"`
	SupplierName     string `json:"supplier_name"`
	SupplierStatus   string `json:"supplier_status"`
	RatingAvg        any    `json:"rating_avg"`
	PoCount          int64  `json:"po_count"`
	CommittedSpend   any    `json:"committed_spend"`
	InvoiceCount     int64  `json:"invoice_count"`
	GrnCount         int64  `json:"grn_count"`
	OnTimeCount      int64  `json:"on_time_count"`
	AvgQuality       string `json:"avg_quality"`
	AvgDelivery      string `json:"avg_delivery"`
	AvgPrice         string `json:"avg_price"`
	AvgService       string `json:"avg_service"`
	AvgOverall       string `json:"avg_overall"`
	EvaluationCount  int64  `json:"evaluation_count"`
}

func (h *ProjectsHandler) reportSupplierSpend(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.SupplierSpendReport(ctx, db.SupplierSpendReportParams{
		ViewAll: f.viewAll, MemberUserID: f.memberID,
		CompanyID: f.companyID, SupplierID: f.supplierID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "supplier-spend", err)
		return
	}
	showRates := h.showBoqRates(ctx)
	views := make([]supplierSpendView, 0, len(rows))
	for _, row := range rows {
		v := supplierSpendView{
			SupplierPublicID: publicID(row.SupplierPublicID), SupplierCode: row.SupplierCode,
			SupplierName: row.SupplierName, SupplierStatus: row.SupplierStatus,
			RatingAvg: nullStr(row.RatingAvg), PoCount: toInt64(row.PoCount),
			InvoiceCount: toInt64(row.InvoiceCount), GrnCount: toInt64(row.GrnCount),
			OnTimeCount: toInt64(row.OnTimeCount), AvgQuality: reportScore(row.AvgQuality),
			AvgDelivery: reportScore(row.AvgDelivery), AvgPrice: reportScore(row.AvgPrice),
			AvgService: reportScore(row.AvgService), AvgOverall: reportScore(row.AvgOverall),
			EvaluationCount: toInt64(row.EvaluationCount),
		}
		if showRates {
			v.CommittedSpend = reportMoney(row.CommittedSpend)
		}
		views = append(views, v)
	}
	writeReport(w, "supplier-spend", "rows", views, len(views), f.page)
}

// --- 9. price-history ------------------------------------------------------------

type priceHistoryView struct {
	ItemPublicID     string `json:"item_public_id"`
	ItemCode         string `json:"item_code"`
	ItemName         string `json:"item_name"`
	UnitCode         any    `json:"unit_code"`
	UnitName         any    `json:"unit_name"`
	SupplierPublicID any    `json:"supplier_public_id"`
	SupplierCode     any    `json:"supplier_code"`
	SupplierName     any    `json:"supplier_name"`
	UnitPrice        string `json:"unit_price"`
	Currency         string `json:"currency"`
	ValidFrom        string `json:"valid_from"`
	ValidTo          any    `json:"valid_to"`
	Source           string `json:"source"`
}

func (h *ProjectsHandler) reportPriceHistory(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.PriceHistoryReport(ctx, db.PriceHistoryReportParams{
		CompanyID: f.companyID, SupplierID: f.supplierID,
		From: f.from, To: f.to, Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "price-history", err)
		return
	}
	views := make([]priceHistoryView, 0, len(rows))
	for _, row := range rows {
		views = append(views, priceHistoryView{
			ItemPublicID: publicID(row.ItemPublicID), ItemCode: row.ItemCode, ItemName: row.ItemName,
			UnitCode: nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
			SupplierPublicID: nullPublicID(row.SupplierPublicID), SupplierCode: nullStr(row.SupplierCode),
			SupplierName: nullStr(row.SupplierName), UnitPrice: rateStr(decVal(row.UnitPrice)),
			Currency: row.Currency, ValidFrom: dateOnly(row.ValidFrom), ValidTo: nullDate(row.ValidTo),
			Source: row.Source,
		})
	}
	writeReport(w, "price-history", "rows", views, len(views), f.page)
}

// --- 10. quotation-comparison ----------------------------------------------------

// reportQuotationComparison reuses the RFQ comparison queries rather than
// duplicating them: the report is the same matrix the award screen shows, kept
// for approvers and audits. It needs ?rfq_id=.
func (h *ProjectsHandler) reportQuotationComparison(ctx context.Context, w http.ResponseWriter,
	r *http.Request, scope Scope) {
	raw := first(r.URL.Query(), "rfq_id")
	if raw == "" {
		httpx.WriteBadRequest(w, "rfq_id is required for the quotation-comparison report")
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, raw)
	if !ok {
		return
	}
	lineRows, err := h.q.ListRfqLines(ctx, db.ListRfqLinesParams{CompanyID: scope.CompanyID, RfqID: rfq.ID})
	if err != nil {
		reportQueryErr(ctx, w, "quotation-comparison", err)
		return
	}
	quotations, err := h.q.ListQuotationsForRfq(ctx, db.ListQuotationsForRfqParams{CompanyID: scope.CompanyID, RfqID: rfq.ID})
	if err != nil {
		reportQueryErr(ctx, w, "quotation-comparison", err)
		return
	}
	quoteLines, err := h.q.ListQuotationLinesForRfq(ctx, db.ListQuotationLinesForRfqParams{CompanyID: scope.CompanyID, RfqID: rfq.ID})
	if err != nil {
		reportQueryErr(ctx, w, "quotation-comparison", err)
		return
	}
	byQuotation := make(map[uint64]db.ListQuotationsForRfqRow, len(quotations))
	for _, qt := range quotations {
		byQuotation[qt.ID] = qt
	}
	lowest := make(map[uint64]decimal.Decimal, len(lineRows))
	for _, ql := range quoteLines {
		price := decVal(ql.UnitPrice)
		current, seen := lowest[ql.RfqLineID]
		if !seen || price.LessThan(current) {
			lowest[ql.RfqLineID] = price
		}
	}
	cellsByLine := make(map[uint64][]comparisonCell, len(lineRows))
	for _, ql := range quoteLines {
		qt, ok := byQuotation[ql.QuotationID]
		if !ok {
			continue
		}
		cellsByLine[ql.RfqLineID] = append(cellsByLine[ql.RfqLineID], comparisonCell{
			QuotationID: ql.ID, QuotationPublic: publicID(qt.PublicID), SupplierName: qt.SupplierName,
			Quantity: ql.Quantity, UnitPrice: ql.UnitPrice, LineTotal: ql.LineTotal,
			LeadTimeDays: nullInt32(ql.LeadTimeDays), BrandOrSpec: nullStr(ql.BrandOrSpec),
			IsLowest:   decVal(ql.UnitPrice).Equal(lowest[ql.RfqLineID]),
			IsSelected: ql.IsSelected,
		})
	}
	lines := make([]comparisonRow, 0, len(lineRows))
	for _, l := range lineRows {
		cells := cellsByLine[l.ID]
		for i := range cells {
			for j := i + 1; j < len(cells); j++ {
				if decVal(cells[j].UnitPrice).LessThan(decVal(cells[i].UnitPrice)) {
					cells[i], cells[j] = cells[j], cells[i]
				}
			}
		}
		row := comparisonRow{
			RfqLineID: l.ID, LineNo: l.LineNo, Description: l.Description,
			UnitCode: nullStr(l.UnitCode), Quantity: l.Quantity, Cells: cells,
		}
		if len(cells) > 0 {
			row.LowestTotal = cells[0].LineTotal
		}
		lines = append(lines, row)
	}

	type supplierTotal struct {
		QuotationPublic string `json:"quotation_public_id"`
		QuotationNumber string `json:"quotation_number"`
		SupplierName    string `json:"supplier_name"`
		Subtotal        string `json:"subtotal"`
		VatAmount       string `json:"vat_amount"`
		Total           string `json:"total"`
		DeliveryDays    any    `json:"delivery_days"`
		ValidUntil      any    `json:"valid_until"`
		Status          string `json:"status"`
		EvaluationScore any    `json:"evaluation_score"`
		IsLowest        bool   `json:"is_lowest_total"`
		Expired         bool   `json:"is_expired"`
	}
	totals := make([]supplierTotal, 0, len(quotations))
	for _, qt := range quotations {
		expired := qt.ValidUntil.Valid && qt.ValidUntil.Time.Before(tenantToday())
		totals = append(totals, supplierTotal{
			QuotationPublic: publicID(qt.PublicID), QuotationNumber: qt.QuotationNumber,
			SupplierName: qt.SupplierName, Subtotal: qt.Subtotal, VatAmount: qt.VatAmount,
			Total: qt.Total, DeliveryDays: nullInt32(qt.DeliveryDays),
			ValidUntil: nullDate(qt.ValidUntil), Status: qt.Status,
			EvaluationScore: nullStr(qt.EvaluationScore), Expired: expired,
		})
	}
	if len(totals) > 0 {
		best := totals[0].Total
		for _, t := range totals[1:] {
			if decVal(t.Total).LessThan(decVal(best)) {
				best = t.Total
			}
		}
		for i := range totals {
			totals[i].IsLowest = decVal(totals[i].Total).Equal(decVal(best))
		}
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"report":          "quotation-comparison",
		"rfq":             publicID(rfq.PublicID),
		"rfq_number":      rfq.RfqNumber,
		"status":          rfq.Status,
		"quotation_count": len(quotations),
		"lines":           lines,
		"totals":          totals,
	})
}

// --- 11. procurement-cycle-time --------------------------------------------------

type procurementCycleTimeView struct {
	PoPublicID            string `json:"po_public_id"`
	PoNumber              string `json:"po_number"`
	OrderDate             string `json:"order_date"`
	Status                string `json:"status"`
	SupplierPublicID      string `json:"supplier_public_id"`
	SupplierCode          string `json:"supplier_code"`
	SupplierName          string `json:"supplier_name"`
	ProjectPublicID       any    `json:"project_public_id"`
	ProjectNumber         any    `json:"project_number"`
	ProjectName           any    `json:"project_name"`
	RequisitionNumber     any    `json:"requisition_number"`
	RequestedDate         any    `json:"requested_date"`
	DeliveredDate         any    `json:"delivered_date"`
	InvoicedDate          any    `json:"invoiced_date"`
	DaysRequestToPo       int64  `json:"days_request_to_po"`
	DaysPoToDelivery      int64  `json:"days_po_to_delivery"`
	DaysDeliveryToInvoice int64  `json:"days_delivery_to_invoice"`
}

func (h *ProjectsHandler) reportProcurementCycleTime(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.ProcurementCycleTimeReport(ctx, db.ProcurementCycleTimeReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, SupplierID: f.supplierID,
		From: f.from, To: f.to, ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "procurement-cycle-time", err)
		return
	}
	views := make([]procurementCycleTimeView, 0, len(rows))
	for _, row := range rows {
		views = append(views, procurementCycleTimeView{
			PoPublicID: publicID(row.PoPublicID), PoNumber: row.PoNumber,
			OrderDate: dateOnly(row.OrderDate), Status: row.Status,
			SupplierPublicID: publicID(row.SupplierPublicID), SupplierCode: row.SupplierCode,
			SupplierName: row.SupplierName, ProjectPublicID: nullPublicID(row.ProjectPublicID),
			ProjectNumber: nullStr(row.ProjectNumber), ProjectName: nullStr(row.ProjectName),
			RequisitionNumber: nullStr(row.RequisitionNumber), RequestedDate: nullDate(row.RequestedDate),
			DeliveredDate: reportDate(row.DeliveredDate), InvoicedDate: reportDate(row.InvoicedDate),
			DaysRequestToPo: toInt64(row.DaysRequestToPo), DaysPoToDelivery: toInt64(row.DaysPoToDelivery),
			DaysDeliveryToInvoice: toInt64(row.DaysDeliveryToInvoice),
		})
	}
	writeReport(w, "procurement-cycle-time", "rows", views, len(views), f.page)
}

// --- 12. purchase-register-vat ---------------------------------------------------

type purchaseRegisterVatView struct {
	InvoicePublicID       string `json:"invoice_public_id"`
	InternalReference     string `json:"internal_reference"`
	SupplierInvoiceNumber string `json:"supplier_invoice_number"`
	InvoiceDate           string `json:"invoice_date"`
	Currency              string `json:"currency"`
	EisReference          any    `json:"eis_reference"`
	EisVerified           bool   `json:"eis_verified"`
	InputVatClaimable     bool   `json:"input_vat_claimable"`
	Subtotal              string `json:"subtotal"`
	VatAmount             string `json:"vat_amount"`
	TotalAmount           string `json:"total_amount"`
	WhtAmount             string `json:"wht_amount"`
	SupplierPublicID      string `json:"supplier_public_id"`
	SupplierCode          string `json:"supplier_code"`
	SupplierName          string `json:"supplier_name"`
	VatRegistered         bool   `json:"vat_registered"`
	Tpin                  any    `json:"tpin"`
	ProjectPublicID       any    `json:"project_public_id"`
	ProjectNumber         any    `json:"project_number"`
	ProjectName           any    `json:"project_name"`
	PoNumber              any    `json:"po_number"`
}

func (h *ProjectsHandler) reportPurchaseRegisterVat(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	rows, err := h.q.PurchaseRegisterVatReport(ctx, db.PurchaseRegisterVatReportParams{
		CompanyID: f.companyID, ProjectID: f.projectID, SupplierID: f.supplierID,
		From: f.from, To: f.to, ViewAll: f.viewAll, MemberUserID: f.memberID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "purchase-register-vat", err)
		return
	}
	views := make([]purchaseRegisterVatView, 0, len(rows))
	for _, row := range rows {
		views = append(views, purchaseRegisterVatView{
			InvoicePublicID: publicID(row.InvoicePublicID), InternalReference: row.InternalReference,
			SupplierInvoiceNumber: row.SupplierInvoiceNumber, InvoiceDate: dateOnly(row.InvoiceDate),
			Currency: row.Currency, EisReference: nullStr(row.EisReference),
			EisVerified: row.EisVerified, InputVatClaimable: row.InputVatClaimable,
			Subtotal: reportMoney(row.Subtotal), VatAmount: reportMoney(row.VatAmount),
			TotalAmount: reportMoney(row.TotalAmount), WhtAmount: reportMoney(row.WhtAmount),
			SupplierPublicID: publicID(row.SupplierPublicID), SupplierCode: row.SupplierCode,
			SupplierName: row.SupplierName, VatRegistered: row.VatRegistered, Tpin: nullStr(row.Tpin),
			ProjectPublicID: nullPublicID(row.ProjectPublicID), ProjectNumber: nullStr(row.ProjectNumber),
			ProjectName: nullStr(row.ProjectName), PoNumber: nullStr(row.PoNumber),
		})
	}
	writeReport(w, "purchase-register-vat", "rows", views, len(views), f.page)
}

// --- 13. supplier-compliance -----------------------------------------------------

type supplierComplianceView struct {
	SupplierPublicID string `json:"supplier_public_id"`
	SupplierCode     string `json:"supplier_code"`
	SupplierName     string `json:"supplier_name"`
	SupplierStatus   string `json:"supplier_status"`
	DocumentPublicID string `json:"document_public_id"`
	DocumentNumber   string `json:"document_number"`
	Title            string `json:"title"`
	ExpiryDate       any    `json:"expiry_date"`
	DocumentStatus   string `json:"document_status"`
	DocumentTypeCode string `json:"document_type_code"`
	DocumentTypeName string `json:"document_type_name"`
	DaysUntilExpiry  int32  `json:"days_until_expiry"`
}

// reportSupplierCompliance lists supplier documents that have expired or will
// expire within the horizon (default 90 days, or ?to=). Supplier compliance
// papers are Phase 2 documents attached to the supplier through document_links
// (entity_type = 'supplier'); there is no supplier-specific expiry table.
func (h *ProjectsHandler) reportSupplierCompliance(ctx context.Context, w http.ResponseWriter, f reportFilters) {
	horizon := sql.NullTime{Time: tenantToday().AddDate(0, 0, 90), Valid: true}
	if f.to.Valid {
		horizon = f.to
	}
	rows, err := h.q.SupplierComplianceReport(ctx, db.SupplierComplianceReportParams{
		CompanyID: f.companyID, Horizon: horizon, SupplierID: f.supplierID,
		Limit: int32(f.page.Limit), Offset: int32(f.page.Offset),
	})
	if err != nil {
		reportQueryErr(ctx, w, "supplier-compliance", err)
		return
	}
	views := make([]supplierComplianceView, 0, len(rows))
	for _, row := range rows {
		views = append(views, supplierComplianceView{
			SupplierPublicID: publicID(row.SupplierPublicID), SupplierCode: row.SupplierCode,
			SupplierName: row.SupplierName, SupplierStatus: row.SupplierStatus,
			DocumentPublicID: publicID(row.DocumentPublicID), DocumentNumber: row.DocumentNumber,
			Title: row.Title, ExpiryDate: nullDate(row.ExpiryDate), DocumentStatus: row.DocumentStatus,
			DocumentTypeCode: row.DocumentTypeCode, DocumentTypeName: row.DocumentTypeName,
			DaysUntilExpiry: row.DaysUntilExpiry,
		})
	}
	writeReport(w, "supplier-compliance", "rows", views, len(views), f.page)
}
