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

// Phase 4D: goods receipts (GRNs) and goods returns (doc 7.5, 9.2).
//
// A goods receipt records what actually arrived against a purchase order. It
// is created as a draft and only posting it moves money and quantity: the PO
// lines it consumes are locked FOR UPDATE, the over-delivery tolerance from
// the company's procurement settings is enforced, qty_received moves, and the
// order rolls forward to partially_received, received or closed. Doc 17's
// separation of duties is checked here too - the person who raised the order
// may not be the person who receives against it.

// grnReceivablePoStatuses are the only order states a receipt may be raised
// against. Received and closed orders have nothing left to deliver.
var grnReceivablePoStatuses = map[string]bool{
	"approved": true, "issued": true, "partially_received": true,
}

var grnInspectionStatuses = map[string]bool{
	"not_required": true, "passed": true, "partial": true, "failed": true,
}

// --- views -----------------------------------------------------------------------

type grnLineView struct {
	ID                uint64 `json:"id"`
	LineNo            int32  `json:"line_no"`
	PoLineID          uint64 `json:"po_line_id"`
	Description       string `json:"description"`
	UnitCode          any    `json:"unit_code"`
	UnitName          any    `json:"unit_name"`
	QuantityDelivered string `json:"quantity_delivered"`
	QuantityAccepted  string `json:"quantity_accepted"`
	QuantityRejected  string `json:"quantity_rejected"`
	RejectionReason   any    `json:"rejection_reason"`
	BatchOrLot        any    `json:"batch_or_lot"`
	StorageLocation   any    `json:"storage_location"`
	InventoryStatus   string `json:"inventory_status"`
}

type grnView struct {
	PublicID            string        `json:"public_id"`
	GrnNumber           string        `json:"grn_number"`
	PoID                uint64        `json:"po_id"`
	PoNumber            string        `json:"po_number"`
	SupplierID          uint64        `json:"supplier_id"`
	SupplierName        string        `json:"supplier_name"`
	SupplierCode        string        `json:"supplier_code"`
	ProjectID           any           `json:"project_id"`
	ProjectNumber       any           `json:"project_number"`
	ProjectName         any           `json:"project_name"`
	SiteID              any           `json:"site_id"`
	ReceivedDate        string        `json:"received_date"`
	ReceivedByUserID    uint64        `json:"received_by_user_id"`
	DeliveryNoteNumber  any           `json:"delivery_note_number"`
	VehicleRegistration any           `json:"vehicle_registration"`
	DriverName          any           `json:"driver_name"`
	InspectionStatus    string        `json:"inspection_status"`
	Status              string        `json:"status"`
	Notes               any           `json:"notes"`
	PostedAt            any           `json:"posted_at"`
	PostedByUserID      any           `json:"posted_by_user_id"`
	LineCount           int64         `json:"line_count"`
	Lines               []grnLineView `json:"lines,omitempty"`
	CreatedAt           string        `json:"created_at"`
}

func grnLineToView(row db.ListGoodsReceiptLinesRow) grnLineView {
	return grnLineView{
		ID: row.ID, LineNo: row.LineNo, PoLineID: row.PoLineID,
		Description: row.Description, UnitCode: nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
		QuantityDelivered: row.QuantityDelivered, QuantityAccepted: row.QuantityAccepted,
		QuantityRejected: row.QuantityRejected, RejectionReason: nullStr(row.RejectionReason),
		BatchOrLot: nullStr(row.BatchOrLot), StorageLocation: nullStr(row.StorageLocation),
		InventoryStatus: row.InventoryStatus,
	}
}

func grnDetailToView(row db.GetGoodsReceiptDetailRow, lines []grnLineView) grnView {
	return grnView{
		PublicID: publicID(row.PublicID), GrnNumber: row.GrnNumber, PoID: row.PoID, PoNumber: row.PoNumber,
		SupplierID: row.SupplierID, SupplierName: row.SupplierName, SupplierCode: row.SupplierCode,
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName), SiteID: nullInt(row.SiteID),
		ReceivedDate: row.ReceivedDate.Format("2006-01-02"), ReceivedByUserID: row.ReceivedByUserID,
		DeliveryNoteNumber: nullStr(row.DeliveryNoteNumber), VehicleRegistration: nullStr(row.VehicleRegistration),
		DriverName: nullStr(row.DriverName), InspectionStatus: row.InspectionStatus, Status: row.Status,
		Notes: nullStr(row.Notes), PostedAt: nullDate(row.PostedAt), PostedByUserID: nullInt(row.PostedByUserID),
		Lines: lines, CreatedAt: row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

func grnListToView(row db.ListGoodsReceiptsRow) grnView {
	return grnView{
		PublicID: publicID(row.PublicID), GrnNumber: row.GrnNumber, PoID: row.PoID, PoNumber: row.PoNumber,
		SupplierID: row.SupplierID, SupplierName: row.SupplierName, SupplierCode: row.SupplierCode,
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName), SiteID: nullInt(row.SiteID),
		ReceivedDate: row.ReceivedDate.Format("2006-01-02"), ReceivedByUserID: row.ReceivedByUserID,
		DeliveryNoteNumber: nullStr(row.DeliveryNoteNumber), VehicleRegistration: nullStr(row.VehicleRegistration),
		DriverName: nullStr(row.DriverName), InspectionStatus: row.InspectionStatus, Status: row.Status,
		Notes: nullStr(row.Notes), PostedAt: nullDate(row.PostedAt), PostedByUserID: nullInt(row.PostedByUserID),
		LineCount: row.LineCount, CreatedAt: row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

type goodsReturnLineView struct {
	ID               uint64 `json:"id"`
	LineNo           int32  `json:"line_no"`
	GrnLineID        uint64 `json:"grn_line_id"`
	Description      string `json:"description"`
	UnitCode         any    `json:"unit_code"`
	UnitName         any    `json:"unit_name"`
	QuantityAccepted string `json:"quantity_accepted"`
	Quantity         string `json:"quantity"`
	Reason           any    `json:"reason"`
}

type goodsReturnView struct {
	PublicID      string                `json:"public_id"`
	ReturnNumber  string                `json:"return_number"`
	GrnID         uint64                `json:"grn_id"`
	GrnNumber     string                `json:"grn_number"`
	SupplierID    uint64                `json:"supplier_id"`
	SupplierName  string                `json:"supplier_name"`
	SupplierCode  string                `json:"supplier_code"`
	ProjectID     any                   `json:"project_id"`
	ProjectNumber any                   `json:"project_number"`
	ProjectName   any                   `json:"project_name"`
	ReturnDate    string                `json:"return_date"`
	Reason        string                `json:"reason"`
	Status        string                `json:"status"`
	Notes         any                   `json:"notes"`
	LineCount     int64                 `json:"line_count"`
	Lines         []goodsReturnLineView `json:"lines,omitempty"`
	CreatedAt     string                `json:"created_at"`
}

func goodsReturnLineToView(row db.ListGoodsReturnLinesRow) goodsReturnLineView {
	return goodsReturnLineView{
		ID: row.ID, LineNo: row.LineNo, GrnLineID: row.GrnLineID,
		Description: row.Description, UnitCode: nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
		QuantityAccepted: row.QuantityAccepted, Quantity: row.Quantity, Reason: nullStr(row.Reason),
	}
}

func goodsReturnDetailToView(row db.GetGoodsReturnDetailRow, lines []goodsReturnLineView) goodsReturnView {
	return goodsReturnView{
		PublicID: publicID(row.PublicID), ReturnNumber: row.ReturnNumber, GrnID: row.GrnID, GrnNumber: row.GrnNumber,
		SupplierID: row.SupplierID, SupplierName: row.SupplierName, SupplierCode: row.SupplierCode,
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName), ReturnDate: row.ReturnDate.Format("2006-01-02"),
		Reason: row.Reason, Status: row.Status, Notes: nullStr(row.Notes),
		Lines: lines, CreatedAt: row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

func goodsReturnListToView(row db.ListGoodsReturnsRow) goodsReturnView {
	return goodsReturnView{
		PublicID: publicID(row.PublicID), ReturnNumber: row.ReturnNumber, GrnID: row.GrnID, GrnNumber: row.GrnNumber,
		SupplierID: row.SupplierID, SupplierName: row.SupplierName, SupplierCode: row.SupplierCode,
		ProjectID: nullInt(row.ProjectID), ProjectNumber: nullStr(row.ProjectNumber),
		ProjectName: nullStr(row.ProjectName), ReturnDate: row.ReturnDate.Format("2006-01-02"),
		Reason: row.Reason, Status: row.Status, Notes: nullStr(row.Notes), LineCount: row.LineCount,
		CreatedAt: row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

// --- loading ---------------------------------------------------------------------

func (h *ProjectsHandler) resolveGoodsReceipt(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.GoodsReceipt, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.GoodsReceipt{}, false
	}
	grn, err := h.q.GetGoodsReceiptByPublicID(ctx, db.GetGoodsReceiptByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "goods receipt")
			return db.GoodsReceipt{}, false
		}
		slog.ErrorContext(ctx, "resolve goods receipt: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.GoodsReceipt{}, false
	}
	if grn.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(grn.ProjectID.Int64)) {
		return db.GoodsReceipt{}, false
	}
	return grn, true
}

func (h *ProjectsHandler) grnDetail(ctx context.Context, w http.ResponseWriter,
	scope Scope, grn db.GoodsReceipt) (grnView, bool) {
	row, err := h.q.GetGoodsReceiptDetail(ctx, db.GetGoodsReceiptDetailParams{
		CompanyID: scope.CompanyID, ID: grn.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "goods receipt detail: query failed", "error", err)
		httpx.WriteInternalError(w)
		return grnView{}, false
	}
	lineRows, err := h.q.ListGoodsReceiptLines(ctx, db.ListGoodsReceiptLinesParams{
		CompanyID: scope.CompanyID, GrnID: grn.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "goods receipt detail: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return grnView{}, false
	}
	lines := make([]grnLineView, 0, len(lineRows))
	for _, l := range lineRows {
		lines = append(lines, grnLineToView(l))
	}
	return grnDetailToView(row, lines), true
}

func (h *ProjectsHandler) goodsReturnViewFor(ctx context.Context, w http.ResponseWriter,
	scope Scope, ret db.GoodsReturn) (goodsReturnView, bool) {
	row, err := h.q.GetGoodsReturnDetail(ctx, db.GetGoodsReturnDetailParams{
		CompanyID: scope.CompanyID, ID: ret.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "goods return detail: query failed", "error", err)
		httpx.WriteInternalError(w)
		return goodsReturnView{}, false
	}
	lineRows, err := h.q.ListGoodsReturnLines(ctx, db.ListGoodsReturnLinesParams{
		CompanyID: scope.CompanyID, ReturnID: ret.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "goods return detail: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return goodsReturnView{}, false
	}
	lines := make([]goodsReturnLineView, 0, len(lineRows))
	for _, l := range lineRows {
		lines = append(lines, goodsReturnLineToView(l))
	}
	return goodsReturnDetailToView(row, lines), true
}

// --- line parsing ----------------------------------------------------------------

type grnLineInput struct {
	PoLineID          *uint64 `json:"po_line_id"`
	QuantityDelivered string  `json:"quantity_delivered"`
	QuantityAccepted  *string `json:"quantity_accepted"`
	QuantityRejected  *string `json:"quantity_rejected"`
	RejectionReason   *string `json:"rejection_reason"`
	BatchOrLot        *string `json:"batch_or_lot"`
	StorageLocation   *string `json:"storage_location"`
}

type grnRequest struct {
	PurchaseOrderPublicID *string        `json:"purchase_order_public_id"`
	PurchaseOrderID       *uint64        `json:"purchase_order_id"`
	ReceivedDate          *string        `json:"received_date"`
	DeliveryNoteNumber    *string        `json:"delivery_note_number"`
	VehicleRegistration   *string        `json:"vehicle_registration"`
	DriverName            *string        `json:"driver_name"`
	InspectionStatus      *string        `json:"inspection_status"`
	Notes                 *string        `json:"notes"`
	Lines                 []grnLineInput `json:"lines"`
}

type parsedGRNLine struct {
	PoLineID        uint64
	BudgetLineID    sql.NullInt64
	Delivered       decimal.Decimal
	Accepted        decimal.Decimal
	Rejected        decimal.Decimal
	RejectionReason sql.NullString
	BatchOrLot      sql.NullString
	StorageLocation sql.NullString
}

// parseGRNLines validates the receipt lines against the order's own lines. A
// line id that is not on the order, a cancelled line, a non-positive delivery
// or a negative acceptance is refused before anything is written. A blank
// quantity_accepted defaults to the delivered quantity, so a clean delivery
// needs only the line ids and quantities.
func parseGRNLines(inputs []grnLineInput, poLines map[uint64]db.ListPurchaseOrderLinesRow) ([]parsedGRNLine, error) {
	out := make([]parsedGRNLine, 0, len(inputs))
	for i, in := range inputs {
		if in.PoLineID == nil || *in.PoLineID == 0 {
			return nil, errf("line %d: po_line_id is required", i+1)
		}
		poLine, found := poLines[*in.PoLineID]
		if !found {
			return nil, errf("line %d: that line does not belong to the purchase order", i+1)
		}
		if poLine.Status == "cancelled" {
			return nil, errf("line %d: that purchase order line is cancelled", i+1)
		}
		delivered, err := parseDecimalField("quantity_delivered", in.QuantityDelivered)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		if !delivered.IsPositive() {
			return nil, errf("line %d: quantity_delivered must be a positive number", i+1)
		}
		accepted, err := parseOptionalDecimal("quantity_accepted", in.QuantityAccepted)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		rejected, err := parseOptionalDecimal("quantity_rejected", in.QuantityRejected)
		if err != nil {
			return nil, errf("line %d: %s", i+1, err.Error())
		}
		if in.QuantityAccepted == nil && in.QuantityRejected == nil {
			accepted = delivered
		} else if in.QuantityAccepted == nil {
			accepted = delivered.Sub(rejected)
			if accepted.IsNegative() {
				return nil, errf("line %d: quantity_rejected cannot exceed quantity_delivered", i+1)
			}
		}
		out = append(out, parsedGRNLine{
			PoLineID: poLine.ID, BudgetLineID: poLine.BudgetLineID,
			Delivered: delivered, Accepted: accepted, Rejected: rejected,
			RejectionReason: nullIfBlank(stringValue(in.RejectionReason)),
			BatchOrLot:      nullIfBlank(stringValue(in.BatchOrLot)),
			StorageLocation: nullIfBlank(stringValue(in.StorageLocation)),
		})
	}
	return out, nil
}

// --- endpoints -------------------------------------------------------------------

// GetGoodsReceipt GET /v1/goods-receipts/{public_id}
func (h *ProjectsHandler) GetGoodsReceipt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	grn, ok := h.resolveGoodsReceipt(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.grnDetail(ctx, w, scope, grn)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// CreateGoodsReceipt POST /v1/goods-receipts
//
// The order supplies the supplier, project and site - they are never taken
// from the body. Only an order that can still receive goods is accepted.
func (h *ProjectsHandler) CreateGoodsReceipt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req grnRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.Lines) == 0 {
		httpx.WriteBadRequest(w, "a goods receipt needs at least one line")
		return
	}

	var poID uint64
	switch {
	case strings.TrimSpace(stringValue(req.PurchaseOrderPublicID)) != "":
		idBytes, ok := parsePublicID(w, strings.TrimSpace(stringValue(req.PurchaseOrderPublicID)))
		if !ok {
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
			slog.ErrorContext(ctx, "create goods receipt: purchase order failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		poID = po.ID
	case req.PurchaseOrderID != nil:
		poID = *req.PurchaseOrderID
	default:
		httpx.WriteBadRequest(w, "purchase_order_public_id is required")
		return
	}
	po, err := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
		CompanyID: scope.CompanyID, ID: poID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "purchase order")
			return
		}
		slog.ErrorContext(ctx, "create goods receipt: purchase order failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if po.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(po.ProjectID.Int64)) {
		return
	}
	if !grnReceivablePoStatuses[po.Status] {
		httpx.WriteBadRequest(w, "the purchase order is "+po.Status+" and cannot receive goods")
		return
	}

	receivedDate, err := parseDateField("received_date", stringValue(req.ReceivedDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !receivedDate.Valid {
		receivedDate = sql.NullTime{Time: tenantNow(), Valid: true}
	}
	inspection := "not_required"
	if raw := strings.TrimSpace(stringValue(req.InspectionStatus)); raw != "" {
		if !grnInspectionStatuses[raw] {
			httpx.WriteBadRequest(w, "inspection_status must be not_required, passed, partial or failed")
			return
		}
		inspection = raw
	}

	var newID uint64
	var lineCount int
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		poLines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
			CompanyID: scope.CompanyID, PoID: po.ID,
		})
		if err != nil {
			return err
		}
		byID := make(map[uint64]db.ListPurchaseOrderLinesRow, len(poLines))
		for _, pl := range poLines {
			byID[pl.ID] = pl
		}
		parsed, err := parseGRNLines(req.Lines, byID)
		if err != nil {
			return err
		}
		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesGRN, "")
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreateGoodsReceipt(ctx, db.CreateGoodsReceiptParams{
			PublicID: pub, CompanyID: scope.CompanyID, GrnNumber: number,
			PoID: po.ID, SupplierID: po.SupplierID, ProjectID: po.ProjectID, SiteID: po.DeliverySiteID,
			ReceivedDate: receivedDate.Time, ReceivedByUserID: scope.UserID,
			DeliveryNoteNumber:  nullIfBlank(stringValue(req.DeliveryNoteNumber)),
			VehicleRegistration: nullIfBlank(stringValue(req.VehicleRegistration)),
			DriverName:          nullIfBlank(stringValue(req.DriverName)),
			InspectionStatus:    inspection,
			Notes:               nullIfBlank(stringValue(req.Notes)),
		})
		if err != nil {
			return err
		}
		grnID, err := insertID(res)
		if err != nil {
			return err
		}
		for _, l := range parsed {
			if _, err := q.InsertGoodsReceiptLine(ctx, db.InsertGoodsReceiptLineParams{
				CompanyID: scope.CompanyID, GrnID: grnID, PoLineID: l.PoLineID,
				BudgetLineID:      l.BudgetLineID,
				QuantityDelivered: qtyStr(l.Delivered), QuantityAccepted: qtyStr(l.Accepted),
				QuantityRejected: qtyStr(l.Rejected), RejectionReason: l.RejectionReason,
				BatchOrLot: l.BatchOrLot, StorageLocation: l.StorageLocation,
			}); err != nil {
				return err
			}
		}
		newID = grnID
		lineCount = len(parsed)
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "create goods receipt: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionGrnCreate, EntityGoodsReceipt, "",
		map[string]interface{}{"purchase_order": publicID(po.PublicID), "lines": lineCount})
	stored, err := h.q.GetGoodsReceipt(ctx, db.GetGoodsReceiptParams{
		CompanyID: scope.CompanyID, ID: newID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.grnDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// ListGoodsReceipts GET /v1/goods-receipts
func (h *ProjectsHandler) ListGoodsReceipts(w http.ResponseWriter, r *http.Request) {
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
	filters := db.ListGoodsReceiptsParams{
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
	rows, err := h.q.ListGoodsReceipts(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list goods receipts: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountGoodsReceipts(ctx, db.CountGoodsReceiptsParams{
		CompanyID: filters.CompanyID, ProjectID: filters.ProjectID, SupplierID: filters.SupplierID,
		Status: filters.Status, ViewAll: filters.ViewAll, MemberUserID: filters.MemberUserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count goods receipts: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	items := make([]grnView, 0, len(rows))
	for _, row := range rows {
		items = append(items, grnListToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"goods_receipts": items}, httpx.NewPagination(page.Limit, page.Offset, total))
}

// PostGoodsReceipt POST /v1/goods-receipts/{public_id}/post
//
// The one moment a receipt changes what the order has received. Everything
// runs in one transaction: the receipt row is locked and moved to posted, the
// order's own lines are locked FOR UPDATE (doc 9.2), the over-delivery
// tolerance from procurement settings is enforced, qty_received moves by the
// accepted quantity, and the order rolls forward. Doc 17: an order raised by
// the poster is refused when the company requires separate users.
func (h *ProjectsHandler) PostGoodsReceipt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	grn, ok := h.resolveGoodsReceipt(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if grn.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft goods receipt can be posted")
		return
	}

	var poStatus string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		locked, err := q.LockGoodsReceiptForUpdate(ctx, db.LockGoodsReceiptForUpdateParams{
			CompanyID: scope.CompanyID, ID: grn.ID,
		})
		if err != nil {
			return err
		}
		if locked.Status != "draft" {
			return errf("the receipt was already posted or cancelled")
		}
		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		po, err := q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
			CompanyID: scope.CompanyID, ID: locked.PoID,
		})
		if err != nil {
			return err
		}
		if settings.RequireSeparateGrnAndPoUsers && po.CreatedByUserID == scope.UserID {
			return errf("the purchase order was raised by you; a different user must receive against it")
		}
		if !grnReceivablePoStatuses[po.Status] {
			return errf("the purchase order is %s and cannot receive goods", po.Status)
		}

		lines, err := q.ListGoodsReceiptLines(ctx, db.ListGoodsReceiptLinesParams{
			CompanyID: scope.CompanyID, GrnID: locked.ID,
		})
		if err != nil {
			return err
		}
		if len(lines) == 0 {
			return errf("the receipt has no lines")
		}
		tolerance := decVal(settings.GrnOverDeliveryTolerancePercent)
		factor := decimal.NewFromInt(1).Add(tolerance.Div(hundred))
		for _, l := range lines {
			poLine, err := q.LockPurchaseOrderLine(ctx, db.LockPurchaseOrderLineParams{
				CompanyID: scope.CompanyID, ID: l.PoLineID,
			})
			if err != nil {
				return err
			}
			if poLine.PoID != locked.PoID {
				return errf("line %d does not belong to the purchase order", l.LineNo)
			}
			delivered := decVal(l.QuantityAccepted).Add(decVal(l.QuantityRejected))
			maxAllowed := decVal(poLine.Quantity).Mul(factor)
			if delivered.GreaterThan(maxAllowed) {
				return errf("line %d: receiving %s exceeds the ordered %s by more than %s%%",
					l.LineNo, delivered.StringFixed(3), decVal(poLine.Quantity).StringFixed(3), tolerance.String())
			}
			if err := q.AddPurchaseOrderLineReceived(ctx, db.AddPurchaseOrderLineReceivedParams{
				Delta: qtyStr(decVal(l.QuantityAccepted)), CompanyID: scope.CompanyID, ID: poLine.ID,
			}); err != nil {
				return err
			}
		}

		if err := q.SetGoodsReceiptLinesPosted(ctx, db.SetGoodsReceiptLinesPostedParams{
			CompanyID: scope.CompanyID, GrnID: locked.ID,
		}); err != nil {
			return err
		}
		// Phase 6A: accepted quantities move into the stock ledger in the same
		// transaction, valued at the PO unit price (doc 4.3). direct_to_site
		// and unstocked items are flagged on the GRN line instead.
		if err := h.postGRNStockReceipt(ctx, q, scope, locked, lines); err != nil {
			return err
		}
		if err := q.PostGoodsReceipt(ctx, db.PostGoodsReceiptParams{
			PostedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			CompanyID:      scope.CompanyID, ID: locked.ID,
		}); err != nil {
			return err
		}
		stockValue, err := stockLedgerSourceValue(ctx, q, scope.CompanyID, "goods_receipt", locked.ID)
		if err != nil {
			return err
		}
		projectID := uint64(0)
		if locked.ProjectID.Valid {
			projectID = uint64(locked.ProjectID.Int64)
		}
		if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "inventory_receipt",
			"goods_receipt", locked.ID, stockValue, locked.ReceivedDate,
			"Goods receipt "+locked.GrnNumber, scope.UserID, projectID, 0, 0); err != nil {
			return err
		}

		poLines, err := q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
			CompanyID: scope.CompanyID, PoID: po.ID,
		})
		if err != nil {
			return err
		}
		anyOpen, allReceived := false, true
		for _, pl := range poLines {
			if pl.Status == "cancelled" {
				continue
			}
			anyOpen = true
			if decVal(pl.QtyReceived).LessThan(decVal(pl.Quantity)) {
				allReceived = false
			}
		}
		next := ""
		switch {
		case !anyOpen:
		case allReceived:
			if settings.AutoClosePoOnFullReceipt {
				next = "closed"
			} else {
				next = "received"
			}
		default:
			next = "partially_received"
		}
		if next != "" {
			if err := q.SetPurchaseOrderOutcome(ctx, db.SetPurchaseOrderOutcomeParams{
				Status: next, CompanyID: scope.CompanyID, ID: po.ID,
			}); err != nil {
				return err
			}
		}
		poStatus = next

		// Close the loop for site-request-driven POs: goods physically received
		// means the request is delivered on site. The clerk still confirms
		// receipt into the site store separately (delivered -> received).
		if po.RequisitionID.Valid {
			if pr, err := q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
				CompanyID: scope.CompanyID, ID: uint64(po.RequisitionID.Int64),
			}); err == nil && pr.SiteRequestID.Valid {
				_, _ = q.MarkSiteRequestDelivered(ctx, db.MarkSiteRequestDeliveredParams{
					CompanyID: scope.CompanyID, ID: uint64(pr.SiteRequestID.Int64),
				})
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
		slog.ErrorContext(ctx, "post goods receipt: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionGrnPost, EntityGoodsReceipt, publicID(grn.PublicID),
		map[string]interface{}{"purchase_order_status": poStatus})
	stored, err := h.q.GetGoodsReceipt(ctx, db.GetGoodsReceiptParams{
		CompanyID: scope.CompanyID, ID: grn.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.grnDetail(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// CancelGoodsReceipt POST /v1/goods-receipts/{public_id}/cancel
// Only a draft receipt can be cancelled; a posted one has moved order quantity.
func (h *ProjectsHandler) CancelGoodsReceipt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	grn, ok := h.resolveGoodsReceipt(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if grn.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft goods receipt can be cancelled")
		return
	}
	if err := h.q.CancelGoodsReceipt(ctx, db.CancelGoodsReceiptParams{
		CompanyID: scope.CompanyID, ID: grn.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "cancel goods receipt: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionGrnCancel, EntityGoodsReceipt, publicID(grn.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// --- goods returns ---------------------------------------------------------------

type goodsReturnLineInput struct {
	GrnLineID uint64  `json:"grn_line_id"`
	Quantity  string  `json:"quantity"`
	Reason    *string `json:"reason"`
}

type goodsReturnRequest struct {
	GoodsReceiptPublicID *string                `json:"goods_receipt_public_id"`
	GoodsReceiptID       *uint64                `json:"goods_receipt_id"`
	ReturnDate           *string                `json:"return_date"`
	Reason               string                 `json:"reason"`
	Notes                *string                `json:"notes"`
	Lines                []goodsReturnLineInput `json:"lines"`
}

// CreateGoodsReturn POST /v1/goods-returns
//
// A return can only be raised against a posted receipt, and no line may return
// more than the accepted quantity that is still outstanding for it.
func (h *ProjectsHandler) CreateGoodsReturn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req goodsReturnRequest
	if !decodeBody(w, r, &req) {
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		httpx.WriteBadRequest(w, "reason is required")
		return
	}
	if len(req.Lines) == 0 {
		httpx.WriteBadRequest(w, "a goods return needs at least one line")
		return
	}

	var grn db.GoodsReceipt
	switch {
	case strings.TrimSpace(stringValue(req.GoodsReceiptPublicID)) != "":
		resolved, ok := h.resolveGoodsReceipt(ctx, w, scope, strings.TrimSpace(stringValue(req.GoodsReceiptPublicID)))
		if !ok {
			return
		}
		grn = resolved
	case req.GoodsReceiptID != nil:
		resolved, err := h.q.GetGoodsReceipt(ctx, db.GetGoodsReceiptParams{
			CompanyID: scope.CompanyID, ID: *req.GoodsReceiptID,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "goods receipt")
				return
			}
			slog.ErrorContext(ctx, "create goods return: receipt failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if resolved.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(resolved.ProjectID.Int64)) {
			return
		}
		grn = resolved
	default:
		httpx.WriteBadRequest(w, "goods_receipt_public_id is required")
		return
	}
	if grn.Status != "posted" {
		httpx.WriteError(w, http.StatusConflict, "only a posted goods receipt can be returned against")
		return
	}

	returnDate, err := parseDateField("return_date", stringValue(req.ReturnDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !returnDate.Valid {
		returnDate = sql.NullTime{Time: tenantNow(), Valid: true}
	}

	var newID uint64
	var lineCount int
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesGRT, "")
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreateGoodsReturn(ctx, db.CreateGoodsReturnParams{
			PublicID: pub, CompanyID: scope.CompanyID, ReturnNumber: number,
			GrnID: grn.ID, SupplierID: grn.SupplierID, ReturnDate: returnDate.Time,
			Reason: reason, Notes: nullIfBlank(stringValue(req.Notes)),
		})
		if err != nil {
			return err
		}
		returnID, err := insertID(res)
		if err != nil {
			return err
		}
		for i, in := range req.Lines {
			if in.GrnLineID == 0 {
				return errf("line %d: grn_line_id is required", i+1)
			}
			grnLine, err := q.GetGoodsReceiptLine(ctx, db.GetGoodsReceiptLineParams{
				CompanyID: scope.CompanyID, ID: in.GrnLineID,
			})
			if errors.Is(err, sql.ErrNoRows) {
				return errf("line %d: unknown receipt line", i+1)
			}
			if err != nil {
				return err
			}
			if grnLine.GrnID != grn.ID {
				return errf("line %d: that line belongs to another receipt", i+1)
			}
			qty, err := parseDecimalField("quantity", in.Quantity)
			if err != nil {
				return errf("line %d: %s", i+1, err.Error())
			}
			if !qty.IsPositive() {
				return errf("line %d: quantity must be a positive number", i+1)
			}
			alreadyRaw, err := q.SumGoodsReturnedForGRNLine(ctx, db.SumGoodsReturnedForGRNLineParams{
				CompanyID: scope.CompanyID, GrnLineID: grnLine.ID,
			})
			if err != nil {
				return err
			}
			remaining := decVal(grnLine.QuantityAccepted).Sub(decVal(numStr(alreadyRaw)))
			if qty.GreaterThan(remaining) {
				return errf("line %d: only %s of the accepted quantity remains returnable", i+1, remaining.StringFixed(3))
			}
			if _, err := q.InsertGoodsReturnLine(ctx, db.InsertGoodsReturnLineParams{
				CompanyID: scope.CompanyID, ReturnID: returnID, GrnLineID: grnLine.ID,
				Quantity: qtyStr(qty), Reason: nullIfBlank(stringValue(in.Reason)),
			}); err != nil {
				return err
			}
		}
		newID = returnID
		lineCount = len(req.Lines)
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "create goods return: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionGrtCreate, EntityGoodsReturn, "",
		map[string]interface{}{"goods_receipt": publicID(grn.PublicID), "lines": lineCount})
	stored, err := h.q.GetGoodsReturn(ctx, db.GetGoodsReturnParams{
		CompanyID: scope.CompanyID, ID: newID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.goodsReturnViewFor(ctx, w, scope, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// ListGoodsReturns GET /v1/goods-returns
func (h *ProjectsHandler) ListGoodsReturns(w http.ResponseWriter, r *http.Request) {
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
	filters := db.ListGoodsReturnsParams{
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
	rows, err := h.q.ListGoodsReturns(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list goods returns: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountGoodsReturns(ctx, db.CountGoodsReturnsParams{
		CompanyID: filters.CompanyID, ProjectID: filters.ProjectID, SupplierID: filters.SupplierID,
		Status: filters.Status, ViewAll: filters.ViewAll, MemberUserID: filters.MemberUserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count goods returns: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	items := make([]goodsReturnView, 0, len(rows))
	for _, row := range rows {
		items = append(items, goodsReturnListToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"goods_returns": items}, httpx.NewPagination(page.Limit, page.Offset, total))
}
