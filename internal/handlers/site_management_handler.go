package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/mail"
	"github.com/konzani/buildflow/internal/rbac"
)

var siteMoneyPattern = regexp.MustCompile(`^\d{1,14}(\.\d{1,2})?$`)
var sitePercentPattern = regexp.MustCompile(`^\d{1,3}(\.\d{1,2})?$`)

var siteRequestTypes = map[string]bool{
	"material": true, "plant": true, "labour": true, "information": true,
	"inspection": true, "variation": true, "access": true, "other": true,
}

var sitePriorities = map[string]bool{
	"low": true, "normal": true, "high": true, "urgent": true,
}

var siteMilestoneStatuses = map[string]bool{
	"planned": true, "in_progress": true, "completed": true, "blocked": true, "cancelled": true,
}

type siteRequestView struct {
	PublicID        string                `json:"public_id"`
	ProjectPublicID string                `json:"project_public_id"`
	SitePublicID    string                `json:"site_public_id"`
	SiteName        string                `json:"site_name"`
	RequestNumber   string                `json:"request_number"`
	RequestType     string                `json:"request_type"`
	Priority        string                `json:"priority"`
	Title           string                `json:"title"`
	Description     string                `json:"description"`
	RequiredBy      any                   `json:"required_by"`
	EstimatedCost   string                `json:"estimated_cost"`
	Status          string                `json:"status"`
	RequesterName   string                `json:"requester_name"`
	Resolution      any                   `json:"resolution"`
	SubmittedAt     any                   `json:"submitted_at"`
	CreatedAt       string                `json:"created_at"`
	Items           []siteRequestItemView `json:"items"`
	PRNumber        any                   `json:"pr_number"`
	PRStatus        any                   `json:"pr_status"`
	PRPublicID      any                   `json:"pr_public_id"`
}

type procurementSiteMaterialRequestView struct {
	PublicID            string `json:"public_id"`
	RequestNumber       string `json:"request_number"`
	ProjectNumber       string `json:"project_number"`
	ProjectName         string `json:"project_name"`
	SiteName            string `json:"site_name"`
	Title               string `json:"title"`
	RequestedByName     string `json:"requested_by_name"`
	RequisitionPublicID string `json:"requisition_public_id"`
	RequisitionNumber   string `json:"requisition_number"`
	Status              string `json:"status"`
	Priority            string `json:"priority"`
	RequiredDate        any    `json:"required_date"`
	LineCount           int64  `json:"line_count"`
	CreatedAt           string `json:"created_at"`
}

type siteRequestItemView struct {
	ItemNumber  int32  `json:"item_number"`
	Description string `json:"description"`
	Quantity    string `json:"quantity"`
	UnitCode    string `json:"unit_code"`
}

type siteReportView struct {
	PublicID        string `json:"public_id"`
	ProjectPublicID string `json:"project_public_id"`
	SitePublicID    string `json:"site_public_id"`
	SiteName        string `json:"site_name"`
	ReportNumber    string `json:"report_number"`
	PeriodType      string `json:"period_type"`
	PeriodStart     string `json:"period_start"`
	PeriodEnd       string `json:"period_end"`
	Status          string `json:"status"`
	Weather         any    `json:"weather"`
	WorkforceCount  uint32 `json:"workforce_count"`
	WorkCompleted   string `json:"work_completed"`
	IssuesAndDelays any    `json:"issues_and_delays"`
	SafetyIncidents uint32 `json:"safety_incidents"`
	NextPeriodPlan  any    `json:"next_period_plan"`
	ProgressPercent any    `json:"progress_percent"`
	Resolution      any    `json:"resolution"`
	AuthorName      string `json:"author_name"`
	SubmittedAt     any    `json:"submitted_at"`
	CreatedAt       string `json:"created_at"`
}

type siteMilestoneView struct {
	PublicID        string `json:"public_id"`
	ProjectPublicID string `json:"project_public_id"`
	SiteName        string `json:"site_name"`
	Title           string `json:"title"`
	Description     any    `json:"description"`
	PlannedStart    any    `json:"planned_start"`
	PlannedEnd      any    `json:"planned_end"`
	ActualStart     any    `json:"actual_start"`
	ActualEnd       any    `json:"actual_end"`
	ProgressPercent string `json:"progress_percent"`
	Status          string `json:"status"`
	SortOrder       int32  `json:"sort_order"`
	UpdatedAt       string `json:"updated_at"`
}

type siteStaffView struct {
	PublicID     string `json:"public_id"`
	UserPublicID string `json:"user_public_id"`
	UserName     string `json:"user_name"`
	UserEmail    string `json:"user_email"`
	SitePublicID string `json:"site_public_id"`
	SiteName     string `json:"site_name"`
	Role         string `json:"role"`
	AssignedAt   string `json:"assigned_at"`
}

func strOrNil(v any) any {
	str, _ := v.(string)
	if str == "" {
		return nil
	}
	return str
}

func siteRequestToView(row db.ListSiteRequestsRow, projectPublicID string, items []siteRequestItemView) siteRequestView {
	if items == nil {
		items = []siteRequestItemView{}
	}
	return siteRequestView{
		PublicID:        publicID(row.PublicID),
		ProjectPublicID: projectPublicID,
		SitePublicID:    row.SitePublicID,
		SiteName:        row.SiteName,
		RequestNumber:   row.RequestNumber,
		RequestType:     row.RequestType,
		Priority:        row.Priority,
		Title:           row.Title,
		Description:     row.Description,
		RequiredBy:      nullDate(row.RequiredBy),
		EstimatedCost:   row.EstimatedCost,
		Status:          row.Status,
		RequesterName:   row.RequesterName,
		Resolution:      nullStr(row.Resolution),
		SubmittedAt:     nullTimeRFC3339(row.SubmittedAt),
		CreatedAt:       timeRFC3339(row.CreatedAt),
		Items:           items,
		PRNumber:        nullStr(row.PrNumber),
		PRStatus:        nullStr(row.PrStatus),
		PRPublicID:      strOrNil(row.PrPublicID),
	}
}

func siteReportToView(row db.ListSiteReportsRow, projectPublicID string) siteReportView {
	return siteReportView{
		PublicID:        publicID(row.PublicID),
		ProjectPublicID: projectPublicID,
		SiteName:        row.SiteName,
		ReportNumber:    row.ReportNumber,
		PeriodType:      row.PeriodType,
		PeriodStart:     dateOnly(row.PeriodStart),
		PeriodEnd:       dateOnly(row.PeriodEnd),
		Status:          row.Status,
		Weather:         nullStr(row.Weather),
		WorkforceCount:  row.WorkforceCount,
		WorkCompleted:   row.WorkCompleted,
		IssuesAndDelays: nullStr(row.IssuesAndDelays),
		SafetyIncidents: row.SafetyIncidents,
		NextPeriodPlan:  nullStr(row.NextPeriodPlan),
		ProgressPercent: nullStr(row.ProgressPercent),
		Resolution:      nullStr(row.Resolution),
		AuthorName:      row.AuthorName,
		SubmittedAt:     nullTimeRFC3339(row.SubmittedAt),
		CreatedAt:       timeRFC3339(row.CreatedAt),
	}
}

func siteMilestoneToView(row db.ListSiteMilestonesRow, projectPublicID string) siteMilestoneView {
	return siteMilestoneView{
		PublicID:        publicID(row.PublicID),
		ProjectPublicID: projectPublicID,
		SiteName:        row.SiteName,
		Title:           row.Title,
		Description:     nullStr(row.Description),
		PlannedStart:    nullDate(row.PlannedStart),
		PlannedEnd:      nullDate(row.PlannedEnd),
		ActualStart:     nullDate(row.ActualStart),
		ActualEnd:       nullDate(row.ActualEnd),
		ProgressPercent: row.ProgressPercent,
		Status:          row.Status,
		SortOrder:       row.SortOrder,
		UpdatedAt:       timeRFC3339(row.UpdatedAt),
	}
}

func (h *ProjectsHandler) siteProject(w http.ResponseWriter, r *http.Request, permission string) (Scope, db.GetProjectByPublicIDRow, bool) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	if !h.callerHas(ctx, permission) {
		httpx.WriteForbidden(w, permission)
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	// No projects.view requirement here: site staff (clerk, engineer,
	// storekeeper) reach these endpoints with site permissions alone.
	// loadProject -> canSeeProject still confines them to projects they are a
	// member of, are site-assigned to, or can view company-wide.
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	return scope, project, ok
}

func sitePublicID(w http.ResponseWriter, raw string) ([]byte, bool) {
	if strings.TrimSpace(raw) == "" {
		httpx.WriteBadRequest(w, "site_public_id is required")
		return nil, false
	}
	return parsePublicID(w, raw)
}

// siteScope resolves how site-level scoping applies to the caller. It returns
// the user ID to pass as the queries' scope_user_id (0 = unrestricted) plus
// every site ID the caller is assigned to company-wide (nil when
// unrestricted). Scoping only bites for users who hold site-staff
// assignments and lack the company-wide site permissions - and it applies in
// every project, so an assignment in one project never leaks visibility into
// another.
func (h *ProjectsHandler) siteScope(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow) (uint64, []uint64, bool) {
	_ = project
	if h.callerHas(ctx, rbac.ProjectsViewAll) || h.callerHas(ctx, rbac.SitesStaffManage) {
		return 0, nil, true
	}
	ids, err := h.q.ListCallerAllAssignedSiteIDs(ctx, db.ListCallerAllAssignedSiteIDsParams{
		CompanyID: scope.CompanyID, UserID: scope.UserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "resolve site scope: query failed", "error", err)
		httpx.WriteInternalError(w)
		return 0, nil, false
	}
	if len(ids) == 0 {
		return 0, nil, true
	}
	return scope.UserID, ids, true
}

// requireSiteScope writes 403 and returns false when the caller is scoped to
// assigned sites and siteID is not one of them.
func (h *ProjectsHandler) requireSiteScope(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow, siteID uint64) bool {
	uid, ids, ok := h.siteScope(ctx, w, scope, project)
	if !ok {
		return false
	}
	if uid == 0 {
		return true
	}
	for _, id := range ids {
		if id == siteID {
			return true
		}
	}
	httpx.WriteForbidden(w, rbac.SitesView)
	return false
}

// siteFilterID resolves the optional ?site=<site_public_id> query param to an
// internal site ID. Returns 0 when no filter was requested.
func (h *ProjectsHandler) siteFilterID(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow, raw string) (uint64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, true
	}
	site, ok := h.projectSite(ctx, w, scope, project, raw)
	if !ok {
		return 0, false
	}
	return site.ID, true
}

func (h *ProjectsHandler) projectSite(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow, raw string) (db.ProjectSite, bool) {
	idBytes, ok := sitePublicID(w, raw)
	if !ok {
		return db.ProjectSite{}, false
	}
	site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "site")
		} else {
			slog.ErrorContext(ctx, "load site management site: query failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return db.ProjectSite{}, false
	}
	if site.ProjectID != project.ID {
		httpx.WriteNotFound(w, "site")
		return db.ProjectSite{}, false
	}
	return site, true
}

// ListSiteRequests GET /v1/projects/{public_id}/site-requests
func (h *ProjectsHandler) ListSiteRequests(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SitesView)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	siteID, ok := h.siteFilterID(r.Context(), w, scope, project, r.URL.Query().Get("site"))
	if !ok {
		return
	}
	scopeUID, _, ok := h.siteScope(r.Context(), w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListSiteRequests(r.Context(), db.ListSiteRequestsParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: siteID, ScopeUserID: scopeUID, ScopeProjectID: project.ID, Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "list site requests: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSiteRequests(r.Context(), db.CountSiteRequestsParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: siteID, ScopeUserID: scopeUID, ScopeProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "count site requests: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	itemsByRequest := map[uint64][]siteRequestItemView{}
	if len(rows) > 0 {
		ids := make([]uint64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		itemRows, err := h.q.ListSiteRequestItemsForRequests(r.Context(), db.ListSiteRequestItemsForRequestsParams{
			CompanyID: scope.CompanyID, RequestIds: ids,
		})
		if err != nil {
			slog.ErrorContext(r.Context(), "list site request items: query failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		for _, item := range itemRows {
			itemsByRequest[item.RequestID] = append(itemsByRequest[item.RequestID], siteRequestItemView{
				ItemNumber: item.ItemNumber, Description: item.Description,
				Quantity: item.Quantity, UnitCode: item.UnitCode,
			})
		}
	}
	out := make([]siteRequestView, 0, len(rows))
	for _, row := range rows {
		view := siteRequestToView(row, publicID(project.PublicID), itemsByRequest[row.ID])
		out = append(out, view)
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"requests": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// ListProcurementSiteMaterialRequests includes material-type Site Management
// requests in Procurement's Project Material Requests list.
func (h *ProjectsHandler) ListProcurementSiteMaterialRequests(w http.ResponseWriter, r *http.Request) {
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

	status := nullIfBlank(strings.TrimSpace(r.URL.Query().Get("status")))
	search := nullIfBlank(strings.TrimSpace(r.URL.Query().Get("search")))
	viewAll, memberUserID := h.projectScope(ctx, scope)
	params := db.ListProcurementSiteMaterialRequestsParams{
		CompanyID: scope.CompanyID, Status: status, Search: search,
		ViewAll: viewAll, MemberUserID: sql.NullInt64{Int64: int64(memberUserID), Valid: true},
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	}
	rows, err := h.q.ListProcurementSiteMaterialRequests(ctx, params)
	if err != nil {
		slog.ErrorContext(ctx, "list procurement site material requests: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountProcurementSiteMaterialRequests(ctx, db.CountProcurementSiteMaterialRequestsParams{
		CompanyID: scope.CompanyID, Status: status, Search: search,
		ViewAll: viewAll, MemberUserID: sql.NullInt64{Int64: int64(memberUserID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "list procurement site material requests: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]procurementSiteMaterialRequestView, 0, len(rows))
	for _, row := range rows {
		requisitionPublicID := ""
		if row.RequisitionPublicID.Valid {
			requisitionPublicID = publicID([]byte(row.RequisitionPublicID.String))
		}
		views = append(views, procurementSiteMaterialRequestView{
			PublicID: publicID(row.PublicID), RequestNumber: row.RequestNumber,
			ProjectNumber: row.ProjectNumber, ProjectName: row.ProjectName,
			SiteName: row.SiteName, Title: row.Title, RequestedByName: row.RequestedByName,
			RequisitionPublicID: requisitionPublicID, RequisitionNumber: row.RequisitionNumber,
			Status: row.Status, Priority: row.Priority, RequiredDate: nullDate(row.RequiredBy),
			LineCount: row.LineCount, CreatedAt: timeRFC3339(row.CreatedAt),
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"requests": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

type siteRequestItemBody struct {
	Description string `json:"description"`
	Quantity    string `json:"quantity"`
	UnitCode    string `json:"unit_code"`
}

type createSiteRequestBody struct {
	SitePublicID  string                `json:"site_public_id"`
	RequestType   string                `json:"request_type"`
	Priority      string                `json:"priority"`
	Title         string                `json:"title"`
	Description   string                `json:"description"`
	RequiredBy    string                `json:"required_by"`
	EstimatedCost string                `json:"estimated_cost"`
	Items         []siteRequestItemBody `json:"items"`
}

// CreateSiteRequest POST /v1/projects/{public_id}/site-requests
func (h *ProjectsHandler) CreateSiteRequest(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SiteRequestsCreate)
	if !ok {
		return
	}
	ctx := r.Context()
	var body createSiteRequestBody
	if !decodeBody(w, r, &body) {
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	body.Description = strings.TrimSpace(body.Description)
	body.RequestType = strings.TrimSpace(body.RequestType)
	body.Priority = strings.TrimSpace(body.Priority)
	amount := strings.TrimSpace(body.EstimatedCost)
	if !siteRequestTypes[body.RequestType] {
		httpx.WriteBadRequest(w, "request_type must be material, plant, labour, information, inspection, variation, access or other")
		return
	}
	if body.Priority == "" {
		body.Priority = "normal"
	} else if !sitePriorities[body.Priority] {
		httpx.WriteBadRequest(w, "priority must be low, normal, high or urgent")
		return
	}
	if body.Title == "" || len(body.Title) > 200 || body.Description == "" || len(body.Description) > 10000 {
		httpx.WriteBadRequest(w, "title (200 characters max) and description (10,000 characters max) are required")
		return
	}
	if amount == "" {
		amount = "0"
	}
	if !siteMoneyPattern.MatchString(amount) {
		httpx.WriteBadRequest(w, "estimated_cost must be a non-negative amount with at most two decimal places")
		return
	}
	if len(body.Items) > 100 {
		httpx.WriteBadRequest(w, "a request can have at most 100 line items")
		return
	}
	for i := range body.Items {
		item := &body.Items[i]
		item.Description = strings.TrimSpace(item.Description)
		item.Quantity = strings.TrimSpace(item.Quantity)
		item.UnitCode = strings.TrimSpace(item.UnitCode)
		qty, err := strconv.ParseFloat(item.Quantity, 64)
		if item.Description == "" || len(item.Description) > 500 || item.UnitCode == "" || len(item.UnitCode) > 20 ||
			err != nil || qty <= 0 {
			httpx.WriteBadRequest(w, "each item needs a description (500 chars max), a positive quantity and a unit code")
			return
		}
	}
	requiredBy, err := parseDateField("required_by", body.RequiredBy)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	site, ok := h.projectSite(ctx, w, scope, project, body.SitePublicID)
	if !ok || !h.requireSiteScope(ctx, w, scope, project, site.ID) {
		return
	}
	public, publicString := db.NewPublicID()
	requestNumber := fmt.Sprintf("SR-%s-%s", tenantNow().Format("2006"), strings.ToUpper(publicString[:8]))
	var created db.SiteRequest
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateSiteRequest(ctx, db.CreateSiteRequestParams{
			PublicID: public, CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: site.ID,
			RequestNumber: requestNumber, RequestType: body.RequestType, Priority: body.Priority,
			Title: body.Title, Description: body.Description, RequiredBy: requiredBy,
			EstimatedCost: amount, RequestedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		created.ID = uint64(id)
		created.Status = "draft"
		for i, item := range body.Items {
			if err := q.InsertSiteRequestItem(ctx, db.InsertSiteRequestItemParams{
				CompanyID: scope.CompanyID, RequestID: created.ID,
				ItemNumber: int32(i + 1), Description: item.Description,
				Quantity: item.Quantity, UnitCode: item.UnitCode,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if writeApprovalRuleError(w, err) {
			return
		}
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a site request already exists with conflicting details")
			return
		}
		slog.ErrorContext(ctx, "create site request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteRequestCreate, EntitySiteRequest, publicID(public),
		map[string]interface{}{"project_id": publicID(project.PublicID), "site_id": publicID(site.PublicID), "status": created.Status})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"public_id": publicID(public), "request_number": requestNumber, "status": created.Status,
		"approval_public_id": nil,
	})
}

// ListSiteReports GET /v1/projects/{public_id}/site-reports
func (h *ProjectsHandler) ListSiteReports(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SitesView)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	siteID, ok := h.siteFilterID(r.Context(), w, scope, project, r.URL.Query().Get("site"))
	if !ok {
		return
	}
	scopeUID, _, ok := h.siteScope(r.Context(), w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListSiteReports(r.Context(), db.ListSiteReportsParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: siteID, ScopeUserID: scopeUID, ScopeProjectID: project.ID, Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "list site reports: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSiteReports(r.Context(), db.CountSiteReportsParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: siteID, ScopeUserID: scopeUID, ScopeProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "count site reports: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]siteReportView, 0, len(rows))
	for _, row := range rows {
		view := siteReportToView(row, publicID(project.PublicID))
		out = append(out, view)
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"reports": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// companySiteReportView is one row of GET /v1/site-reports: the report plus the
// site and project it belongs to, for the company-wide Reports module.
type companySiteReportView struct {
	PublicID        string `json:"public_id"`
	ReportNumber    string `json:"report_number"`
	PeriodType      string `json:"period_type"`
	PeriodStart     string `json:"period_start"`
	PeriodEnd       string `json:"period_end"`
	Status          string `json:"status"`
	Weather         any    `json:"weather"`
	WorkforceCount  uint32 `json:"workforce_count"`
	WorkCompleted   string `json:"work_completed"`
	IssuesAndDelays any    `json:"issues_and_delays"`
	SafetyIncidents uint32 `json:"safety_incidents"`
	NextPeriodPlan  any    `json:"next_period_plan"`
	ProgressPercent any    `json:"progress_percent"`
	Resolution      any    `json:"resolution"`
	AuthorName      string `json:"author_name"`
	SubmittedAt     any    `json:"submitted_at"`
	CreatedAt       string `json:"created_at"`
	SitePublicID    string `json:"site_public_id"`
	SiteName        string `json:"site_name"`
	ProjectPublicID string `json:"project_public_id"`
	ProjectName     string `json:"project_name"`
}

// ListCompanySiteReports GET /v1/site-reports lists site reports across every
// project for the Reports module, scoped to the caller's site assignments the
// same way GET /v1/sites is. Optional filters: site (public id), status,
// period_type.
func (h *ProjectsHandler) ListCompanySiteReports(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SitesReportsView) {
		httpx.WriteForbidden(w, rbac.SitesReportsView)
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	var siteFilterID uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("site")); raw != "" {
		siteBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: siteBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "site")
				return
			}
			slog.ErrorContext(ctx, "list company site reports: site lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		siteFilterID = site.ID
	}

	var scopeUID uint64
	if !h.callerHas(ctx, rbac.ProjectsViewAll) && !h.callerHas(ctx, rbac.SitesStaffManage) {
		ids, err := h.q.ListCallerAllAssignedSiteIDs(ctx, db.ListCallerAllAssignedSiteIDsParams{
			CompanyID: scope.CompanyID, UserID: scope.UserID,
		})
		if err != nil {
			slog.ErrorContext(ctx, "list company site reports: scope query failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if len(ids) > 0 {
			scopeUID = scope.UserID
		}
	}

	params := db.ListCompanySiteReportsParams{
		CompanyID:   scope.CompanyID,
		SiteID:      siteFilterID,
		Status:      strings.TrimSpace(r.URL.Query().Get("status")),
		PeriodType:  strings.TrimSpace(r.URL.Query().Get("period_type")),
		ScopeUserID: scopeUID,
		Limit:       int32(page.Limit),
		Offset:      int32(page.Offset),
	}
	rows, err := h.q.ListCompanySiteReports(ctx, params)
	if err != nil {
		slog.ErrorContext(ctx, "list company site reports: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountCompanySiteReports(ctx, db.CountCompanySiteReportsParams{
		CompanyID: params.CompanyID, SiteID: params.SiteID,
		Status: params.Status, PeriodType: params.PeriodType, ScopeUserID: params.ScopeUserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count company site reports: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]companySiteReportView, 0, len(rows))
	for _, row := range rows {
		out = append(out, companySiteReportView{
			PublicID:        publicID(row.PublicID),
			ReportNumber:    row.ReportNumber,
			PeriodType:      row.PeriodType,
			PeriodStart:     dateOnly(row.PeriodStart),
			PeriodEnd:       dateOnly(row.PeriodEnd),
			Status:          row.Status,
			Weather:         nullStr(row.Weather),
			WorkforceCount:  row.WorkforceCount,
			WorkCompleted:   row.WorkCompleted,
			IssuesAndDelays: nullStr(row.IssuesAndDelays),
			SafetyIncidents: row.SafetyIncidents,
			NextPeriodPlan:  nullStr(row.NextPeriodPlan),
			ProgressPercent: nullStr(row.ProgressPercent),
			Resolution:      nullStr(row.Resolution),
			AuthorName:      row.AuthorName,
			SubmittedAt:     nullTimeRFC3339(row.SubmittedAt),
			CreatedAt:       timeRFC3339(row.CreatedAt),
			SitePublicID:    row.SitePublicID,
			SiteName:        row.SiteName,
			ProjectPublicID: row.ProjectPublicID,
			ProjectName:     row.ProjectName,
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"reports": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

type createSiteReportBody struct {
	SitePublicID    string `json:"site_public_id"`
	PeriodType      string `json:"period_type"`
	PeriodStart     string `json:"period_start"`
	PeriodEnd       string `json:"period_end"`
	Weather         string `json:"weather"`
	WorkforceCount  uint32 `json:"workforce_count"`
	WorkCompleted   string `json:"work_completed"`
	IssuesAndDelays string `json:"issues_and_delays"`
	SafetyIncidents uint32 `json:"safety_incidents"`
	NextPeriodPlan  string `json:"next_period_plan"`
	ProgressPercent string `json:"progress_percent"`
}

func validateReportPeriod(periodType, startText, endText string) (time.Time, time.Time, string) {
	if periodType != "weekly" && periodType != "monthly" {
		return time.Time{}, time.Time{}, "period_type must be weekly or monthly"
	}
	start, err := time.Parse("2006-01-02", strings.TrimSpace(startText))
	if err != nil {
		return time.Time{}, time.Time{}, "period_start must be a date in YYYY-MM-DD form"
	}
	end, err := time.Parse("2006-01-02", strings.TrimSpace(endText))
	if err != nil {
		return time.Time{}, time.Time{}, "period_end must be a date in YYYY-MM-DD form"
	}
	if periodType == "weekly" {
		weekday := (int(start.Weekday()) + 6) % 7
		if weekday != 0 || !end.Equal(start.AddDate(0, 0, 6)) {
			return time.Time{}, time.Time{}, "weekly reports must run Monday through Sunday"
		}
	} else {
		if start.Day() != 1 || !end.Equal(start.AddDate(0, 1, -1)) {
			return time.Time{}, time.Time{}, "monthly reports must cover a full calendar month"
		}
	}
	return start.UTC(), end.UTC(), ""
}

// CreateSiteReport POST /v1/projects/{public_id}/site-reports. Reports are
// submitted into the shared approval engine in the same transaction.
func (h *ProjectsHandler) CreateSiteReport(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SiteReportsCreate)
	if !ok {
		return
	}
	ctx := r.Context()
	var body createSiteReportBody
	if !decodeBody(w, r, &body) {
		return
	}
	body.WorkCompleted = strings.TrimSpace(body.WorkCompleted)
	if len(body.WorkCompleted) == 0 || len(body.WorkCompleted) > 10000 ||
		len(body.IssuesAndDelays) > 10000 || len(body.NextPeriodPlan) > 10000 || len(body.Weather) > 120 {
		httpx.WriteBadRequest(w, "work_completed is required; report text fields are limited to 10,000 characters and weather to 120")
		return
	}
	start, end, problem := validateReportPeriod(body.PeriodType, body.PeriodStart, body.PeriodEnd)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	progress := sql.NullString{}
	if raw := strings.TrimSpace(body.ProgressPercent); raw != "" {
		value, err := strconv.ParseFloat(raw, 64)
		if err != nil || !sitePercentPattern.MatchString(raw) || value < 0 || value > 100 {
			httpx.WriteBadRequest(w, "progress_percent must be between 0 and 100")
			return
		}
		progress = sql.NullString{String: raw, Valid: true}
	}
	site, ok := h.projectSite(ctx, w, scope, project, body.SitePublicID)
	if !ok || !h.requireSiteScope(ctx, w, scope, project, site.ID) {
		return
	}
	public, publicString := db.NewPublicID()
	reportNumber := fmt.Sprintf("SRPT-%s-%s", tenantNow().Format("2006"), strings.ToUpper(publicString[:8]))
	// Reports are submitted directly - no approval step. Filing the report is
	// the send action, so it lands as 'submitted' straight away.
	const status = "submitted"
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateSiteReport(ctx, db.CreateSiteReportParams{
			PublicID: public, CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: site.ID,
			ReportNumber: reportNumber, PeriodType: body.PeriodType, PeriodStart: start, PeriodEnd: end,
			Weather: nullIfBlank(strings.TrimSpace(body.Weather)), WorkforceCount: body.WorkforceCount,
			WorkCompleted: body.WorkCompleted, IssuesAndDelays: nullIfBlank(strings.TrimSpace(body.IssuesAndDelays)),
			SafetyIncidents: body.SafetyIncidents, NextPeriodPlan: nullIfBlank(strings.TrimSpace(body.NextPeriodPlan)),
			ProgressPercent: progress, SubmittedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		return q.SetSiteReportApproval(ctx, db.SetSiteReportApprovalParams{
			Status: status, ApprovalRequestID: sql.NullInt64{},
			CompanyID: scope.CompanyID, ID: uint64(id),
		})
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a report already exists for this site and reporting period")
			return
		}
		slog.ErrorContext(ctx, "create site report: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteReportCreate, EntitySiteReport, publicID(public),
		map[string]interface{}{"project_id": publicID(project.PublicID), "period_type": body.PeriodType, "status": status})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"public_id": publicID(public), "report_number": reportNumber, "status": status,
	})
}

// ListSiteMilestones GET /v1/projects/{public_id}/site-milestones
func (h *ProjectsHandler) ListSiteMilestones(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SitesView)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	siteID, ok := h.siteFilterID(r.Context(), w, scope, project, r.URL.Query().Get("site"))
	if !ok {
		return
	}
	scopeUID, _, ok := h.siteScope(r.Context(), w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListSiteMilestones(r.Context(), db.ListSiteMilestonesParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID,
		SiteID: sql.NullInt64{Int64: int64(siteID), Valid: true}, ScopeUserID: scopeUID, ScopeProjectID: project.ID,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "list site milestones: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountSiteMilestones(r.Context(), db.CountSiteMilestonesParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID,
		SiteID: sql.NullInt64{Int64: int64(siteID), Valid: true}, ScopeUserID: scopeUID, ScopeProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "count site milestones: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]siteMilestoneView, 0, len(rows))
	for _, row := range rows {
		out = append(out, siteMilestoneToView(row, publicID(project.PublicID)))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"milestones": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

type createSiteMilestoneBody struct {
	SitePublicID string `json:"site_public_id"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	PlannedStart string `json:"planned_start"`
	PlannedEnd   string `json:"planned_end"`
	SortOrder    int32  `json:"sort_order"`
}

func (h *ProjectsHandler) CreateSiteMilestone(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SiteMilestonesManage)
	if !ok {
		return
	}
	ctx := r.Context()
	var body createSiteMilestoneBody
	if !decodeBody(w, r, &body) {
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	if body.Title == "" || len(body.Title) > 200 || len(body.Description) > 10000 || body.SortOrder < 0 {
		httpx.WriteBadRequest(w, "title is required (200 characters max), description must be under 10,000 characters and sort_order cannot be negative")
		return
	}
	start, err := parseDateField("planned_start", body.PlannedStart)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	end, err := parseDateField("planned_end", body.PlannedEnd)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if start.Valid && end.Valid && end.Time.Before(start.Time) {
		httpx.WriteBadRequest(w, "planned_end cannot be before planned_start")
		return
	}
	var siteID sql.NullInt64
	if strings.TrimSpace(body.SitePublicID) != "" {
		site, ok := h.projectSite(ctx, w, scope, project, body.SitePublicID)
		if !ok || !h.requireSiteScope(ctx, w, scope, project, site.ID) {
			return
		}
		siteID = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	public, _ := db.NewPublicID()
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateSiteMilestone(ctx, db.CreateSiteMilestoneParams{
			PublicID: public, CompanyID: scope.CompanyID, ProjectID: project.ID,
			SiteID: siteID, Title: body.Title, Description: nullIfBlank(strings.TrimSpace(body.Description)),
			PlannedStart: start, PlannedEnd: end, SortOrder: body.SortOrder, CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		return q.InsertSiteMilestoneUpdate(ctx, db.InsertSiteMilestoneUpdateParams{
			CompanyID: scope.CompanyID, MilestoneID: uint64(id), ProgressPercent: "0",
			Status: "planned", Note: sql.NullString{String: "Milestone created", Valid: true},
			RecordedByUserID: scope.UserID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "create site milestone: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteMilestoneCreate, EntitySiteMilestone, publicID(public),
		map[string]interface{}{"project_id": publicID(project.PublicID)})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(public)})
}

type updateSiteMilestoneBody struct {
	ProgressPercent string `json:"progress_percent"`
	Status          string `json:"status"`
	Note            string `json:"note"`
}

func (h *ProjectsHandler) UpdateSiteMilestoneProgress(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SiteMilestonesManage)
	if !ok {
		return
	}
	ctx := r.Context()
	idBytes, ok := parsePublicID(w, r.PathValue("milestone_public_id"))
	if !ok {
		return
	}
	milestone, err := h.q.GetSiteMilestoneByPublicID(ctx, db.GetSiteMilestoneByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "milestone")
		} else {
			slog.ErrorContext(ctx, "load site milestone: query failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}
	if milestone.ProjectID != project.ID {
		httpx.WriteNotFound(w, "milestone")
		return
	}
	if milestone.SiteID.Valid && !h.requireSiteScope(ctx, w, scope, project, uint64(milestone.SiteID.Int64)) {
		return
	}
	var body updateSiteMilestoneBody
	if !decodeBody(w, r, &body) {
		return
	}
	body.ProgressPercent = strings.TrimSpace(body.ProgressPercent)
	value, err := strconv.ParseFloat(body.ProgressPercent, 64)
	if err != nil || !sitePercentPattern.MatchString(body.ProgressPercent) || value < 0 || value > 100 {
		httpx.WriteBadRequest(w, "progress_percent must be between 0 and 100")
		return
	}
	if !siteMilestoneStatuses[body.Status] {
		httpx.WriteBadRequest(w, "status must be planned, in_progress, completed, blocked or cancelled")
		return
	}
	if (body.Status == "completed") != (value == 100) ||
		(body.Status == "planned" && value > 0) ||
		(body.Status == "in_progress" && (value == 0 || value == 100)) {
		httpx.WriteBadRequest(w, "completed milestones must be 100% complete, and 100% progress requires completed status")
		return
	}
	if len(body.Note) > 1000 {
		httpx.WriteBadRequest(w, "note must be 1,000 characters or fewer")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpdateSiteMilestoneProgress(ctx, db.UpdateSiteMilestoneProgressParams{
			ProgressPercent: body.ProgressPercent, Status: body.Status, Column3: body.ProgressPercent,
			Column4: body.ProgressPercent, CompanyID: scope.CompanyID, ID: milestone.ID,
		}); err != nil {
			return err
		}
		return q.InsertSiteMilestoneUpdate(ctx, db.InsertSiteMilestoneUpdateParams{
			CompanyID: scope.CompanyID, MilestoneID: milestone.ID,
			ProgressPercent: body.ProgressPercent, Status: body.Status,
			Note: nullIfBlank(strings.TrimSpace(body.Note)), RecordedByUserID: scope.UserID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "update site milestone progress: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteMilestoneUpdate, EntitySiteMilestone, publicID(milestone.PublicID),
		map[string]interface{}{"progress_percent": body.ProgressPercent, "status": body.Status})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

func (h *ProjectsHandler) ListSiteMilestoneUpdates(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SitesView)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("milestone_public_id"))
	if !ok {
		return
	}
	milestone, err := h.q.GetSiteMilestoneByPublicID(r.Context(), db.GetSiteMilestoneByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "milestone")
		} else {
			httpx.WriteInternalError(w)
		}
		return
	}
	if milestone.ProjectID != project.ID {
		httpx.WriteNotFound(w, "milestone")
		return
	}
	rows, err := h.q.ListSiteMilestoneUpdates(r.Context(), db.ListSiteMilestoneUpdatesParams{
		CompanyID: scope.CompanyID, MilestoneID: milestone.ID,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "list milestone updates: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type updateView struct {
		ProgressPercent string `json:"progress_percent"`
		Status          string `json:"status"`
		Note            any    `json:"note"`
		RecordedBy      string `json:"recorded_by"`
		CreatedAt       string `json:"created_at"`
	}
	out := make([]updateView, 0, len(rows))
	for _, row := range rows {
		out = append(out, updateView{
			ProgressPercent: row.ProgressPercent, Status: row.Status, Note: nullStr(row.Note),
			RecordedBy: row.RecorderName, CreatedAt: timeRFC3339(row.CreatedAt),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"updates": out})
}

// Site staff management

type createSiteStaffBody struct {
	SitePublicID string `json:"site_public_id"`
	UserPublicID string `json:"user_public_id"`
	Role         string `json:"role"`
}

var siteStaffRoles = map[string]bool{
	"site_supervisor": true,
	"site_clerk":      true,
	"site_engineer":   true,
	"storekeeper":     true,
}

func (h *ProjectsHandler) ListSiteStaff(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SitesView)
	if !ok {
		return
	}
	rows, err := h.q.ListSiteStaff(r.Context(), db.ListSiteStaffParams{
		CompanyID: scope.CompanyID, ScopeProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "list site staff: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	staff := make([]siteStaffView, 0, len(rows))
	for _, row := range rows {
		staff = append(staff, siteStaffView{
			PublicID:     publicID(row.PublicID),
			UserPublicID: row.UserPublicID,
			UserName:     row.UserName,
			UserEmail:    row.UserEmail,
			SitePublicID: row.SitePublicID,
			SiteName:     row.SiteName,
			Role:         row.Role,
			AssignedAt:   timeRFC3339(row.AssignedAt),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"staff": staff})
}

func (h *ProjectsHandler) CreateSiteStaff(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SitesStaffManage)
	if !ok {
		return
	}
	ctx := r.Context()
	var body createSiteStaffBody
	if !decodeBody(w, r, &body) {
		return
	}
	body.Role = strings.TrimSpace(body.Role)
	if !siteStaffRoles[body.Role] {
		httpx.WriteBadRequest(w, "role must be site_supervisor, site_clerk, site_engineer or storekeeper")
		return
	}
	site, ok := h.projectSite(ctx, w, scope, project, body.SitePublicID)
	if !ok {
		return
	}
	user, ok := h.userByPublicID(ctx, w, scope, body.UserPublicID)
	if !ok {
		return
	}
	public, _ := db.NewPublicID()
	var id int64
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.CreateSiteStaffAssignment(ctx, db.CreateSiteStaffAssignmentParams{
			PublicID:         public,
			CompanyID:        scope.CompanyID,
			ProjectID:        project.ID,
			SiteID:           site.ID,
			UserID:           user.ID,
			Role:             body.Role,
			AssignedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "this user already has this role on this site")
			return
		}
		slog.ErrorContext(ctx, "create site staff: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteStaffCreate, EntitySiteStaff, publicID(public),
		map[string]interface{}{"site_id": site.ID, "user_id": user.ID, "role": body.Role})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"public_id": publicID(public),
		"id":        id,
	})
}

func (h *ProjectsHandler) DeleteSiteStaff(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SitesStaffManage) {
		httpx.WriteForbidden(w, rbac.SitesStaffManage)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	staff, err := h.q.GetSiteStaffByPublicID(ctx, db.GetSiteStaffByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "site staff assignment")
		} else {
			httpx.WriteInternalError(w)
		}
		return
	}
	if !h.canSeeProject(ctx, w, scope, staff.ProjectID) {
		return
	}
	err = h.q.DeleteSiteStaffAssignment(r.Context(), db.DeleteSiteStaffAssignmentParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "delete site staff: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteStaffDelete, EntitySiteStaff, publicID(idBytes),
		map[string]interface{}{"site_id": staff.SiteID, "user_id": staff.UserID, "role": staff.Role})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (h *ProjectsHandler) userByPublicID(ctx context.Context, w http.ResponseWriter, scope Scope, publicID string) (db.User, bool) {
	idBytes, ok := parsePublicID(w, publicID)
	if !ok {
		return db.User{}, false
	}
	user, err := h.q.GetUserByPublicID(ctx, idBytes)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "user")
		} else {
			httpx.WriteInternalError(w)
		}
		return db.User{}, false
	}
	return user, true
}

type siteRecordRef struct {
	ID         uint64
	ProjectID  uint64
	EntityType string
}

func (h *ProjectsHandler) siteRecord(ctx context.Context, scope Scope, kind string, public []byte) (siteRecordRef, error) {
	switch kind {
	case "request":
		row, err := h.q.GetSiteRequestByPublicID(ctx, db.GetSiteRequestByPublicIDParams{CompanyID: scope.CompanyID, PublicID: public})
		return siteRecordRef{ID: row.ID, ProjectID: row.ProjectID, EntityType: "site_request"}, err
	case "report":
		row, err := h.q.GetSiteReportByPublicID(ctx, db.GetSiteReportByPublicIDParams{CompanyID: scope.CompanyID, PublicID: public})
		return siteRecordRef{ID: row.ID, ProjectID: row.ProjectID, EntityType: "site_report"}, err
	case "milestone":
		row, err := h.q.GetSiteMilestoneByPublicID(ctx, db.GetSiteMilestoneByPublicIDParams{CompanyID: scope.CompanyID, PublicID: public})
		return siteRecordRef{ID: row.ID, ProjectID: row.ProjectID, EntityType: "site_milestone"}, err
	default:
		return siteRecordRef{}, sql.ErrNoRows
	}
}

func (h *ProjectsHandler) SiteRecordDocuments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	// Site staff attach files to their records with documents.create/download,
	// not the full documents workspace, so sites.view alone is enough here -
	// the confidentiality filter below still decides which documents show.
	if !h.callerHas(ctx, rbac.SitesView) {
		httpx.WriteForbidden(w, rbac.SitesView)
		return
	}
	public, ok := parsePublicID(w, r.PathValue("record_public_id"))
	if !ok {
		return
	}
	record, err := h.siteRecord(ctx, scope, r.PathValue("record_type"), public)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "site record")
		} else {
			httpx.WriteInternalError(w)
		}
		return
	}
	if !h.canSeeProject(ctx, w, scope, record.ProjectID) {
		return
	}
	access := accessFor(ctx, scope)
	rows, err := h.q.ListSiteRecordDocuments(ctx, db.ListSiteRecordDocumentsParams{
		CompanyID: scope.CompanyID, EntityType: record.EntityType, EntityID: record.ID,
		UserID: scope.UserID, CanViewRestricted: access.CanViewRestricted,
		ShareUserID: access.ShareUserID, ShareRoleID: access.ShareRoleID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list site record documents: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type linkedDocument struct {
		PublicID       string  `json:"public_id"`
		Title          string  `json:"title"`
		DocumentNumber string  `json:"document_number"`
		Status         string  `json:"status"`
		FileName       *string `json:"file_name"`
		DownloadURL    *string `json:"download_url"`
	}
	out := make([]linkedDocument, 0, len(rows))
	for _, row := range rows {
		item := linkedDocument{
			PublicID: publicID(row.PublicID), Title: row.Title,
			DocumentNumber: row.DocumentNumber, Status: row.Status,
		}
		if row.FileName.Valid {
			name := row.FileName.String
			item.FileName = &name
		}
		if row.CurrentVersionNumber.Valid && row.CurrentVersionNumber.Int32 > 0 {
			url := downloadPathFor(publicID(row.PublicID), uint32(row.CurrentVersionNumber.Int32))
			item.DownloadURL = &url
		}
		out = append(out, item)
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"documents": out})
}

type siteDocumentLinkBody struct {
	DocumentPublicID string `json:"document_public_id"`
}

func (h *ProjectsHandler) LinkSiteRecordDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	// Attaching is part of filing a site record: whoever can upload a document
	// (documents.create) or manage documents (documents.update) may link one.
	if !h.callerHas(ctx, rbac.SitesView) ||
		(!h.callerHas(ctx, rbac.DocumentsUpdate) && !h.callerHas(ctx, rbac.DocumentsCreate)) {
		httpx.WriteForbidden(w, rbac.DocumentsUpdate)
		return
	}
	recordPublic, ok := parsePublicID(w, r.PathValue("record_public_id"))
	if !ok {
		return
	}
	record, err := h.siteRecord(ctx, scope, r.PathValue("record_type"), recordPublic)
	if err != nil {
		httpx.WriteNotFound(w, "site record")
		return
	}
	if !h.canSeeProject(ctx, w, scope, record.ProjectID) {
		return
	}
	var body siteDocumentLinkBody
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
		slog.ErrorContext(ctx, "link site document: document lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	err = h.q.CreateSiteRecordDocumentLink(ctx, db.CreateSiteRecordDocumentLinkParams{
		CompanyID: scope.CompanyID, DocumentID: doc.ID, EntityType: record.EntityType, EntityID: record.ID,
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "document is already linked to this site record")
			return
		}
		slog.ErrorContext(ctx, "link site document: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteDocumentLink, record.EntityType, r.PathValue("record_public_id"),
		map[string]interface{}{"document_public_id": publicID(doc.PublicID)})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "linked"})
}

func (h *ProjectsHandler) UnlinkSiteRecordDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.SitesView) ||
		(!h.callerHas(ctx, rbac.DocumentsUpdate) && !h.callerHas(ctx, rbac.DocumentsCreate)) {
		httpx.WriteForbidden(w, rbac.DocumentsUpdate)
		return
	}
	recordPublic, ok := parsePublicID(w, r.PathValue("record_public_id"))
	if !ok {
		return
	}
	record, err := h.siteRecord(ctx, scope, r.PathValue("record_type"), recordPublic)
	if err != nil {
		httpx.WriteNotFound(w, "site record")
		return
	}
	if !h.canSeeProject(ctx, w, scope, record.ProjectID) {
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
		CompanyID: scope.CompanyID, DocumentID: doc.ID, EntityType: record.EntityType, EntityID: record.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "unlink site document: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteDocumentUnlink, record.EntityType, r.PathValue("record_public_id"),
		map[string]interface{}{"document_public_id": publicID(doc.PublicID)})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "unlinked"})
}

// --- Site request procurement lifecycle ---------------------------------------
// draft -> sent (raises a draft PR) -> delivered -> received (clerk confirms
// into the site store, which writes stock-in movements).

func (h *ProjectsHandler) loadSiteRequestForLifecycle(w http.ResponseWriter, r *http.Request, scope Scope, project db.GetProjectByPublicIDRow) (db.SiteRequest, bool) {
	idBytes, ok := parsePublicID(w, r.PathValue("request_public_id"))
	if !ok {
		return db.SiteRequest{}, false
	}
	sr, err := h.q.GetSiteRequestByPublicID(r.Context(), db.GetSiteRequestByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil || sr.ProjectID != project.ID {
		httpx.WriteNotFound(w, "site request")
		return db.SiteRequest{}, false
	}
	if !h.requireSiteScope(r.Context(), w, scope, project, sr.SiteID) {
		return db.SiteRequest{}, false
	}
	return sr, true
}

// SendSiteRequest POST .../site-requests/{request_public_id}/send
// Hands the request to procurement: status draft -> sent and a draft PR is
// raised in the same transaction.
func (h *ProjectsHandler) SendSiteRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteProject(w, r, rbac.SiteRequestsCreate)
	if !ok {
		return
	}
	sr, ok := h.loadSiteRequestForLifecycle(w, r, scope, project)
	if !ok {
		return
	}
	if sr.Status != "draft" && sr.Status != "returned" {
		httpx.WriteBadRequest(w, "only a draft or returned request can be sent to procurement")
		return
	}
	if sr.RequestType != "material" && sr.RequestType != "plant" {
		httpx.WriteBadRequest(w, "only material and plant requests go to procurement - this request type is actioned on site")
		return
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.SendSiteRequestToProcurement(ctx, db.SendSiteRequestToProcurementParams{
			CompanyID: scope.CompanyID, ID: sr.ID,
		})
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errf("request is no longer a draft")
		}
		return h.createRequisitionForSiteRequestRow(ctx, q, scope.CompanyID, sr)
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "send site request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteRequestSend, EntitySiteRequest, publicID(project.PublicID), nil)
	h.notifyProcurementSiteRequest(r, scope, project, sr)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "sent"})
}

// notifyProcurementSiteRequest emails every active member holding the
// procurement role that a site request was sent their way. Fire-and-forget:
// a mail failure never fails the send itself.
func (h *ProjectsHandler) notifyProcurementSiteRequest(r *http.Request, scope Scope, project db.GetProjectByPublicIDRow, sr db.SiteRequest) {
	if h.mailer == nil || !h.mailer.Enabled() {
		return
	}
	ctx := r.Context()
	recipients, err := h.q.ListActiveMemberEmailsByRoleCode(ctx, db.ListActiveMemberEmailsByRoleCodeParams{
		CompanyID: scope.CompanyID, RoleCode: "procurement",
	})
	if err != nil {
		slog.ErrorContext(ctx, "site request notify: member lookup failed", "error", err)
		return
	}
	if len(recipients) == 0 {
		return
	}
	siteName := ""
	if site, err := h.q.GetProjectSite(ctx, db.GetProjectSiteParams{CompanyID: scope.CompanyID, ID: sr.SiteID}); err == nil {
		siteName = site.Name
	}
	requester := ""
	if u, err := h.q.GetUserByID(ctx, sr.RequestedByUserID); err == nil {
		requester = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	neededBy := ""
	if sr.RequiredBy.Valid {
		neededBy = sr.RequiredBy.Time.Format("2006-01-02")
	}
	go func() {
		for _, rec := range recipients {
			subject, text, html := mail.SiteRequestSentEmail(rec.FirstName, sr.Title, sr.RequestNumber, project.Name, siteName, sr.RequestType, neededBy, requester)
			if err := h.mailer.SendHTML(rec.Email, subject, text, html); err != nil {
				slog.ErrorContext(ctx, "site request procurement email failed", "error", err, "to", rec.Email)
				continue
			}
			slog.InfoContext(ctx, "site request procurement email sent", "to", rec.Email, "request", sr.RequestNumber)
		}
	}()
}

// DeliverSiteRequest POST .../site-requests/{request_public_id}/deliver
// Marks goods as arrived on site: sent -> delivered.
func (h *ProjectsHandler) DeliverSiteRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteProject(w, r, rbac.SiteReportsCreate)
	if !ok {
		return
	}
	sr, ok := h.loadSiteRequestForLifecycle(w, r, scope, project)
	if !ok {
		return
	}
	if sr.Status != "sent" {
		httpx.WriteBadRequest(w, "only a request sent to procurement can be marked delivered")
		return
	}
	res, err := h.q.MarkSiteRequestDelivered(ctx, db.MarkSiteRequestDeliveredParams{
		CompanyID: scope.CompanyID, ID: sr.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "deliver site request: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.WriteBadRequest(w, "request is no longer awaiting delivery")
		return
	}
	h.auditOf(r, scope, ActionSiteRequestDeliver, EntitySiteRequest, publicID(project.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "delivered"})
}

// ReceiveSiteRequest POST .../site-requests/{request_public_id}/receive
// The clerk confirms the goods into the site store: delivered -> received,
// and every request item becomes a stock-in movement in the same transaction.
func (h *ProjectsHandler) ReceiveSiteRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteProject(w, r, rbac.SitesStoreManage)
	if !ok {
		return
	}
	sr, ok := h.loadSiteRequestForLifecycle(w, r, scope, project)
	if !ok {
		return
	}
	if sr.Status != "delivered" {
		httpx.WriteBadRequest(w, "only a delivered request can be received into the store")
		return
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.ReceiveSiteRequest(ctx, db.ReceiveSiteRequestParams{
			CompanyID: scope.CompanyID, ID: sr.ID,
			ReceivedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		})
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errf("request is no longer awaiting receipt")
		}
		items, err := q.ListSiteRequestItems(ctx, db.ListSiteRequestItemsParams{
			CompanyID: scope.CompanyID, RequestID: sr.ID,
		})
		if err != nil {
			return err
		}
		for _, item := range items {
			name := strings.TrimSpace(item.Description)
			if name == "" {
				name = fmt.Sprintf("Item %d", item.ItemNumber)
			}
			if name == "" {
				continue
			}
			buf, _ := db.NewPublicID()
			if _, err := q.CreateSiteStoreMovement(ctx, db.CreateSiteStoreMovementParams{
				PublicID: buf, CompanyID: scope.CompanyID, ProjectID: sr.ProjectID, SiteID: sr.SiteID,
				MovementDate: tenantNow(), Direction: "in", Item: name,
				Quantity:         item.Quantity,
				Unit:             sql.NullString{String: item.UnitCode, Valid: item.UnitCode != ""},
				Note:             sql.NullString{String: "Received against " + sr.RequestNumber, Valid: true},
				RecordedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			}); err != nil {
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
		slog.ErrorContext(ctx, "receive site request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteRequestReceive, EntitySiteRequest, publicID(project.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "received"})
}

// UpdateSiteRequest PUT .../site-requests/{request_public_id}
// Draft-only edit of the header fields; item lines are replaced wholesale
// when items are supplied.
func (h *ProjectsHandler) UpdateSiteRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteProject(w, r, rbac.SiteRequestsCreate)
	if !ok {
		return
	}
	sr, ok := h.loadSiteRequestForLifecycle(w, r, scope, project)
	if !ok {
		return
	}
	if sr.Status != "draft" && sr.Status != "returned" {
		httpx.WriteBadRequest(w, "only a draft or returned request can be edited")
		return
	}
	var body struct {
		RequestType   string `json:"request_type"`
		Priority      string `json:"priority"`
		Title         string `json:"title"`
		Description   string `json:"description"`
		RequiredBy    string `json:"required_by"`
		EstimatedCost string `json:"estimated_cost"`
		Items         []struct {
			Description string `json:"description"`
			Quantity    string `json:"quantity"`
			UnitCode    string `json:"unit_code"`
		} `json:"items"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	body.Description = strings.TrimSpace(body.Description)
	body.RequestType = strings.TrimSpace(body.RequestType)
	body.Priority = strings.TrimSpace(body.Priority)
	if !siteRequestTypes[body.RequestType] {
		httpx.WriteBadRequest(w, "request_type must be material, plant, labour, information, inspection, variation, access or other")
		return
	}
	if body.Priority == "" {
		body.Priority = "normal"
	} else if !sitePriorities[body.Priority] {
		httpx.WriteBadRequest(w, "priority must be low, normal, high or urgent")
		return
	}
	if body.Title == "" || body.Description == "" {
		httpx.WriteBadRequest(w, "title and description are required")
		return
	}
	amount := strings.TrimSpace(body.EstimatedCost)
	if amount == "" {
		amount = "0"
	}
	if !siteMoneyPattern.MatchString(amount) {
		httpx.WriteBadRequest(w, "estimated_cost must be a non-negative amount with at most two decimal places")
		return
	}
	var requiredBy sql.NullTime
	if d := strings.TrimSpace(body.RequiredBy); d != "" {
		parsed, err := time.ParseInLocation("2006-01-02", d, time.UTC)
		if err != nil {
			httpx.WriteBadRequest(w, "required_by must be YYYY-MM-DD")
			return
		}
		requiredBy = sql.NullTime{Time: parsed, Valid: true}
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.UpdateSiteRequestDraft(ctx, db.UpdateSiteRequestDraftParams{
			CompanyID: scope.CompanyID, ID: sr.ID,
			RequestType: body.RequestType, Priority: body.Priority,
			Title: body.Title, Description: body.Description,
			RequiredBy: requiredBy, EstimatedCost: amount,
		})
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return errf("request is no longer a draft")
		}
		if body.Items != nil {
			if err := q.DeleteSiteRequestItems(ctx, db.DeleteSiteRequestItemsParams{
				CompanyID: scope.CompanyID, RequestID: sr.ID,
			}); err != nil {
				return err
			}
			for i, item := range body.Items {
				desc := strings.TrimSpace(item.Description)
				if desc == "" {
					continue
				}
				if err := q.InsertSiteRequestItem(ctx, db.InsertSiteRequestItemParams{
					CompanyID: scope.CompanyID, RequestID: sr.ID,
					ItemNumber: int32(i + 1), Description: desc,
					Quantity: item.Quantity, UnitCode: item.UnitCode,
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
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "update site request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteRequestUpdate, EntitySiteRequest, publicID(project.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteSiteRequest DELETE .../site-requests/{request_public_id}
// Draft-only delete; once sent to procurement the request is part of the PR
// chain and must be cancelled there instead.
func (h *ProjectsHandler) DeleteSiteRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteProject(w, r, rbac.SiteRequestsCreate)
	if !ok {
		return
	}
	sr, ok := h.loadSiteRequestForLifecycle(w, r, scope, project)
	if !ok {
		return
	}
	if sr.Status != "draft" && sr.Status != "returned" {
		httpx.WriteBadRequest(w, "only a draft or returned request can be deleted - cancel it in procurement once sent")
		return
	}
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if _, err := q.DeleteSiteRequest(ctx, db.DeleteSiteRequestParams{
			CompanyID: scope.CompanyID, ID: sr.ID,
		}); err != nil {
			return err
		}
		return q.DeleteSiteRequestItems(ctx, db.DeleteSiteRequestItemsParams{
			CompanyID: scope.CompanyID, RequestID: sr.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete site request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteRequestDelete, EntitySiteRequest, publicID(project.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- HR routed requests -------------------------------------------------------
//
// Approved labour/access site requests land here for HR to action (staffing,
// access for people). They are company-wide - HR is not scoped to one project.
// A request leaves the queue when resolution is set by the fulfil action.

// ListHRSiteRequests GET /v1/hr/site-requests
func (h *ProjectsHandler) ListHRSiteRequests(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.HREmployeesView) {
		httpx.WriteForbidden(w, rbac.HREmployeesView)
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListHRRoutedSiteRequests(ctx, db.ListHRRoutedSiteRequestsParams{
		CompanyID: scope.CompanyID, Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list HR site requests: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountHRRoutedSiteRequests(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "count HR site requests: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	itemsByRequest := map[uint64][]siteRequestItemView{}
	if len(rows) > 0 {
		ids := make([]uint64, 0, len(rows))
		for _, row := range rows {
			ids = append(ids, row.ID)
		}
		itemRows, err := h.q.ListSiteRequestItemsForRequests(ctx, db.ListSiteRequestItemsForRequestsParams{
			CompanyID: scope.CompanyID, RequestIds: ids,
		})
		if err != nil {
			slog.ErrorContext(ctx, "list HR site request items: query failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		for _, item := range itemRows {
			itemsByRequest[item.RequestID] = append(itemsByRequest[item.RequestID], siteRequestItemView{
				ItemNumber: item.ItemNumber, Description: item.Description,
				Quantity: item.Quantity, UnitCode: item.UnitCode,
			})
		}
	}
	out := make([]siteRequestView, 0, len(rows))
	for _, row := range rows {
		out = append(out, siteRequestView{
			PublicID:        publicID(row.PublicID),
			ProjectPublicID: row.ProjectPublicID,
			SitePublicID:    row.SitePublicID,
			SiteName:        row.SiteName,
			RequestNumber:   row.RequestNumber,
			RequestType:     row.RequestType,
			Priority:        row.Priority,
			Title:           row.Title,
			Description:     row.Description,
			RequiredBy:      nullDate(row.RequiredBy),
			EstimatedCost:   row.EstimatedCost,
			Status:          row.Status,
			RequesterName:   row.RequesterName,
			CreatedAt:       timeRFC3339(row.CreatedAt),
			Items:           itemsByRequest[row.ID],
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"requests": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

type fulfilSiteRequestBody struct {
	Note string `json:"note"`
}

// FulfilSiteRequest POST /v1/hr/site-requests/{public_id}/fulfil
// Marks an approved labour/access request as actioned by HR. The note lands in
// resolution, which also removes it from the queue and shows on the site card.
func (h *ProjectsHandler) FulfilSiteRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.HREmployeesUpdate) {
		httpx.WriteForbidden(w, rbac.HREmployeesUpdate)
		return
	}
	var body fulfilSiteRequestBody
	if !decodeBody(w, r, &body) {
		return
	}
	public, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	siteRequest, err := h.q.GetSiteRequestByPublicID(ctx, db.GetSiteRequestByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: public,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "site request")
		} else {
			slog.ErrorContext(ctx, "load site request for HR fulfil: query failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}
	if siteRequest.Status != "approved" ||
		(siteRequest.RequestType != "labour" && siteRequest.RequestType != "access") {
		httpx.WriteBadRequest(w, "only an approved labour or access request can be marked fulfilled")
		return
	}
	note := strings.TrimSpace(body.Note)
	if note == "" {
		note = "Actioned by HR"
	}
	if len(note) > 2000 {
		httpx.WriteBadRequest(w, "note is limited to 2,000 characters")
		return
	}
	res, err := h.q.FulfilSiteRequest(ctx, db.FulfilSiteRequestParams{
		Resolution:       sql.NullString{String: note, Valid: true},
		ResolvedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		CompanyID:        scope.CompanyID,
		PublicID:         siteRequest.PublicID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fulfil site request: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		httpx.WriteError(w, http.StatusConflict, "this request was already actioned")
		return
	}
	h.auditOf(r, scope, ActionSiteRequestUpdate, EntitySiteRequest, r.PathValue("public_id"),
		map[string]interface{}{"action": "hr_fulfilled", "note": note})
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"fulfilled": true})
}

// SubmitSiteRequest POST /v1/projects/{public_id}/site-requests/{request_public_id}/submit
// Non-procurement request types (labour, access, information, inspection,
// variation, other) are actioned on site, so they go through the approval
// engine rather than procurement. Material and plant requests use
// SendSiteRequest - their authorization is the purchase requisition approval.
func (h *ProjectsHandler) SubmitSiteRequest(w http.ResponseWriter, r *http.Request) {
	scope, project, ok := h.siteProject(w, r, rbac.SiteRequestsCreate)
	if !ok {
		return
	}
	ctx := r.Context()
	sr, ok := h.loadSiteRequestForLifecycle(w, r, scope, project)
	if !ok {
		return
	}
	if sr.Status != "draft" && sr.Status != "returned" {
		httpx.WriteBadRequest(w, "only a draft or returned request can be submitted for approval")
		return
	}
	if sr.RequestType == "material" || sr.RequestType == "plant" {
		httpx.WriteBadRequest(w, "material and plant requests are sent to procurement instead")
		return
	}
	var approvalPublicID any
	var status string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		approval, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntitySiteRequest, sr.ID,
			sql.NullInt64{Int64: int64(project.ID), Valid: true}, sr.EstimatedCost)
		if err != nil {
			return err
		}
		if err := q.SetSiteRequestApproval(ctx, db.SetSiteRequestApprovalParams{
			Status:            approval.Status,
			ApprovalRequestID: sql.NullInt64{Int64: int64(approval.ID), Valid: true},
			CompanyID:         scope.CompanyID, ID: sr.ID,
		}); err != nil {
			return err
		}
		status = approval.Status
		approvalPublicID = publicID(approval.PublicID)
		return nil
	})
	if err != nil {
		if writeApprovalRuleError(w, err) {
			return
		}
		slog.ErrorContext(ctx, "submit site request: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteRequestUpdate, EntitySiteRequest, r.PathValue("request_public_id"),
		map[string]interface{}{"action": "submitted_for_approval", "status": status})
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"status": status, "approval_public_id": approvalPublicID,
	})
}
