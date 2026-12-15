package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Site attendance: employees are assigned to project sites and clock in/out
// daily. Every punch lands in attendance_records (the Phase 3 payroll table)
// with source='register', so the payroll engine sees these days exactly like
// supervisor-entered ones.
//
// Attendance permissions are separate from site reports: managers can view and
// maintain the register, while workers can only record their own punches.

// siteAttendanceScope resolves a caller with site, attendance or site-store
// access and loads the requested project.
func (h *ProjectsHandler) siteAttendanceScope(w http.ResponseWriter, r *http.Request) (Scope, db.GetProjectByPublicIDRow, bool) {
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	if !h.callerHas(r.Context(), rbac.SitesView) &&
		!h.callerHas(r.Context(), rbac.SitesAttendanceView) &&
		!h.callerHas(r.Context(), rbac.SitesAttendanceManage) &&
		!h.callerHas(r.Context(), rbac.SitesAttendanceSelf) &&
		!h.callerHas(r.Context(), rbac.SitesStoreManage) {
		httpx.WriteForbidden(w, "sites.view or site-specific access")
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	project, ok := h.loadProject(r.Context(), w, scope, idBytes)
	return scope, project, ok
}

func (h *ProjectsHandler) siteAttendanceManager(w http.ResponseWriter, r *http.Request) bool {
	if h.callerHas(r.Context(), rbac.SitesAttendanceManage) {
		return true
	}
	httpx.WriteForbidden(w, rbac.SitesAttendanceManage)
	return false
}

func (h *ProjectsHandler) siteAttendanceRecorder(w http.ResponseWriter, r *http.Request) bool {
	if h.callerHas(r.Context(), rbac.SitesAttendanceManage) ||
		h.callerHas(r.Context(), rbac.SitesAttendanceSelf) {
		return true
	}
	httpx.WriteForbidden(w, rbac.SitesAttendanceManage+" or "+rbac.SitesAttendanceSelf)
	return false
}

func canPunchForEmployee(canManage bool, ownEmployeeID, targetEmployeeID uint64) bool {
	return canManage || (ownEmployeeID != 0 && ownEmployeeID == targetEmployeeID)
}

// loadAttendanceSite resolves {site_public_id} inside the project.
func (h *ProjectsHandler) loadAttendanceSite(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow, raw string) (db.ProjectSite, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.ProjectSite{}, false
	}
	site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil || site.ProjectID != project.ID {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "site")
		} else {
			slog.ErrorContext(ctx, "site attendance: site lookup failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return db.ProjectSite{}, false
	}
	return site, true
}

// sqlTimeString normalizes a MySQL TIME value scanned into interface{}:
// the driver hands back []byte for TIME_FORMAT results.
func sqlTimeString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

func sitePublicIDOrNil(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// ListAttendanceEmployees GET /v1/projects/{pid}/site-attendance/employees
// The picker list is limited to attendance managers and exposes minimal fields.
func (h *ProjectsHandler) ListAttendanceEmployees(w http.ResponseWriter, r *http.Request) {
	scope, _, ok := h.siteAttendanceScope(w, r)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListSiteAssignableEmployees(r.Context(), db.ListSiteAssignableEmployeesParams{
		CompanyID: scope.CompanyID, Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "list attendance employees: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"public_id":       publicID(row.PublicID),
			"employee_number": row.EmployeeNumber,
			"full_name":       row.FullName,
			"worker_type":     row.WorkerType,
			"status":          row.Status,
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"employees": out},
		httpx.NewPagination(page.Limit, page.Offset, int64(len(out))))
}

// ListSiteAttendanceAssignments GET .../site-attendance/assignments?site=
func (h *ProjectsHandler) ListSiteAttendanceAssignments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok {
		return
	}
	var siteFilter sql.NullInt64
	if raw := strings.TrimSpace(r.URL.Query().Get("site")); raw != "" {
		site, found := h.loadAttendanceSite(ctx, w, scope, project, raw)
		if !found {
			return
		}
		siteFilter = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	scopeUID, _, ok := h.siteScope(ctx, w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListEmployeeSiteAssignments(ctx, db.ListEmployeeSiteAssignmentsParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, SiteID: siteFilter, ScopeUserID: scopeUID, ScopeProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list site assignments: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type assignmentView struct {
		PublicID         string `json:"public_id"`
		EmployeePublicID string `json:"employee_public_id"`
		EmployeeNumber   string `json:"employee_number"`
		EmployeeName     string `json:"employee_name"`
		SitePublicID     string `json:"site_public_id"`
		SiteName         string `json:"site_name"`
		RoleOnSite       string `json:"role_on_site"`
	}
	out := make([]assignmentView, 0, len(rows))
	for _, row := range rows {
		out = append(out, assignmentView{
			PublicID:         publicID(row.PublicID),
			EmployeePublicID: row.EmployeePublicID,
			EmployeeNumber:   row.EmployeeNumber,
			EmployeeName:     row.EmployeeName,
			SitePublicID:     row.SitePublicID,
			SiteName:         row.SiteName,
			RoleOnSite:       row.RoleOnSite.String,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"assignments": out})
}

// AssignEmployeeToSite POST .../site-attendance/assignments
// {"employee_public_id": "...", "site_public_id": "..."}
func (h *ProjectsHandler) AssignEmployeeToSite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok || !h.siteAttendanceManager(w, r) {
		return
	}
	var body struct {
		EmployeePublicID string `json:"employee_public_id"`
		SitePublicID     string `json:"site_public_id"`
		RoleOnSite       string `json:"role_on_site"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	empIDBytes, ok := parsePublicID(w, body.EmployeePublicID)
	if !ok {
		return
	}
	site, ok := h.loadAttendanceSite(ctx, w, scope, project, body.SitePublicID)
	if !ok || !h.requireSiteScope(ctx, w, scope, project, site.ID) {
		return
	}
	employee, err := h.q.GetEmployeeForSite(ctx, db.GetEmployeeForSiteParams{
		CompanyID: scope.CompanyID, PublicID: empIDBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "employee")
		} else {
			slog.ErrorContext(ctx, "assign employee: lookup failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}
	if employee.Status != "active" {
		httpx.WriteBadRequest(w, "only an active employee can be assigned to a site")
		return
	}
	role := strings.TrimSpace(body.RoleOnSite)
	if len(role) > 100 {
		httpx.WriteBadRequest(w, "role_on_site must be 100 characters or fewer")
		return
	}
	buf, _ := db.NewPublicID()
	_, err = h.q.CreateEmployeeSiteAssignment(ctx, db.CreateEmployeeSiteAssignmentParams{
		PublicID: buf, CompanyID: scope.CompanyID,
		EmployeeID: employee.ID, ProjectID: project.ID, SiteID: site.ID,
		RoleOnSite:       sql.NullString{String: role, Valid: role != ""},
		AssignedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "that employee is already assigned to this site")
			return
		}
		slog.ErrorContext(ctx, "assign employee: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteAttendanceAssign, EntitySiteRequest, publicID(project.PublicID),
		map[string]interface{}{"employee_public_id": publicID(employee.PublicID), "site_public_id": publicID(site.PublicID)})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "assigned"})
}

// UnassignEmployeeFromSite DELETE .../site-attendance/assignments/{public_id}
func (h *ProjectsHandler) UnassignEmployeeFromSite(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok || !h.siteAttendanceManager(w, r) {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("assignment_public_id"))
	if !ok {
		return
	}
	assignment, err := h.q.GetEmployeeSiteAssignment(ctx, db.GetEmployeeSiteAssignmentParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil || assignment.ProjectID != project.ID {
		httpx.WriteNotFound(w, "site assignment")
		return
	}
	if !h.requireSiteScope(ctx, w, scope, project, assignment.SiteID) {
		return
	}
	if err := h.q.DeleteEmployeeSiteAssignment(ctx, db.DeleteEmployeeSiteAssignmentParams{
		CompanyID: scope.CompanyID, ID: assignment.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "unassign employee: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteAttendanceUnassign, EntitySiteRequest, publicID(project.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "unassigned"})
}

// UpdateEmployeeSiteAssignmentRole PATCH .../site-attendance/assignments/{public_id}
func (h *ProjectsHandler) UpdateEmployeeSiteAssignmentRole(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok || !h.siteAttendanceManager(w, r) {
		return
	}
	var body struct {
		RoleOnSite string `json:"role_on_site"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	role := strings.TrimSpace(body.RoleOnSite)
	if len(role) > 100 {
		httpx.WriteBadRequest(w, "role_on_site must be 100 characters or fewer")
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("assignment_public_id"))
	if !ok {
		return
	}
	assignment, err := h.q.GetEmployeeSiteAssignment(ctx, db.GetEmployeeSiteAssignmentParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil || assignment.ProjectID != project.ID {
		httpx.WriteNotFound(w, "site assignment")
		return
	}
	if !h.requireSiteScope(ctx, w, scope, project, assignment.SiteID) {
		return
	}
	if err := h.q.UpdateEmployeeSiteAssignmentRole(ctx, db.UpdateEmployeeSiteAssignmentRoleParams{
		RoleOnSite: sql.NullString{String: role, Valid: role != ""},
		CompanyID:  scope.CompanyID, PublicID: idBytes,
	}); err != nil {
		slog.ErrorContext(ctx, "update assignment role: failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionSiteAttendanceAssign, EntitySiteRequest, publicID(project.PublicID),
		map[string]interface{}{"assignment_public_id": publicID(assignment.PublicID), "role_on_site": role})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// siteAttendancePunch is the shared clock in/out body: resolve employee+site,
// then run the punch inside a transaction so the audit and the write commit
// together.
func (h *ProjectsHandler) siteAttendancePunch(w http.ResponseWriter, r *http.Request, clockIn bool) {
	h.siteAttendancePunchGate(w, r, clockIn, false)
}

func (h *ProjectsHandler) siteAttendancePunchGate(w http.ResponseWriter, r *http.Request, clockIn, biometricGate bool) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok || !h.siteAttendanceRecorder(w, r) {
		return
	}
	var body struct {
		EmployeePublicID string `json:"employee_public_id"`
		SitePublicID     string `json:"site_public_id"`
		BiometricType    string `json:"biometric_type"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	empIDBytes, ok := parsePublicID(w, body.EmployeePublicID)
	if !ok {
		return
	}
	site, ok := h.loadAttendanceSite(ctx, w, scope, project, body.SitePublicID)
	if !ok || !h.requireSiteScope(ctx, w, scope, project, site.ID) {
		return
	}
	employee, err := h.q.GetEmployeeForSite(ctx, db.GetEmployeeForSiteParams{
		CompanyID: scope.CompanyID, PublicID: empIDBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "employee")
		} else {
			slog.ErrorContext(ctx, "attendance punch: employee lookup failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}
	canManage := h.callerHas(ctx, rbac.SitesAttendanceManage)
	var ownEmployeeID uint64
	if !canManage {
		ownEmployee, err := h.q.GetEmployeeByUserID(ctx, db.GetEmployeeByUserIDParams{
			CompanyID: scope.CompanyID,
			UserID:    sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
		})
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteForbidden(w, rbac.SitesAttendanceSelf)
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "attendance punch: caller employee lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		ownEmployeeID = ownEmployee.ID
	}
	if !canPunchForEmployee(canManage, ownEmployeeID, employee.ID) {
		httpx.WriteForbidden(w, rbac.SitesAttendanceSelf)
		return
	}

	if biometricGate && clockIn {
		bioType := strings.ToLower(strings.TrimSpace(body.BiometricType))
		if bioType != "" && bioType != "fingerprint" && bioType != "face" {
			httpx.WriteBadRequest(w, "biometric_type must be fingerprint or face")
			return
		}
		if !h.hasEnrolledBiometric(ctx, scope.CompanyID, employee.ID, bioType) {
			httpx.WriteError(w, http.StatusForbidden, "this employee has no enrolled biometric template")
			return
		}
	}

	if clockIn {
		day, err := h.q.GetTodaySiteAttendance(ctx, db.GetTodaySiteAttendanceParams{
			CompanyID: scope.CompanyID, EmployeeID: employee.ID,
		})
		if err == nil && sqlTimeString(day.ClockIn) != "" {
			httpx.WriteError(w, http.StatusConflict, "this employee is already clocked in today")
			return
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "attendance punch: day lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	} else {
		day, err := h.q.GetTodaySiteAttendance(ctx, db.GetTodaySiteAttendanceParams{
			CompanyID: scope.CompanyID, EmployeeID: employee.ID,
		})
		if errors.Is(err, sql.ErrNoRows) || (err == nil && (sqlTimeString(day.ClockIn) == "" || sqlTimeString(day.ClockOut) != "")) {
			httpx.WriteError(w, http.StatusConflict, "this employee has no open clock-in today")
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "attendance punch: day lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if clockIn {
			buf, _ := db.NewPublicID()
			return q.ClockInSiteAttendance(ctx, db.ClockInSiteAttendanceParams{
				PublicID: buf, CompanyID: scope.CompanyID, EmployeeID: employee.ID,
				ProjectID:        sql.NullInt64{Int64: int64(project.ID), Valid: true},
				SiteID:           sql.NullInt64{Int64: int64(site.ID), Valid: true},
				SiteName:         sql.NullString{String: site.Name, Valid: true},
				RecordedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			})
		}
		return q.ClockOutSiteAttendance(ctx, db.ClockOutSiteAttendanceParams{
			CompanyID: scope.CompanyID, EmployeeID: employee.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "attendance punch: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	action := ActionSiteAttendanceClockOut
	if clockIn {
		action = ActionSiteAttendanceClockIn
	}
	h.auditOf(r, scope, action, EntitySiteRequest, publicID(project.PublicID),
		map[string]interface{}{"employee_public_id": publicID(employee.PublicID), "site_public_id": publicID(site.PublicID)})

	day, err := h.q.GetTodaySiteAttendance(r.Context(), db.GetTodaySiteAttendanceParams{
		CompanyID: scope.CompanyID, EmployeeID: employee.ID,
	})
	if err != nil {
		httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "recorded"})
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"status":    "recorded",
		"clock_in":  sqlTimeString(day.ClockIn),
		"clock_out": sqlTimeString(day.ClockOut),
		"work_date": time.Now().Format("2006-01-02"),
	})
}

// ClockInSiteAttendance POST .../site-attendance/clock-in
func (h *ProjectsHandler) ClockInSiteAttendance(w http.ResponseWriter, r *http.Request) {
	h.siteAttendancePunch(w, r, true)
}

// ClockOutSiteAttendance POST .../site-attendance/clock-out
func (h *ProjectsHandler) ClockOutSiteAttendance(w http.ResponseWriter, r *http.Request) {
	h.siteAttendancePunch(w, r, false)
}

// ListSiteAttendanceDay GET .../site-attendance?date=YYYY-MM-DD&site=
// The register for payroll review: every register-source row for the project
// on that day, optionally narrowed to one site.
func (h *ProjectsHandler) ListSiteAttendanceDay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok {
		return
	}
	dateStr := strings.TrimSpace(r.URL.Query().Get("date"))
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}
	workDate, err := time.ParseInLocation("2006-01-02", dateStr, time.UTC)
	if err != nil {
		httpx.WriteBadRequest(w, "date must be YYYY-MM-DD")
		return
	}
	var siteFilter sql.NullInt64
	if raw := strings.TrimSpace(r.URL.Query().Get("site")); raw != "" {
		site, found := h.loadAttendanceSite(ctx, w, scope, project, raw)
		if !found {
			return
		}
		siteFilter = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	scopeUID, _, ok := h.siteScope(ctx, w, scope, project)
	if !ok {
		return
	}
	rows, err := h.q.ListSiteAttendanceDay(ctx, db.ListSiteAttendanceDayParams{
		CompanyID: scope.CompanyID,
		ProjectID: sql.NullInt64{Int64: int64(project.ID), Valid: true},
		WorkDate:  workDate,
		SiteID:    siteFilter,
		ScopeUserID:    scopeUID,
		ScopeProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list site attendance: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type rowView struct {
		EmployeePublicID string `json:"employee_public_id"`
		EmployeeNumber   string `json:"employee_number"`
		EmployeeName     string `json:"employee_name"`
		SitePublicID     any    `json:"site_public_id"`
		SiteName         any    `json:"site_name"`
		Status           string `json:"status"`
		ClockIn          any    `json:"clock_in"`
		ClockOut         any    `json:"clock_out"`
		HoursWorked      string `json:"hours_worked"`
		RecordStatus     string `json:"record_status"`
	}
	out := make([]rowView, 0, len(rows))
	for _, row := range rows {
		out = append(out, rowView{
			EmployeePublicID: row.EmployeePublicID,
			EmployeeNumber:   row.EmployeeNumber,
			EmployeeName:     row.EmployeeName,
			SitePublicID:     sitePublicIDOrNil(row.SitePublicID),
			SiteName:         nullStr(row.SiteName),
			Status:           row.Status,
			ClockIn:          sqlTimeString(row.ClockIn),
			ClockOut:         sqlTimeString(row.ClockOut),
			HoursWorked:      row.HoursWorked,
			RecordStatus:     row.RecordStatus,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"date": dateStr, "records": out})
}

// ListHRSiteAttendanceDay GET /v1/hr/site-attendance?date=&project=&site=
// HR's cross-project view of the site clock register for one day.
func (h *ProjectsHandler) ListHRSiteAttendanceDay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.HRAttendanceView) {
		httpx.WriteForbidden(w, rbac.HRAttendanceView)
		return
	}
	q := r.URL.Query()
	dateStr := strings.TrimSpace(q.Get("date"))
	if dateStr == "" {
		dateStr = time.Now().Format("2006-01-02")
	}
	workDate, err := time.ParseInLocation("2006-01-02", dateStr, time.UTC)
	if err != nil {
		httpx.WriteBadRequest(w, "date must be YYYY-MM-DD")
		return
	}
	var projectFilter, siteFilter sql.NullInt64
	if raw := strings.TrimSpace(q.Get("project")); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		project, ok := h.loadProject(ctx, w, scope, idBytes)
		if !ok {
			return
		}
		projectFilter = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	if raw := strings.TrimSpace(q.Get("site")); raw != "" {
		idBytes, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		site, err := h.q.GetProjectSiteByPublicID(ctx, db.GetProjectSiteByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteNotFound(w, "site")
			return
		}
		siteFilter = sql.NullInt64{Int64: int64(site.ID), Valid: true}
	}
	rows, err := h.q.ListHRSiteAttendanceDay(ctx, db.ListHRSiteAttendanceDayParams{
		CompanyID: scope.CompanyID, WorkDate: workDate,
		ProjectID: projectFilter, SiteID: siteFilter,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list HR site attendance: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type rowView struct {
		EmployeePublicID string `json:"employee_public_id"`
		EmployeeName     string `json:"employee_name"`
		ProjectPublicID  string `json:"project_public_id"`
		ProjectName      any    `json:"project_name"`
		SitePublicID     any    `json:"site_public_id"`
		SiteName         any    `json:"site_name"`
		Status           string `json:"status"`
		ClockIn          any    `json:"clock_in"`
		ClockOut         any    `json:"clock_out"`
		HoursWorked      string `json:"hours_worked"`
		RecordStatus     string `json:"record_status"`
	}
	out := make([]rowView, 0, len(rows))
	for _, row := range rows {
		out = append(out, rowView{
			EmployeePublicID: row.EmployeePublicID,
			EmployeeName:     row.EmployeeName,
			ProjectPublicID:  row.ProjectPublicID,
			ProjectName:      nullStr(row.ProjectName),
			SitePublicID:     sitePublicIDOrNil(row.SitePublicID),
			SiteName:         nullStr(row.SiteDisplayName),
			Status:           row.Status,
			ClockIn:          sqlTimeString(row.ClockIn),
			ClockOut:         sqlTimeString(row.ClockOut),
			HoursWorked:      row.HoursWorked,
			RecordStatus:     row.RecordStatus,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"date": dateStr, "records": out})
}
