package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Phase 4D: supplier invoices and the 3-way match (doc 7.6, 8.4).
//
// A supplier invoice is the claim that arrives after a delivery. It is captured
// as a draft with its money recomputed server-side, matched line by line
// against the purchase order and the accepted goods receipt, and only then
// submitted into the shared approval engine. The unique key on
// (company_id, supplier_id, supplier_invoice_number) is the duplicate guard;
// doc 17's separation of duties stops the capturer approving their own invoice.

// invoiceTypes are the three document kinds a supplier may send.
var invoiceTypes = map[string]bool{
	"invoice": true, "credit_note": true, "debit_note": true,
}

// invoiceMatchableStatuses are the states a match may run from: everything that
// is still editable before it reaches the approval engine or is settled.
var invoiceMatchableStatuses = map[string]bool{
	"draft": true, "pending_match": true, "matched": true, "exception": true, "rejected": true,
}

// invoiceSubmittableStatuses are the states a submit may leave from.
var invoiceSubmittableStatuses = map[string]bool{
	"draft": true, "pending_match": true, "matched": true, "exception": true, "rejected": true,
}

var errInvoiceSelfApprove = errors.New("cannot approve an invoice you captured")

// --- views -----------------------------------------------------------------------

type invoiceLineView struct {
	ID               uint64 `json:"id"`
	PoLineID         any    `json:"po_line_id"`
	GrnLineID        any    `json:"grn_line_id"`
	BudgetLineID     any    `json:"budget_line_id"`
	Description      string `json:"description"`
	Quantity         string `json:"quantity"`
	UnitPrice        string `json:"unit_price"`
	VatRate          string `json:"vat_rate"`
	LineTotal        string `json:"line_total"`
	MatchedQuantity  string `json:"matched_quantity"`
	PriceVariance    string `json:"price_variance"`
	QuantityVariance string `json:"quantity_variance"`
}

type invoiceView struct {
	PublicID              string            `json:"public_id"`
	InternalReference     string            `json:"internal_reference"`
	InvoiceType           string            `json:"invoice_type"`
	SupplierID            uint64            `json:"supplier_id"`
	SupplierName          string            `json:"supplier_name"`
	SupplierCode          string            `json:"supplier_code"`
	PoID                  any               `json:"po_id"`
	PoNumber              any               `json:"po_number"`
	ProjectID             any               `json:"project_id"`
	ProjectNumber         any               `json:"project_number"`
	ProjectName           any               `json:"project_name"`
	SupplierInvoiceNumber string            `json:"supplier_invoice_number"`
	InvoiceDate           string            `json:"invoice_date"`
	DueDate               any               `json:"due_date"`
	Currency              string            `json:"currency"`
	ExchangeRate          string            `json:"exchange_rate"`
	Subtotal              string            `json:"subtotal"`
	VatAmount             string            `json:"vat_amount"`
	TotalAmount           string            `json:"total_amount"`
	WhtCategory           string            `json:"wht_category"`
	WhtRate               string            `json:"wht_rate"`
	WhtAmount             string            `json:"wht_amount"`
	AmountPayable         string            `json:"amount_payable"`
	EisReference          any               `json:"eis_reference"`
	EisVerified           bool              `json:"eis_verified"`
	InputVatClaimable     bool              `json:"input_vat_claimable"`
	MatchStatus           string            `json:"match_status"`
	Status                string            `json:"status"`
	VarianceReason        any               `json:"variance_reason"`
	ApprovalRequestID     any               `json:"approval_request_id"`
	DocumentID            any               `json:"document_id"`
	CapturedByUserID      uint64            `json:"captured_by_user_id"`
	ApprovedByUserID      any               `json:"approved_by_user_id"`
	ApprovedAt            any               `json:"approved_at"`
	LineCount             int64             `json:"line_count"`
	Lines                 []invoiceLineView `json:"lines,omitempty"`
	CreatedAt             string            `json:"created_at"`
}

func invoiceLineToView(row db.SupplierInvoiceLine) invoiceLineView {
	return invoiceLineView{
		ID: row.ID, PoLineID: nullInt(row.PoLineID), GrnLineID: nullInt(row.GrnLineID),
		BudgetLineID: nullInt(row.BudgetLineID), Description: row.Description,
		Quantity: row.Quantity, UnitPrice: row.UnitPrice, VatRate: row.VatRate,
		LineTotal: row.LineTotal, MatchedQuantity: row.MatchedQuantity,
		PriceVariance: row.PriceVariance, QuantityVariance: row.QuantityVariance,
	}
}

func invoiceHeaderView(header invoiceView, row db.GetSupplierInvoiceDetailRow) invoiceView {
	header.PublicID = publicID(row.PublicID)
	header.InternalReference = row.InternalReference
	header.InvoiceType = row.InvoiceType
	header.SupplierID = row.SupplierID
	header.SupplierName = row.SupplierName
	header.SupplierCode = row.SupplierCode
	header.PoID = nullInt(row.PoID)
	header.PoNumber = nullStr(row.PoNumber)
	header.ProjectID = nullInt(row.ProjectID)
	header.ProjectNumber = nullStr(row.ProjectNumber)
	header.ProjectName = nullStr(row.ProjectName)
	header.SupplierInvoiceNumber = row.SupplierInvoiceNumber
	header.InvoiceDate = dateOnly(row.InvoiceDate)
	header.DueDate = nullDateOnly(row.DueDate)
	header.Currency = row.Currency
	header.ExchangeRate = row.ExchangeRate
	header.Subtotal = row.Subtotal
	header.VatAmount = row.VatAmount
	header.TotalAmount = row.TotalAmount
	header.WhtCategory = row.WhtCategory
	header.WhtRate = row.WhtRate
	header.WhtAmount = row.WhtAmount
	header.AmountPayable = row.AmountPayable
	header.EisReference = nullStr(row.EisReference)
	header.EisVerified = row.EisVerified
	header.InputVatClaimable = row.InputVatClaimable
	header.MatchStatus = row.MatchStatus
	header.Status = row.Status
	header.VarianceReason = nullStr(row.VarianceReason)
	header.ApprovalRequestID = nullInt(row.ApprovalRequestID)
	header.DocumentID = nullInt(row.DocumentID)
	header.CapturedByUserID = row.CapturedByUserID
	header.ApprovedByUserID = nullInt(row.ApprovedByUserID)
	header.ApprovedAt = nullTimeRFC3339(row.ApprovedAt)
	header.CreatedAt = timeRFC3339(row.CreatedAt)
	return header
}

func invoiceDetailToView(row db.GetSupplierInvoiceDetailRow, lines []invoiceLineView) invoiceView {
	view := invoiceHeaderView(invoiceView{}, row)
	view.LineCount = int64(len(lines))
	view.Lines = lines
	return view
}

func invoiceListToView(row db.ListSupplierInvoicesRow) invoiceView {
	return invoiceView{
		PublicID: publicID(row.PublicID), InternalReference: row.InternalReference,
		InvoiceType: row.InvoiceType, SupplierID: row.SupplierID, SupplierName: row.SupplierName,
		SupplierCode: row.SupplierCode, PoID: nullInt(row.PoID), PoNumber: nullStr(row.PoNumber),
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName), SupplierInvoiceNumber: row.SupplierInvoiceNumber,
		InvoiceDate: dateOnly(row.InvoiceDate), DueDate: nullDateOnly(row.DueDate),
		Currency: row.Currency, ExchangeRate: row.ExchangeRate, Subtotal: row.Subtotal,
		VatAmount: row.VatAmount, TotalAmount: row.TotalAmount, WhtCategory: row.WhtCategory,
		WhtRate: row.WhtRate, WhtAmount: row.WhtAmount, AmountPayable: row.AmountPayable,
		EisReference: nullStr(row.EisReference), EisVerified: row.EisVerified,
		InputVatClaimable: row.InputVatClaimable, MatchStatus: row.MatchStatus, Status: row.Status,
		VarianceReason: nullStr(row.VarianceReason), ApprovalRequestID: nullInt(row.ApprovalRequestID),
		DocumentID: nullInt(row.DocumentID), CapturedByUserID: row.CapturedByUserID,
		ApprovedByUserID: nullInt(row.ApprovedByUserID), ApprovedAt: nullTimeRFC3339(row.ApprovedAt),
		LineCount: row.LineCount, CreatedAt: timeRFC3339(row.CreatedAt),
	}
}

func invoiceExceptionToView(row db.ListSupplierInvoiceExceptionsRow) invoiceView {
	return invoiceView{
		PublicID: publicID(row.PublicID), InternalReference: row.InternalReference,
		InvoiceType: row.InvoiceType, SupplierID: row.SupplierID, SupplierName: row.SupplierName,
		SupplierCode: row.SupplierCode, PoID: nullInt(row.PoID), PoNumber: nullStr(row.PoNumber),
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName), SupplierInvoiceNumber: row.SupplierInvoiceNumber,
		InvoiceDate: dateOnly(row.InvoiceDate), DueDate: nullDateOnly(row.DueDate),
		Currency: row.Currency, ExchangeRate: row.ExchangeRate, Subtotal: row.Subtotal,
		VatAmount: row.VatAmount, TotalAmount: row.TotalAmount, WhtCategory: row.WhtCategory,
		WhtRate: row.WhtRate, WhtAmount: row.WhtAmount, AmountPayable: row.AmountPayable,
		EisReference: nullStr(row.EisReference), EisVerified: row.EisVerified,
		InputVatClaimable: row.InputVatClaimable, MatchStatus: row.MatchStatus, Status: row.Status,
		VarianceReason: nullStr(row.VarianceReason), ApprovalRequestID: nullInt(row.ApprovalRequestID),
		DocumentID: nullInt(row.DocumentID), CapturedByUserID: row.CapturedByUserID,
		ApprovedByUserID: nullInt(row.ApprovedByUserID), ApprovedAt: nullTimeRFC3339(row.ApprovedAt),
		LineCount: row.LineCount, CreatedAt: timeRFC3339(row.CreatedAt),
	}
}

// --- loading ---------------------------------------------------------------------

func (h *ProjectsHandler) resolveSupplierInvoice(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.SupplierInvoice, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.SupplierInvoice{}, false
	}
	invoice, err := h.q.GetSupplierInvoiceByPublicID(ctx, db.GetSupplierInvoiceByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "supplier invoice")
			return db.SupplierInvoice{}, false
		}
		slog.ErrorContext(ctx, "resolve supplier invoice: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.SupplierInvoice{}, false
	}
	if invoice.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(invoice.ProjectID.Int64)) {
		return db.SupplierInvoice{}, false
	}
	return invoice, true
}

func (h *ProjectsHandler) invoiceDetail(ctx context.Context, w http.ResponseWriter,
	scope Scope, invoice db.SupplierInvoice) (invoiceView, bool) {
	row, err := h.q.GetSupplierInvoiceDetail(ctx, db.GetSupplierInvoiceDetailParams{
		CompanyID: scope.CompanyID, ID: invoice.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "supplier invoice detail: query failed", "error", err)
		httpx.WriteInternalError(w)
		return invoiceView{}, false
	}
	lineRows, err := h.q.ListSupplierInvoiceLines(ctx, db.ListSupplierInvoiceLinesParams{
		CompanyID: scope.CompanyID, InvoiceID: invoice.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "supplier invoice detail: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return invoiceView{}, false
	}
	lines := make([]invoiceLineView, 0, len(lineRows))
	for _, l := range lineRows {
		lines = append(lines, invoiceLineToView(l))
	}
	return invoiceDetailToView(row, lines), true
}

// --- line parsing ----------------------------------------------------------------

type invoiceLineInput struct {
	PoLineID     *uint64 `json:"po_line_id"`
	GrnLineID    *uint64 `json:"grn_line_id"`
	BudgetLineID *uint64 `json:"budget_line_id"`
	Description  string  `json:"description"`
	Quantity     string  `json:"quantity"`
	UnitPrice    string  `json:"unit_price"`
	VatRate      *string `json:"vat_rate"`
}

type supplierInvoiceRequest struct {
	InvoiceType           *string            `json:"invoice_type"`
	SupplierPublicID      string             `json:"supplier_public_id"`
	PoPublicID            *string            `json:"purchase_order_public_id"`
	ProjectPublicID       *string            `json:"project_public_id"`
	SupplierInvoiceNumber string             `json:"supplier_invoice_number"`
	InvoiceDate           *string            `json:"invoice_date"`
	DueDate               *string            `json:"due_date"`
	Currency              *string            `json:"currency"`
	ExchangeRate          *string            `json:"exchange_rate"`
	EisReference          *string            `json:"eis_reference"`
	EisVerified           *bool              `json:"eis_verified"`
	DocumentPublicID      *string            `json:"document_public_id"`
	Lines                 []invoiceLineInput `json:"lines"`
}

type parsedInvoiceLine struct {
	PoLineID     sql.NullInt64
	GrnLineID    sql.NullInt64
	BudgetLineID sql.NullInt64
	Description  string
	Quantity     decimal.Decimal
	UnitPrice    decimal.Decimal
	VatRate      decimal.Decimal
	Money        lineMoney
}

// parseInvoiceLines validates the invoice's lines. A line that names a purchase
// order line must be one of the order's live lines, and inherits that line's
// budget link and description when the caller leaves them out. Every figure is
// recomputed here: the money is never taken from the request body.
func parseInvoiceLines(inputs []invoiceLineInput, poLines map[uint64]db.ListPurchaseOrderLinesRow,
	hasPO bool, defaultVat decimal.Decimal) ([]parsedInvoiceLine, error) {

	out := make([]parsedInvoiceLine, 0, len(inputs))
	for i, in := range inputs {
		line := parsedInvoiceLine{}
		desc := strings.TrimSpace(in.Description)

		if in.PoLineID != nil && *in.PoLineID != 0 {
			if !hasPO {
				return nil, errf("line %d: the invoice has no purchase order to match that line to", i+1)
			}
			pl, found := poLines[*in.PoLineID]
			if !found {
				return nil, errf("line %d: that line does not belong to the purchase order", i+1)
			}
			if pl.Status == "cancelled" {
				return nil, errf("line %d: that purchase order line is cancelled", i+1)
			}
			line.PoLineID = sql.NullInt64{Int64: int64(pl.ID), Valid: true}
			line.BudgetLineID = pl.BudgetLineID
			if desc == "" {
				desc = pl.Description
			}
		}
		if desc == "" {
			return nil, errf("line %d has no description", i+1)
		}
		qty, err := parseDecimalField("quantity", in.Quantity)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		if !qty.IsPositive() {
			return nil, errf("line %d: quantity must be a positive number", i+1)
		}
		unitPrice, err := parseDecimalField("unit_price", in.UnitPrice)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		vatRate := defaultVat
		if in.VatRate != nil && strings.TrimSpace(*in.VatRate) != "" {
			v, err := parsePercent("vat_rate", *in.VatRate)
			if err != nil {
				return nil, errf("line %d: %s", i+1, err.Error())
			}
			vatRate = v
		}
		if in.BudgetLineID != nil && *in.BudgetLineID != 0 {
			line.BudgetLineID = sql.NullInt64{Int64: int64(*in.BudgetLineID), Valid: true}
		}
		if in.GrnLineID != nil && *in.GrnLineID != 0 {
			line.GrnLineID = sql.NullInt64{Int64: int64(*in.GrnLineID), Valid: true}
		}

		line.Description = desc
		line.Quantity = qty
		line.UnitPrice = unitPrice
		line.VatRate = vatRate
		// Discount is not a field of an invoice line; the VAT-exclusive amount
		// (doc 9.3: invoiced cost is exclusive of VAT) is the stored line total.
		line.Money = moneyForLine(qty, unitPrice, decimal.Zero, vatRate)
		out = append(out, line)
	}
	return out, nil
}

// --- endpoints -------------------------------------------------------------------

// CreateSupplierInvoice POST /v1/supplier-invoices
//
// The supplier, and the order and project when given, are resolved before
// anything is written. The internal SIN reference is minted inside the
// transaction, and the subtotal, VAT, total, WHT and payable are recomputed
// from the lines so a caller can never assert its own totals (doc 22.5). A
// repeated supplier invoice number for the same supplier is a 409, not a 500.
func (h *ProjectsHandler) CreateSupplierInvoice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req supplierInvoiceRequest
	if !decodeBody(w, r, &req) {
		return
	}
	supplierNumber := strings.TrimSpace(req.SupplierInvoiceNumber)
	if supplierNumber == "" {
		httpx.WriteBadRequest(w, "supplier_invoice_number is required")
		return
	}
	if len(req.Lines) == 0 {
		httpx.WriteBadRequest(w, "an invoice needs at least one line")
		return
	}
	invoiceType := "invoice"
	if raw := strings.ToLower(strings.TrimSpace(stringValue(req.InvoiceType))); raw != "" {
		if !invoiceTypes[raw] {
			httpx.WriteBadRequest(w, "invoice_type must be invoice, credit_note or debit_note")
			return
		}
		invoiceType = raw
	}

	supplierBytes, ok := parsePublicID(w, strings.TrimSpace(req.SupplierPublicID))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, supplierBytes)
	if !ok {
		return
	}

	var po db.PurchaseOrder
	poID := sql.NullInt64{}
	if raw := strings.TrimSpace(stringValue(req.PoPublicID)); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		loaded, err := h.q.GetPurchaseOrderByPublicID(ctx, db.GetPurchaseOrderByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "purchase order")
				return
			}
			slog.ErrorContext(ctx, "create supplier invoice: purchase order failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if loaded.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(loaded.ProjectID.Int64)) {
			return
		}
		if loaded.SupplierID != supplier.ID {
			httpx.WriteBadRequest(w, "that purchase order belongs to a different supplier")
			return
		}
		po = loaded
		poID = sql.NullInt64{Int64: int64(loaded.ID), Valid: true}
	}

	projectID := sql.NullInt64{}
	if poID.Valid {
		projectID = po.ProjectID
	}
	if raw := strings.TrimSpace(stringValue(req.ProjectPublicID)); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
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
		if !h.canSeeProject(ctx, w, scope, project.ID) {
			return
		}
		projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	} else if projectID.Valid {
		if !h.canSeeProject(ctx, w, scope, uint64(projectID.Int64)) {
			return
		}
	}

	invoiceDate, err := parseDateField("invoice_date", stringValue(req.InvoiceDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !invoiceDate.Valid {
		invoiceDate = sql.NullTime{Time: tenantNow(), Valid: true}
	}
	dueDate, err := parseDateField("due_date", stringValue(req.DueDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	currency := "MWK"
	if raw := strings.ToUpper(strings.TrimSpace(stringValue(req.Currency))); raw != "" {
		currency = raw
	}
	exchangeRate := decimal.NewFromInt(1)
	if raw := strings.TrimSpace(stringValue(req.ExchangeRate)); raw != "" {
		v, err := parseDecimalField("exchange_rate", raw)
		if err != nil || !v.IsPositive() {
			httpx.WriteBadRequest(w, "exchange_rate must be a positive number")
			return
		}
		exchangeRate = v
	}
	eisReference := strings.TrimSpace(stringValue(req.EisReference))
	eisVerified := false
	if req.EisVerified != nil {
		eisVerified = *req.EisVerified
	}

	documentID := sql.NullInt64{}
	if raw := strings.TrimSpace(stringValue(req.DocumentPublicID)); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		doc, err := h.q.GetDocument(ctx, db.GetDocumentParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
			UserID: scope.UserID, CanViewRestricted: 1,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "document")
				return
			}
			slog.ErrorContext(ctx, "create supplier invoice: document lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		documentID = sql.NullInt64{Int64: int64(doc.ID), Valid: true}
	}

	var newID uint64
	var lineCount int
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		defaultVat := decVal(settings.DefaultVatRate)

		poLines := map[uint64]db.ListPurchaseOrderLinesRow{}
		if poID.Valid {
			rows, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
				CompanyID: scope.CompanyID, PoID: po.ID,
			})
			if err != nil {
				return err
			}
			for _, pl := range rows {
				poLines[pl.ID] = pl
			}
		}
		parsed, err := parseInvoiceLines(req.Lines, poLines, poID.Valid, defaultVat)
		if err != nil {
			return err
		}

		totals := docTotals{}
		for _, l := range parsed {
			totals.add(l.Money)
		}
		subtotal := totals.Subtotal
		vatAmount := totals.VatAmount
		totalAmount := totals.Total

		// WHT is the supplier's category and rate, applied to the gross total
		// (doc 7.6: amount_payable = total - WHT, settled in the Finance phase).
		whtCategory := supplier.WhtCategory
		whtRate := decimal.Zero
		if supplier.WhtRateOverride.Valid {
			whtRate = decVal(supplier.WhtRateOverride.String)
		}
		whtAmount := totalAmount.Mul(whtRate).Div(hundred).Round(2)
		amountPayable := totalAmount.Sub(whtAmount)

		reference, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesSIN, "")
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreateSupplierInvoice(ctx, db.CreateSupplierInvoiceParams{
			PublicID: pub, CompanyID: scope.CompanyID, InternalReference: reference,
			InvoiceType: invoiceType, SupplierID: supplier.ID, PoID: poID, ProjectID: projectID,
			SupplierInvoiceNumber: supplierNumber, InvoiceDate: invoiceDate.Time, DueDate: dueDate,
			Currency: currency, ExchangeRate: rateStr(exchangeRate),
			Subtotal: moneyStr(subtotal), VatAmount: moneyStr(vatAmount),
			TotalAmount: moneyStr(totalAmount), WhtCategory: whtCategory,
			WhtRate: moneyStr(whtRate), WhtAmount: moneyStr(whtAmount),
			AmountPayable: moneyStr(amountPayable), EisReference: nullIfBlank(eisReference),
			// Input VAT is claimable only when the supplier is VAT-registered and
			// an EIS reference is present (doc 8.4).
			EisVerified: eisVerified, InputVatClaimable: supplier.VatRegistered && eisReference != "",
			DocumentID: documentID, CapturedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		invoiceID, err := insertID(res)
		if err != nil {
			return err
		}
		for _, l := range parsed {
			if _, err := q.InsertSupplierInvoiceLine(ctx, db.InsertSupplierInvoiceLineParams{
				CompanyID: scope.CompanyID, InvoiceID: invoiceID, PoLineID: l.PoLineID,
				GrnLineID: l.GrnLineID, BudgetLineID: l.BudgetLineID, Description: l.Description,
				Quantity: qtyStr(l.Quantity), UnitPrice: rateStr(l.UnitPrice),
				VatRate: rateStr(l.VatRate), LineTotal: moneyStr(l.Money.Amount),
			}); err != nil {
				return err
			}
		}
		newID = invoiceID
		lineCount = len(parsed)
		return nil
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict,
				"an invoice with that number already exists for this supplier")
			return
		}
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "create supplier invoice: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionInvoiceCreate, EntitySupplierInvoice, "",
		map[string]interface{}{"supplier": publicID(supplier.PublicID), "lines": lineCount})
	stored, err := h.q.GetSupplierInvoice(ctx, db.GetSupplierInvoiceParams{
		CompanyID: scope.CompanyID, ID: newID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.invoiceDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// ListSupplierInvoices GET /v1/supplier-invoices
func (h *ProjectsHandler) ListSupplierInvoices(w http.ResponseWriter, r *http.Request) {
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
	filters := db.ListSupplierInvoicesParams{
		CompanyID: scope.CompanyID, ViewAll: viewAll,
		MemberUserID: sql.NullInt64{Int64: int64(userID), Valid: true},
		Status:       nullIfBlank(strings.TrimSpace(r.URL.Query().Get("status"))),
		MatchStatus:  nullIfBlank(strings.TrimSpace(r.URL.Query().Get("match_status"))),
		Limit:        int32(page.Limit), Offset: int32(page.Offset),
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("project_public_id")); raw != "" {
		projectID, ok := h.resolveInvoiceFilterProject(ctx, w, scope, raw)
		if !ok {
			return
		}
		filters.ProjectID = projectID
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("supplier_public_id")); raw != "" {
		supplierID, ok := h.resolveInvoiceFilterSupplier(ctx, w, scope, raw)
		if !ok {
			return
		}
		filters.SupplierID = supplierID
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("purchase_order_public_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "invalid purchase order id")
			return
		}
		po, err := h.q.GetPurchaseOrderByPublicID(ctx, db.GetPurchaseOrderByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "purchase order")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		filters.PoID = sql.NullInt64{Int64: int64(po.ID), Valid: true}
	}

	rows, err := h.q.ListSupplierInvoices(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list supplier invoices: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSupplierInvoices(ctx, db.CountSupplierInvoicesParams{
		CompanyID: filters.CompanyID, ProjectID: filters.ProjectID, SupplierID: filters.SupplierID,
		PoID: filters.PoID, Status: filters.Status, MatchStatus: filters.MatchStatus,
		ViewAll: filters.ViewAll, MemberUserID: filters.MemberUserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count supplier invoices: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	items := make([]invoiceView, 0, len(rows))
	for _, row := range rows {
		items = append(items, invoiceListToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"supplier_invoices": items}, httpx.NewPagination(page.Limit, page.Offset, total))
}

// ListSupplierInvoiceExceptions GET /v1/supplier-invoices/exceptions
// The invoices that did not match cleanly: either their match_status is a
// variance or they were parked in the exception state for an approver.
func (h *ProjectsHandler) ListSupplierInvoiceExceptions(w http.ResponseWriter, r *http.Request) {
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
	filters := db.ListSupplierInvoiceExceptionsParams{
		CompanyID: scope.CompanyID, ViewAll: viewAll,
		MemberUserID: sql.NullInt64{Int64: int64(userID), Valid: true},
		Limit:        int32(page.Limit), Offset: int32(page.Offset),
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("project_public_id")); raw != "" {
		projectID, ok := h.resolveInvoiceFilterProject(ctx, w, scope, raw)
		if !ok {
			return
		}
		filters.ProjectID = projectID
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("supplier_public_id")); raw != "" {
		supplierID, ok := h.resolveInvoiceFilterSupplier(ctx, w, scope, raw)
		if !ok {
			return
		}
		filters.SupplierID = supplierID
	}

	rows, err := h.q.ListSupplierInvoiceExceptions(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list supplier invoice exceptions: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSupplierInvoiceExceptions(ctx, db.CountSupplierInvoiceExceptionsParams{
		CompanyID: filters.CompanyID, ProjectID: filters.ProjectID,
		SupplierID: filters.SupplierID, ViewAll: filters.ViewAll, MemberUserID: filters.MemberUserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count supplier invoice exceptions: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	items := make([]invoiceView, 0, len(rows))
	for _, row := range rows {
		items = append(items, invoiceExceptionToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"supplier_invoices": items}, httpx.NewPagination(page.Limit, page.Offset, total))
}

func (h *ProjectsHandler) resolveInvoiceFilterProject(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (sql.NullInt64, bool) {
	idBytes, ok := parsePublicIDValue(raw)
	if !ok {
		httpx.WriteBadRequest(w, "invalid project id")
		return sql.NullInt64{}, false
	}
	project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "project")
			return sql.NullInt64{}, false
		}
		httpx.WriteInternalError(w)
		return sql.NullInt64{}, false
	}
	return sql.NullInt64{Int64: int64(project.ID), Valid: true}, true
}

func (h *ProjectsHandler) resolveInvoiceFilterSupplier(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (sql.NullInt64, bool) {
	idBytes, ok := parsePublicIDValue(raw)
	if !ok {
		httpx.WriteBadRequest(w, "invalid supplier id")
		return sql.NullInt64{}, false
	}
	supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "supplier")
			return sql.NullInt64{}, false
		}
		httpx.WriteInternalError(w)
		return sql.NullInt64{}, false
	}
	return sql.NullInt64{Int64: int64(supplier.ID), Valid: true}, true
}

// GetSupplierInvoice GET /v1/supplier-invoices/{public_id}
func (h *ProjectsHandler) GetSupplierInvoice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	invoice, ok := h.resolveSupplierInvoice(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.invoiceDetail(ctx, w, scope, invoice)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// MatchSupplierInvoice POST /v1/supplier-invoices/{public_id}/match
//
// The 3-way match, run inside one transaction. Per line it compares the invoice
// against the purchase order's price and the accepted goods receipt's quantity,
// stores the matched quantity and both variances percent, and derives the
// header's match_status: no_po when the invoice names no order, variance when a
// line is outside the company's price or quantity tolerance, matched otherwise.
// When a variance is not allowed it parks the invoice in exception and insists
// on a reason the approver can stand behind (doc 8.4).
func (h *ProjectsHandler) MatchSupplierInvoice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	invoice, ok := h.resolveSupplierInvoice(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if !invoiceMatchableStatuses[invoice.Status] {
		httpx.WriteError(w, http.StatusConflict, "this invoice cannot be matched in its current state")
		return
	}
	var req struct {
		VarianceReason string `json:"variance_reason"`
	}
	if r.ContentLength > 0 && !decodeBody(w, r, &req) {
		return
	}
	reason := strings.TrimSpace(req.VarianceReason)

	matchStatus := "matched"
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		locked, err := q.LockSupplierInvoiceForUpdate(ctx, db.LockSupplierInvoiceForUpdateParams{
			CompanyID: scope.CompanyID, ID: invoice.ID,
		})
		if err != nil {
			return err
		}
		if !invoiceMatchableStatuses[locked.Status] {
			return errf("the invoice was already matched, submitted or settled")
		}
		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		priceTolerance := decVal(settings.InvoicePriceTolerancePercent)
		qtyTolerance := decVal(settings.InvoiceQtyTolerancePercent)

		lines, err := q.ListSupplierInvoiceLines(ctx, db.ListSupplierInvoiceLinesParams{
			CompanyID: scope.CompanyID, InvoiceID: locked.ID,
		})
		if err != nil {
			return err
		}
		if len(lines) == 0 {
			return errf("the invoice has no lines to match")
		}

		status := "matched"
		if !locked.PoID.Valid {
			// No order to match against: honour allow_unmatched_invoices.
			if !settings.AllowUnmatchedInvoices && reason == "" {
				return errf("this invoice has no purchase order; a variance_reason is required")
			}
			matchStatus = "no_po"
			if !settings.AllowUnmatchedInvoices {
				status = "exception"
			}
		} else {
			anyVariance := false
			for _, l := range lines {
				if !l.PoLineID.Valid {
					// A line the caller never tied to an order can never match.
					anyVariance = true
					if err := q.SetSupplierInvoiceLineMatch(ctx, db.SetSupplierInvoiceLineMatchParams{
						MatchedQuantity: qtyStr(decimal.Zero), PriceVariance: rateStr(decimal.Zero),
						QuantityVariance: rateStr(decimal.Zero), CompanyID: scope.CompanyID, ID: l.ID,
					}); err != nil {
						return err
					}
					continue
				}
				poLine, err := q.GetPurchaseOrderLine(ctx, db.GetPurchaseOrderLineParams{
					CompanyID: scope.CompanyID, ID: uint64(l.PoLineID.Int64),
				})
				if err != nil {
					return err
				}

				// Price variance percent against the ordered unit price.
				priceVariance := decimal.Zero
				if poPrice := decVal(poLine.UnitPrice); poPrice.IsPositive() {
					priceVariance = decVal(l.UnitPrice).Sub(poPrice).
						Div(poPrice).Mul(hundred).Round(4)
				}

				// Accepted quantity: the named receipt line, or the sum of every
				// posted receipt of that order line.
				accepted := decimal.Zero
				if l.GrnLineID.Valid {
					grnLine, err := q.GetGoodsReceiptLine(ctx, db.GetGoodsReceiptLineParams{
						CompanyID: scope.CompanyID, ID: uint64(l.GrnLineID.Int64),
					})
					if err != nil {
						return err
					}
					accepted = decVal(grnLine.QuantityAccepted)
				} else {
					raw, err := q.SumAcceptedGoodsReceiptForPoLine(ctx, db.SumAcceptedGoodsReceiptForPoLineParams{
						CompanyID: scope.CompanyID, PoLineID: uint64(l.PoLineID.Int64),
					})
					if err != nil {
						return err
					}
					accepted = decVal(numStr(raw))
				}

				matched := decVal(l.Quantity)
				if accepted.LessThan(matched) {
					matched = accepted
				}
				if matched.IsNegative() {
					matched = decimal.Zero
				}

				// Quantity variance percent against the received quantity when
				// there is one, otherwise against the ordered quantity.
				baseline := decVal(poLine.Quantity)
				if accepted.IsPositive() {
					baseline = accepted
				}
				qtyVariance := decimal.Zero
				if baseline.IsPositive() {
					qtyVariance = decVal(l.Quantity).Sub(baseline).
						Div(baseline).Mul(hundred).Round(4)
				}

				if priceVariance.Abs().GreaterThan(priceTolerance) ||
					qtyVariance.Abs().GreaterThan(qtyTolerance) {
					anyVariance = true
				}
				if err := q.SetSupplierInvoiceLineMatch(ctx, db.SetSupplierInvoiceLineMatchParams{
					MatchedQuantity: qtyStr(matched), PriceVariance: rateStr(priceVariance),
					QuantityVariance: rateStr(qtyVariance), CompanyID: scope.CompanyID, ID: l.ID,
				}); err != nil {
					return err
				}
			}
			if anyVariance {
				matchStatus = "variance"
				if !settings.AllowUnmatchedInvoices {
					status = "exception"
				}
			}
		}

		if status == "exception" && reason == "" {
			return errf("this invoice is outside tolerance; a variance_reason is required")
		}
		if err := q.SetSupplierInvoiceMatchResult(ctx, db.SetSupplierInvoiceMatchResultParams{
			MatchStatus: matchStatus, Status: status,
			VarianceReason: nullIfBlank(reason), CompanyID: scope.CompanyID, ID: locked.ID,
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "match supplier invoice: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionInvoiceMatch, EntitySupplierInvoice, publicID(invoice.PublicID),
		map[string]interface{}{"match_status": matchStatus})
	stored, err := h.q.GetSupplierInvoice(ctx, db.GetSupplierInvoiceParams{
		CompanyID: scope.CompanyID, ID: invoice.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.invoiceDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// SubmitSupplierInvoice POST /v1/supplier-invoices/{public_id}/submit
//
// Submission hands the invoice to the same approval engine a purchase order
// uses. A matching rule is required before the invoice can enter
// pending_approval.
func (h *ProjectsHandler) SubmitSupplierInvoice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	invoice, ok := h.resolveSupplierInvoice(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if !invoiceSubmittableStatuses[invoice.Status] {
		httpx.WriteError(w, http.StatusConflict, "only a draft or matched invoice can be submitted")
		return
	}

	var approvalPublic string
	var autoApproved bool
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		locked, err := q.LockSupplierInvoiceForUpdate(ctx, db.LockSupplierInvoiceForUpdateParams{
			CompanyID: scope.CompanyID, ID: invoice.ID,
		})
		if err != nil {
			return err
		}
		if !invoiceSubmittableStatuses[locked.Status] {
			return errf("the invoice was already submitted by somebody else")
		}
		request, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntitySupplierInvoice, locked.ID, locked.ProjectID, locked.TotalAmount)
		if err != nil {
			return err
		}
		approvalPublic = publicID(request.PublicID)
		if request.Status != "approved" {
			return q.SetSupplierInvoiceApprovalRequest(ctx, db.SetSupplierInvoiceApprovalRequestParams{
				ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
				CompanyID:         scope.CompanyID, ID: locked.ID,
			})
		}
		autoApproved = true
		return h.applySupplierInvoiceOutcome(ctx, q, request, "approved", sql.NullInt64{})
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
		slog.ErrorContext(ctx, "submit supplier invoice: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionInvoiceSubmit, EntitySupplierInvoice, publicID(invoice.PublicID),
		map[string]interface{}{"approval": approvalPublic, "auto_approved": autoApproved})
	stored, err := h.q.GetSupplierInvoice(ctx, db.GetSupplierInvoiceParams{
		CompanyID: scope.CompanyID, ID: invoice.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"status": stored.Status, "approval_request_id": approvalPublic, "auto_approved": autoApproved,
	})
}

// ApproveSupplierInvoice POST /v1/supplier-invoices/{public_id}/approve
//
// The direct approval used once the invoice is in the engine's queue or parked
// as an exception. Doc 17: when the company requires it, the person who
// captured the invoice may not be the person who approves it.
func (h *ProjectsHandler) ApproveSupplierInvoice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	invoice, ok := h.resolveSupplierInvoice(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if invoice.Status != "pending_approval" && invoice.Status != "exception" {
		httpx.WriteError(w, http.StatusConflict, "only a submitted or exception invoice can be approved")
		return
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		locked, err := q.LockSupplierInvoiceForUpdate(ctx, db.LockSupplierInvoiceForUpdateParams{
			CompanyID: scope.CompanyID, ID: invoice.ID,
		})
		if err != nil {
			return err
		}
		if locked.Status != "pending_approval" && locked.Status != "exception" {
			return errf("the invoice was already decided")
		}
		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		if settings.RequireSeparateInvoiceCaptureAndApproval && locked.CapturedByUserID == scope.UserID {
			return errInvoiceSelfApprove
		}
		if err := q.ApproveSupplierInvoice(ctx, db.ApproveSupplierInvoiceParams{
			ApprovedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			CompanyID:        scope.CompanyID, ID: locked.ID,
		}); err != nil {
			return err
		}
		return enqueueSupplierInvoicePostingEvents(ctx, q, locked, scope.UserID)
	})
	if err != nil {
		switch {
		case errors.Is(err, errInvoiceSelfApprove):
			httpx.WriteForbidden(w, "approving an invoice you captured")
		default:
			var ue *boqUserError
			if errors.As(err, &ue) {
				httpx.WriteError(w, http.StatusConflict, ue.Error())
				return
			}
			slog.ErrorContext(ctx, "approve supplier invoice: transaction failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}

	h.auditOf(r, scope, ActionInvoiceApprove, EntitySupplierInvoice, publicID(invoice.PublicID), nil)
	stored, err := h.q.GetSupplierInvoice(ctx, db.GetSupplierInvoiceParams{
		CompanyID: scope.CompanyID, ID: invoice.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.invoiceDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// applySupplierInvoiceOutcome lands the approval engine's verdict on the
// invoice: approval is the moment it becomes ready to pay, a rejection returns
// it to the capturer, and a withdrawal returns it to draft.
func (h *ProjectsHandler) applySupplierInvoiceOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string, actedBy sql.NullInt64) error {
	switch status {
	case "approved":
		if err := q.ApproveSupplierInvoice(ctx, db.ApproveSupplierInvoiceParams{
			ApprovedByUserID: actedBy, CompanyID: request.CompanyID, ID: request.EntityID,
		}); err != nil {
			return err
		}
		invoice, err := q.GetSupplierInvoice(ctx, db.GetSupplierInvoiceParams{
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
		if err != nil {
			return err
		}
		actorID := invoice.CapturedByUserID
		if actedBy.Valid && actedBy.Int64 > 0 {
			actorID = uint64(actedBy.Int64)
		}
		return enqueueSupplierInvoicePostingEvents(ctx, q, invoice, actorID)
	case "rejected":
		return q.SetSupplierInvoiceOutcome(ctx, db.SetSupplierInvoiceOutcomeParams{
			Status: "rejected", CompanyID: request.CompanyID, ID: request.EntityID,
		})
	default:
		return q.SetSupplierInvoiceOutcome(ctx, db.SetSupplierInvoiceOutcomeParams{
			Status: "draft", CompanyID: request.CompanyID, ID: request.EntityID,
		})
	}
}
