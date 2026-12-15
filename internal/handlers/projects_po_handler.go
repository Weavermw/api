package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jung-kurt/gofpdf"
	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Phase 4C: purchase orders (doc 7.4, 8.4, 9.2).
//
// draft -> pending_approval -> approved -> issued -> partially_received ->
// received -> closed, with cancelled as the exit from anything that has not
// been received. Approval is what commits quantity against the requisition;
// cancelling, withdrawing or amending gives it back.

var poOrderTypes = map[string]bool{
	"goods": true, "services": true, "equipment_hire": true, "subcontract": true,
}

// --- views ---------------------------------------------------------------------

type poLineView struct {
	ID                uint64 `json:"id"`
	LineNo            int32  `json:"line_no"`
	BudgetLineID      any    `json:"budget_line_id"`
	RequisitionLineID any    `json:"requisition_line_id"`
	QuotationLineID   any    `json:"quotation_line_id"`
	CatalogItemID     any    `json:"catalog_item_id"`
	CatalogItemCode   any    `json:"catalog_item_code"`
	Description       string `json:"description"`
	UnitCode          any    `json:"unit_code"`
	UnitName          any    `json:"unit_name"`
	Quantity          string `json:"quantity"`
	UnitPrice         string `json:"unit_price"`
	DiscountPercent   string `json:"discount_percent"`
	VatRate           string `json:"vat_rate"`
	LineTotal         string `json:"line_total"`
	QtyReceived       string `json:"qty_received"`
	QtyInvoiced       string `json:"qty_invoiced"`
	RequiredDate      any    `json:"required_date"`
	Status            string `json:"status"`
}

type poView struct {
	PublicID               string       `json:"public_id"`
	PoNumber               string       `json:"po_number"`
	RevisionNumber         int32        `json:"revision_number"`
	OrderType              string       `json:"order_type"`
	ProjectID              any          `json:"project_id"`
	ProjectNumber          any          `json:"project_number"`
	ProjectName            any          `json:"project_name"`
	SupplierID             uint64       `json:"supplier_id"`
	SupplierName           string       `json:"supplier_name"`
	SupplierCode           string       `json:"supplier_code"`
	RfqID                  any          `json:"rfq_id"`
	QuotationID            any          `json:"quotation_id"`
	RequisitionID          any          `json:"requisition_id"`
	OrderDate              string       `json:"order_date"`
	RequiredDate           any          `json:"required_date"`
	DeliverySiteID         any          `json:"delivery_site_id"`
	DeliveryAddress        any          `json:"delivery_address"`
	Currency               string       `json:"currency"`
	ExchangeRate           string       `json:"exchange_rate"`
	PaymentTermsDays       any          `json:"payment_terms_days"`
	Subtotal               string       `json:"subtotal"`
	DiscountAmount         string       `json:"discount_amount"`
	VatAmount              string       `json:"vat_amount"`
	TotalAmount            string       `json:"total_amount"`
	TotalAmountBase        string       `json:"total_amount_base"`
	TermsAndConditions     any          `json:"terms_and_conditions"`
	Notes                  any          `json:"notes"`
	VatInclusive           bool         `json:"vat_inclusive"`
	Status                 string       `json:"status"`
	ApprovalRequestID      any          `json:"approval_request_id"`
	IssuedAt               any          `json:"issued_at"`
	SupplierAcknowledgedAt any          `json:"supplier_acknowledged_at"`
	CancelledReason        any          `json:"cancelled_reason"`
	LineCount              int64        `json:"line_count"`
	Lines                  []poLineView `json:"lines,omitempty"`
	CreatedAt              string       `json:"created_at"`
}

func poLineToView(row db.ListPurchaseOrderLinesRow) poLineView {
	return poLineView{
		ID: row.ID, LineNo: row.LineNo,
		BudgetLineID: nullInt(row.BudgetLineID), RequisitionLineID: nullInt(row.RequisitionLineID),
		QuotationLineID: nullInt(row.QuotationLineID), CatalogItemID: nullInt(row.CatalogItemID),
		CatalogItemCode: nullStr(row.CatalogItemCode), Description: row.Description,
		UnitCode: nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
		Quantity: row.Quantity, UnitPrice: row.UnitPrice,
		DiscountPercent: row.DiscountPercent, VatRate: row.VatRate, LineTotal: row.LineTotal,
		QtyReceived: row.QtyReceived, QtyInvoiced: row.QtyInvoiced,
		RequiredDate: nullDate(row.RequiredDate), Status: row.Status,
	}
}

func poDetailToView(row db.GetPurchaseOrderDetailRow, lines []poLineView) poView {
	return poView{
		PublicID: publicID(row.PublicID), PoNumber: row.PoNumber,
		RevisionNumber: row.RevisionNumber, OrderType: row.OrderType,
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName),
		SupplierID:  row.SupplierID, SupplierName: row.SupplierName, SupplierCode: row.SupplierCode,
		RfqID: nullInt(row.RfqID), QuotationID: nullInt(row.QuotationID),
		RequisitionID: nullInt(row.RequisitionID),
		OrderDate:     row.OrderDate.Format("2006-01-02"), RequiredDate: nullDate(row.RequiredDate),
		DeliverySiteID: nullInt(row.DeliverySiteID), DeliveryAddress: nullStr(row.DeliveryAddress),
		Currency: row.Currency, ExchangeRate: row.ExchangeRate,
		PaymentTermsDays: nullInt32(row.PaymentTermsDays),
		Subtotal:         row.Subtotal, DiscountAmount: row.DiscountAmount, VatAmount: row.VatAmount,
		TotalAmount: row.TotalAmount, TotalAmountBase: row.TotalAmountBase,
		TermsAndConditions: nullStr(row.TermsAndConditions), Notes: nullStr(row.Notes),
		VatInclusive: row.VatInclusive,
		Status:       row.Status, ApprovalRequestID: nullInt(row.ApprovalRequestID),
		IssuedAt: nullDate(row.IssuedAt), SupplierAcknowledgedAt: nullDate(row.SupplierAcknowledgedAt),
		CancelledReason: nullStr(row.CancelledReason),
		Lines:           lines,
		CreatedAt:       row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

func poListToView(row db.ListPurchaseOrdersRow) poView {
	return poView{
		PublicID: publicID(row.PublicID), PoNumber: row.PoNumber,
		RevisionNumber: row.RevisionNumber, OrderType: row.OrderType,
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName),
		SupplierID:  row.SupplierID, SupplierName: nullStrStr(row.SupplierName), SupplierCode: nullStrStr(row.SupplierCode),
		RfqID: nullInt(row.RfqID), QuotationID: nullInt(row.QuotationID),
		RequisitionID: nullInt(row.RequisitionID),
		OrderDate:     row.OrderDate.Format("2006-01-02"), RequiredDate: nullDate(row.RequiredDate),
		DeliverySiteID: nullInt(row.DeliverySiteID), DeliveryAddress: nullStr(row.DeliveryAddress),
		Currency: row.Currency, ExchangeRate: row.ExchangeRate,
		PaymentTermsDays: nullInt32(row.PaymentTermsDays),
		Subtotal:         row.Subtotal, DiscountAmount: row.DiscountAmount, VatAmount: row.VatAmount,
		TotalAmount: row.TotalAmount, TotalAmountBase: row.TotalAmountBase,
		TermsAndConditions: nullStr(row.TermsAndConditions), Notes: nullStr(row.Notes),
		VatInclusive: row.VatInclusive,
		Status:       row.Status, ApprovalRequestID: nullInt(row.ApprovalRequestID),
		IssuedAt: nullDate(row.IssuedAt), SupplierAcknowledgedAt: nullDate(row.SupplierAcknowledgedAt),
		CancelledReason: nullStr(row.CancelledReason), LineCount: row.LineCount,
		CreatedAt: row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

// --- loading ---------------------------------------------------------------------

func (h *ProjectsHandler) resolvePurchaseOrder(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.PurchaseOrder, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.PurchaseOrder{}, false
	}
	po, err := h.q.GetPurchaseOrderByPublicID(ctx, db.GetPurchaseOrderByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "purchase order")
			return db.PurchaseOrder{}, false
		}
		slog.ErrorContext(ctx, "resolve purchase order: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.PurchaseOrder{}, false
	}
	if po.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(po.ProjectID.Int64)) {
		return db.PurchaseOrder{}, false
	}
	return po, true
}

func (h *ProjectsHandler) poDetail(ctx context.Context, w http.ResponseWriter,
	scope Scope, po db.PurchaseOrder) (poView, bool) {
	row, err := h.q.GetPurchaseOrderDetail(ctx, db.GetPurchaseOrderDetailParams{
		CompanyID: scope.CompanyID, ID: po.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "purchase order detail: query failed", "error", err)
		httpx.WriteInternalError(w)
		return poView{}, false
	}
	lineRows, err := h.q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
		CompanyID: scope.CompanyID, PoID: po.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "purchase order detail: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return poView{}, false
	}
	lines := make([]poLineView, 0, len(lineRows))
	for _, l := range lineRows {
		lines = append(lines, poLineToView(l))
	}
	return poDetailToView(row, lines), true
}

// --- line parsing ----------------------------------------------------------------

type poLineInput struct {
	BudgetLinePublicID  *string `json:"budget_line_public_id"`
	RequisitionLineID   *uint64 `json:"requisition_line_id"`
	CatalogItemPublicID *string `json:"catalog_item_public_id"`
	Description         string  `json:"description"`
	Unit                string  `json:"unit"`
	Quantity            string  `json:"quantity"`
	UnitPrice           string  `json:"unit_price"`
	DiscountPercent     *string `json:"discount_percent"`
	VatRate             *string `json:"vat_rate"`
	RequiredDate        *string `json:"required_date"`
}

type poRequest struct {
	OrderType            *string       `json:"order_type"`
	ProjectPublicID      *string       `json:"project_public_id"`
	SupplierPublicID     string        `json:"supplier_public_id"`
	RfqPublicID          *string       `json:"rfq_public_id"`
	QuotationPublicID    *string       `json:"quotation_public_id"`
	RequisitionPublicID  *string       `json:"requisition_public_id"`
	RequiredDate         *string       `json:"required_date"`
	DeliverySitePublicID *string       `json:"delivery_site_public_id"`
	DeliveryAddress      *string       `json:"delivery_address"`
	Currency             *string       `json:"currency"`
	ExchangeRate         *string       `json:"exchange_rate"`
	PaymentTermsDays     *int32        `json:"payment_terms_days"`
	TermsAndConditions   *string       `json:"terms_and_conditions"`
	Notes                *string       `json:"notes"`
	VatInclusive         bool          `json:"vat_inclusive"`
	Lines                []poLineInput `json:"lines"`
}

type parsedPoLine struct {
	BudgetLineID      sql.NullInt64
	RequisitionLineID sql.NullInt64
	QuotationLineID   sql.NullInt64
	CatalogItemID     sql.NullInt64
	Description       string
	UnitID            uint64
	Quantity          decimal.Decimal
	UnitPrice         decimal.Decimal
	DiscountPercent   decimal.Decimal
	VatRate           decimal.Decimal
	Money             lineMoney
	RequiredDate      sql.NullTime
}

func (h *ProjectsHandler) parsePOLines(ctx context.Context, q *db.Queries, companyID uint64,
	projectID sql.NullInt64, defaultVat decimal.Decimal, inputs []poLineInput) ([]parsedPoLine, error) {
	if len(inputs) == 0 {
		return nil, errf("an order needs at least one line")
	}
	company := sql.NullInt64{Int64: int64(companyID), Valid: true}
	parsed := make([]parsedPoLine, 0, len(inputs))
	for i, in := range inputs {
		desc := strings.TrimSpace(in.Description)
		if desc == "" {
			return nil, errf("line %d has no description", i+1)
		}
		code := strings.ToUpper(strings.TrimSpace(in.Unit))
		if code == "" {
			return nil, errf("line %d has no unit", i+1)
		}
		unit, err := q.GetUnitByCode(ctx, db.GetUnitByCodeParams{
			Code: code, CompanyID: company,
		})
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errf("line %d: unknown unit %s", i+1, code)
		}
		if err != nil {
			return nil, err
		}
		qty, err := parseDecimalField("quantity", in.Quantity)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		if !qty.IsPositive() {
			return nil, errf("line %d: quantity must be a positive number", i+1)
		}
		price, err := parseDecimalField("unit_price", in.UnitPrice)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		disc := decimal.Zero
		if raw := strings.TrimSpace(stringValue(in.DiscountPercent)); raw != "" {
			v, err := parsePercent("discount_percent", raw)
			if err != nil {
				return nil, errf("line %d: %s", i+1, err.Error())
			}
			disc = v
		}
		vatRate := defaultVat
		if raw := strings.TrimSpace(stringValue(in.VatRate)); raw != "" {
			v, err := parsePercent("vat_rate", raw)
			if err != nil {
				return nil, errf("line %d: %s", i+1, err.Error())
			}
			vatRate = v
		}
		requiredDate, err := parseDateField("required_date", stringValue(in.RequiredDate))
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}

		line := parsedPoLine{
			Description: desc, UnitID: unit.ID, Quantity: qty, UnitPrice: price,
			DiscountPercent: disc, VatRate: vatRate,
			Money:        moneyForLine(qty, price, disc, vatRate),
			RequiredDate: requiredDate,
		}
		if raw := stringValue(in.BudgetLinePublicID); raw != "" {
			idBytes, ok := parsePublicIDValue(raw)
			if !ok {
				return nil, errf("line %d: invalid budget line id", i+1)
			}
			bl, err := q.GetBudgetLineByPublicID(ctx, db.GetBudgetLineByPublicIDParams{
				CompanyID: companyID, PublicID: idBytes,
			})
			if errors.Is(err, sql.ErrNoRows) {
				return nil, errf("line %d: unknown budget line", i+1)
			}
			if err != nil {
				return nil, err
			}
			if projectID.Valid && bl.ProjectID != uint64(projectID.Int64) {
				return nil, errf("line %d: budget line belongs to another project", i+1)
			}
			if bl.Status != "active" {
				return nil, errf("line %d: budget line is no longer active", i+1)
			}
			line.BudgetLineID = sql.NullInt64{Int64: int64(bl.ID), Valid: true}
		}
		if in.RequisitionLineID != nil {
			rl, err := q.GetPurchaseRequisitionLine(ctx, db.GetPurchaseRequisitionLineParams{
				CompanyID: companyID, ID: *in.RequisitionLineID,
			})
			if errors.Is(err, sql.ErrNoRows) {
				return nil, errf("line %d: unknown requisition line", i+1)
			}
			if err != nil {
				return nil, err
			}
			line.RequisitionLineID = sql.NullInt64{Int64: int64(rl.ID), Valid: true}
			if !line.BudgetLineID.Valid {
				line.BudgetLineID = rl.BudgetLineID
			}
			if !line.CatalogItemID.Valid {
				line.CatalogItemID = rl.CatalogItemID
			}
		}
		if raw := stringValue(in.CatalogItemPublicID); raw != "" {
			idBytes, ok := parsePublicIDValue(raw)
			if !ok {
				return nil, errf("line %d: invalid catalog item id", i+1)
			}
			item, err := q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
				CompanyID: companyID, PublicID: idBytes,
			})
			if errors.Is(err, sql.ErrNoRows) {
				return nil, errf("line %d: unknown catalog item", i+1)
			}
			if err != nil {
				return nil, err
			}
			line.CatalogItemID = sql.NullInt64{Int64: int64(item.ID), Valid: true}
		}
		parsed = append(parsed, line)
	}
	return parsed, nil
}

// insertPOLines writes the lines and returns the header rollup, so every route
// that changes an order's shape ends up with the same arithmetic (doc 22.5).
func (h *ProjectsHandler) insertPOLines(ctx context.Context, q *db.Queries, companyID,
	poID uint64, lines []parsedPoLine) (docTotals, error) {
	var totals docTotals
	for i, l := range lines {
		if _, err := q.InsertPurchaseOrderLine(ctx, db.InsertPurchaseOrderLineParams{
			CompanyID: companyID, PoID: poID, LineNo: int32(i + 1),
			BudgetLineID: l.BudgetLineID, RequisitionLineID: l.RequisitionLineID,
			QuotationLineID: l.QuotationLineID, CatalogItemID: l.CatalogItemID,
			Description: l.Description, UnitID: l.UnitID,
			Quantity: qtyStr(l.Quantity), UnitPrice: moneyStr(l.UnitPrice),
			DiscountPercent: rateStr(l.DiscountPercent), VatRate: rateStr(l.VatRate),
			LineTotal: moneyStr(l.Money.Total), RequiredDate: l.RequiredDate,
		}); err != nil {
			return docTotals{}, err
		}
		totals.add(l.Money)
	}
	return totals, nil
}

// recomputePoTotals re-reads the stored lines and rewrites the header money. It
// is the only way an order's figures move, which keeps the client out of the
// arithmetic entirely.
func (h *ProjectsHandler) recomputePoTotals(ctx context.Context, q *db.Queries,
	companyID, poID uint64, exchangeRate decimal.Decimal) (docTotals, error) {
	po, err := q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{CompanyID: companyID, ID: poID})
	if err != nil {
		return docTotals{}, err
	}
	lines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
		CompanyID: companyID, PoID: poID,
	})
	if err != nil {
		return docTotals{}, err
	}
	var totals docTotals
	inclusive := po.VatInclusive
	for _, l := range lines {
		if l.Status == "cancelled" {
			continue
		}
		totals.add(moneyForLineVAT(decVal(l.Quantity), decVal(l.UnitPrice),
			decVal(l.DiscountPercent), decVal(l.VatRate), inclusive))
	}
	if !exchangeRate.IsPositive() {
		exchangeRate = decimal.NewFromInt(1)
	}
	if err := q.SetPurchaseOrderTotals(ctx, db.SetPurchaseOrderTotalsParams{
		Subtotal: moneyStr(totals.Subtotal), DiscountAmount: moneyStr(totals.DiscountAmount),
		VatAmount: moneyStr(totals.VatAmount), TotalAmount: moneyStr(totals.Total),
		TotalAmountBase: moneyStr(totals.base(exchangeRate)),
		CompanyID:       companyID, ID: poID,
	}); err != nil {
		return docTotals{}, err
	}
	return totals, nil
}

func firstNullInt32(vals ...sql.NullInt32) sql.NullInt32 {
	for _, v := range vals {
		if v.Valid {
			return v
		}
	}
	return sql.NullInt32{}
}

// --- endpoints -------------------------------------------------------------------

// CreatePurchaseOrder POST /v1/purchase-orders
//
// An order can be typed, or lifted from a quotation the enquiry never reached
// (a single-quote purchase under the policy threshold). Either way the money is
// computed here, never accepted.
func (h *ProjectsHandler) CreatePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req poRequest
	if !decodeBody(w, r, &req) {
		return
	}
	orderType := "goods"
	if req.OrderType != nil {
		orderType = strings.TrimSpace(*req.OrderType)
		if !poOrderTypes[orderType] {
			httpx.WriteBadRequest(w, "order_type must be goods, services, equipment_hire or subcontract")
			return
		}
	}
	supplierBytes, ok := parsePublicID(w, strings.TrimSpace(req.SupplierPublicID))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, supplierBytes)
	if !ok {
		return
	}
	currency := "MWK"
	if raw := strings.TrimSpace(stringValue(req.Currency)); raw != "" {
		currency = strings.ToUpper(raw)
	}
	exchangeRate := decimal.NewFromInt(1)
	if raw := strings.TrimSpace(stringValue(req.ExchangeRate)); raw != "" {
		v, err := parseDecimalField("exchange_rate", raw)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		if !v.IsPositive() {
			httpx.WriteBadRequest(w, "exchange_rate must be greater than zero")
			return
		}
		exchangeRate = v
	}
	requiredDate, err := parseDateField("required_date", stringValue(req.RequiredDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	var projectID, siteID, rfqID, quotationID, requisitionID sql.NullInt64
	if raw := stringValue(req.ProjectPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		project, ok := h.loadProject(ctx, w, scope, idBytes)
		if !ok {
			return
		}
		projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	if raw := stringValue(req.DeliverySitePublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "project site")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		if projectID.Valid && site.ProjectID != uint64(projectID.Int64) {
			httpx.WriteBadRequest(w, "site belongs to another project")
			return
		}
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	if raw := stringValue(req.RfqPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		rfq, err := h.q.GetRfqByPublicID(ctx, db.GetRfqByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "rfq")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		rfqID = sql.NullInt64{Int64: int64(rfq.ID), Valid: true}
		if !projectID.Valid {
			projectID = rfq.ProjectID
		}
		if !requisitionID.Valid {
			requisitionID = rfq.RequisitionID
		}
		if !siteID.Valid {
			siteID = rfq.DeliverySiteID
		}
		if !requiredDate.Valid {
			requiredDate = rfq.RequiredDate
		}
	}
	paymentTermsDays := nullInt32IfPresent(req.PaymentTermsDays)
	if raw := stringValue(req.QuotationPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		quotation, err := h.q.GetQuotationByPublicID(ctx, db.GetQuotationByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "quotation")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		if quotation.SupplierID != supplier.ID {
			httpx.WriteBadRequest(w, "that quotation belongs to another supplier")
			return
		}
		if rfqID.Valid && rfqID.Int64 != int64(quotation.RfqID) {
			httpx.WriteBadRequest(w, "that quotation belongs to another RFQ")
			return
		}
		quotationID = sql.NullInt64{Int64: int64(quotation.ID), Valid: true}
		currency = quotation.Currency
		if v := decVal(quotation.ExchangeRate); v.IsPositive() {
			exchangeRate = v
		}
		if !rfqID.Valid {
			rfqID = sql.NullInt64{Int64: int64(quotation.RfqID), Valid: true}
		}
		paymentTermsDays = firstNullInt32(paymentTermsDays, quotation.PaymentTermsDays)
	}
	if raw := stringValue(req.RequisitionPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		pr, err := h.q.GetPurchaseRequisitionByPublicID(ctx, db.GetPurchaseRequisitionByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "requisition")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		requisitionID = sql.NullInt64{Int64: int64(pr.ID), Valid: true}
		if !projectID.Valid {
			projectID = pr.ProjectID
		}
	}
	if rfqID.Valid {
		rfq, err := h.q.GetRfq(ctx, db.GetRfqParams{
			CompanyID: scope.CompanyID, ID: uint64(rfqID.Int64),
		})
		if err != nil {
			slog.ErrorContext(ctx, "create purchase order: load RFQ failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if rfq.ProjectID.Valid {
			if projectID.Valid && projectID.Int64 != rfq.ProjectID.Int64 {
				httpx.WriteBadRequest(w, "purchase order project does not match the RFQ")
				return
			}
			projectID = rfq.ProjectID
		}
		if rfq.RequisitionID.Valid {
			if requisitionID.Valid && requisitionID.Int64 != rfq.RequisitionID.Int64 {
				httpx.WriteBadRequest(w, "purchase order requisition does not match the RFQ")
				return
			}
			requisitionID = rfq.RequisitionID
		}
		if rfq.DeliverySiteID.Valid {
			if siteID.Valid && siteID.Int64 != rfq.DeliverySiteID.Int64 {
				httpx.WriteBadRequest(w, "purchase order delivery site does not match the RFQ")
				return
			}
			siteID = rfq.DeliverySiteID
		}
	}
	if requisitionID.Valid {
		pr, err := h.q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
			CompanyID: scope.CompanyID, ID: uint64(requisitionID.Int64),
		})
		if err != nil {
			slog.ErrorContext(ctx, "create purchase order: load requisition failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if pr.ProjectID.Valid {
			if projectID.Valid && projectID.Int64 != pr.ProjectID.Int64 {
				httpx.WriteBadRequest(w, "purchase order project does not match the requisition")
				return
			}
			projectID = pr.ProjectID
		}
		if pr.SiteID.Valid {
			if siteID.Valid && siteID.Int64 != pr.SiteID.Int64 {
				httpx.WriteBadRequest(w, "purchase order delivery site does not match the requisition")
				return
			}
			siteID = pr.SiteID
		}
	}
	if siteID.Valid {
		site, err := h.q.GetProjectSite(ctx, db.GetProjectSiteParams{
			CompanyID: scope.CompanyID, ID: uint64(siteID.Int64),
		})
		if err != nil {
			slog.ErrorContext(ctx, "create purchase order: load delivery site failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if projectID.Valid && uint64(projectID.Int64) != site.ProjectID {
			httpx.WriteBadRequest(w, "purchase order delivery site does not match the project")
			return
		}
		if !projectID.Valid {
			if !h.canSeeProject(ctx, w, scope, site.ProjectID) {
				return
			}
			projectID = sql.NullInt64{Int64: int64(site.ProjectID), Valid: true}
		}
	}
	if projectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(projectID.Int64)) {
		return
	}

	var newID uint64
	var lineCount int
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		projectNumber := ""
		if projectID.Valid {
			project, err := q.GetProjectByID(ctx, db.GetProjectByIDParams{
				CompanyID: scope.CompanyID, ID: uint64(projectID.Int64),
			})
			if err != nil {
				return err
			}
			projectNumber = project.ProjectNumber
		}
		settings := h.procurementSettings(ctx, q, scope.CompanyID)

		inputs := req.Lines
		quotedLineByRfqLine := map[uint64]uint64{}
		if quotationID.Valid && len(inputs) == 0 {
			// Copy the paper quotation: description, quantity, price and VAT
			// rate come from the supplier's own line, and the mapping the
			// enquiry carried (requisition line, catalog item, unit) follows.
			quoted, err := q.ListQuotationLines(ctx, db.ListQuotationLinesParams{
				CompanyID: scope.CompanyID, QuotationID: uint64(quotationID.Int64),
			})
			if err != nil {
				return err
			}
			if len(quoted) == 0 {
				return errf("that quotation has no lines")
			}
			for _, ql := range quoted {
				rfqLine, err := q.GetRfqLine(ctx, db.GetRfqLineParams{
					CompanyID: scope.CompanyID, ID: ql.RfqLineID,
				})
				if errors.Is(err, sql.ErrNoRows) {
					return errf("the quotation references a line that has gone")
				}
				if err != nil {
					return err
				}
				unit, err := q.GetUnit(ctx, db.GetUnitParams{
					ID: rfqLine.UnitID, CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
				})
				if err != nil {
					return err
				}
				vatRate := ql.VatRate
				in := poLineInput{
					Description: rfqLine.Description, Unit: unit.Code,
					Quantity: ql.Quantity, UnitPrice: ql.UnitPrice, VatRate: &vatRate,
				}
				if rfqLine.RequisitionLineID.Valid {
					id := uint64(rfqLine.RequisitionLineID.Int64)
					in.RequisitionLineID = &id
					quotedLineByRfqLine[ql.ID] = ql.ID
				}
				inputs = append(inputs, in)
			}
		}
		parsed, err := h.parsePOLines(ctx, q, scope.CompanyID, projectID,
			decVal(settings.DefaultVatRate), inputs)
		if err != nil {
			return err
		}
		if quotationID.Valid {
			byRequisitionLine, err := h.quotationLineIDsByRequisitionLine(ctx, q,
				scope.CompanyID, uint64(quotationID.Int64))
			if err != nil {
				return err
			}
			for i := range parsed {
				if parsed[i].RequisitionLineID.Valid {
					if id, found := byRequisitionLine[uint64(parsed[i].RequisitionLineID.Int64)]; found {
						parsed[i].QuotationLineID = sql.NullInt64{Int64: int64(id), Valid: true}
					}
				}
			}
		}

		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesPO, projectNumber)
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreatePurchaseOrder(ctx, db.CreatePurchaseOrderParams{
			PublicID: pub, CompanyID: scope.CompanyID, PoNumber: number, OrderType: orderType,
			ProjectID: projectID, SupplierID: supplier.ID,
			RfqID: rfqID, QuotationID: quotationID, RequisitionID: requisitionID,
			OrderDate: tenantNow(), RequiredDate: requiredDate, DeliverySiteID: siteID,
			DeliveryAddress: nullIfBlank(stringValue(req.DeliveryAddress)),
			Currency:        currency, ExchangeRate: rateStr(exchangeRate),
			PaymentTermsDays:   paymentTermsDays,
			TermsAndConditions: nullIfBlank(stringValue(req.TermsAndConditions)),
			Notes:              nullIfBlank(stringValue(req.Notes)), CreatedByUserID: scope.UserID,
			VatInclusive: req.VatInclusive,
		})
		if err != nil {
			return err
		}
		poID, err := insertID(res)
		if err != nil {
			return err
		}
		totals, err := h.insertPOLines(ctx, q, scope.CompanyID, poID, parsed)
		if err != nil {
			return err
		}
		if err := q.SetPurchaseOrderTotals(ctx, db.SetPurchaseOrderTotalsParams{
			Subtotal: moneyStr(totals.Subtotal), DiscountAmount: moneyStr(totals.DiscountAmount),
			VatAmount: moneyStr(totals.VatAmount), TotalAmount: moneyStr(totals.Total),
			TotalAmountBase: moneyStr(totals.base(exchangeRate)),
			CompanyID:       scope.CompanyID, ID: poID,
		}); err != nil {
			return err
		}
		newID = poID
		lineCount = len(parsed)
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "create purchase order: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	created, err := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
		CompanyID: scope.CompanyID, ID: newID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoCreate, EntityPurchaseOrder, publicID(created.PublicID),
		map[string]interface{}{"supplier": supplier.Name, "lines": lineCount})
	view, ok := h.poDetail(ctx, w, scope, created)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// quotationLineIDsByRequisitionLine walks quotation line -> enquiry line ->
// requisition line so an order copied from paper keeps its full provenance.
func (h *ProjectsHandler) quotationLineIDsByRequisitionLine(ctx context.Context, q *db.Queries,
	companyID, quotationID uint64) (map[uint64]uint64, error) {
	rows, err := q.ListQuotationLines(ctx, db.ListQuotationLinesParams{
		CompanyID: companyID, QuotationID: quotationID,
	})
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]uint64, len(rows))
	for _, ql := range rows {
		rfqLine, err := q.GetRfqLine(ctx, db.GetRfqLineParams{CompanyID: companyID, ID: ql.RfqLineID})
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if rfqLine.RequisitionLineID.Valid {
			out[uint64(rfqLine.RequisitionLineID.Int64)] = ql.ID
		}
	}
	return out, nil
}

// ListPurchaseOrders GET /v1/purchase-orders
func (h *ProjectsHandler) ListPurchaseOrders(w http.ResponseWriter, r *http.Request) {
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
	viewAll, userID := h.projectScope(ctx, scope)
	filters := db.ListPurchaseOrdersParams{
		CompanyID: scope.CompanyID, ViewAll: viewAll,
		MemberUserID: sql.NullInt64{Int64: int64(userID), Valid: true},
		Status:       nullIfBlank(strings.TrimSpace(r.URL.Query().Get("status"))),
		Limit:        int32(page.Limit), Offset: int32(page.Offset),
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("project_public_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "invalid project id")
			return
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "project")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		filters.ProjectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("supplier_public_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "invalid supplier id")
			return
		}
		supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "supplier")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		filters.SupplierID = sql.NullInt64{Int64: int64(supplier.ID), Valid: true}
	}
	rows, err := h.q.ListPurchaseOrders(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list purchase orders: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountPurchaseOrders(ctx, db.CountPurchaseOrdersParams{
		CompanyID: filters.CompanyID, ProjectID: filters.ProjectID, SupplierID: filters.SupplierID,
		Status: filters.Status, ViewAll: filters.ViewAll, MemberUserID: filters.MemberUserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count purchase orders: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	items := make([]poView, 0, len(rows))
	for _, row := range rows {
		items = append(items, poListToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"purchase_orders": items}, httpx.NewPagination(page.Limit, page.Offset, toInt64(total)))
}

// GetPurchaseOrder GET /v1/purchase-orders/{public_id}
func (h *ProjectsHandler) GetPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.poDetail(ctx, w, scope, po)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// UpdatePurchaseOrder PATCH /v1/purchase-orders/{public_id}
// Draft only, and the lines are replaced wholesale.
func (h *ProjectsHandler) UpdatePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if po.Status != "draft" && po.Status != "returned" {
		httpx.WriteError(w, http.StatusConflict, "only a draft or returned order can be edited")
		return
	}
	var req poRequest
	if !decodeBody(w, r, &req) {
		return
	}
	orderType := po.OrderType
	if req.OrderType != nil {
		orderType = strings.TrimSpace(*req.OrderType)
		if !poOrderTypes[orderType] {
			httpx.WriteBadRequest(w, "order_type must be goods, services, equipment_hire or subcontract")
			return
		}
	}
	supplierID := po.SupplierID
	if raw := strings.TrimSpace(req.SupplierPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "supplier")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		supplierID = supplier.ID
	}
	currency := po.Currency
	if raw := strings.TrimSpace(stringValue(req.Currency)); raw != "" {
		currency = strings.ToUpper(raw)
	}
	exchangeRate := decVal(po.ExchangeRate)
	if raw := strings.TrimSpace(stringValue(req.ExchangeRate)); raw != "" {
		v, err := parseDecimalField("exchange_rate", raw)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		if !v.IsPositive() {
			httpx.WriteBadRequest(w, "exchange_rate must be greater than zero")
			return
		}
		exchangeRate = v
	}
	requiredDate, err := parseDateField("required_date", stringValue(req.RequiredDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !requiredDate.Valid {
		requiredDate = po.RequiredDate
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpdatePurchaseOrderDraft(ctx, db.UpdatePurchaseOrderDraftParams{
			OrderType: orderType, ProjectID: po.ProjectID, SupplierID: supplierID,
			RequiredDate: requiredDate, DeliverySiteID: po.DeliverySiteID,
			DeliveryAddress: nullIfBlank(stringValue(req.DeliveryAddress)),
			Currency:        currency, ExchangeRate: rateStr(exchangeRate),
			PaymentTermsDays:   firstNullInt32(nullInt32IfPresent(req.PaymentTermsDays), po.PaymentTermsDays),
			TermsAndConditions: firstNullString(nullIfBlank(stringValue(req.TermsAndConditions)), po.TermsAndConditions),
			Notes:              firstNullString(nullIfBlank(stringValue(req.Notes)), po.Notes),
			VatInclusive:       req.VatInclusive,
			CompanyID:          scope.CompanyID, ID: po.ID,
		}); err != nil {
			return err
		}
		if req.Lines != nil {
			current, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
				CompanyID: scope.CompanyID, PoID: po.ID,
			})
			if err != nil {
				return err
			}
			for _, l := range current {
				if decVal(l.QtyReceived).IsPositive() {
					return errf("lines cannot be replaced once goods have been received against them")
				}
			}
			if err := q.DeletePurchaseOrderLines(ctx, db.DeletePurchaseOrderLinesParams{
				CompanyID: scope.CompanyID, PoID: po.ID,
			}); err != nil {
				return err
			}
			settings := h.procurementSettings(ctx, q, scope.CompanyID)
			parsed, err := h.parsePOLines(ctx, q, scope.CompanyID, po.ProjectID,
				decVal(settings.DefaultVatRate), req.Lines)
			if err != nil {
				return err
			}
			if _, err := h.insertPOLines(ctx, q, scope.CompanyID, po.ID, parsed); err != nil {
				return err
			}
		}
		_, err := h.recomputePoTotals(ctx, q, scope.CompanyID, po.ID, exchangeRate)
		return err
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "update purchase order: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoUpdate, EntityPurchaseOrder, publicID(po.PublicID), nil)
	stored, err := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
		CompanyID: scope.CompanyID, ID: po.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.poDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

func firstNullString(vals ...sql.NullString) sql.NullString {
	for _, v := range vals {
		if v.Valid {
			return v
		}
	}
	return sql.NullString{}
}

// SubmitPurchaseOrder POST /v1/purchase-orders/{public_id}/submit
//
// The order leaves the buyer's hands: money is recomputed, each mapped budget
// line is locked and tested (doc 9.2), and the approval engine decides who signs.
func (h *ProjectsHandler) SubmitPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if po.Status != "draft" && po.Status != "rejected" && po.Status != "returned" {
		httpx.WriteError(w, http.StatusConflict, "only a draft, rejected or returned order can be submitted")
		return
	}

	auditNote := map[string]interface{}{}
	var approvalPublic string
	var autoApproved bool
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if _, err := q.LockPurchaseOrderForUpdate(ctx, db.LockPurchaseOrderForUpdateParams{
			CompanyID: scope.CompanyID, ID: po.ID,
		}); err != nil {
			return err
		}
		stored, err := q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
			CompanyID: scope.CompanyID, ID: po.ID,
		})
		if err != nil {
			return err
		}
		if stored.Status != "draft" && stored.Status != "rejected" && stored.Status != "returned" {
			return errf("the order was submitted by somebody else")
		}
		settings := h.procurementSettings(ctx, q, scope.CompanyID)

		supplier, err := q.GetSupplierByID(ctx, db.GetSupplierByIDParams{
			CompanyID: scope.CompanyID, ID: stored.SupplierID,
		})
		if err != nil {
			return err
		}
		if settings.BlockUnapprovedSuppliers && supplier.Status != "approved" {
			return errf("%s is not an approved supplier", supplier.Name)
		}

		lines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
			CompanyID: scope.CompanyID, PoID: stored.ID,
		})
		if err != nil {
			return err
		}
		if len(lines) == 0 {
			return errf("an order needs lines before it can be approved")
		}
		exchangeRate := decVal(stored.ExchangeRate)
		totals, err := h.recomputePoTotals(ctx, q, scope.CompanyID, stored.ID, exchangeRate)
		if err != nil {
			return err
		}

		// Budget test on the locked line, the same arithmetic the material
		// request used, so nothing drifts between the two checks.
		addByBudget := map[uint64]decimal.Decimal{}
		overFound := false
		for _, l := range lines {
			if l.Status == "cancelled" || !l.BudgetLineID.Valid {
				continue
			}
			id := uint64(l.BudgetLineID.Int64)
			addByBudget[id] = addByBudget[id].Add(decVal(l.Quantity))
		}
		for id, add := range addByBudget {
			progress, err := lockBudgetForCheck(ctx, q, scope.CompanyID, id)
			if err != nil {
				return err
			}
			exceeds, blocked := overBudgetDecision(settings.OverBudgetAction,
				progress.QtyRequested.Add(progress.QtyOrdered), add, progress.BudgetQty)
			if blocked != nil {
				return blocked
			}
			if exceeds {
				overFound = true
			}
		}
		auditNote["over_budget"] = overFound

		amount := moneyStr(totals.base(exchangeRate))
		request, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntityPurchaseOrder, stored.ID, stored.ProjectID, amount)
		if err != nil {
			return err
		}
		approvalPublic = publicID(request.PublicID)
		auditNote["approval"] = approvalPublic
		auditNote["amount"] = amount

		if overFound && settings.OverBudgetAction == "extra_approval" && request.Status == "pending" {
			ownerRole, err := h.ownerRoleIDOf(ctx, q, scope.CompanyID)
			if err != nil {
				return err
			}
			if ownerRole.Valid {
				steps, err := q.ListApprovalSteps(ctx, db.ListApprovalStepsParams{
					CompanyID: scope.CompanyID, RequestID: request.ID,
				})
				if err != nil {
					return err
				}
				var maxStep int32
				for _, s := range steps {
					if s.StepOrder > maxStep {
						maxStep = s.StepOrder
					}
				}
				if _, err := q.InsertApprovalStep(ctx, db.InsertApprovalStepParams{
					CompanyID: scope.CompanyID, RequestID: request.ID, StepOrder: maxStep + 1,
					ApproverKind: "role", ApproverRoleID: ownerRole,
					StepKind: "single", MinApprovals: 1,
				}); err != nil {
					return err
				}
			}
		}

		if request.Status != "approved" {
			return q.SetPurchaseOrderApprovalRequest(ctx, db.SetPurchaseOrderApprovalRequestParams{
				ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
				CompanyID:         scope.CompanyID, ID: stored.ID,
			})
		}
		autoApproved = true
		return h.applyPurchaseOrderOutcome(ctx, q, request, "approved", sql.NullInt64{}, "")
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		if writeApprovalRuleError(w, err) {
			return
		}
		slog.ErrorContext(ctx, "submit purchase order: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPoSubmit, EntityPurchaseOrder, publicID(po.PublicID), auditNote)
	stored, err := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
		CompanyID: scope.CompanyID, ID: po.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"status": stored.Status, "approval_request_id": approvalPublic,
		"auto_approved": autoApproved,
	})
}

// applyPurchaseOrderOutcome lands the approval decision on the order (doc 8.4).
//
// Approval is the moment the requisition is committed: every line with a
// requisition parent takes its qty_ordered and the requisition rolls forward.
// A rejection leaves the order editable; a withdrawal returns it to draft.
func (h *ProjectsHandler) applyPurchaseOrderOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string, actedBy sql.NullInt64, comment string) error {
	po, err := q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
		CompanyID: request.CompanyID, ID: request.EntityID,
	})
	if err != nil {
		return err
	}
	switch status {
	case "approved":
		settings := h.procurementSettings(ctx, q, request.CompanyID)
		if settings.OverBudgetAction != "warn" {
			lines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
				CompanyID: request.CompanyID, PoID: po.ID,
			})
			if err != nil {
				return err
			}
			addByBudget := map[uint64]decimal.Decimal{}
			for _, l := range lines {
				if l.Status == "cancelled" || !l.BudgetLineID.Valid {
					continue
				}
				id := uint64(l.BudgetLineID.Int64)
				addByBudget[id] = addByBudget[id].Add(decVal(l.Quantity))
			}
			for id, add := range addByBudget {
				progress, err := lockBudgetForCheck(ctx, q, request.CompanyID, id)
				if err != nil {
					return err
				}
				_, blocked := overBudgetDecision(settings.OverBudgetAction,
					progress.QtyRequested.Add(progress.QtyOrdered), add, progress.BudgetQty)
				if blocked != nil {
					return blocked
				}
			}
		}
		if err := q.SetPurchaseOrderOutcome(ctx, db.SetPurchaseOrderOutcomeParams{
			Status: "approved", CompanyID: request.CompanyID, ID: po.ID,
		}); err != nil {
			return err
		}
		return h.reserveRequisitionForOrder(ctx, q, request.CompanyID, po.ID, decimal.NewFromInt(1))
	case "rejected":
		return q.SetPurchaseOrderOutcome(ctx, db.SetPurchaseOrderOutcomeParams{
			Status: "rejected", CompanyID: request.CompanyID, ID: po.ID,
		})
	case "returned":
		return q.SetPurchaseOrderReturned(ctx, db.SetPurchaseOrderReturnedParams{
			RejectionReason: sql.NullString{String: comment, Valid: comment != ""},
			CompanyID:       request.CompanyID, ID: po.ID,
		})
	default:
		return q.SetPurchaseOrderOutcome(ctx, db.SetPurchaseOrderOutcomeParams{
			Status: "draft", CompanyID: request.CompanyID, ID: po.ID,
		})
	}
}

// reserveRequisitionForOrder moves qty_ordered on the requisition lines the
// order draws from, then rolls each requisition's own status. sign is +1 when
// an order is approved and -1 when it is cancelled, withdrawn or amended.
func (h *ProjectsHandler) reserveRequisitionForOrder(ctx context.Context, q *db.Queries,
	companyID, poID uint64, sign decimal.Decimal) error {
	lines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
		CompanyID: companyID, PoID: poID,
	})
	if err != nil {
		return err
	}
	touched := make(map[uint64]bool)
	for _, l := range lines {
		if !l.RequisitionLineID.Valid || l.Status == "cancelled" {
			continue
		}
		requisitionLineID := uint64(l.RequisitionLineID.Int64)
		if err := q.AddRequisitionLineOrdered(ctx, db.AddRequisitionLineOrderedParams{
			Delta: qtyStr(decVal(l.Quantity).Mul(sign)), CompanyID: companyID, ID: requisitionLineID,
		}); err != nil {
			return err
		}
		rl, err := q.GetPurchaseRequisitionLine(ctx, db.GetPurchaseRequisitionLineParams{
			CompanyID: companyID, ID: requisitionLineID,
		})
		if err != nil {
			return err
		}
		touched[rl.RequisitionID] = true
	}
	for requisitionID := range touched {
		if err := h.recomputeRequisitionOrderStatus(ctx, q, companyID, requisitionID); err != nil {
			return err
		}
	}
	return nil
}

func (h *ProjectsHandler) recomputeRequisitionOrderStatus(ctx context.Context, q *db.Queries,
	companyID, requisitionID uint64) error {
	pr, err := q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
		CompanyID: companyID, ID: requisitionID,
	})
	if err != nil {
		return err
	}
	if pr.Status != "approved" && pr.Status != "partially_ordered" && pr.Status != "ordered" {
		return nil
	}
	lines, err := q.ListPurchaseRequisitionLines(ctx, db.ListPurchaseRequisitionLinesParams{
		CompanyID: companyID, RequisitionID: requisitionID,
	})
	if err != nil {
		return err
	}
	ordered := false
	allOrdered := true
	for _, l := range lines {
		if l.Status == "cancelled" {
			continue
		}
		if decVal(l.QtyOrdered).IsPositive() {
			ordered = true
		}
		if decVal(l.QtyOrdered).LessThan(decVal(l.Quantity)) {
			allOrdered = false
		}
	}
	next := "approved"
	switch {
	case allOrdered && ordered:
		next = "ordered"
	case ordered:
		next = "partially_ordered"
	}
	if next == pr.Status {
		return nil
	}
	return q.SetPurchaseRequisitionStatus(ctx, db.SetPurchaseRequisitionStatusParams{
		Status: next, ExpectStatus: pr.Status, CompanyID: companyID, ID: requisitionID,
	})
}

// IssuePurchaseOrder POST /v1/purchase-orders/{public_id}/issue
func (h *ProjectsHandler) IssuePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if po.Status != "approved" {
		httpx.WriteError(w, http.StatusConflict, "only an approved order can be issued")
		return
	}
	if err := h.q.IssuePurchaseOrder(ctx, db.IssuePurchaseOrderParams{
		IssuedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		CompanyID:      scope.CompanyID, ID: po.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "issue purchase order: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoIssue, EntityPurchaseOrder, publicID(po.PublicID), nil)
	stored, err := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
		CompanyID: scope.CompanyID, ID: po.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.poDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// AcknowledgePurchaseOrder POST /v1/purchase-orders/{public_id}/acknowledge
// The supplier's "we accept", recorded by whoever speaks to them.
func (h *ProjectsHandler) AcknowledgePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if err := h.q.AcknowledgePurchaseOrder(ctx, db.AcknowledgePurchaseOrderParams{
		CompanyID: scope.CompanyID, ID: po.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "acknowledge purchase order: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoIssue, EntityPurchaseOrder, publicID(po.PublicID),
		map[string]interface{}{"action": "acknowledge"})
	w.WriteHeader(http.StatusNoContent)
}

// CancelPurchaseOrder POST /v1/purchase-orders/{public_id}/cancel
//
// Cancelling releases whatever the approval committed, but only while nothing
// has arrived: once goods are on site the order has receipts to answer to.
func (h *ProjectsHandler) CancelPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req struct {
		Reason *string `json:"reason"`
	}
	if r.ContentLength > 0 && !decodeBody(w, r, &req) {
		return
	}
	reason := strings.TrimSpace(stringValue(req.Reason))
	hadReservation := po.Status == "approved" || po.Status == "issued" ||
		po.Status == "partially_received"

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		lines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
			CompanyID: scope.CompanyID, PoID: po.ID,
		})
		if err != nil {
			return err
		}
		for _, l := range lines {
			if decVal(l.QtyReceived).IsPositive() {
				return errf("goods have been received against this order; cancel the receipts first")
			}
		}
		if err := q.CancelPurchaseOrder(ctx, db.CancelPurchaseOrderParams{
			Reason: nullIfBlank(reason), CompanyID: scope.CompanyID, ID: po.ID,
		}); err != nil {
			return err
		}
		if hadReservation {
			return h.reserveRequisitionForOrder(ctx, q, scope.CompanyID, po.ID, decimal.NewFromInt(-1))
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "cancel purchase order: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoCancel, EntityPurchaseOrder, publicID(po.PublicID),
		map[string]interface{}{"reason": reason})
	w.WriteHeader(http.StatusNoContent)
}

type poAmendRequest struct {
	Reason *string       `json:"reason"`
	Lines  []poLineInput `json:"lines"`
}

// AmendPurchaseOrder POST /v1/purchase-orders/{public_id}/amend
//
// The order returns to draft with its revision number up by one, and the
// document being replaced is stored as a snapshot first, so the version the
// supplier signed stays printable (doc 7.4).
func (h *ProjectsHandler) AmendPurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if po.Status != "approved" && po.Status != "issued" {
		httpx.WriteError(w, http.StatusConflict, "only an approved or issued order can be amended")
		return
	}
	var req poAmendRequest
	if r.ContentLength > 0 && !decodeBody(w, r, &req) {
		return
	}
	reason := strings.TrimSpace(stringValue(req.Reason))

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if _, err := q.LockPurchaseOrderForUpdate(ctx, db.LockPurchaseOrderForUpdateParams{
			CompanyID: scope.CompanyID, ID: po.ID,
		}); err != nil {
			return err
		}
		lines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
			CompanyID: scope.CompanyID, PoID: po.ID,
		})
		if err != nil {
			return err
		}
		for _, l := range lines {
			if decVal(l.QtyReceived).IsPositive() {
				return errf("an order with receipts cannot be amended")
			}
		}
		snapshot, err := json.Marshal(map[string]interface{}{
			"order": po, "lines": lines,
		})
		if err != nil {
			return err
		}
		if _, err := q.CreatePurchaseOrderSnapshot(ctx, db.CreatePurchaseOrderSnapshotParams{
			CompanyID: scope.CompanyID, PoID: po.ID, RevisionNumber: po.RevisionNumber,
			Snapshot: json.RawMessage(snapshot), Reason: nullIfBlank(reason),
			CreatedByUserID: scope.UserID,
		}); err != nil {
			return err
		}
		if err := q.BumpPurchaseOrderRevision(ctx, db.BumpPurchaseOrderRevisionParams{
			CompanyID: scope.CompanyID, ID: po.ID,
		}); err != nil {
			return err
		}
		if err := q.SetPurchaseOrderStatus(ctx, db.SetPurchaseOrderStatusParams{
			Status: "draft", ExpectStatus: po.Status, CompanyID: scope.CompanyID, ID: po.ID,
		}); err != nil {
			return err
		}
		if req.Lines != nil {
			if err := q.DeletePurchaseOrderLines(ctx, db.DeletePurchaseOrderLinesParams{
				CompanyID: scope.CompanyID, PoID: po.ID,
			}); err != nil {
				return err
			}
			settings := h.procurementSettings(ctx, q, scope.CompanyID)
			parsed, err := h.parsePOLines(ctx, q, scope.CompanyID, po.ProjectID,
				decVal(settings.DefaultVatRate), req.Lines)
			if err != nil {
				return err
			}
			if _, err := h.insertPOLines(ctx, q, scope.CompanyID, po.ID, parsed); err != nil {
				return err
			}
		}
		if _, err := h.recomputePoTotals(ctx, q, scope.CompanyID, po.ID, decVal(po.ExchangeRate)); err != nil {
			return err
		}
		// Back in draft the order no longer holds the requisition's quantity.
		return h.reserveRequisitionForOrder(ctx, q, scope.CompanyID, po.ID, decimal.NewFromInt(-1))
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "amend purchase order: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoAmend, EntityPurchaseOrder, publicID(po.PublicID),
		map[string]interface{}{"reason": reason, "revision": po.RevisionNumber + 1})
	stored, err := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
		CompanyID: scope.CompanyID, ID: po.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.poDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// ListPurchaseOrderRevisions GET /v1/purchase-orders/{public_id}/revisions
func (h *ProjectsHandler) ListPurchaseOrderRevisions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	rows, err := h.q.ListPurchaseOrderSnapshots(ctx, db.ListPurchaseOrderSnapshotsParams{
		CompanyID: scope.CompanyID, PoID: po.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list purchase order revisions: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type revisionView struct {
		RevisionNumber int32           `json:"revision_number"`
		Snapshot       json.RawMessage `json:"snapshot"`
		Reason         any             `json:"reason"`
		CreatedAt      string          `json:"created_at"`
	}
	items := make([]revisionView, 0, len(rows))
	for _, s := range rows {
		items = append(items, revisionView{
			RevisionNumber: s.RevisionNumber, Snapshot: s.Snapshot,
			Reason: nullStr(s.Reason), CreatedAt: s.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, items)
}

// ClosePurchaseOrder POST /v1/purchase-orders/{public_id}/close
// Manual close for an order that is fully received but the supplier has finished
// billing against, or that will never be received further.
func (h *ProjectsHandler) ClosePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if po.Status != "received" && po.Status != "partially_received" && po.Status != "issued" {
		httpx.WriteError(w, http.StatusConflict, "only an issued or received order can be closed")
		return
	}
	if err := h.q.SetPurchaseOrderStatus(ctx, db.SetPurchaseOrderStatusParams{
		Status: "closed", ExpectStatus: po.Status, CompanyID: scope.CompanyID, ID: po.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "close purchase order: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoIssue, EntityPurchaseOrder, publicID(po.PublicID),
		map[string]interface{}{"action": "close"})
	w.WriteHeader(http.StatusNoContent)
}

// PurchaseOrderPDF GET /v1/purchase-orders/{public_id}/pdf
//
// The document the supplier is actually paid against, assembled from the stored
// order on every request so the PDF can never drift from the numbers.
func (h *ProjectsHandler) PurchaseOrderPDF(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	po, ok := h.resolvePurchaseOrder(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	detail, err := h.q.GetPurchaseOrderDetail(ctx, db.GetPurchaseOrderDetailParams{
		CompanyID: scope.CompanyID, ID: po.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "purchase order pdf: detail failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	lines, err := h.q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
		CompanyID: scope.CompanyID, PoID: po.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "purchase order pdf: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	company, err := h.q.GetCompanyByID(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "purchase order pdf: company failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	buf, err := renderPurchaseOrderPDF(company, detail, lines)
	if err != nil {
		slog.ErrorContext(ctx, "purchase order pdf: render failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPoCreate, EntityPurchaseOrder, publicID(po.PublicID),
		map[string]interface{}{"action": "pdf"})
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("inline; filename=%q", detail.PoNumber+".pdf"))
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.ErrorContext(ctx, "purchase order pdf: write failed", "error", err)
	}
}

// --- pdf rendering ---------------------------------------------------------------

// poPrintTheme is the ink used by the document: one accent, two greys, and the
// hairline that separates the header block from the line table.
var (
	poInk      = [3]int{28, 36, 51}
	poMuted    = [3]int{107, 114, 128}
	poRule     = [3]int{226, 232, 240}
	poBand     = [3]int{241, 245, 249}
	poAccent   = [3]int{37, 99, 235}
	poPageTop  = 15.0
	poPageStop = 262.0
)

func poMoney(value string) string {
	d, err := decimal.NewFromString(strings.TrimSpace(value))
	if err != nil {
		return value
	}
	return thousands(d.StringFixed(2))
}

// thousands inserts group separators into the integer half of a fixed number.
func thousands(value string) string {
	sign := ""
	if strings.HasPrefix(value, "-") {
		sign, value = "-", value[1:]
	}
	dot := strings.Index(value, ".")
	integer, fraction := value, ""
	if dot >= 0 {
		integer, fraction = value[:dot], value[dot:]
	}
	var out strings.Builder
	for i, r := range integer {
		if i > 0 && (len(integer)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(r)
	}
	return sign + out.String() + fraction
}

func renderPurchaseOrderPDF(company db.Company, po db.GetPurchaseOrderDetailRow,
	lines []db.ListPurchaseOrderLinesRow) (*bytes.Buffer, error) {
	pdf := gofpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(15, poPageTop, 15)
	pdf.SetAutoPageBreak(true, 18)
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	pdf.SetDrawColor(poRule[0], poRule[1], poRule[2])
	pdf.SetLineWidth(0.2)
	pdf.AliasNbPages("{pages}")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-14)
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		pdf.CellFormat(0, 5, company.Name, "", 0, "L", false, 0, "")
		pdf.CellFormat(0, 5, fmt.Sprintf("Page %d of {pages}", pdf.PageNo()), "", 1, "R", false, 0, "")
	})
	pdf.AddPage()

	// Letterhead: logo above the company name on the left, the document
	// identity on the right, both starting at the same baseline.
	nameY := poLetterheadLogo(pdf, company.LogoUrl.String)
	pdf.SetFont("Helvetica", "B", 15)
	pdf.SetXY(15, nameY)
	pdf.CellFormat(110, 7, company.Name, "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "B", 13)
	pdf.SetXY(125, nameY)
	pdf.SetTextColor(poAccent[0], poAccent[1], poAccent[2])
	pdf.CellFormat(70, 7, "PURCHASE ORDER", "", 1, "R", false, 0, "")
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetXY(15, nameY+8)
	pdf.CellFormat(110, 4.5, poIdentityLine(company), "", 1, "L", false, 0, "")
	pdf.SetXY(125, nameY+8)
	pdf.CellFormat(70, 4.5, po.PoNumber, "", 1, "R", false, 0, "")

	pdf.SetY(nameY + 17)
	pdf.Line(15, pdf.GetY(), 195, pdf.GetY())

	// Two panels: who is being ordered from, and the terms of the order.
	panelY := pdf.GetY() + 6
	pdf.SetFillColor(poBand[0], poBand[1], poBand[2])
	pdf.Rect(15, panelY, 85, 34, "F")
	pdf.Rect(110, panelY, 85, 34, "F")

	pdf.SetXY(19, panelY+3)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.CellFormat(77, 4, "SUPPLIER", "", 1, "L", false, 0, "")
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	pdf.SetXY(19, panelY+8)
	pdf.SetFont("Helvetica", "B", 11)
	pdf.MultiCell(77, 5, po.SupplierName, "", "L", false)
	pdf.SetXY(19, panelY+22)
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.CellFormat(77, 4, "Code "+po.SupplierCode, "", 1, "L", false, 0, "")
	if addr := strings.TrimSpace(po.DeliveryAddress.String); addr != "" {
		pdf.SetXY(19, panelY+27)
		pdf.MultiCell(77, 3.6, firstLine(addr), "", "L", false)
	}

	pdf.SetXY(114, panelY+3)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.CellFormat(77, 4, "ORDER", "", 1, "L", false, 0, "")
	facts := [][2]string{
		{"Order date", po.OrderDate.Format("02 Jan 2006")},
		{"Revision", fmt.Sprintf("R%d", po.RevisionNumber)},
		{"Status", strings.ToUpper(po.Status)},
	}
	if po.RequiredDate.Valid {
		facts = append(facts, [2]string{"Required by", po.RequiredDate.Time.Format("02 Jan 2006")})
	}
	if po.PaymentTermsDays.Valid {
		facts = append(facts, [2]string{"Payment terms", fmt.Sprintf("Net %d days", po.PaymentTermsDays.Int32)})
	}
	facts = append(facts, [2]string{"Currency", fmt.Sprintf("%s @ %s", po.Currency, po.ExchangeRate)})
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	for i, fact := range facts {
		y := panelY + 8 + float64(i)*4.6
		pdf.SetXY(114, y)
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		pdf.CellFormat(26, 4.2, fact[0], "", 0, "L", false, 0, "")
		pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.CellFormat(51, 4.2, fact[1], "", 1, "R", false, 0, "")
	}

	if po.ProjectNumber.Valid {
		pdf.SetY(panelY + 38)
		pdf.SetX(15)
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		pdf.CellFormat(30, 4.5, "Project", "", 0, "L", false, 0, "")
		pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.CellFormat(0, 4.5, fmt.Sprintf("%s - %s", po.ProjectNumber.String, po.ProjectName.String),
			"", 1, "L", false, 0, "")
	}

	// Line table. Widths sum to the 180mm printable strip of A4 at 15mm margins.
	tableY := panelY + 48
	if po.ProjectNumber.Valid {
		tableY = panelY + 50
	}
	columns := []struct {
		label string
		width float64
		align string
	}{
		{"#", 8, "L"}, {"Description", 64, "L"}, {"Unit", 14, "L"},
		{"Qty", 20, "R"}, {"Unit price", 26, "R"}, {"Disc %", 14, "R"},
		{"VAT %", 14, "R"}, {"Amount", 20, "R"},
	}
	drawPoHeader(pdf, columns, tableY)

	pdf.SetFont("Helvetica", "", 8.5)
	rowY := tableY + 7
	for _, l := range lines {
		if rowY > poPageStop {
			pdf.AddPage()
			rowY = poPageTop
			drawPoHeader(pdf, columns, rowY)
			rowY += 7
			pdf.SetFont("Helvetica", "", 8.5)
		}
		if l.Status == "cancelled" {
			pdf.SetFont("Helvetica", "D", 8.5)
		} else {
			pdf.SetFont("Helvetica", "", 8.5)
		}
		pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
		pdf.SetXY(15, rowY)
		amount := moneyForLineVAT(decVal(l.Quantity), decVal(l.UnitPrice),
			decVal(l.DiscountPercent), decVal(l.VatRate), po.VatInclusive)
		pdf.CellFormat(columns[0].width, 6, fmt.Sprintf("%d", l.LineNo), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[1].width, 6, clip(l.Description, 60), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[2].width, 6, nullStrText(l.UnitCode), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[3].width, 6, thousands(decVal(l.Quantity).StringFixed(2)), "B", 0, "R", false, 0, "")
		pdf.CellFormat(columns[4].width, 6, poMoney(l.UnitPrice), "B", 0, "R", false, 0, "")
		pdf.CellFormat(columns[5].width, 6, trimRate(l.DiscountPercent), "B", 0, "R", false, 0, "")
		pdf.CellFormat(columns[6].width, 6, trimRate(l.VatRate), "B", 0, "R", false, 0, "")
		pdf.CellFormat(columns[7].width, 6, poMoney(amount.Total.String()), "B", 1, "R", false, 0, "")
		rowY += 6
	}

	// Totals block, aligned under the amount column.
	pdf.SetY(rowY + 4)
	pdf.SetX(111)
	pdf.SetFont("Helvetica", "", 9)
	vatLabel := "VAT"
	if po.VatInclusive {
		vatLabel = "VAT (inclusive)"
	}
	totalLines := []struct {
		label, value string
		bold         bool
	}{
		{"Subtotal", poMoney(po.Subtotal), false},
		{"Discount", "(" + poMoney(po.DiscountAmount) + ")", false},
		{vatLabel, poMoney(po.VatAmount), false},
		{"Total " + po.Currency, poMoney(po.TotalAmount), true},
	}
	if base := decVal(po.TotalAmountBase); !base.Equal(decVal(po.TotalAmount)) {
		totalLines = append(totalLines, struct {
			label, value string
			bold         bool
		}{"In base currency", poMoney(po.TotalAmountBase), false})
	}
	for _, t := range totalLines {
		pdf.SetX(111)
		if t.bold {
			pdf.SetFont("Helvetica", "B", 10)
			pdf.SetFillColor(poBand[0], poBand[1], poBand[2])
		} else {
			pdf.SetFont("Helvetica", "", 9)
		}
		pdf.CellFormat(40, 6, t.label, "", 0, "L", t.bold, 0, "")
		pdf.CellFormat(44, 6, t.value, "", 1, "R", t.bold, 0, "")
	}

	// Terms and notes travel underneath, in the muted register.
	bodyY := pdf.GetY() + 8
	if bodyY < poPageStop-20 {
		pdf.SetXY(15, bodyY)
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		if terms := strings.TrimSpace(po.TermsAndConditions.String); terms != "" {
			pdf.CellFormat(180, 5, "TERMS", "", 1, "L", false, 0, "")
			pdf.SetFont("Helvetica", "", 8.5)
			pdf.MultiCell(180, 4.4, terms, "", "L", false)
			pdf.Ln(3)
		}
		if notes := strings.TrimSpace(po.Notes.String); notes != "" {
			pdf.SetXY(15, pdf.GetY())
			pdf.SetFont("Helvetica", "B", 8.5)
			pdf.CellFormat(180, 5, "NOTES", "", 1, "L", false, 0, "")
			pdf.SetFont("Helvetica", "", 8.5)
			pdf.MultiCell(180, 4.4, notes, "", "L", false)
		}
	}

	if po.Status == "draft" || po.Status == "cancelled" {
		poWatermark(pdf, strings.ToUpper(po.Status))
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return &buf, nil
}

func drawPoHeader(pdf *gofpdf.Fpdf, columns []struct {
	label string
	width float64
	align string
}, y float64) {
	pdf.SetFillColor(poBand[0], poBand[1], poBand[2])
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.SetFont("Helvetica", "B", 8)
	pdf.SetXY(15, y)
	for _, c := range columns {
		pdf.CellFormat(c.width, 7, strings.ToUpper(c.label), "B", 0, c.align, true, 0, "")
	}
	pdf.Ln(-1)
}

func poIdentityLine(company db.Company) string {
	parts := make([]string, 0, 3)
	if company.RegistrationNumber.Valid {
		parts = append(parts, "Reg "+company.RegistrationNumber.String)
	}
	if company.Tpin.Valid {
		parts = append(parts, "TPIN "+company.Tpin.String)
	}
	if company.VatNumber.Valid {
		parts = append(parts, "VAT "+company.VatNumber.String)
	}
	if company.Email.Valid {
		parts = append(parts, company.Email.String)
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "  |  ")
}

// poLetterheadLogo draws the company logo uploaded in Settings (stored as a
// data: URI on companies.logo_url) above the company name in the letterhead
// and returns the y position the company text block should start at. When
// there is no usable logo it draws nothing and returns the default top margin.
func poLetterheadLogo(pdf *gofpdf.Fpdf, logoURL string) float64 {
	const (
		logoX    = 15.0
		logoMaxW = 35.0
		logoMaxH = 12.0
		gap      = 3.0
	)
	if !strings.HasPrefix(logoURL, "data:") {
		return poPageTop
	}
	comma := strings.IndexByte(logoURL, ',')
	if comma < 0 {
		return poPageTop
	}
	head, payload := logoURL[:comma], logoURL[comma+1:]
	if !strings.HasSuffix(head, ";base64") {
		return poPageTop
	}
	mime := strings.TrimSuffix(strings.TrimPrefix(head, "data:"), ";base64")
	imgType := map[string]string{
		"image/png":  "png",
		"image/jpeg": "jpg",
		"image/jpg":  "jpg",
		"image/gif":  "gif",
	}[mime]
	if imgType == "" {
		return poPageTop
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return poPageTop
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return poPageTop
	}
	w := logoMaxW
	h := float64(cfg.Height) * w / float64(cfg.Width)
	if h > logoMaxH {
		h = logoMaxH
		w = float64(cfg.Width) * h / float64(cfg.Height)
	}
	if pdf.RegisterImageOptionsReader("company_logo",
		gofpdf.ImageOptions{ImageType: imgType}, bytes.NewReader(raw)) == nil {
		return poPageTop
	}
	pdf.Image("company_logo", logoX, poPageTop, w, h, false, "", 0, "")
	return poPageTop + h + gap
}

func firstLine(value string) string {
	if idx := strings.IndexByte(value, '\n'); idx >= 0 {
		return value[:idx]
	}
	return value
}

func clip(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return strings.TrimSpace(string(runes[:max-1])) + "…"
}

// trimRate prints a stored percent without the trailing storage precision.
func trimRate(value string) string {
	d := decVal(value)
	if d.IsZero() {
		return "-"
	}
	return strings.TrimRight(strings.TrimRight(d.StringFixed(2), "0"), ".")
}

func poWatermark(pdf *gofpdf.Fpdf, label string) {
	pdf.SetAlpha(0.12, "Normal")
	pdf.SetFont("Helvetica", "B", 54)
	pdf.SetTextColor(148, 163, 184)
	pdf.SetXY(20, 110)
	pdf.CellFormat(170, 20, label, "", 1, "C", false, 0, "")
	pdf.SetAlpha(1, "Normal")
	pdf.SetTextColor(28, 36, 51)
}
