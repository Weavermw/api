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

// Phase 4C: purchase requisitions (doc 7.2, 8.2).
//
// A requisition is built from approved material-request lines (requests
// merge, lines split) or written directly for office purchases or site
// deliveries. qty_converted on the material request line updates in the same
// transaction that creates the requisition lines, so a quantity can never be
// requisitioned twice.

type prLineInput struct {
	CatalogItemPublicID *string `json:"catalog_item_public_id"`
	BudgetLinePublicID  *string `json:"budget_line_public_id"`
	Description         string  `json:"description"`
	Unit                string  `json:"unit"`
	Quantity            string  `json:"quantity"`
	EstimatedRate       *string `json:"estimated_rate"`
}

type prRequest struct {
	ProjectPublicID *string       `json:"project_public_id"`
	SitePublicID    *string       `json:"site_public_id"`
	RequiredDate    *string       `json:"required_date"`
	Purpose         string        `json:"purpose"`
	Lines           []prLineInput `json:"lines"`
}

type prFromRequestsLine struct {
	MaterialRequestLineID uint64 `json:"material_request_line_id"`
	Quantity              string `json:"quantity"`
}

type prFromRequestsRequest struct {
	ProjectPublicID *string              `json:"project_public_id"`
	RequiredDate    *string              `json:"required_date"`
	Purpose         string               `json:"purpose"`
	Lines           []prFromRequestsLine `json:"lines"`
}

type prLineView struct {
	ID                    uint64 `json:"id"`
	LineNo                int32  `json:"line_no"`
	MaterialRequestLineID any    `json:"material_request_line_id"`
	MaterialRequestNumber any    `json:"material_request_number"`
	BudgetLineID          any    `json:"budget_line_id"`
	CatalogItemID         any    `json:"catalog_item_id"`
	CatalogItemCode       any    `json:"catalog_item_code"`
	Description           string `json:"description"`
	UnitCode              any    `json:"unit_code"`
	UnitName              any    `json:"unit_name"`
	Quantity              string `json:"quantity"`
	EstimatedRate         any    `json:"estimated_rate"`
	QtyOrdered            string `json:"qty_ordered"`
	Status                string `json:"status"`
}

func bytesToString(v any) any {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return v
}

type prView struct {
	PublicID          string             `json:"public_id"`
	RequisitionNumber string             `json:"requisition_number"`
	ProjectNumber     any                `json:"project_number"`
	ProjectName       any                `json:"project_name"`
	RequestedByName   any                `json:"requested_by_name"`
	RequestDate       string             `json:"request_date"`
	RequiredDate      any                `json:"required_date"`
	Purpose           string             `json:"purpose"`
	EstimatedTotal    string             `json:"estimated_total"`
	Status            string             `json:"status"`
	ProcurementMethod any                `json:"procurement_method"`
	ApprovalRequestID any                `json:"approval_request_id"`
	RejectionReason   any                `json:"rejection_reason"`
	LineCount         int64              `json:"line_count"`
	SiteRequestNumber any                `json:"site_request_number"`
	SiteRequestTitle  any                `json:"site_request_title"`
	SitePublicID      any                `json:"site_public_id"`
	SiteName          any                `json:"site_name"`
	OpenRfqPublicID   any                `json:"open_rfq_public_id"`
	Lines             []prLineView       `json:"lines,omitempty"`
	SiteRequest       *prSiteRequestView `json:"site_request,omitempty"`
	CreatedAt         string             `json:"created_at"`
}

type prSiteRequestItemView struct {
	ItemNumber  int32  `json:"item_number"`
	Description string `json:"description"`
	Quantity    string `json:"quantity"`
	UnitCode    string `json:"unit_code"`
}

type prSiteRequestView struct {
	PublicID      string                  `json:"public_id"`
	RequestNumber string                  `json:"request_number"`
	Title         string                  `json:"title"`
	Description   string                  `json:"description"`
	Status        string                  `json:"status"`
	RequiredBy    any                     `json:"required_by"`
	SitePublicID  any                     `json:"site_public_id"`
	SiteName      any                     `json:"site_name"`
	Items         []prSiteRequestItemView `json:"items"`
}

func prLineToView(row db.ListPurchaseRequisitionLinesRow) prLineView {
	return prLineView{
		ID: row.ID, LineNo: row.LineNo,
		MaterialRequestLineID: nullInt(row.MaterialRequestLineID),
		MaterialRequestNumber: nullStr(row.MaterialRequestNumber),
		BudgetLineID:          nullInt(row.BudgetLineID),
		CatalogItemID:         nullInt(row.CatalogItemID),
		CatalogItemCode:       nullStr(row.CatalogItemCode),
		Description:           row.Description,
		UnitCode:              nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
		Quantity: row.Quantity, EstimatedRate: nullStr(row.EstimatedRate),
		QtyOrdered: row.QtyOrdered, Status: row.Status,
	}
}

func prListToView(row db.ListPurchaseRequisitionsRow) prView {
	return prView{
		PublicID: publicID(row.PublicID), RequisitionNumber: row.RequisitionNumber,
		ProjectNumber: nullStr(row.ProjectNumber), ProjectName: nullStr(row.ProjectName),
		RequestedByName: bytesToString(row.RequestedByName),
		RequestDate:     row.RequestDate.Format("2006-01-02"),
		RequiredDate:    nullDate(row.RequiredDate),
		Purpose:         row.Purpose, EstimatedTotal: row.EstimatedTotal,
		Status: row.Status, ProcurementMethod: nullStr(row.ProcurementMethod),
		ApprovalRequestID: nullInt(row.ApprovalRequestID),
		RejectionReason:   nullStr(row.RejectionReason), LineCount: row.LineCount,
		SiteRequestNumber: nullStr(row.SiteRequestNumber), SiteRequestTitle: nullStr(row.SiteRequestTitle),
		SitePublicID: strOrNil(row.SitePublicID), SiteName: nullStr(row.SiteName),
		OpenRfqPublicID: strOrNil(row.OpenRfqPublicID),
		CreatedAt:       row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

func (h *ProjectsHandler) requisitionView(ctx context.Context, w http.ResponseWriter,
	pr db.PurchaseRequisition, withLines bool) (prView, bool) {
	row, err := h.q.GetPurchaseRequisitionDetail(ctx, db.GetPurchaseRequisitionDetailParams{
		CompanyID: pr.CompanyID, ID: pr.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return prView{}, false
	}
	view := prView{
		PublicID: publicID(row.PublicID), RequisitionNumber: row.RequisitionNumber,
		ProjectNumber: nullStr(row.ProjectNumber), ProjectName: nullStr(row.ProjectName),
		RequestedByName: bytesToString(row.RequestedByName),
		RequestDate:     row.RequestDate.Format("2006-01-02"),
		RequiredDate:    nullDate(row.RequiredDate),
		Purpose:         row.Purpose, EstimatedTotal: row.EstimatedTotal,
		Status: row.Status, ProcurementMethod: nullStr(row.ProcurementMethod),
		ApprovalRequestID: nullInt(row.ApprovalRequestID),
		RejectionReason:   nullStr(row.RejectionReason),
		SitePublicID:      strOrNil(row.SitePublicID),
		SiteName:          nullStr(row.SiteName),
		CreatedAt:         row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
	if pr.SiteRequestID.Valid {
		if sr, err := h.q.GetSiteRequestByID(ctx, db.GetSiteRequestByIDParams{
			CompanyID: pr.CompanyID, ID: uint64(pr.SiteRequestID.Int64),
		}); err == nil {
			items, _ := h.q.ListSiteRequestItems(ctx, db.ListSiteRequestItemsParams{
				CompanyID: pr.CompanyID, RequestID: sr.ID,
			})
			view.SiteRequest = &prSiteRequestView{
				PublicID: publicID(sr.PublicID), RequestNumber: sr.RequestNumber,
				Title: sr.Title, Description: sr.Description, Status: sr.Status,
				RequiredBy: nullDate(sr.RequiredBy), Items: []prSiteRequestItemView{},
			}
			if sr.SiteID != 0 {
				if site, serr := h.q.GetProjectSite(ctx, db.GetProjectSiteParams{
					CompanyID: pr.CompanyID, ID: sr.SiteID,
				}); serr == nil {
					view.SiteRequest.SitePublicID = publicID(site.PublicID)
					view.SiteRequest.SiteName = site.Name
				}
			}
			for _, it := range items {
				view.SiteRequest.Items = append(view.SiteRequest.Items, prSiteRequestItemView{
					ItemNumber: it.ItemNumber, Description: it.Description,
					Quantity: it.Quantity, UnitCode: it.UnitCode,
				})
			}
		}
	}
	if withLines {
		lineRows, err := h.q.ListPurchaseRequisitionLines(ctx, db.ListPurchaseRequisitionLinesParams{
			CompanyID: pr.CompanyID, RequisitionID: pr.ID,
		})
		if err != nil {
			httpx.WriteInternalError(w)
			return prView{}, false
		}
		for _, l := range lineRows {
			view.Lines = append(view.Lines, prLineToView(l))
		}
		view.LineCount = int64(len(lineRows))
	}
	return view, true
}

// resolveRequisition loads a requisition and applies the project data scope
// when the requisition is project-linked. Office purchases are open to every
// holder of the route permission (doc 11).
func (h *ProjectsHandler) resolveRequisition(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.PurchaseRequisition, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.PurchaseRequisition{}, false
	}
	pr, err := h.q.GetPurchaseRequisitionByPublicID(ctx, db.GetPurchaseRequisitionByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "purchase requisition")
			return db.PurchaseRequisition{}, false
		}
		httpx.WriteInternalError(w)
		return db.PurchaseRequisition{}, false
	}
	if pr.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(pr.ProjectID.Int64)) {
		return db.PurchaseRequisition{}, false
	}
	return pr, true
}

// parsePRLines validates direct requisition lines (same rules as MR lines).
func (h *ProjectsHandler) parsePRLines(ctx context.Context, q *db.Queries, companyID uint64,
	projectID sql.NullInt64, inputs []prLineInput) ([]mrParsedLine, error) {
	if len(inputs) == 0 {
		return nil, errf("at least one line is required")
	}
	parsed := make([]mrParsedLine, 0, len(inputs))
	for i, in := range inputs {
		desc := strings.TrimSpace(in.Description)
		if desc == "" {
			return nil, errf("line %d has no description", i+1)
		}
		code := strings.ToUpper(strings.TrimSpace(in.Unit))
		unit, err := q.GetUnitByCode(ctx, db.GetUnitByCodeParams{
			Code: code, CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
		})
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errf("line %d: unknown unit %s", i+1, code)
		}
		if err != nil {
			return nil, err
		}
		qty, err := decimal.NewFromString(strings.TrimSpace(in.Quantity))
		if err != nil || !qty.IsPositive() {
			return nil, errf("line %d: quantity must be a positive number", i+1)
		}
		line := mrParsedLine{Description: desc, UnitID: unit.ID, Quantity: qty}
		if raw := stringValue(in.EstimatedRate); raw != "" {
			rate, err := decimal.NewFromString(raw)
			if err != nil || rate.IsNegative() {
				return nil, errf("line %d: estimated rate must be a non-negative number", i+1)
			}
			line.EstimatedRate = sql.NullString{String: rateStr(rate), Valid: true}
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
			if !projectID.Valid || uint64(projectID.Int64) != bl.ProjectID {
				return nil, errf("line %d: budget line belongs to another project", i+1)
			}
			line.BudgetLineID = sql.NullInt64{Int64: int64(bl.ID), Valid: true}
		}
		parsed = append(parsed, line)
	}
	return parsed, nil
}

func prEstimatedTotal(lines []mrParsedLine) string {
	total := decimal.Zero
	for _, l := range lines {
		if l.EstimatedRate.Valid {
			total = total.Add(l.Quantity.Mul(decVal(l.EstimatedRate.String)))
		}
	}
	return moneyStr(total)
}

func (h *ProjectsHandler) insertPRLines(ctx context.Context, q *db.Queries, companyID,
	requisitionID uint64, lines []mrParsedLine) error {
	for i, l := range lines {
		if _, err := q.InsertPurchaseRequisitionLine(ctx, db.InsertPurchaseRequisitionLineParams{
			CompanyID: companyID, RequisitionID: requisitionID, LineNo: int32(i + 1),
			MaterialRequestLineID: sql.NullInt64{},
			BudgetLineID:          l.BudgetLineID, CatalogItemID: l.CatalogItemID,
			Description: l.Description, UnitID: l.UnitID,
			Quantity: qtyStr(l.Quantity), EstimatedRate: l.EstimatedRate,
		}); err != nil {
			return err
		}
	}
	return nil
}

// CreatePurchaseRequisition POST /v1/requisitions - a direct requisition,
// optionally linked to a project and delivery site.
func (h *ProjectsHandler) CreatePurchaseRequisition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req prRequest
	if !decodeBody(w, r, &req) {
		return
	}
	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" {
		httpx.WriteBadRequest(w, "purpose is required")
		return
	}
	var projectID sql.NullInt64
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
	var siteID sql.NullInt64
	if raw := stringValue(req.SitePublicID); raw != "" {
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
		if !projectID.Valid {
			if !h.canSeeProject(ctx, w, scope, site.ProjectID) {
				return
			}
			projectID = sql.NullInt64{Int64: int64(site.ProjectID), Valid: true}
		}
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	requiredDate, err := parseDateField("required_date", stringValue(req.RequiredDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	var lines []mrParsedLine
	var newID uint64
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		parsed, err := h.parsePRLines(ctx, q, scope.CompanyID, projectID, req.Lines)
		if err != nil {
			return err
		}
		lines = parsed
		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesPR, "")
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreatePurchaseRequisition(ctx, db.CreatePurchaseRequisitionParams{
			PublicID: pub, CompanyID: scope.CompanyID, RequisitionNumber: number,
			ProjectID: projectID, SiteID: siteID, RequestedByUserID: scope.UserID,
			RequestDate: tenantNow(), RequiredDate: requiredDate,
			Purpose: purpose, EstimatedTotal: prEstimatedTotal(lines),
		})
		if err != nil {
			return err
		}
		id, err := insertID(res)
		if err != nil {
			return err
		}
		if err := h.insertPRLines(ctx, q, scope.CompanyID, id, lines); err != nil {
			return err
		}
		newID = id
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "create requisition: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPRCreate, EntityPurchaseRequisition, "",
		map[string]interface{}{"lines": len(lines)})
	stored, err := h.q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
		CompanyID: scope.CompanyID, ID: newID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.requisitionView(ctx, w, stored, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// CreateRequisitionFromRequests POST /v1/requisitions/from-requests
// Merges approved material-request lines into one requisition. Several
// requests can merge and one request can split; every chosen quantity moves
// qty_converted on the source line in this same transaction (doc 8.2).
func (h *ProjectsHandler) CreateRequisitionFromRequests(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req prFromRequestsRequest
	if !decodeBody(w, r, &req) {
		return
	}
	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" {
		httpx.WriteBadRequest(w, "purpose is required")
		return
	}
	requiredDate, err := parseDateField("required_date", stringValue(req.RequiredDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	var newID uint64
	var totalLines int
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if len(req.Lines) == 0 {
			return errf("select at least one material request line")
		}
		touchedRequests := make(map[uint64]bool)
		projectID := sql.NullInt64{}
		siteID := sql.NullInt64{}
		sourceSiteSet := false
		type chosen struct {
			line db.MaterialRequestLine
			qty  decimal.Decimal
		}
		var picks []chosen
		total := decimal.Zero
		for i, in := range req.Lines {
			ml, err := q.GetMaterialRequestLine(ctx, db.GetMaterialRequestLineParams{
				CompanyID: scope.CompanyID, ID: in.MaterialRequestLineID,
			})
			if errors.Is(err, sql.ErrNoRows) {
				return errf("line %d: unknown material request line", i+1)
			}
			if err != nil {
				return err
			}
			mr, err := q.GetMaterialRequest(ctx, db.GetMaterialRequestParams{
				CompanyID: scope.CompanyID, ID: ml.RequestID,
			})
			if err != nil {
				return err
			}
			if mr.Status != "approved" && mr.Status != "partially_converted" && mr.Status != "converted" {
				return errf("line %d: request %s is not approved", i+1, mr.RequestNumber)
			}
			visible, err := h.canSeeProjectInTx(ctx, q, scope, mr.ProjectID)
			if err != nil {
				return err
			}
			if !visible {
				return errf("line %d: you are not a member of that project", i+1)
			}
			if mr.ProjectID != uint64(projectID.Int64) && projectID.Valid {
				return errf("all lines must belong to the same project")
			}
			if !projectID.Valid {
				projectID = sql.NullInt64{Int64: int64(mr.ProjectID), Valid: true}
			}
			if !sourceSiteSet {
				siteID = mr.SiteID
				sourceSiteSet = true
			} else if siteID.Valid != mr.SiteID.Valid ||
				(siteID.Valid && siteID.Int64 != mr.SiteID.Int64) {
				return errf("all lines must belong to the same delivery site; split requests for different sites")
			}
			qty, err := decimal.NewFromString(strings.TrimSpace(in.Quantity))
			if err != nil || !qty.IsPositive() {
				return errf("line %d: quantity must be a positive number", i+1)
			}
			remaining := decVal(ml.Quantity).Sub(decVal(ml.QtyConverted))
			if qty.GreaterThan(remaining) {
				return errf("line %d: only %s is still available", i+1, remaining.StringFixed(3))
			}
			picks = append(picks, chosen{line: ml, qty: qty})
			if ml.EstimatedRate.Valid {
				total = total.Add(qty.Mul(decVal(ml.EstimatedRate.String)))
			}
			touchedRequests[mr.ID] = true
		}

		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesPR, "")
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreatePurchaseRequisition(ctx, db.CreatePurchaseRequisitionParams{
			PublicID: pub, CompanyID: scope.CompanyID, RequisitionNumber: number,
			ProjectID: projectID, SiteID: siteID, RequestedByUserID: scope.UserID,
			RequestDate: tenantNow(), RequiredDate: requiredDate,
			Purpose: purpose, EstimatedTotal: moneyStr(total),
		})
		if err != nil {
			return err
		}
		requisitionID, err := insertID(res)
		if err != nil {
			return err
		}

		for i, p := range picks {
			ml := p.line
			delta := qtyStr(p.qty)
			if err := q.AddMaterialRequestLineConverted(ctx, db.AddMaterialRequestLineConvertedParams{
				Delta: delta, CompanyID: scope.CompanyID, ID: ml.ID,
			}); err != nil {
				return err
			}
			if _, err := q.InsertPurchaseRequisitionLine(ctx, db.InsertPurchaseRequisitionLineParams{
				CompanyID: scope.CompanyID, RequisitionID: requisitionID, LineNo: int32(i + 1),
				MaterialRequestLineID: sql.NullInt64{Int64: int64(ml.ID), Valid: true},
				BudgetLineID:          ml.BudgetLineID, CatalogItemID: ml.CatalogItemID,
				Description: ml.Description, UnitID: ml.UnitID,
				Quantity: delta, EstimatedRate: ml.EstimatedRate,
			}); err != nil {
				return err
			}
		}

		// Approved requests that now carry converted quantity move to
		// partially_converted (or converted when every line is spent).
		for requestID := range touchedRequests {
			lines, err := q.ListMaterialRequestLines(ctx, db.ListMaterialRequestLinesParams{
				CompanyID: scope.CompanyID, RequestID: requestID,
			})
			if err != nil {
				return err
			}
			anyConverted, allConverted, anyOpen := false, true, false
			for _, l := range lines {
				if l.Status == "cancelled" {
					continue
				}
				anyOpen = true
				if decVal(l.QtyConverted).IsPositive() {
					anyConverted = true
				}
				if decVal(l.QtyConverted).LessThan(decVal(l.Quantity)) {
					allConverted = false
				}
			}
			next := ""
			switch {
			case allConverted && anyOpen:
				next = "converted"
			case anyConverted:
				next = "partially_converted"
			}
			if next != "" {
				if err := q.SetMaterialRequestOutcome(ctx, db.SetMaterialRequestOutcomeParams{
					Status: next, RejectionReason: sql.NullString{},
					CompanyID: scope.CompanyID, ID: requestID,
				}); err != nil {
					return err
				}
			}
		}
		newID = requisitionID
		totalLines = len(picks)
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "requisition from requests: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPRCreate, EntityPurchaseRequisition, "",
		map[string]interface{}{"from_material_request_lines": totalLines})
	stored, err := h.q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
		CompanyID: scope.CompanyID, ID: newID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.requisitionView(ctx, w, stored, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// ListRequisitions GET /v1/requisitions
func (h *ProjectsHandler) ListRequisitions(w http.ResponseWriter, r *http.Request) {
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
	var projectID sql.NullInt64
	if raw := strings.TrimSpace(first(r.URL.Query(), "project")); raw != "" {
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
		projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	status := nullIfBlank(strings.TrimSpace(first(r.URL.Query(), "status")))
	search := nullIfBlank(strings.TrimSpace(first(r.URL.Query(), "search")))
	viewAll, memberUserID := h.projectScope(ctx, scope)

	rows, err := h.q.ListPurchaseRequisitions(ctx, db.ListPurchaseRequisitionsParams{
		CompanyID: scope.CompanyID, ProjectID: projectID, Status: status, Search: search,
		ViewAll: viewAll, MemberUserID: sql.NullInt64{Int64: int64(memberUserID), Valid: true},
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list requisitions: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountPurchaseRequisitions(ctx, db.CountPurchaseRequisitionsParams{
		CompanyID: scope.CompanyID, ProjectID: projectID, Status: status, Search: search,
		ViewAll: viewAll, MemberUserID: sql.NullInt64{Int64: int64(memberUserID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "list requisitions: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	views := make([]prView, 0, len(rows))
	for _, row := range rows {
		views = append(views, prListToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"requisitions": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetRequisition GET /v1/requisitions/{public_id}
func (h *ProjectsHandler) GetRequisition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pr, ok := h.resolveRequisition(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.requisitionView(ctx, w, pr, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// UpdateRequisition PATCH /v1/requisitions/{public_id}
// Draft only. The lines can only be replaced while none of them is linked to
// a material request - that link is what keeps qty_converted honest.
func (h *ProjectsHandler) UpdateRequisition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pr, ok := h.resolveRequisition(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req prRequest
	if !decodeBody(w, r, &req) {
		return
	}
	purpose := strings.TrimSpace(req.Purpose)
	if purpose == "" {
		httpx.WriteBadRequest(w, "purpose is required")
		return
	}
	requiredDate := pr.RequiredDate
	if req.RequiredDate != nil {
		parsed, err := parseDateField("required_date", *req.RequiredDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		requiredDate = parsed
	}
	projectID := pr.ProjectID
	if req.ProjectPublicID != nil {
		raw := strings.TrimSpace(*req.ProjectPublicID)
		if raw == "" {
			projectID = sql.NullInt64{}
		} else {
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
	}
	siteID := pr.SiteID
	if req.SitePublicID != nil {
		raw := strings.TrimSpace(*req.SitePublicID)
		if raw == "" {
			siteID = sql.NullInt64{}
		} else {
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
			if !projectID.Valid {
				if !h.canSeeProject(ctx, w, scope, site.ProjectID) {
					return
				}
				projectID = sql.NullInt64{Int64: int64(site.ProjectID), Valid: true}
			}
			siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
		}
	}
	if siteID.Valid {
		site, err := h.q.GetProjectSite(ctx, db.GetProjectSiteParams{
			CompanyID: scope.CompanyID, ID: uint64(siteID.Int64),
		})
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}
		if !projectID.Valid || site.ProjectID != uint64(projectID.Int64) {
			httpx.WriteBadRequest(w, "delivery site must belong to the selected project")
			return
		}
	}

	var lines []mrParsedLine
	replaceLines := req.Lines != nil
	if replaceLines {
		var perr error
		lines, perr = func() ([]mrParsedLine, error) {
			var out []mrParsedLine
			err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
				parsed, err := h.parsePRLines(ctx, q, scope.CompanyID, projectID, req.Lines)
				if err != nil {
					return err
				}
				out = parsed
				return nil
			})
			return out, err
		}()
		if perr != nil {
			var ue *boqUserError
			if errors.As(perr, &ue) {
				httpx.WriteBadRequest(w, ue.Error())
				return
			}
			httpx.WriteInternalError(w)
			return
		}
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		lineRows, err := q.ListPurchaseRequisitionLines(ctx, db.ListPurchaseRequisitionLinesParams{
			CompanyID: scope.CompanyID, RequisitionID: pr.ID,
		})
		if err != nil {
			return err
		}
		if replaceLines {
			for _, l := range lineRows {
				if l.MaterialRequestLineID.Valid {
					return errf("lines built from material requests cannot be replaced")
				}
			}
			total := prEstimatedTotal(lines)
			if err := q.UpdatePurchaseRequisitionHeader(ctx, db.UpdatePurchaseRequisitionHeaderParams{
				ProjectID: projectID, SiteID: siteID, RequestDate: pr.RequestDate, RequiredDate: requiredDate,
				Purpose: purpose, EstimatedTotal: total,
				CompanyID: scope.CompanyID, ID: pr.ID,
			}); err != nil {
				return errf("only a draft requisition can be edited")
			}
			if err := q.DeletePurchaseRequisitionLines(ctx, db.DeletePurchaseRequisitionLinesParams{
				CompanyID: scope.CompanyID, RequisitionID: pr.ID,
			}); err != nil {
				return err
			}
			return h.insertPRLines(ctx, q, scope.CompanyID, pr.ID, lines)
		}
		if err := q.UpdatePurchaseRequisitionHeader(ctx, db.UpdatePurchaseRequisitionHeaderParams{
			ProjectID: projectID, SiteID: siteID, RequestDate: pr.RequestDate, RequiredDate: requiredDate,
			Purpose: purpose, EstimatedTotal: pr.EstimatedTotal,
			CompanyID: scope.CompanyID, ID: pr.ID,
		}); err != nil {
			return errf("only a draft requisition can be edited")
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "update requisition: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPRUpdate, EntityPurchaseRequisition, publicID(pr.PublicID), nil)
	stored, err := h.q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
		CompanyID: scope.CompanyID, ID: pr.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.requisitionView(ctx, w, stored, true)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// SubmitRequisition POST /v1/requisitions/{public_id}/submit
// The estimated total is recomputed from the lines, the policy rule for that
// amount is stamped as the procurement method, and the approval engine takes
// over from there (doc 8.2).
func (h *ProjectsHandler) SubmitRequisition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pr, ok := h.resolveRequisition(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}

	var approvalPublic, outcome string
	var approvalReq db.ApprovalRequest
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		stored, err := q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
			CompanyID: scope.CompanyID, ID: pr.ID,
		})
		if err != nil {
			return err
		}
		if stored.Status != "draft" && stored.Status != "returned" {
			return errf("only a draft or returned requisition can be submitted")
		}
		lineRows, err := q.ListPurchaseRequisitionLines(ctx, db.ListPurchaseRequisitionLinesParams{
			CompanyID: scope.CompanyID, RequisitionID: stored.ID,
		})
		if err != nil {
			return err
		}
		if len(lineRows) == 0 {
			return errf("the requisition has no lines")
		}
		total := decimal.Zero
		for _, l := range lineRows {
			if l.Status == "cancelled" {
				continue
			}
			if l.EstimatedRate.Valid {
				total = total.Add(decVal(l.Quantity).Mul(decVal(l.EstimatedRate.String)))
			}
		}
		amount := moneyStr(total)
		if err := q.UpdatePurchaseRequisitionHeader(ctx, db.UpdatePurchaseRequisitionHeaderParams{
			ProjectID: stored.ProjectID, RequestDate: stored.RequestDate,
			RequiredDate: stored.RequiredDate, Purpose: stored.Purpose,
			EstimatedTotal: amount, CompanyID: scope.CompanyID, ID: stored.ID,
		}); err != nil {
			return errf("only a draft requisition can be submitted")
		}

		policy, err := h.policyForAmount(ctx, q, scope.CompanyID, amount)
		if err != nil {
			return err
		}
		if policy.found {
			if err := q.SetPurchaseRequisitionMethod(ctx, db.SetPurchaseRequisitionMethodParams{
				ProcurementMethod: nullIfBlank(policy.method),
				CompanyID:         scope.CompanyID, ID: stored.ID,
			}); err != nil {
				return err
			}
		}

		request, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntityPurchaseRequisition, stored.ID, stored.ProjectID, amount)
		if err != nil {
			return err
		}
		approvalReq = request
		outcome = request.Status
		if request.Status != "approved" {
			if err := q.SetPurchaseRequisitionApprovalRequest(ctx, db.SetPurchaseRequisitionApprovalRequestParams{
				ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
				CompanyID:         scope.CompanyID, ID: stored.ID,
			}); err != nil {
				return err
			}
		}
		approvalPublic = publicID(request.PublicID)
		return nil
	})
	if err != nil {
		if writeApprovalRuleError(w, err) {
			return
		}
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "submit requisition: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPRSubmit, EntityPurchaseRequisition, publicID(pr.PublicID),
		map[string]interface{}{"approval": approvalPublic})
	if approvalReq.Status == "pending" {
		h.notifyApprovalRequested(ctx, scope, approvalReq)
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{
		"status": outcome, "approval_request_id": approvalPublic,
	})
}

// CancelRequisition POST /v1/requisitions/{public_id}/cancel
// Cancelling releases the qty_converted the requisition reserved on the
// material request lines (doc 7.2). Not possible once anything was ordered.
func (h *ProjectsHandler) CancelRequisition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pr, ok := h.resolveRequisition(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if pr.Status != "draft" && pr.Status != "approved" {
		httpx.WriteError(w, http.StatusConflict, "only a draft or approved requisition can be cancelled")
		return
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		lineRows, err := q.ListPurchaseRequisitionLines(ctx, db.ListPurchaseRequisitionLinesParams{
			CompanyID: scope.CompanyID, RequisitionID: pr.ID,
		})
		if err != nil {
			return err
		}
		released := make(map[uint64]decimal.Decimal)
		for _, l := range lineRows {
			if decVal(l.QtyOrdered).IsPositive() {
				return errf("lines of this requisition are already on a purchase order")
			}
			if l.MaterialRequestLineID.Valid {
				id := uint64(l.MaterialRequestLineID.Int64)
				released[id] = released[id].Add(decVal(l.Quantity))
			}
		}
		for mrLineID, qty := range released {
			if err := q.AddMaterialRequestLineConverted(ctx, db.AddMaterialRequestLineConvertedParams{
				Delta: qtyStr(qty.Neg()), CompanyID: scope.CompanyID, ID: mrLineID,
			}); err != nil {
				return err
			}
		}
		if err := q.SetPurchaseRequisitionOutcome(ctx, db.SetPurchaseRequisitionOutcomeParams{
			Status: "cancelled", RejectionReason: nullIfBlank("cancelled by user"),
			CompanyID: scope.CompanyID, ID: pr.ID,
		}); err != nil {
			return err
		}
		requestIDs := make(map[uint64]bool)
		for _, l := range lineRows {
			if l.MaterialRequestLineID.Valid {
				ml, err := q.GetMaterialRequestLine(ctx, db.GetMaterialRequestLineParams{
					CompanyID: scope.CompanyID, ID: uint64(l.MaterialRequestLineID.Int64),
				})
				if err != nil {
					return err
				}
				requestIDs[ml.RequestID] = true
			}
		}
		for requestID := range requestIDs {
			lines, err := q.ListMaterialRequestLines(ctx, db.ListMaterialRequestLinesParams{
				CompanyID: scope.CompanyID, RequestID: requestID,
			})
			if err != nil {
				return err
			}
			anyConverted, allConverted, anyOpen := false, true, false
			for _, l := range lines {
				if l.Status == "cancelled" {
					continue
				}
				anyOpen = true
				if decVal(l.QtyConverted).IsPositive() {
					anyConverted = true
				}
				if decVal(l.QtyConverted).LessThan(decVal(l.Quantity)) {
					allConverted = false
				}
			}
			next := ""
			switch {
			case !anyConverted && anyOpen:
				next = "approved"
			case allConverted && anyOpen:
				next = "converted"
			case anyConverted:
				next = "partially_converted"
			}
			if next != "" {
				if err := q.SetMaterialRequestOutcome(ctx, db.SetMaterialRequestOutcomeParams{
					Status: next, RejectionReason: sql.NullString{},
					CompanyID: scope.CompanyID, ID: requestID,
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "cancel requisition: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPRCancel, EntityPurchaseRequisition, publicID(pr.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// applyPurchaseRequisitionOutcome writes the approval verdict back.
func (h *ProjectsHandler) applyPurchaseRequisitionOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string, comment string) error {

	switch status {
	case "approved":
		return q.SetPurchaseRequisitionOutcome(ctx, db.SetPurchaseRequisitionOutcomeParams{
			Status: "approved", RejectionReason: sql.NullString{},
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
	case "rejected":
		return q.SetPurchaseRequisitionOutcome(ctx, db.SetPurchaseRequisitionOutcomeParams{
			Status: "rejected", RejectionReason: sql.NullString{},
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
	case "returned":
		// Sent back to the requester with the approver's comment; the row stays
		// visible in Procurement as 'returned' until it is edited and resubmitted.
		return q.SetPurchaseRequisitionOutcome(ctx, db.SetPurchaseRequisitionOutcomeParams{
			Status:          "returned",
			RejectionReason: sql.NullString{String: comment, Valid: comment != ""},
			CompanyID:       request.CompanyID, ID: request.EntityID,
		})
	case "cancelled":
		return q.SetPurchaseRequisitionOutcome(ctx, db.SetPurchaseRequisitionOutcomeParams{
			Status: "draft", RejectionReason: sql.NullString{},
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
	default:
		return nil
	}
}
