package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Tenders are the procurement opportunities a company issues against a
// project (docs/TENDERS-PLAN.md). The record itself is a thin lifecycle shell;
// the weight sits in the approval engine (entity_type 'tender') and in the
// document_links rows that attach the bid documents.
//
// Status machine:
//
//	draft --submit--> submitted --approval approved--> under_review
//	   ^--approval rejected/returned/cancelled--+        |
//	                                            award    decline    close
//	                                              |         |          |
//	                                           awarded  declined   closed
//	draft/submitted/under_review --cancel--> cancelled

var tenderStatuses = map[string]bool{
	"draft": true, "submitted": true, "under_review": true,
	"awarded": true, "declined": true, "closed": true, "cancelled": true,
}

// --- views -------------------------------------------------------------------

type tenderSupplierRef struct {
	PublicID string `json:"public_id"`
	Name     string `json:"name"`
}

type tenderView struct {
	PublicID        string             `json:"public_id"`
	ProjectPublicID string             `json:"project_public_id"`
	TenderNumber    string             `json:"tender_number"`
	Title           string             `json:"title"`
	Description     any                `json:"description"`
	Status          string             `json:"status"`
	ClosingDate     any                `json:"closing_date"`
	EstimatedValue  any                `json:"estimated_value"`
	Currency        string             `json:"currency"`
	AwardedSupplier *tenderSupplierRef `json:"awarded_supplier"`
	CreatedByName   string             `json:"created_by_name"`
	ApprovedByName  any                `json:"approved_by_name"`
	ApprovedAt      any                `json:"approved_at"`
	CreatedAt       string             `json:"created_at"`
	UpdatedAt       string             `json:"updated_at"`
}

func tenderRowToView(row db.ListTendersRow, projectPublicID string) tenderView {
	return tenderView{
		PublicID:        publicID(row.PublicID),
		ProjectPublicID: projectPublicID,
		TenderNumber:    row.TenderNumber,
		Title:           row.Title,
		Description:     nullStr(row.Description),
		Status:          row.Status,
		ClosingDate:     nullDateOnly(row.ClosingDate),
		EstimatedValue:  nullStr(row.EstimatedValue),
		Currency:        row.Currency,
		AwardedSupplier: awardedSupplierRef(row.AwardedSupplierPublicID, row.AwardedSupplierName),
		CreatedByName:   row.CreatedByName,
		ApprovedAt:      nullTimeRFC3339(row.ApprovedAt),
		CreatedAt:       timeRFC3339(row.CreatedAt),
		UpdatedAt:       timeRFC3339(row.UpdatedAt),
	}
}

func tenderDetailToView(row db.GetTenderByPublicIDRow, projectPublicID string) tenderView {
	return tenderView{
		PublicID:        publicID(row.PublicID),
		ProjectPublicID: projectPublicID,
		TenderNumber:    row.TenderNumber,
		Title:           row.Title,
		Description:     nullStr(row.Description),
		Status:          row.Status,
		ClosingDate:     nullDateOnly(row.ClosingDate),
		EstimatedValue:  nullStr(row.EstimatedValue),
		Currency:        row.Currency,
		AwardedSupplier: awardedSupplierRef(row.AwardedSupplierPublicID, row.AwardedSupplierName),
		CreatedByName:   row.CreatedByName,
		ApprovedByName:  approvedByNameOrNil(row.ApprovedByName),
		ApprovedAt:      nullTimeRFC3339(row.ApprovedAt),
		CreatedAt:       timeRFC3339(row.CreatedAt),
		UpdatedAt:       timeRFC3339(row.UpdatedAt),
	}
}

func approvedByNameOrNil(v interface{}) any {
	if name, ok := v.(string); ok && name != "" {
		return name
	}
	return nil
}

// awardedSupplierRef renders the join columns; BIN_TO_UUID on a NULL supplier
// yields an empty string rather than NULL, so "" means "no supplier".
func awardedSupplierRef(publicIDValue string, name sql.NullString) *tenderSupplierRef {
	if publicIDValue == "" {
		return nil
	}
	return &tenderSupplierRef{PublicID: publicIDValue, Name: name.String}
}

// --- shared resolution ---------------------------------------------------------

// tenderProject resolves scope, the permission and the project in one step -
// the same triple every site-management route uses.
func (h *ProjectsHandler) tenderProject(w http.ResponseWriter, r *http.Request, permission string) (Scope, db.GetProjectByPublicIDRow, bool) {
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	if !h.callerHas(r.Context(), permission) {
		httpx.WriteForbidden(w, permission)
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	project, ok := h.loadProject(r.Context(), w, scope, idBytes)
	return scope, project, ok
}

// loadTender resolves {public_id} inside the path's project, so a tender id
// from another project answers 404 rather than leaking that it exists.
func (h *ProjectsHandler) loadTender(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow, raw string) (db.GetTenderByPublicIDRow, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.GetTenderByPublicIDRow{}, false
	}
	row, err := h.q.GetTenderByPublicID(ctx, db.GetTenderByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
		ProjectID: project.ID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "tender")
		} else {
			slog.ErrorContext(ctx, "load tender: query failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return db.GetTenderByPublicIDRow{}, false
	}
	return row, true
}

// --- request body ---------------------------------------------------------------

type tenderBody struct {
	TenderNumber            string `json:"tender_number"`
	Title                   string `json:"title"`
	Description             string `json:"description"`
	ClosingDate             string `json:"closing_date"`
	EstimatedValue          string `json:"estimated_value"`
	Currency                string `json:"currency"`
	AwardedSupplierPublicID string `json:"awarded_supplier_public_id"`
}

// tenderParams validates the editable fields into query parameters. tenderNumber
// empty means "auto-number" and is resolved by the caller, which needs the
// transaction for the gap-free sequence.
func (h *ProjectsHandler) tenderParams(ctx context.Context, w http.ResponseWriter, scope Scope, body tenderBody, autoNumber string) (db.CreateTenderParams, bool) {
	title := strings.TrimSpace(body.Title)
	if title == "" || len(title) > 200 {
		httpx.WriteBadRequest(w, "title is required (200 characters max)")
		return db.CreateTenderParams{}, false
	}
	number := strings.TrimSpace(body.TenderNumber)
	if number == "" {
		number = autoNumber
	}
	if len(number) == 0 || len(number) > 30 {
		httpx.WriteBadRequest(w, "tender_number must be 30 characters or fewer")
		return db.CreateTenderParams{}, false
	}
	description := strings.TrimSpace(body.Description)
	if len(description) > 10000 {
		httpx.WriteBadRequest(w, "description must be 10,000 characters or fewer")
		return db.CreateTenderParams{}, false
	}
	closing, err := parseDateField("closing_date", body.ClosingDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return db.CreateTenderParams{}, false
	}
	value := strings.TrimSpace(body.EstimatedValue)
	if value != "" && !approvalAmountPattern.MatchString(value) {
		httpx.WriteBadRequest(w, "estimated_value must be a non-negative amount with at most two decimal places")
		return db.CreateTenderParams{}, false
	}
	currency := strings.ToUpper(strings.TrimSpace(body.Currency))
	if currency == "" {
		currency = "ZMW"
	}
	if len(currency) != 3 {
		httpx.WriteBadRequest(w, "currency must be a three-letter code")
		return db.CreateTenderParams{}, false
	}
	var supplierID sql.NullInt64
	if raw := strings.TrimSpace(body.AwardedSupplierPublicID); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return db.CreateTenderParams{}, false
		}
		supplier, err := h.q.GetSupplierByPublicID(ctx, db.GetSupplierByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "supplier")
			} else {
				slog.ErrorContext(ctx, "tender: supplier lookup failed", "error", err)
				httpx.WriteInternalError(w)
			}
			return db.CreateTenderParams{}, false
		}
		supplierID = sql.NullInt64{Int64: int64(supplier.ID), Valid: true}
	}
	return db.CreateTenderParams{
		TenderNumber:      number,
		Title:             title,
		Description:       sql.NullString{String: description, Valid: description != ""},
		ClosingDate:       closing,
		EstimatedValue:    sql.NullString{String: value, Valid: value != ""},
		Currency:          currency,
		AwardedSupplierID: supplierID,
	}, true
}

// --- endpoints ------------------------------------------------------------------

// ListTenders GET /v1/projects/{public_id}/tenders?status=
func (h *ProjectsHandler) ListTenders(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.tenderProject(w, r, rbac.TendersView)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && !tenderStatuses[status] {
		httpx.WriteBadRequest(w, "unknown tender status")
		return
	}
	rows, err := h.q.ListTenders(r.Context(), db.ListTendersParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID,
		Status: toNullString(status), Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "list tenders: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountTenders(r.Context(), db.CountTendersParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, Status: toNullString(status),
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "count tenders: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]tenderView, 0, len(rows))
	for _, row := range rows {
		out = append(out, tenderRowToView(row, publicID(project.PublicID)))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"tenders": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreateTender POST /v1/projects/{public_id}/tenders
func (h *ProjectsHandler) CreateTender(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.tenderProject(w, r, rbac.TendersManage)
	if !ok {
		return
	}
	ctx := r.Context()
	var body tenderBody
	if !decodeBody(w, r, &body) {
		return
	}

	var createdPublic []byte
	var createdNumber string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		number := strings.TrimSpace(body.TenderNumber)
		if number == "" {
			var err error
			number, err = h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesTender, project.ProjectNumber)
			if err != nil {
				return err
			}
		}
		params, ok := h.tenderParams(ctx, w, scope, body, number)
		if !ok {
			return errTenderInvalid
		}
		params.PublicID = mustPublicID()
		params.CompanyID = scope.CompanyID
		params.ProjectID = project.ID
		params.CreatedByUserID = scope.UserID

		if _, err := q.CreateTender(ctx, params); err != nil {
			return err
		}
		createdPublic = params.PublicID
		createdNumber = params.TenderNumber
		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, errTenderInvalid):
			return // response already written
		case isDuplicateKey(err):
			httpx.WriteError(w, http.StatusConflict, "a tender with that number already exists in this company")
		default:
			slog.ErrorContext(ctx, "create tender: transaction failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}

	h.auditOf(r, scope, ActionTenderCreate, EntityTender, publicID(createdPublic),
		map[string]interface{}{"tender_number": createdNumber, "project_id": project.ProjectNumber})
	detail, err := h.q.GetTenderByPublicID(ctx, db.GetTenderByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: createdPublic, ProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create tender: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, tenderDetailToView(detail, publicID(project.PublicID)))
}

var errTenderInvalid = errors.New("tender request invalid")

// mustPublicID mirrors the db.NewPublicID call sites that ignore the error: a
// UUIDv4 read failure is not a case the code can meaningfully recover from.
func mustPublicID() []byte {
	buf, _ := db.NewPublicID()
	return buf
}

// GetTender GET /v1/projects/{public_id}/tenders/{tender_public_id}
func (h *ProjectsHandler) GetTender(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.tenderProject(w, r, rbac.TendersView)
	if !ok {
		return
	}
	row, ok := h.loadTender(r.Context(), w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, tenderDetailToView(row, publicID(project.PublicID)))
}

// UpdateTender PATCH /v1/projects/{public_id}/tenders/{tender_public_id}
// Drafts only - the WHERE clause carries the guard, so a stale client editing a
// submitted tender gets a conflict rather than silently rewriting history.
func (h *ProjectsHandler) UpdateTender(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.tenderProject(w, r, rbac.TendersManage)
	if !ok {
		return
	}
	ctx := r.Context()
	existing, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	if existing.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft tender can be edited; return it for changes or cancel it")
		return
	}
	var body tenderBody
	if !decodeBody(w, r, &body) {
		return
	}
	params, ok := h.tenderParams(ctx, w, scope, body, existing.TenderNumber)
	if !ok {
		return
	}
	err := h.q.UpdateTender(ctx, db.UpdateTenderParams{
		TenderNumber:      params.TenderNumber,
		Title:             params.Title,
		Description:       params.Description,
		ClosingDate:       params.ClosingDate,
		EstimatedValue:    params.EstimatedValue,
		Currency:          params.Currency,
		AwardedSupplierID: params.AwardedSupplierID,
		CompanyID:         scope.CompanyID,
		ID:                existing.ID,
		ProjectID:         project.ID,
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a tender with that number already exists in this company")
			return
		}
		slog.ErrorContext(ctx, "update tender: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionTenderUpdate, EntityTender, publicID(existing.PublicID), nil)
	row, err := h.q.GetTenderByPublicID(ctx, db.GetTenderByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: existing.PublicID, ProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "update tender: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, tenderDetailToView(row, publicID(project.PublicID)))
}

// SubmitTender POST /v1/projects/{public_id}/tenders/{tender_public_id}/submit
// Moves draft -> submitted and freezes the approval chain in the same
// transaction, exactly like every other engine submitter.
func (h *ProjectsHandler) SubmitTender(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.tenderProject(w, r, rbac.TendersManage)
	if !ok {
		return
	}
	ctx := r.Context()
	tender, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	if tender.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft tender can be submitted")
		return
	}

	var approvalPublic, outcome string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.SetTenderSubmitted(ctx, db.SetTenderSubmittedParams{
			SubmittedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			CompanyID:         scope.CompanyID,
			ID:                tender.ID,
		}); err != nil {
			return err
		}
		amount := "0"
		if tender.EstimatedValue.Valid && tender.EstimatedValue.String != "" {
			amount = tender.EstimatedValue.String
		}
		request, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntityTender, tender.ID,
			sql.NullInt64{Int64: int64(project.ID), Valid: true}, amount)
		if err != nil {
			return err
		}
		outcome = request.Status
		approvalPublic = publicID(request.PublicID)
		return nil
	})
	if err != nil {
		if writeApprovalRuleError(w, err) {
			return
		}
		slog.ErrorContext(ctx, "submit tender: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionTenderSubmit, EntityTender, publicID(tender.PublicID),
		map[string]interface{}{"approval": approvalPublic})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{
		"status": outcome, "approval_request_id": approvalPublic,
	})
}

// tenderTransition is the shared body of award/decline/close/cancel: one
// expected-status guard per verb, executed inside a transaction so the audit
// row and the status write cannot diverge.
func (h *ProjectsHandler) tenderTransition(w http.ResponseWriter, r *http.Request,
	action, fromStatuses string, apply func(q *db.Queries, tender db.GetTenderByPublicIDRow, scope Scope) error) {

	scope, project, ok := h.tenderProject(w, r, rbac.TendersApprove)
	if !ok {
		return
	}
	ctx := r.Context()
	tender, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	allowed := false
	for _, s := range strings.Split(fromStatuses, ",") {
		if tender.Status == s {
			allowed = true
			break
		}
	}
	if !allowed {
		httpx.WriteError(w, http.StatusConflict, "the tender cannot move to that status from "+tender.Status)
		return
	}
	if err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		return apply(q, tender, scope)
	}); err != nil {
		slog.ErrorContext(ctx, "tender "+action+": transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, action, EntityTender, publicID(tender.PublicID), nil)
	row, err := h.q.GetTenderByPublicID(ctx, db.GetTenderByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: tender.PublicID, ProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "tender "+action+": read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, tenderDetailToView(row, publicID(project.PublicID)))
}

// AwardTender POST .../tenders/{id}/award  body: {"awarded_supplier_public_id": "..."}
func (h *ProjectsHandler) AwardTender(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.tenderProject(w, r, rbac.TendersApprove)
	if !ok {
		return
	}
	if _, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id")); !ok {
		return
	}
	var body struct {
		SupplierPublicID string `json:"awarded_supplier_public_id"`
	}
	if r.ContentLength > 0 && !decodeBody(w, r, &body) {
		return
	}
	var supplierID sql.NullInt64
	if raw := strings.TrimSpace(body.SupplierPublicID); raw != "" {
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
			} else {
				slog.ErrorContext(ctx, "award tender: supplier lookup failed", "error", err)
				httpx.WriteInternalError(w)
			}
			return
		}
		supplierID = sql.NullInt64{Int64: int64(supplier.ID), Valid: true}
	}
	if !supplierID.Valid {
		httpx.WriteBadRequest(w, "awarded_supplier_public_id is required")
		return
	}
	h.tenderTransition(w, r, ActionTenderAward, "under_review", func(q *db.Queries, t db.GetTenderByPublicIDRow, s Scope) error {
		return q.AwardTender(r.Context(), db.AwardTenderParams{
			AwardedSupplierID: supplierID,
			ApprovedByUserID:  sql.NullInt64{Int64: int64(s.UserID), Valid: true},
			CompanyID:         s.CompanyID,
			ID:                t.ID,
		})
	})
}

// DeclineTender POST .../tenders/{id}/decline
func (h *ProjectsHandler) DeclineTender(w http.ResponseWriter, r *http.Request) {
	h.tenderTransition(w, r, ActionTenderDecline, "under_review", func(q *db.Queries, t db.GetTenderByPublicIDRow, s Scope) error {
		return q.DeclineTender(r.Context(), db.DeclineTenderParams{
			ApprovedByUserID: sql.NullInt64{Int64: int64(s.UserID), Valid: true},
			CompanyID:        s.CompanyID,
			ID:               t.ID,
		})
	})
}

// CloseTender POST .../tenders/{id}/close
func (h *ProjectsHandler) CloseTender(w http.ResponseWriter, r *http.Request) {
	h.tenderTransition(w, r, ActionTenderClose, "under_review,awarded,declined", func(q *db.Queries, t db.GetTenderByPublicIDRow, s Scope) error {
		return q.CloseTender(r.Context(), db.CloseTenderParams{
			ApprovedByUserID: sql.NullInt64{Int64: int64(s.UserID), Valid: true},
			CompanyID:        s.CompanyID,
			ID:               t.ID,
		})
	})
}

// CancelTender POST .../tenders/{id}/cancel
// Drafts belong to their creator (tenders.manage); pulling a submitted or
// under-review tender back is an approver's call, so the handler upgrades the
// requirement once the tender has left draft.
func (h *ProjectsHandler) CancelTender(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.tenderProject(w, r, rbac.TendersManage)
	if !ok {
		return
	}
	ctx := r.Context()
	tender, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	if tender.Status != "draft" && !h.callerHas(ctx, rbac.TendersApprove) {
		httpx.WriteForbidden(w, rbac.TendersApprove)
		return
	}
	allowed := tender.Status == "draft" || tender.Status == "submitted" || tender.Status == "under_review"
	if !allowed {
		httpx.WriteError(w, http.StatusConflict, "the tender cannot move to that status from "+tender.Status)
		return
	}
	if err := h.q.CancelTender(ctx, db.CancelTenderParams{CompanyID: scope.CompanyID, ID: tender.ID}); err != nil {
		slog.ErrorContext(ctx, "cancel tender: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionTenderCancel, EntityTender, publicID(tender.PublicID), nil)
	row, err := h.q.GetTenderByPublicID(ctx, db.GetTenderByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: tender.PublicID, ProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "cancel tender: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, tenderDetailToView(row, publicID(project.PublicID)))
}

// --- linked documents ---------------------------------------------------------
//
// Tender documents are ordinary Phase 2 documents linked through document_links
// with entity_type='tender'. Upload, versions and lifecycle stay in the
// documents module; these endpoints only move the link, exactly like the site
// record document routes.

// TenderDocuments GET .../tenders/{id}/documents
func (h *ProjectsHandler) TenderDocuments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.tenderProject(w, r, rbac.TendersView)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.DocumentsView) {
		httpx.WriteForbidden(w, rbac.DocumentsView)
		return
	}
	tender, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	access := accessFor(ctx, scope)
	rows, err := h.q.ListSiteRecordDocuments(ctx, db.ListSiteRecordDocumentsParams{
		CompanyID: scope.CompanyID, EntityType: "tender", EntityID: tender.ID,
		UserID: scope.UserID, CanViewRestricted: access.CanViewRestricted,
		ShareUserID: access.ShareUserID, ShareRoleID: access.ShareRoleID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list tender documents: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type linkedDocument struct {
		PublicID       string `json:"public_id"`
		Title          string `json:"title"`
		DocumentNumber string `json:"document_number"`
		Status         string `json:"status"`
	}
	out := make([]linkedDocument, 0, len(rows))
	for _, row := range rows {
		out = append(out, linkedDocument{
			PublicID: publicID(row.PublicID), Title: row.Title,
			DocumentNumber: row.DocumentNumber, Status: row.Status,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"documents": out})
}

// LinkTenderDocument POST .../tenders/{id}/documents  {"document_public_id": "..."}
func (h *ProjectsHandler) LinkTenderDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.tenderProject(w, r, rbac.TendersManage)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.DocumentsUpdate) {
		httpx.WriteForbidden(w, rbac.DocumentsUpdate)
		return
	}
	tender, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	var body struct {
		DocumentPublicID string `json:"document_public_id"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	documentPublic, ok := parsePublicID(w, body.DocumentPublicID)
	if !ok {
		return
	}
	if _, found := h.loadDocument(ctx, scope.CompanyID, accessFor(ctx, scope), documentPublic); !found {
		httpx.WriteNotFound(w, "document")
		return
	}
	doc, err := h.q.GetDocumentForSiteLink(ctx, db.GetDocumentForSiteLinkParams{
		CompanyID: scope.CompanyID, PublicID: documentPublic,
	})
	if err != nil {
		slog.ErrorContext(ctx, "link tender document: document lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	err = h.q.CreateSiteRecordDocumentLink(ctx, db.CreateSiteRecordDocumentLinkParams{
		CompanyID: scope.CompanyID, DocumentID: doc.ID, EntityType: "tender", EntityID: tender.ID,
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "document is already linked to this tender")
			return
		}
		slog.ErrorContext(ctx, "link tender document: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionTenderDocumentLink, EntityTender, publicID(tender.PublicID),
		map[string]interface{}{"document_public_id": publicID(doc.PublicID)})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "linked"})
}

// UnlinkTenderDocument DELETE .../tenders/{id}/documents/{document_public_id}
func (h *ProjectsHandler) UnlinkTenderDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.tenderProject(w, r, rbac.TendersManage)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.DocumentsUpdate) {
		httpx.WriteForbidden(w, rbac.DocumentsUpdate)
		return
	}
	tender, ok := h.loadTender(ctx, w, scope, project, r.PathValue("tender_public_id"))
	if !ok {
		return
	}
	documentPublic, ok := parsePublicID(w, r.PathValue("document_public_id"))
	if !ok {
		return
	}
	if _, found := h.loadDocument(ctx, scope.CompanyID, accessFor(ctx, scope), documentPublic); !found {
		httpx.WriteNotFound(w, "document")
		return
	}
	doc, err := h.q.GetDocumentForSiteLink(ctx, db.GetDocumentForSiteLinkParams{
		CompanyID: scope.CompanyID, PublicID: documentPublic,
	})
	if err != nil {
		httpx.WriteNotFound(w, "document")
		return
	}
	err = h.q.DeleteSiteRecordDocumentLink(ctx, db.DeleteSiteRecordDocumentLinkParams{
		CompanyID: scope.CompanyID, DocumentID: doc.ID, EntityType: "tender", EntityID: tender.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "unlink tender document: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionTenderDocumentUnlink, EntityTender, publicID(tender.PublicID),
		map[string]interface{}{"document_public_id": publicID(doc.PublicID)})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "unlinked"})
}
