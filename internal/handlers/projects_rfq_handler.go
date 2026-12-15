package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jung-kurt/gofpdf"
	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Phase 4C: RFQs, invitations and quotations (doc 7.3, 8.3).
//
// draft -> issued -> closed -> awarded, with cancelled as the exit. Prices only
// ever arrive through a quotation, and every quotation figure the client sends
// is recomputed here from quantity, unit price and VAT rate (doc 22.5).

var rfqSendVia = map[string]bool{"email": true, "print": true, "hand": true}

// --- views ---------------------------------------------------------------------

type rfqLineView struct {
	ID                uint64 `json:"id"`
	LineNo            int32  `json:"line_no"`
	RequisitionLineID any    `json:"requisition_line_id"`
	CatalogItemID     any    `json:"catalog_item_id"`
	CatalogItemCode   any    `json:"catalog_item_code"`
	Description       string `json:"description"`
	Specification     any    `json:"specification"`
	UnitCode          any    `json:"unit_code"`
	UnitName          any    `json:"unit_name"`
	Quantity          string `json:"quantity"`
}

type rfqSupplierView struct {
	SupplierID     uint64 `json:"supplier_id"`
	SupplierName   string `json:"supplier_name"`
	SupplierCode   string `json:"supplier_code"`
	SupplierStatus string `json:"supplier_status"`
	SentVia        any    `json:"sent_via"`
	Status         string `json:"status"`
	InvitedAt      string `json:"invited_at"`
	RespondedAt    any    `json:"responded_at"`
}

type quotationLineView struct {
	ID           uint64 `json:"id"`
	RfqLineID    uint64 `json:"rfq_line_id"`
	RfqLineNo    int32  `json:"rfq_line_no"`
	Description  string `json:"description"`
	UnitCode     any    `json:"unit_code"`
	Quantity     string `json:"quantity"`
	UnitPrice    string `json:"unit_price"`
	VatRate      string `json:"vat_rate"`
	LineTotal    string `json:"line_total"`
	BrandOrSpec  any    `json:"brand_or_spec"`
	LeadTimeDays any    `json:"lead_time_days"`
	IsSelected   bool   `json:"is_selected"`
}

type quotationView struct {
	PublicID         string              `json:"public_id"`
	QuotationNumber  string              `json:"quotation_number"`
	RfqPublicID      string              `json:"rfq_public_id,omitempty"`
	SupplierID       uint64              `json:"supplier_id"`
	SupplierName     string              `json:"supplier_name"`
	SupplierCode     string              `json:"supplier_code"`
	QuoteDate        string              `json:"quote_date"`
	ValidUntil       any                 `json:"valid_until"`
	Currency         string              `json:"currency"`
	ExchangeRate     string              `json:"exchange_rate"`
	DeliveryDays     any                 `json:"delivery_days"`
	PaymentTermsDays any                 `json:"payment_terms_days"`
	Subtotal         string              `json:"subtotal"`
	VatAmount        string              `json:"vat_amount"`
	Total            string              `json:"total"`
	EvaluationScore  any                 `json:"evaluation_score"`
	Status           string              `json:"status"`
	RejectionReason  any                 `json:"rejection_reason"`
	CreatedByName    any                 `json:"created_by_name"`
	Lines            []quotationLineView `json:"lines,omitempty"`
}

type rfqView struct {
	PublicID          string            `json:"public_id"`
	RfqNumber         string            `json:"rfq_number"`
	RequisitionID     any               `json:"requisition_id"`
	RequisitionNumber any               `json:"requisition_number"`
	ProjectID         any               `json:"project_id"`
	ProjectNumber     any               `json:"project_number"`
	ProjectName       any               `json:"project_name"`
	Title             string            `json:"title"`
	Status            string            `json:"status"`
	IssueDate         any               `json:"issue_date"`
	ClosingDate       any               `json:"closing_date"`
	RequiredDate      any               `json:"required_date"`
	DeliverySiteID    any               `json:"delivery_site_id"`
	Terms             any               `json:"terms"`
	AwardNote         any               `json:"award_note"`
	SoleReason        any               `json:"sole_reason"`
	CreatedByName     any               `json:"created_by_name"`
	SupplierCount     int64             `json:"supplier_count"`
	QuotationCount    int64             `json:"quotation_count"`
	Lines             []rfqLineView     `json:"lines,omitempty"`
	Suppliers         []rfqSupplierView `json:"suppliers,omitempty"`
	Quotations        []quotationView   `json:"quotations,omitempty"`
	CreatedAt         string            `json:"created_at"`
}

func rfqLineToView(row db.ListRfqLinesRow) rfqLineView {
	return rfqLineView{
		ID: row.ID, LineNo: row.LineNo,
		RequisitionLineID: nullInt(row.RequisitionLineID),
		CatalogItemID:     nullInt(row.CatalogItemID), CatalogItemCode: nullStr(row.CatalogItemCode),
		Description: row.Description, Specification: nullStr(row.Specification),
		UnitCode: nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
		Quantity: row.Quantity,
	}
}

func rfqSupplierToView(row db.ListRfqSuppliersRow) rfqSupplierView {
	return rfqSupplierView{
		SupplierID: row.SupplierID, SupplierName: row.SupplierName,
		SupplierCode: row.SupplierCode, SupplierStatus: row.SupplierStatus,
		SentVia: nullStr(row.SentVia), Status: row.Status,
		InvitedAt:   row.InvitedAt.Format("2006-01-02 15:04:05"),
		RespondedAt: nullDate(row.RespondedAt),
	}
}

func quotationLineToView(row db.ListQuotationLinesRow) quotationLineView {
	return quotationLineView{
		ID: row.ID, RfqLineID: row.RfqLineID, RfqLineNo: row.RfqLineNo,
		Description: row.RfqLineDescription, UnitCode: nullStr(row.UnitCode),
		Quantity: row.Quantity, UnitPrice: row.UnitPrice, VatRate: row.VatRate,
		LineTotal: row.LineTotal, BrandOrSpec: nullStr(row.BrandOrSpec),
		LeadTimeDays: nullInt32(row.LeadTimeDays), IsSelected: row.IsSelected,
	}
}

// --- loading ---------------------------------------------------------------------

func (h *ProjectsHandler) resolveRfq(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.Rfq, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.Rfq{}, false
	}
	rfq, err := h.q.GetRfqByPublicID(ctx, db.GetRfqByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "rfq")
			return db.Rfq{}, false
		}
		slog.ErrorContext(ctx, "resolve rfq: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.Rfq{}, false
	}
	if rfq.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(rfq.ProjectID.Int64)) {
		return db.Rfq{}, false
	}
	return rfq, true
}

func (h *ProjectsHandler) resolveQuotation(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.Quotation, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.Quotation{}, false
	}
	quotation, err := h.q.GetQuotationByPublicID(ctx, db.GetQuotationByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "quotation")
			return db.Quotation{}, false
		}
		slog.ErrorContext(ctx, "resolve quotation: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.Quotation{}, false
	}
	return quotation, true
}

// rfqDetail assembles the document with its lines and invitations. Quotations
// ride along only on the single-document read, where the buyer is deciding.
func (h *ProjectsHandler) rfqDetail(ctx context.Context, w http.ResponseWriter,
	scope Scope, rfq db.Rfq, withQuotations bool) (rfqView, bool) {
	row, err := h.q.GetRfqDetail(ctx, db.GetRfqDetailParams{
		CompanyID: scope.CompanyID, ID: rfq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "rfq detail: query failed", "error", err)
		httpx.WriteInternalError(w)
		return rfqView{}, false
	}
	lineRows, err := h.q.ListRfqLines(ctx, db.ListRfqLinesParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "rfq detail: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return rfqView{}, false
	}
	supplierRows, err := h.q.ListRfqSuppliers(ctx, db.ListRfqSuppliersParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "rfq detail: suppliers failed", "error", err)
		httpx.WriteInternalError(w)
		return rfqView{}, false
	}

	view := rfqView{
		PublicID: publicID(row.PublicID), RfqNumber: row.RfqNumber,
		RequisitionID: nullInt(row.RequisitionID), RequisitionNumber: nullStr(row.RequisitionNumber),
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName),
		Title:       row.Title, Status: row.Status,
		IssueDate: nullDate(row.IssueDate), ClosingDate: nullDate(row.ClosingDate),
		RequiredDate: nullDate(row.RequiredDate), DeliverySiteID: nullInt(row.DeliverySiteID),
		Terms: nullStr(row.Terms), AwardNote: nullStr(row.AwardNote),
		SoleReason: nullStr(row.SoleReason), CreatedByName: row.CreatedByName,
		SupplierCount: int64(len(supplierRows)),
		Lines:         make([]rfqLineView, 0, len(lineRows)),
		Suppliers:     make([]rfqSupplierView, 0, len(supplierRows)),
		CreatedAt:     row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
	for _, l := range lineRows {
		view.Lines = append(view.Lines, rfqLineToView(l))
	}
	for _, s := range supplierRows {
		view.Suppliers = append(view.Suppliers, rfqSupplierToView(s))
	}

	if withQuotations {
		quotations, err := h.q.ListQuotationsForRfq(ctx, db.ListQuotationsForRfqParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID,
		})
		if err != nil {
			slog.ErrorContext(ctx, "rfq detail: quotations failed", "error", err)
			httpx.WriteInternalError(w)
			return rfqView{}, false
		}
		view.QuotationCount = int64(len(quotations))
		view.Quotations = make([]quotationView, 0, len(quotations))
		for _, qt := range quotations {
			lines, err := h.q.ListQuotationLines(ctx, db.ListQuotationLinesParams{
				CompanyID: scope.CompanyID, QuotationID: qt.ID,
			})
			if err != nil {
				slog.ErrorContext(ctx, "rfq detail: quotation lines failed", "error", err)
				httpx.WriteInternalError(w)
				return rfqView{}, false
			}
			qView := quotationView{
				PublicID: publicID(qt.PublicID), QuotationNumber: qt.QuotationNumber,
				RfqPublicID: publicID(rfq.PublicID),
				SupplierID:  qt.SupplierID, SupplierName: qt.SupplierName, SupplierCode: qt.SupplierCode,
				QuoteDate: qt.QuoteDate.Format("2006-01-02"), ValidUntil: nullDate(qt.ValidUntil),
				Currency: qt.Currency, ExchangeRate: qt.ExchangeRate,
				DeliveryDays: nullInt32(qt.DeliveryDays), PaymentTermsDays: nullInt32(qt.PaymentTermsDays),
				Subtotal: qt.Subtotal, VatAmount: qt.VatAmount, Total: qt.Total,
				EvaluationScore: nullStr(qt.EvaluationScore), Status: qt.Status,
				RejectionReason: nullStr(qt.RejectionReason), CreatedByName: qt.CreatedByName,
				Lines: make([]quotationLineView, 0, len(lines)),
			}
			for _, l := range lines {
				qView.Lines = append(qView.Lines, quotationLineToView(l))
			}
			view.Quotations = append(view.Quotations, qView)
		}
	}
	return view, true
}

// --- endpoints ---------------------------------------------------------------------

type rfqLineInput struct {
	RequisitionLineID   *uint64 `json:"requisition_line_id"`
	CatalogItemID       *uint64 `json:"catalog_item_id"`
	CatalogItemPublicID *string `json:"catalog_item_public_id"`
	Description         string  `json:"description"`
	Specification       *string `json:"specification"`
	Unit                string  `json:"unit"`
	Quantity            string  `json:"quantity"`
}

type rfqSupplierInput struct {
	SupplierPublicID string  `json:"supplier_public_id"`
	SentVia          *string `json:"sent_via"`
}

type rfqRequest struct {
	Title                string             `json:"title"`
	RequisitionPublicID  *string            `json:"requisition_public_id"`
	ProjectPublicID      *string            `json:"project_public_id"`
	ClosingDate          *string            `json:"closing_date"`
	RequiredDate         *string            `json:"required_date"`
	DeliverySitePublicID *string            `json:"delivery_site_public_id"`
	Terms                *string            `json:"terms"`
	Lines                []rfqLineInput     `json:"lines"`
	Suppliers            []rfqSupplierInput `json:"suppliers"`
}

// CreateRfq POST /v1/rfqs
//
// With a requisition the enquiry starts as a copy of its open lines, which is
// the normal path; without one the buyer types the lines themselves.
func (h *ProjectsHandler) CreateRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req rfqRequest
	if !decodeBody(w, r, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		httpx.WriteBadRequest(w, "title is required")
		return
	}
	closingDate, err := parseDateField("closing_date", stringValue(req.ClosingDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	requiredDate, err := parseDateField("required_date", stringValue(req.RequiredDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	var requisitionID, projectID sql.NullInt64
	var siteID sql.NullInt64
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
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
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
		if pr.Status != "approved" && pr.Status != "partially_ordered" {
			httpx.WriteError(w, http.StatusConflict, "only an approved requisition can be quoted")
			return
		}
		if pr.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(pr.ProjectID.Int64)) {
			return
		}
		requisitionID = sql.NullInt64{Int64: int64(pr.ID), Valid: true}
		projectID = pr.ProjectID
		if pr.SiteID.Valid {
			if siteID.Valid && siteID.Int64 != pr.SiteID.Int64 {
				httpx.WriteBadRequest(w, "delivery site does not match the requisition")
				return
			}
			siteID = pr.SiteID
		}
	}
	if raw := stringValue(req.ProjectPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		project, ok := h.loadProject(ctx, w, scope, idBytes)
		if !ok {
			return
		}
		if projectID.Valid && projectID.Int64 != int64(project.ID) {
			httpx.WriteBadRequest(w, "project does not match the requisition")
			return
		}
		projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	if siteID.Valid {
		site, err := h.q.GetProjectSite(ctx, db.GetProjectSiteParams{
			CompanyID: scope.CompanyID, ID: uint64(siteID.Int64),
		})
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}
		if projectID.Valid && uint64(projectID.Int64) != site.ProjectID {
			httpx.WriteBadRequest(w, "delivery site does not match the project")
			return
		}
		if !projectID.Valid {
			if !h.canSeeProject(ctx, w, scope, site.ProjectID) {
				return
			}
			projectID = sql.NullInt64{Int64: int64(site.ProjectID), Valid: true}
		}
	}

	var newID uint64
	var lineCount int
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		lines := req.Lines
		if requisitionID.Valid && len(lines) == 0 {
			// Copy the requisition: every line that still has quantity to buy.
			openLines, err := q.ListPurchaseRequisitionLines(ctx, db.ListPurchaseRequisitionLinesParams{
				CompanyID: scope.CompanyID, RequisitionID: uint64(requisitionID.Int64),
			})
			if err != nil {
				return err
			}
			for _, l := range openLines {
				if l.Status != "open" {
					continue
				}
				remaining := decVal(l.Quantity).Sub(decVal(l.QtyOrdered))
				if !remaining.IsPositive() {
					continue
				}
				line := rfqLineInput{
					Description: l.Description, Unit: nullStrText(l.UnitCode),
					Quantity: remaining.String(),
				}
				id := l.ID
				line.RequisitionLineID = &id
				if l.CatalogItemID.Valid {
					catalogID := uint64(l.CatalogItemID.Int64)
					line.CatalogItemID = &catalogID
				}
				lines = append(lines, line)
			}
			if len(lines) == 0 {
				return errf("the requisition has no lines left to quote")
			}
		}
		parsed, err := h.parseRfqLines(ctx, q, scope.CompanyID, projectID, lines)
		if err != nil {
			return err
		}

		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesRFQ, "")
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreateRfq(ctx, db.CreateRfqParams{
			PublicID: pub, CompanyID: scope.CompanyID, RfqNumber: number,
			RequisitionID: requisitionID, ProjectID: projectID, Title: title,
			ClosingDate: closingDate, DeliverySiteID: siteID, RequiredDate: requiredDate,
			Terms: nullIfBlank(stringValue(req.Terms)), CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		rfqID, err := insertID(res)
		if err != nil {
			return err
		}
		for i, l := range parsed {
			if _, err := q.InsertRfqLine(ctx, db.InsertRfqLineParams{
				CompanyID: scope.CompanyID, RfqID: rfqID, LineNo: int32(i + 1),
				RequisitionLineID: l.RequisitionLineID, CatalogItemID: l.CatalogItemID,
				Description: l.Description, Specification: l.Specification,
				UnitID: l.UnitID, Quantity: qtyStr(l.Quantity),
			}); err != nil {
				return err
			}
		}
		lineCount = len(parsed)

		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		for _, s := range req.Suppliers {
			supplierID, err := h.inviteRfqSupplier(ctx, q, scope, rfqID, s, settings)
			if err != nil {
				return err
			}
			_ = supplierID
		}
		newID = rfqID
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "create rfq: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	stored, err := h.q.GetRfq(ctx, db.GetRfqParams{CompanyID: scope.CompanyID, ID: newID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqCreate, EntityRfq, publicID(stored.PublicID),
		map[string]interface{}{"lines": lineCount, "suppliers": len(req.Suppliers)})
	view, ok := h.rfqDetail(ctx, w, scope, stored, false)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

type rfqParsedLine struct {
	RequisitionLineID sql.NullInt64
	CatalogItemID     sql.NullInt64
	Description       string
	Specification     sql.NullString
	UnitID            uint64
	Quantity          decimal.Decimal
}

func (h *ProjectsHandler) parseRfqLines(ctx context.Context, q *db.Queries, companyID uint64,
	projectID sql.NullInt64, inputs []rfqLineInput) ([]rfqParsedLine, error) {
	if len(inputs) == 0 {
		return nil, errf("an enquiry needs at least one line")
	}
	parsed := make([]rfqParsedLine, 0, len(inputs))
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
			Code: code, CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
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
		line := rfqParsedLine{
			Description: desc, UnitID: unit.ID, Quantity: qty,
			Specification: nullIfBlank(stringValue(in.Specification)),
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
			if projectID.Valid {
				pr, err := q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
					CompanyID: companyID, ID: rl.RequisitionID,
				})
				if err != nil {
					return nil, err
				}
				if pr.ProjectID.Valid && pr.ProjectID.Int64 != projectID.Int64 {
					return nil, errf("line %d: requisition line belongs to another project", i+1)
				}
			}
			line.RequisitionLineID = sql.NullInt64{Int64: int64(rl.ID), Valid: true}
			line.CatalogItemID = rl.CatalogItemID
		}
		if in.CatalogItemID != nil {
			if _, err := q.GetCatalogItem(ctx, db.GetCatalogItemParams{
				CompanyID: companyID, ID: *in.CatalogItemID,
			}); errors.Is(err, sql.ErrNoRows) {
				return nil, errf("line %d: unknown catalog item", i+1)
			} else if err != nil {
				return nil, err
			}
			line.CatalogItemID = sql.NullInt64{Int64: int64(*in.CatalogItemID), Valid: true}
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

// inviteRfqSupplier adds one invitation, refusing suppliers the company policy
// does not allow to be bought from (doc 7.3 rule "block unapproved suppliers").
func (h *ProjectsHandler) inviteRfqSupplier(ctx context.Context, q *db.Queries, scope Scope,
	rfqID uint64, in rfqSupplierInput, settings db.ProcurementSetting) (uint64, error) {
	idBytes, ok := parsePublicIDValue(strings.TrimSpace(in.SupplierPublicID))
	if !ok {
		return 0, errf("invalid supplier id")
	}
	supplier, err := q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errf("unknown supplier")
	}
	if err != nil {
		return 0, err
	}
	if settings.BlockUnapprovedSuppliers && supplier.Status != "approved" {
		return 0, errf("%s is not an approved supplier", supplier.Name)
	}
	via := sql.NullString{}
	if raw := stringValue(in.SentVia); raw != "" {
		via = sql.NullString{String: strings.ToLower(strings.TrimSpace(raw)), Valid: true}
		if !rfqSendVia[via.String] {
			return 0, errf("sent_via must be email, print or hand")
		}
	}
	res, err := q.AddRfqSupplier(ctx, db.AddRfqSupplierParams{
		CompanyID: scope.CompanyID, RfqID: rfqID, SupplierID: supplier.ID, SentVia: via,
	})
	if err != nil {
		if isDuplicateKey(err) {
			return 0, errf("%s is already invited", supplier.Name)
		}
		return 0, err
	}
	id, err := insertID(res)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// ListRfqs GET /v1/rfqs
func (h *ProjectsHandler) ListRfqs(w http.ResponseWriter, r *http.Request) {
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
	filters := db.ListRfqsParams{
		CompanyID: scope.CompanyID, ViewAll: viewAll, MemberUserID: sql.NullInt64{Int64: int64(userID), Valid: true},
		Status: nullIfBlank(strings.TrimSpace(r.URL.Query().Get("status"))),
		Limit:  int32(page.Limit), Offset: int32(page.Offset),
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("requisition_public_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "invalid requisition id")
			return
		}
		rfq, err := h.q.GetRfqByPublicID(ctx, db.GetRfqByPublicIDParams{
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
		filters.RequisitionID = sql.NullInt64{Int64: int64(rfq.RequisitionID.Int64), Valid: rfq.RequisitionID.Valid}
	}
	rows, err := h.q.ListRfqs(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list rfqs: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountRfqs(ctx, db.CountRfqsParams{
		CompanyID: filters.CompanyID, Status: filters.Status,
		RequisitionID: filters.RequisitionID, ViewAll: filters.ViewAll,
		MemberUserID: filters.MemberUserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count rfqs: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	items := make([]rfqView, 0, len(rows))
	for _, row := range rows {
		items = append(items, rfqView{
			PublicID: publicID(row.PublicID), RfqNumber: row.RfqNumber,
			RequisitionID: nullInt(row.RequisitionID), RequisitionNumber: nullStr(row.RequisitionNumber),
			ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
			ProjectName: nullStr(row.ProjectName),
			Title:       row.Title, Status: row.Status,
			IssueDate: nullDate(row.IssueDate), ClosingDate: nullDate(row.ClosingDate),
			RequiredDate: nullDate(row.RequiredDate), DeliverySiteID: nullInt(row.DeliverySiteID),
			Terms: nullStr(row.Terms), AwardNote: nullStr(row.AwardNote),
			SoleReason:    nullStr(row.SoleReason),
			SupplierCount: row.SupplierCount, QuotationCount: row.QuotationCount,
			CreatedAt: row.CreatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"rfqs": items}, httpx.NewPagination(page.Limit, page.Offset, toInt64(total)))
}

// GetRfq GET /v1/rfqs/{public_id}
func (h *ProjectsHandler) GetRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.rfqDetail(ctx, w, scope, rfq, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// UpdateRfq PATCH /v1/rfqs/{public_id}
// Draft only. Lines may be replaced wholesale while nobody has priced them.
func (h *ProjectsHandler) UpdateRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if rfq.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft enquiry can be edited")
		return
	}
	var req rfqRequest
	if !decodeBody(w, r, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = rfq.Title
	}
	closingDate, err := parseDateField("closing_date", stringValue(req.ClosingDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !closingDate.Valid {
		closingDate = rfq.ClosingDate
	}
	requiredDate, err := parseDateField("required_date", stringValue(req.RequiredDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !requiredDate.Valid {
		requiredDate = rfq.RequiredDate
	}
	siteID := rfq.DeliverySiteID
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
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpdateRfqDraft(ctx, db.UpdateRfqDraftParams{
			Title: title, ClosingDate: closingDate, DeliverySiteID: siteID,
			RequiredDate: requiredDate, Terms: nullIfBlank(stringValue(req.Terms)),
			CompanyID: scope.CompanyID, ID: rfq.ID,
		}); err != nil {
			return err
		}
		if req.Lines != nil {
			hasQuotes, err := q.ListQuotationLinesForRfq(ctx, db.ListQuotationLinesForRfqParams{
				CompanyID: scope.CompanyID, RfqID: rfq.ID,
			})
			if err != nil {
				return err
			}
			if len(hasQuotes) > 0 {
				return errf("lines cannot be replaced once a quotation has been recorded")
			}
			if err := q.DeleteRfqLines(ctx, db.DeleteRfqLinesParams{
				CompanyID: scope.CompanyID, RfqID: rfq.ID,
			}); err != nil {
				return err
			}
			parsed, err := h.parseRfqLines(ctx, q, scope.CompanyID, rfq.ProjectID, req.Lines)
			if err != nil {
				return err
			}
			for i, l := range parsed {
				if _, err := q.InsertRfqLine(ctx, db.InsertRfqLineParams{
					CompanyID: scope.CompanyID, RfqID: rfq.ID, LineNo: int32(i + 1),
					RequisitionLineID: l.RequisitionLineID, CatalogItemID: l.CatalogItemID,
					Description: l.Description, Specification: l.Specification,
					UnitID: l.UnitID, Quantity: qtyStr(l.Quantity),
				}); err != nil {
					return err
				}
			}
		}
		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		for _, s := range req.Suppliers {
			if _, err := h.inviteRfqSupplier(ctx, q, scope, rfq.ID, s, settings); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "update rfq: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqCreate, EntityRfq, publicID(rfq.PublicID),
		map[string]interface{}{"action": "update"})
	view, ok := h.rfqDetail(ctx, w, scope, rfq, false)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// AddRfqSupplier POST /v1/rfqs/{public_id}/suppliers
func (h *ProjectsHandler) AddRfqSupplier(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if rfq.Status != "draft" && rfq.Status != "issued" {
		httpx.WriteError(w, http.StatusConflict, "invitations only travel on a draft or issued enquiry")
		return
	}
	var in rfqSupplierInput
	if !decodeBody(w, r, &in) {
		return
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		_, err := h.inviteRfqSupplier(ctx, q, scope, rfq.ID, in, settings)
		return err
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "rfq invite: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqCreate, EntityRfq, publicID(rfq.PublicID),
		map[string]interface{}{"action": "invite", "supplier": strings.TrimSpace(in.SupplierPublicID)})
	view, ok := h.rfqDetail(ctx, w, scope, rfq, false)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// RecordSupplierResponse POST /v1/rfqs/{public_id}/suppliers/{supplier_public_id}/response
// The phone call or email that says "we will quote" or "not this time".
func (h *ProjectsHandler) RecordSupplierResponse(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	supplierBytes, ok := parsePublicID(w, r.PathValue("supplier_public_id"))
	if !ok {
		return
	}
	supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: supplierBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "supplier")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	var body struct {
		Status string `json:"status"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	status := strings.TrimSpace(body.Status)
	if status != "responded" && status != "declined" {
		httpx.WriteBadRequest(w, "status must be responded or declined")
		return
	}
	if _, err := h.q.GetRfqSupplier(ctx, db.GetRfqSupplierParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID, SupplierID: supplier.ID,
	}); errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "invitation")
		return
	} else if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if status == "responded" {
		err = h.q.MarkRfqSupplierResponded(ctx, db.MarkRfqSupplierRespondedParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID, SupplierID: supplier.ID,
		})
	} else {
		err = h.q.MarkRfqSupplierDeclined(ctx, db.MarkRfqSupplierDeclinedParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID, SupplierID: supplier.ID,
		})
	}
	if err != nil {
		slog.ErrorContext(ctx, "rfq supplier response: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqCreate, EntityRfq, publicID(rfq.PublicID),
		map[string]interface{}{"action": "supplier_response", "supplier": supplier.Name, "status": status})
	view, ok := h.rfqDetail(ctx, w, scope, rfq, false)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// IssueRfq POST /v1/rfqs/{public_id}/issue
func (h *ProjectsHandler) IssueRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		lines, err := q.ListRfqLines(ctx, db.ListRfqLinesParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID,
		})
		if err != nil {
			return err
		}
		if len(lines) == 0 {
			return errf("an enquiry needs lines before it can be issued")
		}
		suppliers, err := q.ListRfqSuppliers(ctx, db.ListRfqSuppliersParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID,
		})
		if err != nil {
			return err
		}
		if len(suppliers) == 0 {
			return errf("invite at least one supplier before issuing")
		}
		return q.IssueRfq(ctx, db.IssueRfqParams{
			IssueDate: sql.NullTime{Time: tenantNow(), Valid: true},
			CompanyID: scope.CompanyID, ID: rfq.ID,
		})
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "issue rfq: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqIssue, EntityRfq, publicID(rfq.PublicID), nil)
	stored, err := h.q.GetRfq(ctx, db.GetRfqParams{CompanyID: scope.CompanyID, ID: rfq.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.rfqDetail(ctx, w, scope, stored, false)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// CancelRfq POST /v1/rfqs/{public_id}/cancel
func (h *ProjectsHandler) CancelRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if rfq.Status == "awarded" {
		httpx.WriteError(w, http.StatusConflict, "an awarded enquiry cannot be cancelled")
		return
	}
	if rfq.Status == "cancelled" {
		httpx.WriteError(w, http.StatusConflict, "the enquiry is already cancelled")
		return
	}
	err := h.q.SetRfqStatus(ctx, db.SetRfqStatusParams{
		Status: "cancelled", ExpectStatus: rfq.Status, CompanyID: scope.CompanyID, ID: rfq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "cancel rfq: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqCreate, EntityRfq, publicID(rfq.PublicID),
		map[string]interface{}{"action": "cancel"})
	w.WriteHeader(http.StatusNoContent)
}

// DeleteRfq DELETE /v1/rfqs/{public_id}
//
// Hard-deletes a draft or cancelled enquiry that has no quotations yet.
// Issued/closed/awarded enquiries must be cancelled first, and any RFQ with
// recorded quotations is kept so procurement history survives.
func (h *ProjectsHandler) DeleteRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if rfq.Status != "draft" && rfq.Status != "cancelled" {
		httpx.WriteError(w, http.StatusConflict, "only draft or cancelled enquiries can be deleted")
		return
	}
	count, err := h.q.CountRfqQuotations(ctx, db.CountRfqQuotationsParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete rfq: quotation count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if count > 0 {
		httpx.WriteError(w, http.StatusConflict, "this enquiry has recorded quotations and cannot be deleted")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.DeleteRfqSuppliers(ctx, db.DeleteRfqSuppliersParams{CompanyID: scope.CompanyID, RfqID: rfq.ID}); err != nil {
			return err
		}
		if err := q.DeleteRfqLines(ctx, db.DeleteRfqLinesParams{CompanyID: scope.CompanyID, RfqID: rfq.ID}); err != nil {
			return err
		}
		return q.DeleteRfq(ctx, db.DeleteRfqParams{CompanyID: scope.CompanyID, ID: rfq.ID})
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete rfq: failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqCreate, EntityRfq, publicID(rfq.PublicID),
		map[string]interface{}{"action": "delete"})
	w.WriteHeader(http.StatusNoContent)
}

type quotationLineInput struct {
	RfqLineID    uint64  `json:"rfq_line_id"`
	Quantity     *string `json:"quantity"`
	UnitPrice    string  `json:"unit_price"`
	VatRate      *string `json:"vat_rate"`
	BrandOrSpec  *string `json:"brand_or_spec"`
	LeadTimeDays *int32  `json:"lead_time_days"`
}

type quotationRequest struct {
	SupplierPublicID string               `json:"supplier_public_id"`
	QuotationNumber  *string              `json:"quotation_number"`
	QuoteDate        *string              `json:"quote_date"`
	ValidUntil       *string              `json:"valid_until"`
	Currency         *string              `json:"currency"`
	ExchangeRate     *string              `json:"exchange_rate"`
	DeliveryDays     *int32               `json:"delivery_days"`
	PaymentTermsDays *int32               `json:"payment_terms_days"`
	DocumentPublicID *string              `json:"document_public_id"`
	Lines            []quotationLineInput `json:"lines"`
}

type parsedQuotationLine struct {
	RfqLineID    uint64
	RfqLine      db.RfqLine
	Quantity     decimal.Decimal
	UnitPrice    decimal.Decimal
	VatRate      decimal.Decimal
	Money        lineMoney
	BrandOrSpec  sql.NullString
	LeadTimeDays sql.NullInt32
}

// RecordQuotation POST /v1/rfqs/{public_id}/quotations
//
// The supplier's paper becomes data. Prices are re-multiplied server-side, the
// invitation flips to responded, and every priced catalog item feeds the price
// history so the next requisition quotes off what this supplier just said.
func (h *ProjectsHandler) RecordQuotation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if rfq.Status != "issued" && rfq.Status != "closed" {
		httpx.WriteError(w, http.StatusConflict, "quotations are only received against an issued enquiry")
		return
	}
	var req quotationRequest
	if !decodeBody(w, r, &req) {
		return
	}
	supplierBytes, ok := parsePublicID(w, strings.TrimSpace(req.SupplierPublicID))
	if !ok {
		return
	}
	supplier, ok := h.loadSupplier(ctx, w, scope.CompanyID, supplierBytes)
	if !ok {
		return
	}
	quoteDate, err := parseDateField("quote_date", stringValue(req.QuoteDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !quoteDate.Valid {
		quoteDate = sql.NullTime{Time: tenantToday(), Valid: true}
	}
	validUntil, err := parseDateField("valid_until", stringValue(req.ValidUntil))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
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
	documentID := sql.NullInt64{}
	if raw := stringValue(req.DocumentPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		doc, err := h.q.GetDocument(ctx, db.GetDocumentParams{
			CompanyID: scope.CompanyID, PublicID: idBytes, UserID: scope.UserID,
			CanViewRestricted: 1,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "document")
				return
			}
			slog.ErrorContext(ctx, "record quotation: document lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		documentID = sql.NullInt64{Int64: int64(doc.ID), Valid: true}
	}

	var quotationID uint64
	var lineCount int
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		if settings.BlockUnapprovedSuppliers && supplier.Status != "approved" {
			return errf("%s is not an approved supplier", supplier.Name)
		}
		if _, err := q.GetRfqSupplier(ctx, db.GetRfqSupplierParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID, SupplierID: supplier.ID,
		}); errors.Is(err, sql.ErrNoRows) {
			return errf("%s was not invited to this enquiry", supplier.Name)
		} else if err != nil {
			return err
		}

		defaultVat := decVal(settings.DefaultVatRate)
		parsed, err := h.parseQuotationLines(ctx, q, scope.CompanyID, rfq.ID, defaultVat, req.Lines)
		if err != nil {
			return err
		}

		number := strings.TrimSpace(stringValue(req.QuotationNumber))
		if number == "" {
			number = supplier.SupplierCode + "-" + rfq.RfqNumber
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreateQuotation(ctx, db.CreateQuotationParams{
			PublicID: pub, CompanyID: scope.CompanyID, RfqID: rfq.ID, SupplierID: supplier.ID,
			QuotationNumber: number, QuoteDate: quoteDate.Time, ValidUntil: validUntil,
			Currency: currency, ExchangeRate: rateStr(exchangeRate),
			DeliveryDays:     nullInt32IfPresent(req.DeliveryDays),
			PaymentTermsDays: nullInt32IfPresent(req.PaymentTermsDays),
			DocumentID:       documentID, CreatedByUserID: scope.UserID,
		})
		if errors.Is(err, sql.ErrNoRows) {
			return errf("this supplier already quoted this enquiry with that number")
		}
		if err != nil {
			if isDuplicateKey(err) {
				return errf("quotation %s is already recorded for this supplier", number)
			}
			return err
		}
		quotationID, err = insertID(res)
		if err != nil {
			return err
		}

		var totals docTotals
		quoteDay := quoteDate.Time
		validTo := validUntil
		for _, l := range parsed {
			if _, err := q.InsertQuotationLine(ctx, db.InsertQuotationLineParams{
				CompanyID: scope.CompanyID, QuotationID: quotationID, RfqLineID: l.RfqLineID,
				UnitPrice: moneyStr(l.UnitPrice), Quantity: qtyStr(l.Quantity),
				VatRate: rateStr(l.VatRate), LineTotal: moneyStr(l.Money.Total),
				BrandOrSpec: l.BrandOrSpec, LeadTimeDays: l.LeadTimeDays,
			}); err != nil {
				return err
			}
			totals.add(l.Money)
			if l.RfqLine.CatalogItemID.Valid {
				if _, err := q.InsertCatalogItemPrice(ctx, db.InsertCatalogItemPriceParams{
					CompanyID: scope.CompanyID, CatalogItemID: uint64(l.RfqLine.CatalogItemID.Int64),
					SupplierID: sql.NullInt64{Int64: int64(supplier.ID), Valid: true},
					UnitPrice:  moneyStr(l.UnitPrice), Currency: currency,
					ValidFrom: quoteDay, ValidTo: validTo,
					Source:      "quotation",
					SourceRefID: sql.NullInt64{Int64: int64(quotationID), Valid: true},
				}); err != nil {
					return err
				}
			}
		}
		if err := q.SetQuotationTotals(ctx, db.SetQuotationTotalsParams{
			Subtotal: moneyStr(totals.Subtotal), VatAmount: moneyStr(totals.VatAmount),
			Total: moneyStr(totals.Total), CompanyID: scope.CompanyID, ID: quotationID,
		}); err != nil {
			return err
		}
		if err := q.MarkRfqSupplierResponded(ctx, db.MarkRfqSupplierRespondedParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID, SupplierID: supplier.ID,
		}); err != nil {
			return err
		}
		lineCount = len(parsed)
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "record quotation: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionQuotationCreate, EntityQuotation, "",
		map[string]interface{}{"rfq": rfq.RfqNumber, "supplier": supplier.Name, "lines": lineCount})
	created, err := h.q.GetQuotation(ctx, db.GetQuotationParams{
		CompanyID: scope.CompanyID, ID: quotationID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.quotationView(ctx, w, scope, created, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

func (h *ProjectsHandler) parseQuotationLines(ctx context.Context, q *db.Queries,
	companyID, rfqID uint64, defaultVat decimal.Decimal,
	inputs []quotationLineInput) ([]parsedQuotationLine, error) {
	if len(inputs) == 0 {
		return nil, errf("a quotation needs at least one priced line")
	}
	seen := make(map[uint64]bool, len(inputs))
	parsed := make([]parsedQuotationLine, 0, len(inputs))
	for i, in := range inputs {
		if in.RfqLineID == 0 || seen[in.RfqLineID] {
			return nil, errf("line %d: an enquiry line can only be priced once", i+1)
		}
		line, err := q.GetRfqLine(ctx, db.GetRfqLineParams{CompanyID: companyID, ID: in.RfqLineID})
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errf("line %d: unknown enquiry line", i+1)
		}
		if err != nil {
			return nil, err
		}
		if line.RfqID != rfqID {
			return nil, errf("line %d: that line is not on this enquiry", i+1)
		}
		seen[in.RfqLineID] = true

		qty := decVal(line.Quantity)
		if raw := strings.TrimSpace(stringValue(in.Quantity)); raw != "" {
			v, err := parseDecimalField("quantity", raw)
			if err != nil {
				return nil, errf("line %d: %s", i+1, err.Error())
			}
			if !v.IsPositive() {
				return nil, errf("line %d: quantity must be a positive number", i+1)
			}
			qty = v
		}
		price, err := parseDecimalField("unit_price", in.UnitPrice)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		vatRate := defaultVat
		if raw := strings.TrimSpace(stringValue(in.VatRate)); raw != "" {
			v, err := parsePercent("vat_rate", raw)
			if err != nil {
				return nil, errf("line %d: %s", i+1, err.Error())
			}
			vatRate = v
		}
		parsed = append(parsed, parsedQuotationLine{
			RfqLineID: line.ID, RfqLine: line, Quantity: qty, UnitPrice: price, VatRate: vatRate,
			Money:        moneyForLine(qty, price, decimal.Zero, vatRate),
			BrandOrSpec:  nullIfBlank(stringValue(in.BrandOrSpec)),
			LeadTimeDays: nullInt32IfPresent(in.LeadTimeDays),
		})
	}
	return parsed, nil
}

func (h *ProjectsHandler) quotationView(ctx context.Context, w http.ResponseWriter,
	scope Scope, quotation db.Quotation, withLines bool) (quotationView, bool) {
	detail, err := h.q.GetQuotationDetail(ctx, db.GetQuotationDetailParams{
		CompanyID: scope.CompanyID, ID: quotation.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "quotation view: query failed", "error", err)
		httpx.WriteInternalError(w)
		return quotationView{}, false
	}
	rfq, err := h.q.GetRfq(ctx, db.GetRfqParams{CompanyID: scope.CompanyID, ID: quotation.RfqID})
	if err != nil {
		slog.ErrorContext(ctx, "quotation view: rfq failed", "error", err)
		httpx.WriteInternalError(w)
		return quotationView{}, false
	}
	if rfq.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(rfq.ProjectID.Int64)) {
		return quotationView{}, false
	}
	view := quotationView{
		PublicID: publicID(detail.PublicID), QuotationNumber: detail.QuotationNumber,
		RfqPublicID: publicID(rfq.PublicID),
		SupplierID:  detail.SupplierID, SupplierName: detail.SupplierName, SupplierCode: detail.SupplierCode,
		QuoteDate: detail.QuoteDate.Format("2006-01-02"), ValidUntil: nullDate(detail.ValidUntil),
		Currency: detail.Currency, ExchangeRate: detail.ExchangeRate,
		DeliveryDays: nullInt32(detail.DeliveryDays), PaymentTermsDays: nullInt32(detail.PaymentTermsDays),
		Subtotal: detail.Subtotal, VatAmount: detail.VatAmount, Total: detail.Total,
		EvaluationScore: nullStr(detail.EvaluationScore), Status: detail.Status,
		RejectionReason: nullStr(detail.RejectionReason),
	}
	if withLines {
		rows, err := h.q.ListQuotationLines(ctx, db.ListQuotationLinesParams{
			CompanyID: scope.CompanyID, QuotationID: quotation.ID,
		})
		if err != nil {
			slog.ErrorContext(ctx, "quotation view: lines failed", "error", err)
			httpx.WriteInternalError(w)
			return quotationView{}, false
		}
		view.Lines = make([]quotationLineView, 0, len(rows))
		for _, l := range rows {
			view.Lines = append(view.Lines, quotationLineToView(l))
		}
	}
	return view, true
}

// GetQuotation GET /v1/quotations/{public_id}
func (h *ProjectsHandler) GetQuotation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	quotation, ok := h.resolveQuotation(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.quotationView(ctx, w, scope, quotation, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// ScoreQuotation PATCH /v1/quotations/{public_id}/status
// The non-price evaluation the buyer records before awarding (doc 7.3).
func (h *ProjectsHandler) ScoreQuotation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	quotation, ok := h.resolveQuotation(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	var body struct {
		Status          *string `json:"status"`
		EvaluationScore *string `json:"evaluation_score"`
		RejectionReason *string `json:"rejection_reason"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	status := quotation.Status
	if body.Status != nil {
		status = strings.TrimSpace(*body.Status)
		switch status {
		case "received", "shortlisted", "selected", "rejected":
		default:
			httpx.WriteBadRequest(w, "status must be received, shortlisted, selected or rejected")
			return
		}
		if quotation.Status == "selected" && status != "selected" {
			httpx.WriteError(w, http.StatusConflict, "an awarded quotation keeps its status")
			return
		}
	}
	score := quotation.EvaluationScore
	if body.EvaluationScore != nil {
		raw := strings.TrimSpace(*body.EvaluationScore)
		if raw == "" {
			score = sql.NullString{}
		} else {
			if _, err := parseDecimalField("evaluation_score", raw); err != nil {
				httpx.WriteBadRequest(w, err.Error())
				return
			}
			score = sql.NullString{String: raw, Valid: true}
		}
	}
	reason := quotation.RejectionReason
	if body.RejectionReason != nil {
		reason = nullIfBlank(strings.TrimSpace(*body.RejectionReason))
	}
	if err := h.q.SetQuotationStatus(ctx, db.SetQuotationStatusParams{
		Status: status, RejectionReason: reason, EvaluationScore: score,
		CompanyID: scope.CompanyID, ID: quotation.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "score quotation: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionQuotationCreate, EntityQuotation, publicID(quotation.PublicID),
		map[string]interface{}{"status": status})
	updated, err := h.q.GetQuotation(ctx, db.GetQuotationParams{
		CompanyID: scope.CompanyID, ID: quotation.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.quotationView(ctx, w, scope, updated, false)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// DeleteQuotation DELETE /v1/quotations/{public_id}
// Only a quotation nobody has decided about can be removed: the paper trail of
// an awarded enquiry has to survive.
func (h *ProjectsHandler) DeleteQuotation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	quotation, ok := h.resolveQuotation(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if quotation.Status != "received" {
		httpx.WriteError(w, http.StatusConflict, "only a received quotation can be deleted")
		return
	}
	if err := h.q.DeleteQuotation(ctx, db.DeleteQuotationParams{
		CompanyID: scope.CompanyID, ID: quotation.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "delete quotation: failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionQuotationCreate, EntityQuotation, publicID(quotation.PublicID),
		map[string]interface{}{"action": "delete"})
	w.WriteHeader(http.StatusNoContent)
}

// comparisonCell is one supplier's answer to one line of the enquiry.
type comparisonCell struct {
	QuotationID     uint64 `json:"quotation_line_id"`
	QuotationPublic string `json:"quotation_public_id"`
	SupplierName    string `json:"supplier_name"`
	Quantity        string `json:"quantity"`
	UnitPrice       string `json:"unit_price"`
	LineTotal       string `json:"line_total"`
	LeadTimeDays    any    `json:"lead_time_days"`
	BrandOrSpec     any    `json:"brand_or_spec"`
	IsLowest        bool   `json:"is_lowest"`
	IsSelected      bool   `json:"is_selected"`
}

type comparisonRow struct {
	RfqLineID   uint64           `json:"rfq_line_id"`
	LineNo      int32            `json:"line_no"`
	Description string           `json:"description"`
	UnitCode    any              `json:"unit_code"`
	Quantity    string           `json:"quantity"`
	Cells       []comparisonCell `json:"cells"`
	LowestTotal any              `json:"lowest_total"`
}

// ComparisonRfq GET /v1/rfqs/{public_id}/comparison
//
// The matrix the award is decided on: every priced line of every quotation,
// lowest per line flagged, cheapest overall supplier first.
func (h *ProjectsHandler) ComparisonRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	lineRows, err := h.q.ListRfqLines(ctx, db.ListRfqLinesParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	quotations, err := h.q.ListQuotationsForRfq(ctx, db.ListQuotationsForRfqParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	quoteLines, err := h.q.ListQuotationLinesForRfq(ctx, db.ListQuotationLinesForRfqParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	byQuotation := make(map[uint64]db.ListQuotationsForRfqRow, len(quotations))
	for _, qt := range quotations {
		byQuotation[qt.ID] = qt
	}
	// Lowest unit price per enquiry line, computed before cells are built so
	// the flag is a fact about the market, not about display order.
	lowest := make(map[uint64]decimal.Decimal, len(lineRows))
	for _, ql := range quoteLines {
		price := decVal(ql.UnitPrice)
		current, seen := lowest[ql.RfqLineID]
		if !seen || price.LessThan(current) {
			lowest[ql.RfqLineID] = price
		}
	}

	rows := make([]comparisonRow, 0, len(lineRows))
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
	for _, l := range lineRows {
		cells := cellsByLine[l.ID]
		if cells == nil {
			cells = []comparisonCell{}
		}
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
		rows = append(rows, row)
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

	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"rfq":             publicID(rfq.PublicID),
		"rfq_number":      rfq.RfqNumber,
		"status":          rfq.Status,
		"quotation_count": len(quotations),
		"lines":           rows,
		"totals":          totals,
	})
}

type rfqAwardLineInput struct {
	QuotationLineID uint64  `json:"quotation_line_id"`
	Quantity        *string `json:"quantity"`
}

type rfqAwardRequest struct {
	Lines        []rfqAwardLineInput `json:"lines"`
	AwardNote    *string             `json:"award_note"`
	SoleReason   *string             `json:"sole_reason"`
	VatInclusive bool                `json:"vat_inclusive"`
}

// AwardRfq POST /v1/rfqs/{public_id}/award
//
// The decision. One draft purchase order is cut per supplier whose lines were
// chosen; the enquiry keeps the justification the policy demanded (minimum
// quotations, beaten-price explanation, expired-offer explanation) so the audit
// trail shows why, not just what.
func (h *ProjectsHandler) AwardRfq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if rfq.Status != "issued" && rfq.Status != "closed" {
		httpx.WriteError(w, http.StatusConflict, "only an issued or closed enquiry can be awarded")
		return
	}
	var req rfqAwardRequest
	if !decodeBody(w, r, &req) {
		return
	}
	awardNote := strings.TrimSpace(stringValue(req.AwardNote))
	soleReason := strings.TrimSpace(stringValue(req.SoleReason))

	poNumbers := make([]string, 0, 4)
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if len(req.Lines) == 0 {
			return errf("select the lines to award")
		}
		rfqLines, err := q.ListRfqLines(ctx, db.ListRfqLinesParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID,
		})
		if err != nil {
			return err
		}
		lineByID := make(map[uint64]db.ListRfqLinesRow, len(rfqLines))
		for _, l := range rfqLines {
			lineByID[l.ID] = l
		}
		quotations, err := q.ListQuotationsForRfq(ctx, db.ListQuotationsForRfqParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID,
		})
		if err != nil {
			return err
		}
		quoteByID := make(map[uint64]db.ListQuotationsForRfqRow, len(quotations))
		for _, qt := range quotations {
			quoteByID[qt.ID] = qt
		}
		quoteLines, err := q.ListQuotationLinesForRfq(ctx, db.ListQuotationLinesForRfqParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID,
		})
		if err != nil {
			return err
		}
		qLineByID := make(map[uint64]db.QuotationLine, len(quoteLines))
		lowest := make(map[uint64]decimal.Decimal, len(rfqLines))
		for _, ql := range quoteLines {
			qLineByID[ql.ID] = ql
			price := decVal(ql.UnitPrice)
			if current, seen := lowest[ql.RfqLineID]; !seen || price.LessThan(current) {
				lowest[ql.RfqLineID] = price
			}
		}

		type pick struct {
			quotation db.ListQuotationsForRfqRow
			line      db.QuotationLine
			rfqLine   db.ListRfqLinesRow
			quantity  decimal.Decimal
			money     lineMoney
		}
		order := make([]uint64, 0, 4)
		ordered := make(map[uint64]bool, 4)
		groups := make(map[uint64][]pick)
		covered := make(map[uint64]bool, len(rfqLines))
		defaultVat := decVal(h.procurementSettings(ctx, q, scope.CompanyID).DefaultVatRate)
		var grand docTotals

		for i, in := range req.Lines {
			ql, found := qLineByID[in.QuotationLineID]
			if !found {
				return errf("line %d: that quotation line is not on this enquiry", i+1)
			}
			qt, found := quoteByID[ql.QuotationID]
			if !found {
				return errf("line %d: unknown quotation", i+1)
			}
			rl, found := lineByID[ql.RfqLineID]
			if !found {
				return errf("line %d: unknown enquiry line", i+1)
			}
			if covered[ql.RfqLineID] {
				return errf("line %d: enquiry line %d is already awarded", i+1, rl.LineNo)
			}
			covered[ql.RfqLineID] = true

			qty := decVal(ql.Quantity)
			if raw := strings.TrimSpace(stringValue(in.Quantity)); raw != "" {
				v, err := parseDecimalField("quantity", raw)
				if err != nil {
					return errf("line %d: %s", i+1, err.Error())
				}
				if !v.IsPositive() {
					return errf("line %d: quantity must be a positive number", i+1)
				}
				qty = v
			}
			vatRate := decNullVal(sql.NullString{String: ql.VatRate, Valid: true})
			if vatRate.IsZero() {
				vatRate = defaultVat
			}
			money := moneyForLine(qty, decVal(ql.UnitPrice), decimal.Zero, vatRate)
			groups[ql.QuotationID] = append(groups[ql.QuotationID], pick{
				quotation: qt, line: ql, rfqLine: rl, quantity: qty, money: money,
			})
			if !ordered[ql.QuotationID] {
				ordered[ql.QuotationID] = true
				order = append(order, ql.QuotationID)
			}
			grand.add(money)
		}
		// Partial award is allowed: lines nobody picked stay unprocured on this
		// enquiry and the requisition can source them through another RFQ.

		// Policy: how many answers were required, and whether a beaten price
		// needs a written reason (doc 7.7).
		amount := moneyStr(grand.Total)
		policy, err := h.policyForAmount(ctx, q, scope.CompanyID, amount)
		if err != nil {
			return err
		}
		responded, err := q.CountRespondedRfqSuppliers(ctx, db.CountRespondedRfqSuppliersParams{
			CompanyID: scope.CompanyID, RfqID: rfq.ID,
		})
		if err != nil {
			return err
		}
		if policy.found && policy.minQuotes > 0 && int32(toInt64(responded)) < policy.minQuotes {
			if soleReason == "" {
				return errf("the policy for %s requires %d quotations; %d were received, so a sole-source reason is required",
					amount, policy.minQuotes, toInt64(responded))
			}
		}
		notLowest := false
		expired := false
		for _, id := range order {
			qt := quoteByID[id]
			for _, p := range groups[id] {
				if best, seen := lowest[p.rfqLine.ID]; seen && decVal(p.line.UnitPrice).GreaterThan(best) {
					notLowest = true
				}
			}
			if qt.ValidUntil.Valid && qt.ValidUntil.Time.Before(tenantToday()) {
				expired = true
			}
		}
		if expired && awardNote == "" {
			return errf("an awarded quotation has expired; record the reason in award_note")
		}
		if policy.found && policy.justIfNotLowest && notLowest && awardNote == "" {
			return errf("the award is not the lowest price; the policy requires a justification in award_note")
		}

		projectNumber := ""
		var projectID sql.NullInt64 = rfq.ProjectID
		if rfq.ProjectID.Valid {
			project, err := q.GetProjectByID(ctx, db.GetProjectByIDParams{
				CompanyID: scope.CompanyID, ID: uint64(rfq.ProjectID.Int64),
			})
			if err != nil {
				return err
			}
			projectNumber = project.ProjectNumber
		}

		for _, id := range order {
			picks := groups[id]
			qt := quoteByID[id]
			var totals docTotals
			for _, p := range picks {
				totals.add(p.money)
			}
			number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesPO, projectNumber)
			if err != nil {
				return err
			}
			pub, _ := db.NewPublicID()
			rate := decVal(qt.ExchangeRate)
			if rate.IsZero() {
				rate = decimal.NewFromInt(1)
			}
			res, err := q.CreatePurchaseOrder(ctx, db.CreatePurchaseOrderParams{
				PublicID: pub, CompanyID: scope.CompanyID, PoNumber: number, OrderType: "goods",
				ProjectID: projectID, SupplierID: qt.SupplierID,
				RfqID:         sql.NullInt64{Int64: int64(rfq.ID), Valid: true},
				QuotationID:   sql.NullInt64{Int64: int64(qt.ID), Valid: true},
				RequisitionID: rfq.RequisitionID, OrderDate: tenantNow(),
				RequiredDate: rfq.RequiredDate, DeliverySiteID: rfq.DeliverySiteID,
				Currency: qt.Currency, ExchangeRate: rateStr(rate),
				PaymentTermsDays: qt.PaymentTermsDays, TermsAndConditions: rfq.Terms,
				CreatedByUserID: scope.UserID, VatInclusive: req.VatInclusive,
			})
			if err != nil {
				return err
			}
			poID, err := insertID(res)
			if err != nil {
				return err
			}
			if err := q.SetPurchaseOrderTotals(ctx, db.SetPurchaseOrderTotalsParams{
				Subtotal: moneyStr(totals.Subtotal), DiscountAmount: moneyStr(totals.DiscountAmount),
				VatAmount: moneyStr(totals.VatAmount), TotalAmount: moneyStr(totals.Total),
				TotalAmountBase: moneyStr(totals.base(rate)),
				CompanyID:       scope.CompanyID, ID: poID,
			}); err != nil {
				return err
			}
			for i, p := range picks {
				budgetLineID := sql.NullInt64{}
				if p.rfqLine.RequisitionLineID.Valid {
					rl, err := q.GetPurchaseRequisitionLine(ctx, db.GetPurchaseRequisitionLineParams{
						CompanyID: scope.CompanyID, ID: uint64(p.rfqLine.RequisitionLineID.Int64),
					})
					if errors.Is(err, sql.ErrNoRows) {
						return errf("line %d: its requisition line has gone", i+1)
					}
					if err != nil {
						return err
					}
					budgetLineID = rl.BudgetLineID
				}
				if _, err := q.InsertPurchaseOrderLine(ctx, db.InsertPurchaseOrderLineParams{
					CompanyID: scope.CompanyID, PoID: poID, LineNo: int32(i + 1),
					BudgetLineID: budgetLineID, RequisitionLineID: p.rfqLine.RequisitionLineID,
					QuotationLineID: sql.NullInt64{Int64: int64(p.line.ID), Valid: true},
					CatalogItemID:   p.rfqLine.CatalogItemID,
					Description:     p.rfqLine.Description, UnitID: p.rfqLine.UnitID,
					Quantity: qtyStr(p.quantity), UnitPrice: moneyStr(decVal(p.line.UnitPrice)),
					DiscountPercent: "0.00", VatRate: rateStr(decVal(p.line.VatRate)),
					LineTotal: moneyStr(p.money.Total), RequiredDate: rfq.RequiredDate,
				}); err != nil {
					return err
				}
				if err := q.MarkQuotationLineSelected(ctx, db.MarkQuotationLineSelectedParams{
					CompanyID: scope.CompanyID, ID: p.line.ID,
				}); err != nil {
					return err
				}
			}
			if err := q.SetQuotationStatus(ctx, db.SetQuotationStatusParams{
				Status: "selected", RejectionReason: sql.NullString{},
				EvaluationScore: qt.EvaluationScore, CompanyID: scope.CompanyID, ID: qt.ID,
			}); err != nil {
				return err
			}
			poNumbers = append(poNumbers, number)
		}

		for _, qt := range quotations {
			if _, awarded := groups[qt.ID]; awarded {
				continue
			}
			reason := "not the accepted offer"
			if qt.Status == "received" || qt.Status == "shortlisted" {
				if err := q.SetQuotationStatus(ctx, db.SetQuotationStatusParams{
					Status: "rejected", RejectionReason: sql.NullString{String: reason, Valid: true},
					EvaluationScore: qt.EvaluationScore, CompanyID: scope.CompanyID, ID: qt.ID,
				}); err != nil {
					return err
				}
			}
		}

		return q.SetRfqAward(ctx, db.SetRfqAwardParams{
			AwardNote: nullIfBlank(awardNote), SoleReason: nullIfBlank(soleReason),
			CompanyID: scope.CompanyID, ID: rfq.ID,
		})
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "award rfq: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionRfqAward, EntityRfq, publicID(rfq.PublicID),
		map[string]interface{}{"purchase_orders": poNumbers})
	stored, err := h.q.GetRfq(ctx, db.GetRfqParams{CompanyID: scope.CompanyID, ID: rfq.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.rfqDetail(ctx, w, scope, stored, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// RfqPdf GET /v1/rfqs/{public_id}/pdf
//
// The enquiry a supplier prices against, assembled from the stored document on
// every request so the sheet that leaves the office can never drift from the
// record. Rates never appear here: an RFQ has no prices until quotations
// arrive, so this document asks the question rather than stating an answer.
func (h *ProjectsHandler) RfqPdf(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rfq, ok := h.resolveRfq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	detail, err := h.q.GetRfqDetail(ctx, db.GetRfqDetailParams{
		CompanyID: scope.CompanyID, ID: rfq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "rfq pdf: detail failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	lines, err := h.q.ListRfqLines(ctx, db.ListRfqLinesParams{
		CompanyID: scope.CompanyID, RfqID: rfq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "rfq pdf: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	company, err := h.q.GetCompanyByID(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "rfq pdf: company failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// The delivery site is a project row, not a column on the RFQ: resolve it
	// only when the enquiry names one.
	var site *db.ProjectSite
	if detail.DeliverySiteID.Valid {
		found, err := h.q.GetProjectSite(ctx, db.GetProjectSiteParams{
			CompanyID: scope.CompanyID, ID: uint64(detail.DeliverySiteID.Int64),
		})
		if err != nil {
			slog.ErrorContext(ctx, "rfq pdf: site failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		site = &found
	}

	buf, err := renderRfqPDF(company, detail, lines, site)
	if err != nil {
		slog.ErrorContext(ctx, "rfq pdf: render failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionRfqPdf, EntityRfq, publicID(rfq.PublicID),
		map[string]interface{}{"action": "pdf"})
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("inline; filename=%q", detail.RfqNumber+".pdf"))
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.ErrorContext(ctx, "rfq pdf: write failed", "error", err)
	}
}

func renderRfqPDF(company db.Company, rfq db.GetRfqDetailRow,
	lines []db.ListRfqLinesRow, site *db.ProjectSite) (*bytes.Buffer, error) {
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
	pdf.CellFormat(70, 7, "REQUEST FOR QUOTATION", "", 1, "R", false, 0, "")
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetXY(15, nameY+8)
	pdf.CellFormat(110, 4.5, poIdentityLine(company), "", 1, "L", false, 0, "")
	pdf.SetXY(125, nameY+8)
	pdf.CellFormat(70, 4.5, rfq.RfqNumber, "", 1, "R", false, 0, "")

	pdf.SetY(nameY + 17)
	pdf.Line(15, pdf.GetY(), 195, pdf.GetY())

	// Two panels: where it is delivered, and the terms of the enquiry.
	panelY := pdf.GetY() + 6
	pdf.SetFillColor(poBand[0], poBand[1], poBand[2])
	pdf.Rect(15, panelY, 85, 34, "F")
	pdf.Rect(110, panelY, 85, 34, "F")

	pdf.SetXY(19, panelY+3)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.CellFormat(77, 4, "DELIVERY", "", 1, "L", false, 0, "")
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	pdf.SetXY(19, panelY+8)
	pdf.SetFont("Helvetica", "B", 11)
	siteName := "-"
	if site != nil {
		siteName = site.Name
	}
	pdf.MultiCell(77, 5, siteName, "", "L", false)
	if site != nil {
		parts := make([]string, 0, 2)
		if addr := strings.TrimSpace(site.Address.String); addr != "" {
			parts = append(parts, firstLine(addr))
		}
		if district := strings.TrimSpace(site.District.String); district != "" {
			parts = append(parts, district)
		}
		if len(parts) > 0 {
			pdf.SetXY(19, panelY+22)
			pdf.SetFont("Helvetica", "", 8.5)
			pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
			pdf.MultiCell(77, 3.8, strings.Join(parts, ", "), "", "L", false)
		}
	}
	if rfq.ProjectNumber.Valid {
		pdf.SetXY(19, panelY+28)
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		pdf.CellFormat(77, 4, "Project "+rfq.ProjectNumber.String, "", 1, "L", false, 0, "")
	}

	pdf.SetXY(114, panelY+3)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.CellFormat(77, 4, "ENQUIRY", "", 1, "L", false, 0, "")
	facts := [][2]string{
		{"Issued", dateDash(rfq.IssueDate)},
		{"Closes", dateDash(rfq.ClosingDate)},
		{"Status", strings.ToUpper(rfq.Status)},
	}
	if rfq.RequiredDate.Valid {
		facts = append(facts, [2]string{"Required by", rfq.RequiredDate.Time.Format("02 Jan 2006")})
	}
	if rfq.RequisitionNumber.Valid {
		facts = append(facts, [2]string{"Requisition", rfq.RequisitionNumber.String})
	}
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

	// The title of the enquiry travels underneath the panels.
	pdf.SetY(panelY + 38)
	pdf.SetX(15)
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.CellFormat(30, 4.5, "Title", "", 0, "L", false, 0, "")
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	pdf.SetFont("Helvetica", "B", 8.5)
	pdf.CellFormat(0, 4.5, clip(rfq.Title, 120), "", 1, "L", false, 0, "")

	// Line table. Widths sum to the 180mm printable strip of A4 at 15mm margins.
	tableY := panelY + 48
	columns := []struct {
		label string
		width float64
		align string
	}{
		{"#", 10, "L"}, {"Description", 66, "L"}, {"Specification", 60, "L"},
		{"Unit", 16, "L"}, {"Qty", 28, "R"},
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
		spec := ""
		if l.Specification.Valid {
			spec = firstLine(l.Specification.String)
		}
		pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
		pdf.SetXY(15, rowY)
		pdf.CellFormat(columns[0].width, 6, fmt.Sprintf("%d", l.LineNo), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[1].width, 6, clip(l.Description, 62), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[2].width, 6, clip(spec, 56), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[3].width, 6, nullStrText(l.UnitCode), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[4].width, 6, thousands(decVal(l.Quantity).StringFixed(2)), "B", 1, "R", false, 0, "")
		rowY += 6
	}

	// Terms travel underneath, in the muted register.
	bodyY := pdf.GetY() + 8
	if bodyY < poPageStop-20 {
		if terms := strings.TrimSpace(rfq.Terms.String); terms != "" {
			pdf.SetXY(15, bodyY)
			pdf.SetFont("Helvetica", "B", 8.5)
			pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
			pdf.CellFormat(180, 5, "TERMS", "", 1, "L", false, 0, "")
			pdf.SetFont("Helvetica", "", 8.5)
			pdf.MultiCell(180, 4.4, terms, "", "L", false)
		}
	}

	if rfq.Status == "draft" || rfq.Status == "cancelled" {
		poWatermark(pdf, strings.ToUpper(rfq.Status))
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return &buf, nil
}

// dateDash renders an optional date, or a dash when the enquiry has none.
func dateDash(t sql.NullTime) string {
	if !t.Valid {
		return "-"
	}
	return t.Time.Format("02 Jan 2006")
}
