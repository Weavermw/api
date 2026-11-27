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
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4C: material requests (doc 7.1, 8.1).
//
// draft -> submitted -> approved | rejected -> partially_converted ->
// converted. Submitting runs the budget check (doc 9.2) for every mapped
// line and flags unbudgeted ones; conversion happens when a requisition is
// built from approved lines (projects_pr_handler.go).

var mrPriorities = map[string]bool{"low": true, "normal": true, "urgent": true}

type mrLineInput struct {
	BudgetLinePublicID  *string `json:"budget_line_public_id"`
	CatalogItemPublicID *string `json:"catalog_item_public_id"`
	Description         string  `json:"description"`
	Unit                string  `json:"unit"`
	Quantity            string  `json:"quantity"`
	EstimatedRate       *string `json:"estimated_rate"`
	Notes               *string `json:"notes"`
}

type mrRequest struct {
	ProjectPublicID  *string       `json:"project_public_id"`
	SitePublicID     *string       `json:"site_public_id"`
	RequiredDate     *string       `json:"required_date"`
	Priority         *string       `json:"priority"`
	Reason           *string       `json:"reason"`
	DocumentPublicID *string       `json:"document_public_id"`
	Lines            []mrLineInput `json:"lines"`
}

type mrLineView struct {
	ID                uint64 `json:"id"`
	LineNo            int32  `json:"line_no"`
	BudgetLineID      any    `json:"budget_line_id"`
	BudgetDescription any    `json:"budget_line_description"`
	SourceItemNumber  any    `json:"source_item_number"`
	CatalogItemID     any    `json:"catalog_item_id"`
	CatalogItemCode   any    `json:"catalog_item_code"`
	Description       string `json:"description"`
	UnitCode          any    `json:"unit_code"`
	UnitName          any    `json:"unit_name"`
	Quantity          string `json:"quantity"`
	EstimatedRate     any    `json:"estimated_rate"`
	IsUnbudgeted      bool   `json:"is_unbudgeted"`
	QtyConverted      string `json:"qty_converted"`
	Status            string `json:"status"`
	Notes             any    `json:"notes"`
}

type mrView struct {
	PublicID          string       `json:"public_id"`
	RequestNumber     string       `json:"request_number"`
	ProjectNumber     any          `json:"project_number"`
	ProjectName       any          `json:"project_name"`
	SiteID            any          `json:"site_id"`
	SiteName          any          `json:"site_name"`
	RequestedByName   any          `json:"requested_by_name"`
	RequestDate       string       `json:"request_date"`
	RequiredDate      any          `json:"required_date"`
	Priority          string       `json:"priority"`
	Reason            any          `json:"reason"`
	Status            string       `json:"status"`
	ApprovalRequestID any          `json:"approval_request_id"`
	RejectionReason   any          `json:"rejection_reason"`
	LineCount         int64        `json:"line_count"`
	Lines             []mrLineView `json:"lines,omitempty"`
	CreatedAt         string       `json:"created_at"`
}

func mrLineToView(row db.ListMaterialRequestLinesRow) mrLineView {
	return mrLineView{
		ID: row.ID, LineNo: row.LineNo,
		BudgetLineID: nullInt(row.BudgetLineID), BudgetDescription: nullStr(row.BudgetLineDescription),
		SourceItemNumber: nullStr(row.SourceItemNumber),
		CatalogItemID:    nullInt(row.CatalogItemID), CatalogItemCode: nullStr(row.CatalogItemCode),
		Description: row.Description, UnitCode: nullStr(row.UnitCode), UnitName: nullStr(row.UnitName),
		Quantity: row.Quantity, EstimatedRate: nullStr(row.EstimatedRate),
		IsUnbudgeted: !row.BudgetLineID.Valid, QtyConverted: row.QtyConverted,
		Status: row.Status, Notes: nullStr(row.Notes),
	}
}

func mrDetailToView(row db.GetMaterialRequestDetailRow, lines []mrLineView) mrView {
	return mrView{
		PublicID: publicID(row.PublicID), RequestNumber: row.RequestNumber,
		ProjectNumber: row.ProjectNumber, ProjectName: row.ProjectName,
		SiteID: nullInt(row.SiteID), SiteName: nullStr(row.SiteName),
		RequestedByName: row.RequestedByName,
		RequestDate:     row.RequestDate.Format("2006-01-02"),
		RequiredDate:    nullDate(row.RequiredDate),
		Priority:        row.Priority, Reason: nullStr(row.Reason),
		Status: row.Status, ApprovalRequestID: nullInt(row.ApprovalRequestID),
		RejectionReason: nullStr(row.RejectionReason),
		Lines:           lines,
		CreatedAt:       row.CreatedAt.Format("2006-01-02 15:04:05"),
	}
}

// resolveMaterialRequest loads a request and applies the project data scope.
func (h *ProjectsHandler) resolveMaterialRequest(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.MaterialRequest, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.MaterialRequest{}, false
	}
	mr, err := h.q.GetMaterialRequestByPublicID(ctx, db.GetMaterialRequestByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "material request")
			return db.MaterialRequest{}, false
		}
		httpx.WriteInternalError(w)
		return db.MaterialRequest{}, false
	}
	if !h.canSeeProject(ctx, w, scope, mr.ProjectID) {
		return db.MaterialRequest{}, false
	}
	return mr, true
}

func (h *ProjectsHandler) mrDetail(ctx context.Context, w http.ResponseWriter, r *http.Request,
	mr db.MaterialRequest) (mrView, bool) {
	row, err := h.q.GetMaterialRequestDetail(ctx, db.GetMaterialRequestDetailParams{
		CompanyID: mr.CompanyID, ID: mr.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return mrView{}, false
	}
	lineRows, err := h.q.ListMaterialRequestLines(ctx, db.ListMaterialRequestLinesParams{
		CompanyID: mr.CompanyID, RequestID: mr.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return mrView{}, false
	}
	lines := make([]mrLineView, 0, len(lineRows))
	for _, l := range lineRows {
		lines = append(lines, mrLineToView(l))
	}
	view := mrDetailToView(row, lines)
	view.LineCount = int64(len(lines))
	return view, true
}

// mrParsedLine is one validated request line, ids resolved before insert.
type mrParsedLine struct {
	BudgetLineID  sql.NullInt64
	CatalogItemID sql.NullInt64
	Description   string
	UnitID        uint64
	Quantity      decimal.Decimal
	EstimatedRate sql.NullString
	Notes         sql.NullString
}

// parseMRLines validates every line at once so a bad line never leaves a
// half-written request behind.
func (h *ProjectsHandler) parseMRLines(ctx context.Context, q *db.Queries, companyID,
	projectID uint64, inputs []mrLineInput) ([]mrParsedLine, error) {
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
		qty, err := decimal.NewFromString(strings.TrimSpace(in.Quantity))
		if err != nil || !qty.IsPositive() {
			return nil, errf("line %d: quantity must be a positive number", i+1)
		}
		line := mrParsedLine{
			Description: desc, UnitID: unit.ID, Quantity: qty,
			Notes: nullIfBlank(stringValue(in.Notes)),
		}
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
			if bl.ProjectID != projectID {
				return nil, errf("line %d: budget line belongs to another project", i+1)
			}
			if bl.Status != "active" {
				return nil, errf("line %d: budget line is no longer active", i+1)
			}
			line.BudgetLineID = sql.NullInt64{Int64: int64(bl.ID), Valid: true}
		}
		parsed = append(parsed, line)
	}
	return parsed, nil
}

func (h *ProjectsHandler) insertMRLines(ctx context.Context, q *db.Queries, companyID,
	requestID uint64, lines []mrParsedLine) error {
	for i, l := range lines {
		if _, err := q.InsertMaterialRequestLine(ctx, db.InsertMaterialRequestLineParams{
			CompanyID: companyID, RequestID: requestID, LineNo: int32(i + 1),
			BudgetLineID: l.BudgetLineID, CatalogItemID: l.CatalogItemID,
			Description: l.Description, UnitID: l.UnitID,
			Quantity: qtyStr(l.Quantity), EstimatedRate: l.EstimatedRate,
			Notes: l.Notes,
		}); err != nil {
			return err
		}
	}
	return nil
}

// CreateMaterialRequest POST /v1/material-requests
func (h *ProjectsHandler) CreateMaterialRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req mrRequest
	if !decodeBody(w, r, &req) {
		return
	}
	priority := "normal"
	if req.Priority != nil {
		priority = strings.TrimSpace(*req.Priority)
		if !mrPriorities[priority] {
			httpx.WriteBadRequest(w, "priority must be low, normal or urgent")
			return
		}
	}
	raw := stringValue(req.ProjectPublicID)
	projectBytes, ok := parsePublicID(w, raw)
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, projectBytes)
	if !ok {
		return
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
		if site.ProjectID != project.ID {
			httpx.WriteBadRequest(w, "site belongs to another project")
			return
		}
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	requiredDate, err := parseDateField("required_date", stringValue(req.RequiredDate))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	var documentID sql.NullInt64
	if raw := stringValue(req.DocumentPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		doc, err := h.q.GetDocumentForSiteLink(ctx, db.GetDocumentForSiteLinkParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "document")
				return
			}
			slog.ErrorContext(ctx, "create material request: document lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		documentID = sql.NullInt64{Int64: int64(doc.ID), Valid: true}
	}

	lines, lineErr := func() ([]mrParsedLine, error) {
		var out []mrParsedLine
		err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
			parsed, err := h.parseMRLines(ctx, q, scope.CompanyID, project.ID, req.Lines)
			if err != nil {
				return err
			}
			out = parsed
			return nil
		})
		return out, err
	}()
	if lineErr != nil {
		var ue *boqUserError
		if errors.As(lineErr, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "create material request: line validation failed", "error", lineErr)
		httpx.WriteInternalError(w)
		return
	}

	var newID uint64
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesMR, project.ProjectNumber)
		if err != nil {
			return err
		}
		pub, _ := db.NewPublicID()
		res, err := q.CreateMaterialRequest(ctx, db.CreateMaterialRequestParams{
			PublicID: pub, CompanyID: scope.CompanyID, RequestNumber: number,
			ProjectID: project.ID, SiteID: siteID, RequestedByUserID: scope.UserID,
			RequestDate: tenantNow(), RequiredDate: requiredDate,
			Priority: priority, Reason: nullIfBlank(stringValue(req.Reason)),
		})
		if err != nil {
			return err
		}
		id, err := insertID(res)
		if err != nil {
			return err
		}
		if err := h.insertMRLines(ctx, q, scope.CompanyID, id, lines); err != nil {
			return err
		}
		if documentID.Valid {
			if err := q.CreateSiteRecordDocumentLink(ctx, db.CreateSiteRecordDocumentLinkParams{
				CompanyID: scope.CompanyID, DocumentID: uint64(documentID.Int64),
				EntityType: "material_request", EntityID: id,
			}); err != nil {
				return err
			}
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
		slog.ErrorContext(ctx, "create material request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionMRCreate, EntityMaterialRequest, "",
		map[string]interface{}{"project": project.ProjectNumber, "lines": len(lines)})
	stored, err := h.q.GetMaterialRequest(ctx, db.GetMaterialRequestParams{
		CompanyID: scope.CompanyID, ID: newID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.mrDetail(ctx, w, r, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// ListMaterialRequests GET /v1/material-requests
func (h *ProjectsHandler) ListMaterialRequests(w http.ResponseWriter, r *http.Request) {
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
	priority := nullIfBlank(strings.TrimSpace(first(r.URL.Query(), "priority")))
	viewAll, memberUserID := h.projectScope(ctx, scope)

	rows, err := h.q.ListMaterialRequests(ctx, db.ListMaterialRequestsParams{
		CompanyID: scope.CompanyID, ProjectID: projectID, Status: status,
		Priority: priority, ViewAll: viewAll,
		MemberUserID: sql.NullInt64{Int64: int64(memberUserID), Valid: true},
		Limit:        int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list material requests: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountMaterialRequests(ctx, db.CountMaterialRequestsParams{
		CompanyID: scope.CompanyID, ProjectID: projectID, Status: status,
		Priority: priority, ViewAll: viewAll,
		MemberUserID: sql.NullInt64{Int64: int64(memberUserID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "list material requests: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	views := make([]mrView, 0, len(rows))
	for _, row := range rows {
		view := mrView{
			PublicID: publicID(row.PublicID), RequestNumber: row.RequestNumber,
			ProjectNumber: row.ProjectNumber, ProjectName: row.ProjectName,
			SiteID: nullInt(row.SiteID), SiteName: nullStr(row.SiteName),
			RequestedByName: row.RequestedByName,
			RequestDate:     row.RequestDate.Format("2006-01-02"),
			RequiredDate:    nullDate(row.RequiredDate),
			Priority:        row.Priority, Reason: nullStr(row.Reason),
			Status: row.Status, ApprovalRequestID: nullInt(row.ApprovalRequestID),
			RejectionReason: nullStr(row.RejectionReason), LineCount: row.LineCount,
			CreatedAt: row.CreatedAt.Format("2006-01-02 15:04:05"),
		}
		views = append(views, view)
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"material_requests": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetMaterialRequest GET /v1/material-requests/{public_id}
func (h *ProjectsHandler) GetMaterialRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	mr, ok := h.resolveMaterialRequest(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.mrDetail(ctx, w, r, mr)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// UpdateMaterialRequest PATCH /v1/material-requests/{public_id}
// Draft only, and the lines are replaced whole - the same idempotence rule
// the BOQ tree PUTs follow.
func (h *ProjectsHandler) UpdateMaterialRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	mr, ok := h.resolveMaterialRequest(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req mrRequest
	if !decodeBody(w, r, &req) {
		return
	}
	priority := mr.Priority
	if req.Priority != nil {
		priority = strings.TrimSpace(*req.Priority)
		if !mrPriorities[priority] {
			httpx.WriteBadRequest(w, "priority must be low, normal or urgent")
			return
		}
	}
	var siteID sql.NullInt64
	if mr.SiteID.Valid {
		siteID = mr.SiteID
	}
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
			if site.ProjectID != mr.ProjectID {
				httpx.WriteBadRequest(w, "site belongs to another project")
				return
			}
			siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
		}
	}
	requiredDate := mr.RequiredDate
	if req.RequiredDate != nil {
		parsed, err := parseDateField("required_date", *req.RequiredDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		requiredDate = parsed
	}

	var lines []mrParsedLine
	replaceLines := req.Lines != nil
	if replaceLines {
		var lineErr error
		lines, lineErr = func() ([]mrParsedLine, error) {
			var out []mrParsedLine
			err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
				parsed, err := h.parseMRLines(ctx, q, scope.CompanyID, mr.ProjectID, req.Lines)
				if err != nil {
					return err
				}
				out = parsed
				return nil
			})
			return out, err
		}()
		if lineErr != nil {
			var ue *boqUserError
			if errors.As(lineErr, &ue) {
				httpx.WriteBadRequest(w, ue.Error())
				return
			}
			slog.ErrorContext(ctx, "update material request: line validation failed", "error", lineErr)
			httpx.WriteInternalError(w)
			return
		}
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpdateMaterialRequestHeader(ctx, db.UpdateMaterialRequestHeaderParams{
			SiteID: siteID, RequestDate: mr.RequestDate, RequiredDate: requiredDate,
			Priority: priority, Reason: nullIfBlank(stringValue(req.Reason)),
			CompanyID: scope.CompanyID, ID: mr.ID,
		}); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return errf("only a draft request can be edited")
			}
			return err
		}
		if replaceLines {
			if err := q.DeleteMaterialRequestLines(ctx, db.DeleteMaterialRequestLinesParams{
				CompanyID: scope.CompanyID, RequestID: mr.ID,
			}); err != nil {
				return err
			}
			if err := h.insertMRLines(ctx, q, scope.CompanyID, mr.ID, lines); err != nil {
				return err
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
		slog.ErrorContext(ctx, "update material request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionMRUpdate, EntityMaterialRequest, publicID(mr.PublicID), nil)
	stored, err := h.q.GetMaterialRequest(ctx, db.GetMaterialRequestParams{
		CompanyID: scope.CompanyID, ID: mr.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.mrDetail(ctx, w, r, stored)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// SubmitMaterialRequest POST /v1/material-requests/{public_id}/submit
// The budget check runs before the approval opens (doc 8.1); `block` refuses
// the submission outright and `extra_approval` adds one more frozen step on
// top of whatever the rules produced.
func (h *ProjectsHandler) SubmitMaterialRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	mr, ok := h.resolveMaterialRequest(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.MRApprove) && !h.callerHas(ctx, rbac.MRCreate) {
		httpx.WriteForbidden(w, "submitting a material request")
		return
	}

	var approvalPublic string
	var outcome string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		stored, err := q.GetMaterialRequest(ctx, db.GetMaterialRequestParams{
			CompanyID: scope.CompanyID, ID: mr.ID,
		})
		if err != nil {
			return err
		}
		if stored.Status != "draft" {
			return errf("only a draft request can be submitted")
		}
		lineRows, err := q.ListMaterialRequestLines(ctx, db.ListMaterialRequestLinesParams{
			CompanyID: scope.CompanyID, RequestID: stored.ID,
		})
		if err != nil {
			return err
		}
		if len(lineRows) == 0 {
			return errf("the request has no lines")
		}

		settings := h.procurementSettings(ctx, q, scope.CompanyID)
		addByBudget := make(map[uint64]decimal.Decimal)
		unbudgeted := false
		for _, l := range lineRows {
			if l.Status == "cancelled" {
				continue
			}
			if !l.BudgetLineID.Valid {
				unbudgeted = true
				continue
			}
			id := uint64(l.BudgetLineID.Int64)
			addByBudget[id] = addByBudget[id].Add(decVal(l.Quantity))
		}
		over := false
		for budgetLineID, add := range addByBudget {
			progress, err := lockBudgetForCheck(ctx, q, scope.CompanyID, budgetLineID)
			if err != nil {
				return err
			}
			exceeds, blocked := overBudgetDecision(settings.OverBudgetAction,
				progress.QtyRequested, add, progress.BudgetQty)
			if blocked != nil {
				return blocked
			}
			over = over || exceeds
		}
		needsExtra := settings.OverBudgetAction == "extra_approval" && (over || unbudgeted)

		total, err := q.SumMaterialRequestLineValue(ctx, db.SumMaterialRequestLineValueParams{
			CompanyID: scope.CompanyID, RequestID: stored.ID,
		})
		if err != nil {
			return err
		}
		amount := moneyStr(decVal(numStr(total)))

		request, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntityMaterialRequest, stored.ID,
			sql.NullInt64{Int64: int64(stored.ProjectID), Valid: true}, amount)
		if err != nil {
			return err
		}
		outcome = request.Status

		if needsExtra && request.Status == "pending" {
			ownerRole, err := h.ownerRoleIDOf(ctx, q, scope.CompanyID)
			if err != nil {
				return errf("the extra approval step needs an owner role")
			}
			steps, err := q.ListApprovalSteps(ctx, db.ListApprovalStepsParams{
				CompanyID: scope.CompanyID, RequestID: request.ID,
			})
			if err != nil {
				return err
			}
			next := int32(1)
			for _, s := range steps {
				if s.StepOrder >= next {
					next = s.StepOrder + 1
				}
			}
			if _, err := q.InsertApprovalStep(ctx, db.InsertApprovalStepParams{
				CompanyID: scope.CompanyID, RequestID: request.ID, StepOrder: next,
				ApproverKind: "role", ApproverRoleID: ownerRole,
				ApproverUserID: sql.NullInt64{}, ApproverProjectRole: sql.NullString{},
				StepKind: "single", MinApprovals: 1,
			}); err != nil {
				return err
			}
		}

		if request.Status != "approved" {
			if err := q.SetMaterialRequestApprovalRequest(ctx, db.SetMaterialRequestApprovalRequestParams{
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
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "submit material request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionMRSubmit, EntityMaterialRequest, publicID(mr.PublicID),
		map[string]interface{}{"approval": approvalPublic})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{
		"status": outcome, "approval_request_id": approvalPublic,
	})
}

// CancelMaterialRequest POST /v1/material-requests/{public_id}/cancel
// Approved requests may only be cancelled while nothing has been converted
// (doc 8.1) - a converted line already lives in a requisition.
func (h *ProjectsHandler) CancelMaterialRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	mr, ok := h.resolveMaterialRequest(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if mr.Status != "draft" && mr.Status != "approved" {
		httpx.WriteError(w, http.StatusConflict, "only a draft or approved request can be cancelled")
		return
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		lineRows, err := q.ListMaterialRequestLines(ctx, db.ListMaterialRequestLinesParams{
			CompanyID: scope.CompanyID, RequestID: mr.ID,
		})
		if err != nil {
			return err
		}
		for _, l := range lineRows {
			if decVal(l.QtyConverted).IsPositive() {
				return errf("lines of this request are already in a requisition")
			}
		}
		if mr.Status == "draft" {
			return q.SetMaterialRequestStatus(ctx, db.SetMaterialRequestStatusParams{
				Status: "cancelled", ExpectStatus: "draft", CompanyID: scope.CompanyID, ID: mr.ID,
			})
		}
		return q.SetMaterialRequestStatus(ctx, db.SetMaterialRequestStatusParams{
			Status: "cancelled", ExpectStatus: "approved", CompanyID: scope.CompanyID, ID: mr.ID,
		})
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "cancel material request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionMRCancel, EntityMaterialRequest, publicID(mr.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// applyMaterialRequestOutcome is the approval engine callback for material
// requests. The block-mode budget re-check runs here, after the row locks,
// so a concurrent approval of the same budget line cannot slip through.
func (h *ProjectsHandler) applyMaterialRequestOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string) error {

	switch status {
	case "approved":
		settings := h.procurementSettings(ctx, q, request.CompanyID)
		if settings.OverBudgetAction != "warn" {
			lineRows, err := q.ListMaterialRequestLines(ctx, db.ListMaterialRequestLinesParams{
				CompanyID: request.CompanyID, RequestID: request.EntityID,
			})
			if err != nil {
				return err
			}
			addByBudget := make(map[uint64]decimal.Decimal)
			for _, l := range lineRows {
				if l.Status == "cancelled" || !l.BudgetLineID.Valid {
					continue
				}
				id := uint64(l.BudgetLineID.Int64)
				addByBudget[id] = addByBudget[id].Add(decVal(l.Quantity))
			}
			for budgetLineID, add := range addByBudget {
				progress, err := lockBudgetForCheck(ctx, q, request.CompanyID, budgetLineID)
				if err != nil {
					return err
				}
				_, blocked := overBudgetDecision(settings.OverBudgetAction,
					progress.QtyRequested, add, progress.BudgetQty)
				if blocked != nil {
					return blocked
				}
			}
		}
		return q.SetMaterialRequestOutcome(ctx, db.SetMaterialRequestOutcomeParams{
			Status: "approved", RejectionReason: sql.NullString{},
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
	case "rejected":
		return q.SetMaterialRequestOutcome(ctx, db.SetMaterialRequestOutcomeParams{
			Status: "rejected", RejectionReason: sql.NullString{},
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
	case "cancelled":
		return q.SetMaterialRequestOutcome(ctx, db.SetMaterialRequestOutcomeParams{
			Status: "draft", RejectionReason: sql.NullString{},
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
	default:
		return nil
	}
}
