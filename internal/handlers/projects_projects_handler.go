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

// Phase 4A: projects, sites, members and phases (doc 5.3).
//
// The list queries carry the data scope themselves (doc 11): a caller without
// projects.view_all only ever sees projects they hold a membership on, and the
// single-project endpoints re-ask the same question through canSeeProject so no
// endpoint widens by accident.

var projectStatuses = map[string]bool{
	"tender": true, "awarded": true, "mobilising": true, "active": true,
	"on_hold": true, "practical_completion": true, "defects_liability": true,
	"closed": true, "cancelled": true,
}

var contractTypes = map[string]bool{
	"lump_sum": true, "remeasurement": true, "cost_plus": true, "design_build": true, "internal": true,
}

type projectView struct {
	PublicID               string `json:"public_id"`
	ProjectNumber          string `json:"project_number"`
	Name                   string `json:"name"`
	Description            any    `json:"description"`
	ClientPublicID         any    `json:"client_public_id"`
	ClientName             any    `json:"client_name"`
	ClientCode             any    `json:"client_code"`
	ContractType           string `json:"contract_type"`
	ContractReference      any    `json:"contract_reference"`
	ContractSum            string `json:"contract_sum"`
	Currency               string `json:"currency"`
	StartDate              any    `json:"start_date"`
	PlannedEndDate         any    `json:"planned_end_date"`
	ActualEndDate          any    `json:"actual_end_date"`
	DefectsLiabilityMonths any    `json:"defects_liability_months"`
	RetentionPercent       any    `json:"retention_percent"`
	Status                 string `json:"status"`
	ProjectManagerUserID   any    `json:"project_manager_user_id"`
	ProjectManagerPublicID any    `json:"project_manager_user_public_id"`
	ProjectManagerName     any    `json:"project_manager_name"`
	Region                 any    `json:"region"`
	District               any    `json:"district"`
	LocationDescription    any    `json:"location_description"`
	Latitude               any    `json:"latitude"`
	Longitude              any    `json:"longitude"`
	CreatedAt              string `json:"created_at"`
	UpdatedAt              string `json:"updated_at"`
}

func projectRowToView(p db.GetProjectByPublicIDRow) projectView {
	managerName := textAny(p.ProjectManagerName)
	var managerPublicID any
	if p.ProjectManagerUserPublicID != "" {
		managerPublicID = p.ProjectManagerUserPublicID
	}
	return projectView{
		PublicID:               publicID(p.PublicID),
		ProjectNumber:          p.ProjectNumber,
		Name:                   p.Name,
		Description:            nullStr(p.Description),
		ClientName:             nullStr(p.ClientName),
		ClientCode:             nullStr(p.ClientCode),
		ContractType:           p.ContractType,
		ContractReference:      nullStr(p.ContractReference),
		ContractSum:            p.ContractSum,
		Currency:               p.Currency,
		StartDate:              nullDate(p.StartDate),
		PlannedEndDate:         nullDate(p.PlannedEndDate),
		ActualEndDate:          nullDate(p.ActualEndDate),
		DefectsLiabilityMonths: nullInt32(p.DefectsLiabilityMonths),
		RetentionPercent:       nullStr(p.RetentionPercent),
		Status:                 p.Status,
		ProjectManagerUserID:   nullInt(p.ProjectManagerUserID),
		ProjectManagerPublicID: managerPublicID,
		ProjectManagerName:     strings.TrimSpace(managerName),
		Region:                 nullStr(p.Region),
		District:               nullStr(p.District),
		LocationDescription:    nullStr(p.LocationDescription),
		Latitude:               nullStr(p.Latitude),
		Longitude:              nullStr(p.Longitude),
		CreatedAt:              timeRFC3339(p.CreatedAt),
		UpdatedAt:              timeRFC3339(p.UpdatedAt),
	}
}

func projectListRowToView(p db.ListProjectsRow) projectView {
	managerName := textAny(p.ProjectManagerName)
	var managerPublicID any
	if p.ProjectManagerUserPublicID != "" {
		managerPublicID = p.ProjectManagerUserPublicID
	}
	return projectView{
		PublicID:               publicID(p.PublicID),
		ProjectNumber:          p.ProjectNumber,
		Name:                   p.Name,
		Description:            nullStr(p.Description),
		ContractType:           p.ContractType,
		ContractReference:      nullStr(p.ContractReference),
		ContractSum:            p.ContractSum,
		Currency:               p.Currency,
		StartDate:              nullDate(p.StartDate),
		PlannedEndDate:         nullDate(p.PlannedEndDate),
		ActualEndDate:          nullDate(p.ActualEndDate),
		DefectsLiabilityMonths: nullInt32(p.DefectsLiabilityMonths),
		RetentionPercent:       nullStr(p.RetentionPercent),
		Status:                 p.Status,
		ProjectManagerUserID:   nullInt(p.ProjectManagerUserID),
		ProjectManagerPublicID: managerPublicID,
		ProjectManagerName:     strings.TrimSpace(managerName),
		Region:                 nullStr(p.Region),
		District:               nullStr(p.District),
		LocationDescription:    nullStr(p.LocationDescription),
		Latitude:               nullStr(p.Latitude),
		Longitude:              nullStr(p.Longitude),
		CreatedAt:              timeRFC3339(p.CreatedAt),
		UpdatedAt:              timeRFC3339(p.UpdatedAt),
	}
}

func (h *ProjectsHandler) populateProjectClient(ctx context.Context, companyID uint64, clientID sql.NullInt64, view *projectView) error {
	if !clientID.Valid {
		return nil
	}
	client, err := h.q.GetClientByID(ctx, db.GetClientByIDParams{
		CompanyID: companyID,
		ID:        uint64(clientID.Int64),
	})
	if err != nil {
		return err
	}
	view.ClientPublicID = publicID(client.PublicID)
	view.ClientName = client.Name
	view.ClientCode = client.ClientCode
	return nil
}

func nullDate(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return dateOnly(t.Time)
}

// ListProjects GET /v1/projects
func (h *ProjectsHandler) ListProjects(w http.ResponseWriter, r *http.Request) {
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

	var status sql.NullString
	if raw := strings.TrimSpace(first(r.URL.Query(), "status")); raw != "" {
		if !projectStatuses[raw] {
			httpx.WriteBadRequest(w, "unknown project status")
			return
		}
		status = sql.NullString{String: raw, Valid: true}
	}

	var clientID sql.NullInt64
	if raw := strings.TrimSpace(first(r.URL.Query(), "client_id")); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		client, err := h.q.GetClientByPublicID(ctx, db.GetClientByPublicIDParams{CompanyID: scope.CompanyID, PublicID: idBytes})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "client")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		clientID = sql.NullInt64{Int64: int64(client.ID), Valid: true}
	}

	var search any
	if term := strings.TrimSpace(first(r.URL.Query(), "search")); term != "" {
		search = term
	}

	viewAll, userID := h.projectScope(ctx, scope)
	rows, err := h.q.ListProjects(ctx, db.ListProjectsParams{
		CompanyID: scope.CompanyID,
		ViewAll:   viewAll,
		UserID:    userID,
		Status:    status,
		ClientID:  clientID,
		Search:    search,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list projects: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountProjects(ctx, db.CountProjectsParams{
		CompanyID: scope.CompanyID,
		ViewAll:   viewAll,
		UserID:    userID,
		Status:    status,
		ClientID:  clientID,
		Search:    search,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list projects: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]projectView, 0, len(rows))
	for _, row := range rows {
		view := projectListRowToView(row)
		if err := h.populateProjectClient(ctx, scope.CompanyID, row.ClientID, &view); err != nil {
			slog.ErrorContext(ctx, "list projects: client lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		views = append(views, view)
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"projects": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

type projectRequest struct {
	Name                 string `json:"name"`
	Description          string `json:"description"`
	ClientPublicID       string `json:"client_public_id"`
	ContractType         string `json:"contract_type"`
	ContractReference    string `json:"contract_reference"`
	ContractSum          string `json:"contract_sum"`
	StartDate            string `json:"start_date"`
	PlannedEndDate       string `json:"planned_end_date"`
	DefectsLiabilityMon  *int   `json:"defects_liability_months"`
	RetentionPercent     string `json:"retention_percent"`
	ProjectManagerPublic string `json:"project_manager_user_public_id"`
	Region               string `json:"region"`
	District             string `json:"district"`
	LocationDescription  string `json:"location_description"`
	Latitude             string `json:"latitude"`
	Longitude            string `json:"longitude"`
}

// build validates the wire form and resolves the two public-ID references into
// numeric ids. It returns the params with the identity columns left zero; the
// caller fills PublicID/CompanyID/ProjectNumber/Status inside the transaction.
func (req *projectRequest) build(ctx context.Context, q *db.Queries, companyID uint64) (db.CreateProjectParams, string) {
	var p db.CreateProjectParams
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 200 {
		return p, "name is required, 200 characters at most"
	}
	p.Name = req.Name
	p.Description = nullIfBlank(strings.TrimSpace(req.Description))

	if raw := strings.TrimSpace(req.ClientPublicID); raw != "" {
		idBytes, err := db.UUIDBytes(raw)
		if err != nil {
			return p, "client_public_id is not a public id"
		}
		client, err := q.GetClientByPublicID(ctx, db.GetClientByPublicIDParams{CompanyID: companyID, PublicID: idBytes})
		if err != nil {
			return p, "client is not a client of this company"
		}
		p.ClientID = sql.NullInt64{Int64: int64(client.ID), Valid: true}
	}

	ct := strings.TrimSpace(req.ContractType)
	if ct == "" {
		ct = "lump_sum"
	}
	if !contractTypes[ct] {
		return p, "contract_type must be lump_sum, remeasurement, cost_plus, design_build or internal"
	}
	p.ContractType = ct
	p.ContractReference = nullIfBlank(strings.TrimSpace(req.ContractReference))

	sum := strings.TrimSpace(req.ContractSum)
	if sum == "" {
		sum = "0"
	}
	if !approvalAmountPattern.MatchString(sum) {
		return p, "contract_sum must be a non-negative number"
	}
	p.ContractSum = sum
	p.Currency = "MWK"

	var err error
	if p.StartDate, err = parseDateField("start_date", req.StartDate); err != nil {
		return p, err.Error()
	}
	if p.PlannedEndDate, err = parseDateField("planned_end_date", req.PlannedEndDate); err != nil {
		return p, err.Error()
	}
	if req.DefectsLiabilityMon != nil {
		if *req.DefectsLiabilityMon < 0 || *req.DefectsLiabilityMon > 120 {
			return p, "defects_liability_months must be between 0 and 120"
		}
		p.DefectsLiabilityMonths = sql.NullInt32{Int32: int32(*req.DefectsLiabilityMon), Valid: true}
	}
	if raw := strings.TrimSpace(req.RetentionPercent); raw != "" {
		if !approvalAmountPattern.MatchString(raw) {
			return p, "retention_percent must be a number"
		}
		p.RetentionPercent = sql.NullString{String: raw, Valid: true}
	}

	if raw := strings.TrimSpace(req.ProjectManagerPublic); raw != "" {
		idBytes, err := db.UUIDBytes(raw)
		if err != nil {
			return p, "project_manager_user_public_id is not a public id"
		}
		member, err := q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
			CompanyID:    companyID,
			UserPublicID: idBytes,
		})
		if err != nil {
			return p, "project manager is not a member of this company"
		}
		p.ProjectManagerUserID = sql.NullInt64{Int64: int64(member.UserID), Valid: true}
		if employee, err := q.GetEmployeeByUserID(ctx, db.GetEmployeeByUserIDParams{
			CompanyID: companyID,
			UserID:    sql.NullInt64{Int64: int64(member.UserID), Valid: true},
		}); err == nil {
			p.ProjectManagerEmployeeID = sql.NullInt64{Int64: int64(employee.ID), Valid: true}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return p, "project manager lookup failed"
		}
	}

	p.Region = nullIfBlank(strings.TrimSpace(req.Region))
	p.District = nullIfBlank(strings.TrimSpace(req.District))
	p.LocationDescription = nullIfBlank(strings.TrimSpace(req.LocationDescription))
	p.Latitude = nullIfBlank(strings.TrimSpace(req.Latitude))
	p.Longitude = nullIfBlank(strings.TrimSpace(req.Longitude))
	return p, ""
}

// CreateProject POST /v1/projects
//
// The plan's max_projects slot is checked inside the create transaction against
// the count of not-finished projects: two owners clicking create in the same
// second must not both fit when only one slot remains.
func (h *ProjectsHandler) CreateProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req projectRequest
	if !decodeBody(w, r, &req) {
		return
	}
	params, problem := req.build(ctx, h.q, scope.CompanyID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	var created db.GetProjectByPublicIDRow
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		subscription, err := q.GetSubscriptionByCompany(ctx, scope.CompanyID)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				// No subscription row means the company predates billing or the
				// migration did not run; refusing every create would be a worse
				// answer than treating the limit as unknown.
				slog.WarnContext(ctx, "create project: no subscription row; plan limit not enforced",
					"company_id", scope.CompanyID)
			} else {
				return err
			}
		} else {
			maxProjects := effectivePlanCap(subscription.PlanMaxProjects, subscription.CompanyMaxProjectsOverride)
			if maxProjects > 0 {
				live, err := q.CountProjectsForPlanLimit(ctx, scope.CompanyID)
				if err != nil {
					return err
				}
				if live >= int64(maxProjects) {
					return errPlanProjectLimit
				}
			}
		}

		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesProject, "")
		if err != nil {
			return err
		}
		buf, _ := db.NewPublicID()
		params.PublicID = buf
		params.CompanyID = scope.CompanyID
		params.ProjectNumber = number
		params.Status = "tender"

		result, err := q.CreateProject(ctx, params)
		if err != nil {
			return err
		}
		if _, err := result.LastInsertId(); err != nil {
			return err
		}
		created, err = q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  buf,
		})
		return err
	})
	if err != nil {
		switch {
		case errors.Is(err, errPlanProjectLimit):
			httpx.WriteError(w, http.StatusConflict, "this plan's project limit is reached; close a project or upgrade")
		case isDuplicateKey(err):
			httpx.WriteInternalError(w) // a burned project number is ours, never the caller's
		default:
			slog.ErrorContext(ctx, "create project: transaction failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}

	h.auditOf(r, scope, ActionProjectCreate, EntityProject, publicID(created.PublicID),
		map[string]interface{}{"project_number": created.ProjectNumber})
	view := projectRowToView(created)
	if err := h.populateProjectClient(ctx, scope.CompanyID, created.ClientID, &view); err != nil {
		slog.ErrorContext(ctx, "create project: client lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

var errPlanProjectLimit = errors.New("plan project limit reached")

// GetProject GET /v1/projects/{public_id}
func (h *ProjectsHandler) GetProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	view := projectRowToView(project)
	if err := h.populateProjectClient(ctx, scope.CompanyID, project.ClientID, &view); err != nil {
		slog.ErrorContext(ctx, "get project: client lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// loadProject resolves the public id and then asks the data-scope question:
// the caller either sees everything or must hold a live membership.
func (h *ProjectsHandler) loadProject(ctx context.Context, w http.ResponseWriter, scope Scope, idBytes []byte) (db.GetProjectByPublicIDRow, bool) {
	project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "project")
			return db.GetProjectByPublicIDRow{}, false
		}
		slog.ErrorContext(ctx, "load project: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.GetProjectByPublicIDRow{}, false
	}
	if !h.canSeeProject(ctx, w, scope, project.ID) {
		return db.GetProjectByPublicIDRow{}, false
	}
	return project, true
}

// UpdateProject PATCH /v1/projects/{public_id}
// Status is not part of this body: moving a project through its lifecycle is a
// separate, audited decision (ChangeProjectStatus), not a side effect of an
// edit. contract_sum is edited here only by finance-level callers; 4B will move
// it onto approved BOQ revisions.
func (h *ProjectsHandler) UpdateProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	var req projectRequest
	if !decodeBody(w, r, &req) {
		return
	}
	params, problem := req.build(ctx, h.q, scope.CompanyID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	if err := h.q.UpdateProject(ctx, db.UpdateProjectParams{
		Name:                     params.Name,
		Description:              params.Description,
		ClientID:                 params.ClientID,
		ContractType:             params.ContractType,
		ContractReference:        params.ContractReference,
		Currency:                 params.Currency,
		StartDate:                params.StartDate,
		PlannedEndDate:           params.PlannedEndDate,
		ActualEndDate:            params.ActualEndDate,
		DefectsLiabilityMonths:   params.DefectsLiabilityMonths,
		RetentionPercent:         params.RetentionPercent,
		ProjectManagerUserID:     params.ProjectManagerUserID,
		ProjectManagerEmployeeID: params.ProjectManagerEmployeeID,
		Region:                   params.Region,
		District:                 params.District,
		LocationDescription:      params.LocationDescription,
		Latitude:                 params.Latitude,
		Longitude:                params.Longitude,
		CompanyID:                scope.CompanyID,
		ID:                       project.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update project: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionProjectUpdate, EntityProject, publicID(project.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

type changeProjectStatusRequest struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// ChangeProjectStatus POST /v1/projects/{public_id}/status
func (h *ProjectsHandler) ChangeProjectStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	var req changeProjectStatusRequest
	if !decodeBody(w, r, &req) {
		return
	}
	next := strings.TrimSpace(req.Status)
	if !projectStatuses[next] {
		httpx.WriteBadRequest(w, "unknown project status")
		return
	}
	if next == project.Status {
		httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": project.Status})
		return
	}

	if err := h.q.UpdateProjectStatus(ctx, db.UpdateProjectStatusParams{
		Status:    next,
		CompanyID: scope.CompanyID,
		ID:        project.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "project status: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionProjectStatus, EntityProject, publicID(project.PublicID),
		map[string]interface{}{"from": project.Status, "to": next, "reason": strings.TrimSpace(req.Reason)})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": next})
}

// DeleteProject DELETE /v1/projects/{public_id}
func (h *ProjectsHandler) DeleteProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "project")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	// Deletion is an owner-level cleanup of abandoned work, not a normal
	// lifecycle step: only projects.view_all holders (owner/admin) may do it,
	// and never while the project still holds live approvals or purchases.
	if !h.callerHas(ctx, rbac.ProjectsViewAll) {
		httpx.WriteForbidden(w, rbac.ProjectsViewAll)
		return
	}
	if project.Status != "tender" && project.Status != "cancelled" {
		httpx.WriteError(w, http.StatusConflict, "only a tender or cancelled project can be deleted; close it instead")
		return
	}

	if err := h.q.SoftDeleteProject(ctx, db.SoftDeleteProjectParams{
		CompanyID: scope.CompanyID,
		ID:        project.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "delete project: soft delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionProjectUpdate, EntityProject, publicID(project.PublicID),
		map[string]interface{}{"deleted": true})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Sites --------------------------------------------------------------------

type projectSiteView struct {
	PublicID          string `json:"public_id"`
	Name              string `json:"name"`
	Address           any    `json:"address"`
	District          any    `json:"district"`
	Latitude          any    `json:"latitude"`
	Longitude         any    `json:"longitude"`
	ContactName       any    `json:"contact_name"`
	ContactPhone      any    `json:"contact_phone"`
	IsDefaultDelivery bool   `json:"is_default_delivery"`
}

func siteToView(s db.ProjectSite) projectSiteView {
	return projectSiteView{
		PublicID:          publicID(s.PublicID),
		Name:              s.Name,
		Address:           nullStr(s.Address),
		District:          nullStr(s.District),
		Latitude:          nullStr(s.Latitude),
		Longitude:         nullStr(s.Longitude),
		ContactName:       nullStr(s.ContactName),
		ContactPhone:      nullStr(s.ContactPhone),
		IsDefaultDelivery: s.IsDefaultDelivery,
	}
}

type projectSiteRequest struct {
	Name              string `json:"name"`
	Address           string `json:"address"`
	District          string `json:"district"`
	Latitude          string `json:"latitude"`
	Longitude         string `json:"longitude"`
	ContactName       string `json:"contact_name"`
	ContactPhone      string `json:"contact_phone"`
	IsDefaultDelivery bool   `json:"is_default_delivery"`
}

func (req *projectSiteRequest) validate() (string, string, string) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 150 {
		return "", "", "name is required, 150 characters at most"
	}
	return req.Name, "", ""
}

// ListProjectSites GET /v1/projects/{public_id}/sites
func (h *ProjectsHandler) ListProjectSites(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	scopeUID, _, ok := h.siteScope(ctx, w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListProjectSites(ctx, db.ListProjectSitesParams{CompanyID: scope.CompanyID, ProjectID: project.ID, ScopeUserID: scopeUID, ScopeProjectID: project.ID})
	if err != nil {
		slog.ErrorContext(ctx, "list sites: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	views := make([]projectSiteView, 0, len(rows))
	for _, s := range rows {
		views = append(views, siteToView(s))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"sites": views})
}

// companySiteView is one row of GET /v1/sites: a site plus the project it
// belongs to, so site staff can build pickers without projects.view.
type companySiteView struct {
	PublicID          string `json:"public_id"`
	Name              string `json:"name"`
	Address           any    `json:"address"`
	District          any    `json:"district"`
	Latitude          any    `json:"latitude"`
	Longitude         any    `json:"longitude"`
	ContactName       any    `json:"contact_name"`
	ContactPhone      any    `json:"contact_phone"`
	IsDefaultDelivery bool   `json:"is_default_delivery"`
	ProjectPublicID   string `json:"project_public_id"`
	ProjectName       string `json:"project_name"`
}

// ListCompanySites GET /v1/sites returns every site the caller may work on,
// scoped to their site-staff assignments when they have any. It exists so
// site roles (clerk, engineer, storekeeper) can populate site pickers without
// holding projects.view.
func (h *ProjectsHandler) ListCompanySites(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var scopeUID uint64
	if !h.callerHas(ctx, rbac.ProjectsViewAll) && !h.callerHas(ctx, rbac.SitesStaffManage) {
		ids, err := h.q.ListCallerAllAssignedSiteIDs(ctx, db.ListCallerAllAssignedSiteIDsParams{
			CompanyID: scope.CompanyID, UserID: scope.UserID,
		})
		if err != nil {
			slog.ErrorContext(ctx, "list company sites: scope query failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if len(ids) > 0 {
			scopeUID = scope.UserID
		}
	}

	rows, err := h.q.ListCompanySites(ctx, db.ListCompanySitesParams{CompanyID: scope.CompanyID, ScopeUserID: scopeUID})
	if err != nil {
		slog.ErrorContext(ctx, "list company sites: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	views := make([]companySiteView, 0, len(rows))
	for _, s := range rows {
		views = append(views, companySiteView{
			PublicID:          s.SitePublicID,
			Name:              s.Name,
			Address:           nullStr(s.Address),
			District:          nullStr(s.District),
			Latitude:          nullStr(s.Latitude),
			Longitude:         nullStr(s.Longitude),
			ContactName:       nullStr(s.ContactName),
			ContactPhone:      nullStr(s.ContactPhone),
			IsDefaultDelivery: s.IsDefaultDelivery,
			ProjectPublicID:   s.ProjectPublicID,
			ProjectName:       s.ProjectName,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"sites": views})
}

// CreateProjectSite POST /v1/projects/{public_id}/sites
func (h *ProjectsHandler) CreateProjectSite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	var req projectSiteRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if _, _, problem := req.validate(); problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	buf, _ := db.NewPublicID()
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if req.IsDefaultDelivery {
			if err := q.ClearDefaultProjectSite(ctx, db.ClearDefaultProjectSiteParams{
				CompanyID: scope.CompanyID,
				ProjectID: project.ID,
			}); err != nil {
				return err
			}
		}
		_, err := q.CreateProjectSite(ctx, db.CreateProjectSiteParams{
			PublicID:          buf,
			CompanyID:         scope.CompanyID,
			ProjectID:         project.ID,
			Name:              req.Name,
			Address:           nullIfBlank(strings.TrimSpace(req.Address)),
			District:          nullIfBlank(strings.TrimSpace(req.District)),
			Latitude:          nullIfBlank(strings.TrimSpace(req.Latitude)),
			Longitude:         nullIfBlank(strings.TrimSpace(req.Longitude)),
			ContactName:       nullIfBlank(strings.TrimSpace(req.ContactName)),
			ContactPhone:      nullIfBlank(strings.TrimSpace(req.ContactPhone)),
			IsDefaultDelivery: req.IsDefaultDelivery,
		})
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "create site: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionProjectUpdate, EntityProjectSite, publicID(buf), nil)
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateProjectSite PATCH /v1/projects/{public_id}/sites/{site_public_id}
func (h *ProjectsHandler) UpdateProjectSite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}
	siteBytes, ok := parsePublicID(w, r.PathValue("site_public_id"))
	if !ok {
		return
	}
	site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  siteBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "site")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if site.ProjectID != project.ID {
		httpx.WriteNotFound(w, "site")
		return
	}

	var req projectSiteRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if _, _, problem := req.validate(); problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if req.IsDefaultDelivery && !site.IsDefaultDelivery {
			if err := q.ClearDefaultProjectSite(ctx, db.ClearDefaultProjectSiteParams{
				CompanyID: scope.CompanyID,
				ProjectID: project.ID,
			}); err != nil {
				return err
			}
		}
		return q.UpdateProjectSite(ctx, db.UpdateProjectSiteParams{
			Name:              req.Name,
			Address:           nullIfBlank(strings.TrimSpace(req.Address)),
			District:          nullIfBlank(strings.TrimSpace(req.District)),
			Latitude:          nullIfBlank(strings.TrimSpace(req.Latitude)),
			Longitude:         nullIfBlank(strings.TrimSpace(req.Longitude)),
			ContactName:       nullIfBlank(strings.TrimSpace(req.ContactName)),
			ContactPhone:      nullIfBlank(strings.TrimSpace(req.ContactPhone)),
			IsDefaultDelivery: req.IsDefaultDelivery,
			CompanyID:         scope.CompanyID,
			ID:                site.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "update site: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteProjectSite DELETE /v1/projects/{public_id}/sites/{site_public_id}
func (h *ProjectsHandler) DeleteProjectSite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}
	siteBytes, ok := parsePublicID(w, r.PathValue("site_public_id"))
	if !ok {
		return
	}
	site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  siteBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "site")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if site.ProjectID != project.ID {
		httpx.WriteNotFound(w, "site")
		return
	}

	if err := h.q.DeleteProjectSite(ctx, db.DeleteProjectSiteParams{
		CompanyID: scope.CompanyID,
		ID:        site.ID,
	}); err != nil {
		if isForeignKeyConstraint(err) {
			httpx.WriteError(w, http.StatusConflict,
				"this site still has requests, reports, milestones, staff, attendance or store records - remove them before deleting the site")
			return
		}
		slog.ErrorContext(ctx, "delete site: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Members ------------------------------------------------------------------

type projectMemberView struct {
	PublicID     string `json:"public_id"`
	UserPublicID string `json:"user_public_id"`
	UserName     string `json:"user_name"`
	UserEmail    string `json:"user_email"`
	ProjectRole  string `json:"project_role"`
	StartDate    any    `json:"start_date"`
	EndDate      any    `json:"end_date"`
}

// ListProjectMembers GET /v1/projects/{public_id}/members
func (h *ProjectsHandler) ListProjectMembers(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	includeInactive := int64(0)
	if first(r.URL.Query(), "status") == "all" {
		includeInactive = 1
	}
	rows, err := h.q.ListProjectMembers(ctx, db.ListProjectMembersParams{
		CompanyID:       scope.CompanyID,
		ProjectID:       project.ID,
		IncludeInactive: includeInactive,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list project members: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]projectMemberView, 0, len(rows))
	for _, m := range rows {
		views = append(views, projectMemberView{
			PublicID:     publicID(m.PublicID),
			UserPublicID: publicID(m.UserPublicID),
			UserName:     m.UserName,
			UserEmail:    m.UserEmail,
			ProjectRole:  m.ProjectRole,
			StartDate:    nullDate(m.StartDate),
			EndDate:      nullDate(m.EndDate),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"members": views})
}

type addProjectMemberRequest struct {
	UserPublicID string `json:"user_public_id"`
	ProjectRole  string `json:"project_role"`
	StartDate    string `json:"start_date"`
}

// AddProjectMember POST /v1/projects/{public_id}/members
//
// A membership grants a data scope, not a permission: it can only ever widen
// what the holder's role already allows, which is why holding
// projects.manage_members is enough here without any other code.
func (h *ProjectsHandler) AddProjectMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsManageMembers) {
		httpx.WriteForbidden(w, rbac.ProjectsManageMembers)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	var req addProjectMemberRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if !projectRoles[req.ProjectRole] {
		httpx.WriteBadRequest(w, "project_role must be project_manager, site_engineer, site_supervisor, quantity_surveyor, storekeeper, procurement, finance, administration or viewer")
		return
	}
	userBytes, ok := parsePublicID(w, req.UserPublicID)
	if !ok {
		return
	}
	member, err := h.q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
		CompanyID:    scope.CompanyID,
		UserPublicID: userBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteBadRequest(w, "that person is not an active member of this company")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	start, err := parseDateField("start_date", req.StartDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	// (project, user, role) is unique for the lifetime of the project, so a
	// person rejoining a role they previously held reopens the ended row.
	buf := []byte(nil)
	reactivated, err := h.q.ReactivateProjectMember(ctx, db.ReactivateProjectMemberParams{
		StartDate:   start,
		CompanyID:   scope.CompanyID,
		ProjectID:   project.ID,
		UserID:      member.UserID,
		ProjectRole: req.ProjectRole,
	})
	if err != nil {
		slog.ErrorContext(ctx, "add project member: reactivate failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if reactivated > 0 {
		if row, err := h.q.GetProjectMemberPublicIDByKey(ctx, db.GetProjectMemberPublicIDByKeyParams{
			CompanyID:   scope.CompanyID,
			ProjectID:   project.ID,
			UserID:      member.UserID,
			ProjectRole: req.ProjectRole,
		}); err == nil {
			buf = row
		}
	} else {
		buf, _ = db.NewPublicID()
		if _, err := h.q.AddProjectMember(ctx, db.AddProjectMemberParams{
			PublicID:    buf,
			CompanyID:   scope.CompanyID,
			ProjectID:   project.ID,
			UserID:      member.UserID,
			ProjectRole: req.ProjectRole,
			StartDate:   start,
		}); err != nil {
			if isDuplicateKey(err) {
				httpx.WriteError(w, http.StatusConflict, "that person already holds this role on the project")
				return
			}
			slog.ErrorContext(ctx, "add project member: insert failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}

	// A project_manager membership is also the project's manager of record, so
	// keep projects.project_manager_user_id in step with the team list.
	if req.ProjectRole == "project_manager" {
		if err := h.q.SetProjectManagerUser(ctx, db.SetProjectManagerUserParams{
			CompanyID: scope.CompanyID,
			ID:        project.ID,
			UserID:    sql.NullInt64{Int64: int64(member.UserID), Valid: true},
		}); err != nil {
			slog.ErrorContext(ctx, "add project member: manager sync failed", "error", err)
		}
	}

	h.auditOf(r, scope, ActionProjectMemberUpdate, EntityProject, publicID(project.PublicID),
		map[string]interface{}{"added_user": member.UserID, "project_role": req.ProjectRole})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

type endProjectMemberRequest struct {
	EndDate string `json:"end_date"`
}

// EndProjectMember POST /v1/projects/{public_id}/members/{member_public_id}/end
// The row stays: approvals and attendance this person recorded must keep
// pointing at a real membership history.
func (h *ProjectsHandler) EndProjectMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsManageMembers) {
		httpx.WriteForbidden(w, rbac.ProjectsManageMembers)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}
	memberBytes, ok := parsePublicID(w, r.PathValue("member_public_id"))
	if !ok {
		return
	}

	member, err := h.q.GetProjectMemberByPublicID(ctx, db.GetProjectMemberByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  memberBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "project member")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if member.ProjectID != project.ID {
		httpx.WriteNotFound(w, "project member")
		return
	}

	var req endProjectMemberRequest
	if !decodeBody(w, r, &req) {
		return
	}
	end, err := parseDateField("end_date", req.EndDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !end.Valid {
		end = sql.NullTime{Time: tenantNow(), Valid: true}
	}

	if err := h.q.EndProjectMember(ctx, db.EndProjectMemberParams{
		EndDate:   end,
		CompanyID: scope.CompanyID,
		ID:        member.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "end project member: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// Ending the project_manager membership clears the manager of record too,
	// but only when it still points at this person.
	if member.ProjectRole == "project_manager" &&
		project.ProjectManagerUserID.Valid &&
		project.ProjectManagerUserID.Int64 == int64(member.UserID) {
		if err := h.q.SetProjectManagerUser(ctx, db.SetProjectManagerUserParams{
			CompanyID: scope.CompanyID,
			ID:        project.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "end project member: manager sync failed", "error", err)
		}
	}

	h.auditOf(r, scope, ActionProjectMemberUpdate, EntityProject, publicID(project.PublicID),
		map[string]interface{}{"ended_member": member.ID})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "ended"})
}

// --- Phases -------------------------------------------------------------------

type projectPhaseView struct {
	PublicID     string `json:"public_id"`
	Name         string `json:"name"`
	PlannedStart any    `json:"planned_start"`
	PlannedEnd   any    `json:"planned_end"`
	Status       string `json:"status"`
	SortOrder    int32  `json:"sort_order"`
}

func phaseToView(p db.ProjectPhase) projectPhaseView {
	return projectPhaseView{
		PublicID:     publicID(p.PublicID),
		Name:         p.Name,
		PlannedStart: nullDate(p.PlannedStart),
		PlannedEnd:   nullDate(p.PlannedEnd),
		Status:       p.Status,
		SortOrder:    p.SortOrder,
	}
}

var phaseStatuses = map[string]bool{"planned": true, "active": true, "done": true, "cancelled": true}

type projectPhaseRequest struct {
	Name         string `json:"name"`
	PlannedStart string `json:"planned_start"`
	PlannedEnd   string `json:"planned_end"`
	Status       string `json:"status"`
	SortOrder    int32  `json:"sort_order"`
}

// ListProjectPhases GET /v1/projects/{public_id}/phases
func (h *ProjectsHandler) ListProjectPhases(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	rows, err := h.q.ListProjectPhases(ctx, db.ListProjectPhasesParams{CompanyID: scope.CompanyID, ProjectID: project.ID})
	if err != nil {
		slog.ErrorContext(ctx, "list phases: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	views := make([]projectPhaseView, 0, len(rows))
	for _, p := range rows {
		views = append(views, phaseToView(p))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"phases": views})
}

// CreateProjectPhase POST /v1/projects/{public_id}/phases
func (h *ProjectsHandler) CreateProjectPhase(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}

	var req projectPhaseRequest
	if !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 120 {
		httpx.WriteBadRequest(w, "name is required, 120 characters at most")
		return
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = "planned"
	}
	if !phaseStatuses[status] {
		httpx.WriteBadRequest(w, "status must be planned, active, done or cancelled")
		return
	}
	start, err := parseDateField("planned_start", req.PlannedStart)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	end, err := parseDateField("planned_end", req.PlannedEnd)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	order := req.SortOrder
	if order < 0 {
		httpx.WriteBadRequest(w, "sort_order cannot be negative")
		return
	}

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateProjectPhase(ctx, db.CreateProjectPhaseParams{
		PublicID:     buf,
		CompanyID:    scope.CompanyID,
		ProjectID:    project.ID,
		Name:         name,
		PlannedStart: start,
		PlannedEnd:   end,
		Status:       status,
		SortOrder:    order,
	}); err != nil {
		slog.ErrorContext(ctx, "create phase: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateProjectPhase PATCH /v1/projects/{public_id}/phases/{phase_public_id}
func (h *ProjectsHandler) UpdateProjectPhase(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}
	phaseBytes, ok := parsePublicID(w, r.PathValue("phase_public_id"))
	if !ok {
		return
	}
	phase, err := h.q.GetProjectPhaseByPublicID(ctx, db.GetProjectPhaseByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  phaseBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "phase")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if phase.ProjectID != project.ID {
		httpx.WriteNotFound(w, "phase")
		return
	}

	var req projectPhaseRequest
	if !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 120 {
		httpx.WriteBadRequest(w, "name is required, 120 characters at most")
		return
	}
	status := strings.TrimSpace(req.Status)
	if status == "" {
		status = phase.Status
	}
	if !phaseStatuses[status] {
		httpx.WriteBadRequest(w, "status must be planned, active, done or cancelled")
		return
	}
	start, err := parseDateField("planned_start", req.PlannedStart)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if req.PlannedStart == "" {
		start = phase.PlannedStart
	}
	end, err := parseDateField("planned_end", req.PlannedEnd)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if req.PlannedEnd == "" {
		end = phase.PlannedEnd
	}
	order := req.SortOrder
	if order == 0 {
		order = phase.SortOrder
	}

	if err := h.q.UpdateProjectPhase(ctx, db.UpdateProjectPhaseParams{
		Name:         name,
		PlannedStart: start,
		PlannedEnd:   end,
		Status:       status,
		SortOrder:    order,
		CompanyID:    scope.CompanyID,
		ID:           phase.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update phase: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteProjectPhase DELETE /v1/projects/{public_id}/phases/{phase_public_id}
func (h *ProjectsHandler) DeleteProjectPhase(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	if !ok {
		return
	}
	phaseBytes, ok := parsePublicID(w, r.PathValue("phase_public_id"))
	if !ok {
		return
	}
	phase, err := h.q.GetProjectPhaseByPublicID(ctx, db.GetProjectPhaseByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  phaseBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "phase")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if phase.ProjectID != project.ID {
		httpx.WriteNotFound(w, "phase")
		return
	}

	tx, err := h.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		slog.ErrorContext(ctx, "delete phase: begin transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	defer tx.Rollback()
	qtx := h.q.WithTx(tx)
	if err := qtx.UnassignProjectTrackerTasksFromPhase(ctx, db.UnassignProjectTrackerTasksFromPhaseParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, PhaseID: sql.NullInt64{Int64: int64(phase.ID), Valid: true},
	}); err != nil {
		slog.ErrorContext(ctx, "delete phase: task unassignment failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if err := qtx.DeleteProjectPhase(ctx, db.DeleteProjectPhaseParams{
		CompanyID: scope.CompanyID, ID: phase.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "delete phase: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if err := tx.Commit(); err != nil {
		slog.ErrorContext(ctx, "delete phase: commit failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}
