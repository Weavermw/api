package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

const (
	ActionProjectTrackerTaskCreate   = "projects.tracker.task.create"
	ActionProjectTrackerTaskUpdate   = "projects.tracker.task.update"
	ActionProjectTrackerTaskProgress = "projects.tracker.task.progress"
)

var trackerTaskStatuses = map[string]bool{
	"not_started": true, "in_progress": true, "blocked": true,
	"completed": true, "cancelled": true,
}

var trackerTaskPriorities = map[string]bool{
	"low": true, "normal": true, "high": true, "urgent": true,
}

type trackerTaskView struct {
	PublicID             string    `json:"public_id"`
	PhasePublicID        string    `json:"phase_public_id"`
	PhaseName            string    `json:"phase_name"`
	Title                string    `json:"title"`
	Description          any       `json:"description"`
	AssigneeUserPublicID string    `json:"assignee_user_public_id"`
	AssigneeName         string    `json:"assignee_name"`
	Status               string    `json:"status"`
	Priority             string    `json:"priority"`
	ProgressPercent      string    `json:"progress_percent"`
	PlannedStart         any       `json:"planned_start"`
	PlannedEnd           any       `json:"planned_end"`
	ActualStart          any       `json:"actual_start"`
	ActualEnd            any       `json:"actual_end"`
	EstimatedHours       any       `json:"estimated_hours"`
	SortOrder            int32     `json:"sort_order"`
	DependsOn            []string  `json:"depends_on_public_ids"`
	DependencyTitles     []string  `json:"dependency_titles"`
	UpdatedAt            time.Time `json:"updated_at"`
}

func trackerTaskToView(row db.ListProjectTrackerTasksRow, dependsOn, dependencyTitles map[string][]string) trackerTaskView {
	id := publicID(row.PublicID)
	phaseName := ""
	if row.PhaseName.Valid {
		phaseName = row.PhaseName.String
	}
	return trackerTaskView{
		PublicID:             id,
		PhasePublicID:        textAny(row.PhasePublicID),
		PhaseName:            phaseName,
		Title:                row.Title,
		Description:          nullStr(row.Description),
		AssigneeUserPublicID: textAny(row.AssigneeUserPublicID),
		AssigneeName:         strings.TrimSpace(textAny(row.AssigneeName)),
		Status:               row.Status,
		Priority:             row.Priority,
		ProgressPercent:      row.ProgressPercent,
		PlannedStart:         nullDate(row.PlannedStart),
		PlannedEnd:           nullDate(row.PlannedEnd),
		ActualStart:          nullDate(row.ActualStart),
		ActualEnd:            nullDate(row.ActualEnd),
		EstimatedHours:       nullStr(row.EstimatedHours),
		SortOrder:            row.SortOrder,
		DependsOn:            append([]string{}, dependsOn[id]...),
		DependencyTitles:     append([]string{}, dependencyTitles[id]...),
		UpdatedAt:            row.UpdatedAt,
	}
}

type trackerTaskRequest struct {
	Title                  string   `json:"title"`
	Description            string   `json:"description"`
	PhasePublicID          string   `json:"phase_public_id"`
	AssigneeMemberPublicID string   `json:"assignee_member_public_id"`
	Priority               string   `json:"priority"`
	PlannedStart           string   `json:"planned_start"`
	PlannedEnd             string   `json:"planned_end"`
	EstimatedHours         string   `json:"estimated_hours"`
	SortOrder              int32    `json:"sort_order"`
	DependsOnPublicIDs     []string `json:"depends_on_public_ids"`
}

type trackerTaskProgressRequest struct {
	Status          string  `json:"status"`
	ProgressPercent float64 `json:"progress_percent"`
	Note            string  `json:"note"`
}

type trackerTaskUpdateView struct {
	Status          string    `json:"status"`
	ProgressPercent string    `json:"progress_percent"`
	Note            any       `json:"note"`
	RecordedBy      string    `json:"recorded_by"`
	CreatedAt       time.Time `json:"created_at"`
}

func (h *ProjectsHandler) trackerProject(w http.ResponseWriter, r *http.Request, write bool) (Scope, db.GetProjectByPublicIDRow, bool) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	if write && !h.callerHas(ctx, rbac.ProjectsUpdate) {
		httpx.WriteForbidden(w, rbac.ProjectsUpdate)
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return Scope{}, db.GetProjectByPublicIDRow{}, false
	}
	project, ok := h.loadProject(ctx, w, scope, idBytes)
	return scope, project, ok
}

// ListProjectTrackerTasks returns the scoped project task register and its
// dependency edges. Project visibility is resolved by loadProject.
func (h *ProjectsHandler) ListProjectTrackerTasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.trackerProject(w, r, false)
	if !ok {
		return
	}
	rows, err := h.q.ListProjectTrackerTasks(ctx, db.ListProjectTrackerTasksParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list tracker tasks: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	dependencyRows, err := h.q.ListProjectTrackerTaskDependencies(ctx, db.ListProjectTrackerTaskDependenciesParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list tracker dependencies: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	dependencies := make(map[string][]string)
	for _, row := range dependencyRows {
		taskID := publicID(row.TaskPublicID)
		dependencies[taskID] = append(dependencies[taskID], publicID(row.DependsOnPublicID))
	}
	dependencyTitles := make(map[string][]string)
	for _, row := range dependencyRows {
		dependencyTitles[publicID(row.TaskPublicID)] = append(
			dependencyTitles[publicID(row.TaskPublicID)], row.DependsOnTitle,
		)
	}
	tasks := make([]trackerTaskView, 0, len(rows))
	for _, row := range rows {
		tasks = append(tasks, trackerTaskToView(row, dependencies, dependencyTitles))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func validateTrackerTaskRequest(req trackerTaskRequest) (string, sql.NullString, string, sql.NullTime, sql.NullTime, sql.NullString, int32, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" || len(title) > 200 {
		return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0,
			errors.New("title is required, 200 characters at most")
	}
	description := strings.TrimSpace(req.Description)
	if len(description) > 5000 {
		return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0,
			errors.New("description must be 5000 characters or fewer")
	}
	priority := strings.TrimSpace(req.Priority)
	if priority == "" {
		priority = "normal"
	}
	if !trackerTaskPriorities[priority] {
		return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0,
			errors.New("priority must be low, normal, high or urgent")
	}
	start, err := parseDateField("planned_start", req.PlannedStart)
	if err != nil {
		return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0, err
	}
	end, err := parseDateField("planned_end", req.PlannedEnd)
	if err != nil {
		return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0, err
	}
	if start.Valid && end.Valid && end.Time.Before(start.Time) {
		return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0,
			errors.New("planned_end cannot be before planned_start")
	}
	var estimate sql.NullString
	if strings.TrimSpace(req.EstimatedHours) != "" {
		hours, parseErr := strconv.ParseFloat(strings.TrimSpace(req.EstimatedHours), 64)
		if parseErr != nil || hours < 0.01 || hours > 999999.99 {
			return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0,
				errors.New("estimated_hours must be at least 0.01 and no more than 999999.99")
		}
		estimate = sql.NullString{String: strconv.FormatFloat(hours, 'f', 2, 64), Valid: true}
	}
	if req.SortOrder < 0 {
		return "", sql.NullString{}, "", sql.NullTime{}, sql.NullTime{}, sql.NullString{}, 0,
			errors.New("sort_order cannot be negative")
	}
	desc := sql.NullString{}
	if description != "" {
		desc = sql.NullString{String: description, Valid: true}
	}
	return title, desc, priority, start, end, estimate, req.SortOrder, nil
}

func (h *ProjectsHandler) trackerPhaseID(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow, raw string) (sql.NullInt64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sql.NullInt64{}, true
	}
	phaseBytes, ok := parsePublicID(w, raw)
	if !ok {
		return sql.NullInt64{}, false
	}
	phase, err := h.q.GetProjectPhaseByPublicID(ctx, db.GetProjectPhaseByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: phaseBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteBadRequest(w, "phase_public_id does not belong to this project")
			return sql.NullInt64{}, false
		}
		slog.ErrorContext(ctx, "resolve tracker phase: query failed", "error", err)
		httpx.WriteInternalError(w)
		return sql.NullInt64{}, false
	}
	if phase.ProjectID != project.ID {
		httpx.WriteBadRequest(w, "phase_public_id does not belong to this project")
		return sql.NullInt64{}, false
	}
	return sql.NullInt64{Int64: int64(phase.ID), Valid: true}, true
}

func (h *ProjectsHandler) trackerAssigneeID(ctx context.Context, w http.ResponseWriter, scope Scope, project db.GetProjectByPublicIDRow, raw string, current sql.NullInt64) (sql.NullInt64, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sql.NullInt64{}, true
	}
	memberBytes, ok := parsePublicID(w, raw)
	if !ok {
		return sql.NullInt64{}, false
	}
	member, err := h.q.GetProjectMemberByPublicID(ctx, db.GetProjectMemberByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: memberBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteBadRequest(w, "assignee_member_public_id must identify a project team member")
			return sql.NullInt64{}, false
		}
		slog.ErrorContext(ctx, "resolve tracker assignee: query failed", "error", err)
		httpx.WriteInternalError(w)
		return sql.NullInt64{}, false
	}
	if member.ProjectID != project.ID ||
		(member.EndDate.Valid && member.EndDate.Time.Before(tenantToday()) &&
			(!current.Valid || current.Int64 != int64(member.UserID))) {
		httpx.WriteBadRequest(w, "assignee_member_public_id must identify an active project team member")
		return sql.NullInt64{}, false
	}
	return sql.NullInt64{Int64: int64(member.UserID), Valid: true}, true
}

func resolveTrackerDependencyIDs(ctx context.Context, w http.ResponseWriter, q *db.Queries, companyID, projectID uint64, publicIDs []string) ([]uint64, bool) {
	ids := make([]uint64, 0, len(publicIDs))
	seen := make(map[uint64]bool, len(publicIDs))
	for _, raw := range publicIDs {
		depBytes, ok := parsePublicID(w, raw)
		if !ok {
			return nil, false
		}
		task, err := q.GetProjectTrackerTaskByPublicID(ctx, db.GetProjectTrackerTaskByPublicIDParams{
			CompanyID: companyID, ProjectID: projectID, PublicID: depBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteBadRequest(w, "dependencies must identify tasks in this project")
				return nil, false
			}
			slog.ErrorContext(ctx, "resolve tracker dependency: query failed", "error", err)
			httpx.WriteInternalError(w)
			return nil, false
		}
		if seen[task.ID] {
			httpx.WriteBadRequest(w, "dependencies must not contain duplicates")
			return nil, false
		}
		seen[task.ID] = true
		ids = append(ids, task.ID)
	}
	return ids, true
}

func trackerDependencyWouldCycle(taskID uint64, proposed []uint64, existing []db.ListProjectTrackerTaskDependencyIDsRow) bool {
	graph := make(map[uint64][]uint64)
	for _, edge := range existing {
		if edge.TaskID != taskID {
			graph[edge.TaskID] = append(graph[edge.TaskID], edge.DependsOnTaskID)
		}
	}
	graph[taskID] = proposed
	for _, dependency := range proposed {
		seen := make(map[uint64]bool)
		stack := []uint64{dependency}
		for len(stack) > 0 {
			current := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if current == taskID {
				return true
			}
			if seen[current] {
				continue
			}
			seen[current] = true
			stack = append(stack, graph[current]...)
		}
	}
	return false
}

func lockTrackerProject(ctx context.Context, tx *sql.Tx, companyID, projectID uint64) error {
	var id uint64
	return tx.QueryRowContext(ctx,
		"SELECT id FROM projects WHERE company_id = ? AND id = ? AND deleted_at IS NULL FOR UPDATE",
		companyID, projectID,
	).Scan(&id)
}

func replaceTrackerDependencies(ctx context.Context, q *db.Queries, companyID, projectID, taskID, userID uint64, dependencies []uint64) error {
	if err := q.DeleteProjectTrackerTaskDependencies(ctx, db.DeleteProjectTrackerTaskDependenciesParams{
		CompanyID: companyID, ProjectID: projectID, TaskID: taskID,
	}); err != nil {
		return err
	}
	for _, dependencyID := range dependencies {
		if err := q.CreateProjectTrackerTaskDependency(ctx, db.CreateProjectTrackerTaskDependencyParams{
			CompanyID: companyID, ProjectID: projectID, TaskID: taskID,
			DependsOnTaskID: dependencyID, CreatedByUserID: userID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// CreateProjectTrackerTask POST /v1/projects/{public_id}/tracker/tasks
func (h *ProjectsHandler) CreateProjectTrackerTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.trackerProject(w, r, true)
	if !ok {
		return
	}
	var req trackerTaskRequest
	if !decodeBody(w, r, &req) {
		return
	}
	title, description, priority, start, end, estimate, order, err := validateTrackerTaskRequest(req)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	phaseID, ok := h.trackerPhaseID(ctx, w, scope, project, req.PhasePublicID)
	if !ok {
		return
	}
	assigneeID, ok := h.trackerAssigneeID(ctx, w, scope, project, req.AssigneeMemberPublicID, sql.NullInt64{})
	if !ok {
		return
	}
	dependencies, ok := resolveTrackerDependencyIDs(ctx, w, h.q, scope.CompanyID, project.ID, req.DependsOnPublicIDs)
	if !ok {
		return
	}

	tx, err := h.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		slog.ErrorContext(ctx, "create tracker task: begin transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	defer tx.Rollback()
	if err := lockTrackerProject(ctx, tx, scope.CompanyID, project.ID); err != nil {
		slog.ErrorContext(ctx, "create tracker task: project lock failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	qtx := h.q.WithTx(tx)
	taskPublicID, _ := db.NewPublicID()
	result, err := qtx.CreateProjectTrackerTask(ctx, db.CreateProjectTrackerTaskParams{
		PublicID: taskPublicID, CompanyID: scope.CompanyID, ProjectID: project.ID,
		PhaseID: phaseID, Title: title, Description: description, AssigneeUserID: assigneeID,
		Status: "not_started", Priority: priority, ProgressPercent: "0.00",
		PlannedStart: start, PlannedEnd: end, EstimatedHours: estimate,
		SortOrder: order, CreatedByUserID: scope.UserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create tracker task: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	taskID, err := result.LastInsertId()
	if err != nil {
		slog.ErrorContext(ctx, "create tracker task: retrieve ID failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if err := replaceTrackerDependencies(ctx, qtx, scope.CompanyID, project.ID, uint64(taskID), scope.UserID, dependencies); err != nil {
		slog.ErrorContext(ctx, "create tracker task: save dependencies failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if err := tx.Commit(); err != nil {
		slog.ErrorContext(ctx, "create tracker task: commit failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionProjectTrackerTaskCreate, "project_tracker_task", publicID(taskPublicID), map[string]any{
		"title": title, "project_id": publicID(project.PublicID),
	})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(taskPublicID)})
}

// UpdateProjectTrackerTask PATCH /v1/projects/{public_id}/tracker/tasks/{task_public_id}
func (h *ProjectsHandler) UpdateProjectTrackerTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.trackerProject(w, r, true)
	if !ok {
		return
	}
	taskBytes, ok := parsePublicID(w, r.PathValue("task_public_id"))
	if !ok {
		return
	}
	task, err := h.q.GetProjectTrackerTaskByPublicID(ctx, db.GetProjectTrackerTaskByPublicIDParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, PublicID: taskBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "task")
			return
		}
		slog.ErrorContext(ctx, "update tracker task: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	var req trackerTaskRequest
	if !decodeBody(w, r, &req) {
		return
	}
	title, description, priority, start, end, estimate, order, err := validateTrackerTaskRequest(req)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	phaseID, ok := h.trackerPhaseID(ctx, w, scope, project, req.PhasePublicID)
	if !ok {
		return
	}
	assigneeID, ok := h.trackerAssigneeID(ctx, w, scope, project, req.AssigneeMemberPublicID, task.AssigneeUserID)
	if !ok {
		return
	}
	dependencies, ok := resolveTrackerDependencyIDs(ctx, w, h.q, scope.CompanyID, project.ID, req.DependsOnPublicIDs)
	if !ok {
		return
	}

	tx, err := h.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		slog.ErrorContext(ctx, "update tracker task: begin transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	defer tx.Rollback()
	if err := lockTrackerProject(ctx, tx, scope.CompanyID, project.ID); err != nil {
		slog.ErrorContext(ctx, "update tracker task: project lock failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	qtx := h.q.WithTx(tx)
	edges, err := qtx.ListProjectTrackerTaskDependencyIDs(ctx, db.ListProjectTrackerTaskDependencyIDsParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "update tracker task: dependency lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if trackerDependencyWouldCycle(task.ID, dependencies, edges) {
		httpx.WriteBadRequest(w, "task dependencies cannot create a cycle")
		return
	}
	if err := qtx.UpdateProjectTrackerTask(ctx, db.UpdateProjectTrackerTaskParams{
		PhaseID: phaseID, Title: title, Description: description, AssigneeUserID: assigneeID,
		Priority: priority, PlannedStart: start, PlannedEnd: end, EstimatedHours: estimate,
		SortOrder: order, CompanyID: scope.CompanyID, ProjectID: project.ID, ID: task.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update tracker task: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if err := replaceTrackerDependencies(ctx, qtx, scope.CompanyID, project.ID, task.ID, scope.UserID, dependencies); err != nil {
		slog.ErrorContext(ctx, "update tracker task: save dependencies failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if err := tx.Commit(); err != nil {
		slog.ErrorContext(ctx, "update tracker task: commit failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionProjectTrackerTaskUpdate, "project_tracker_task", publicID(task.PublicID), map[string]any{
		"title": title, "priority": priority,
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// UpdateProjectTrackerTaskProgress POST /v1/projects/{public_id}/tracker/tasks/{task_public_id}/updates
func (h *ProjectsHandler) UpdateProjectTrackerTaskProgress(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.trackerProject(w, r, true)
	if !ok {
		return
	}
	taskBytes, ok := parsePublicID(w, r.PathValue("task_public_id"))
	if !ok {
		return
	}
	var req trackerTaskProgressRequest
	if !decodeBody(w, r, &req) {
		return
	}
	req.Status = strings.TrimSpace(req.Status)
	if !trackerTaskStatuses[req.Status] {
		httpx.WriteBadRequest(w, "status must be not_started, in_progress, blocked, completed or cancelled")
		return
	}
	if req.ProgressPercent < 0 || req.ProgressPercent > 100 {
		httpx.WriteBadRequest(w, "progress_percent must be between 0 and 100")
		return
	}
	if req.Status == "completed" && req.ProgressPercent != 100 {
		httpx.WriteBadRequest(w, "completed tasks must have 100 percent progress")
		return
	}
	if req.Status == "not_started" && req.ProgressPercent != 0 {
		httpx.WriteBadRequest(w, "not_started tasks must have 0 percent progress")
		return
	}
	req.Note = strings.TrimSpace(req.Note)
	if len(req.Note) > 1000 {
		httpx.WriteBadRequest(w, "note must be 1000 characters or fewer")
		return
	}

	tx, err := h.sqlDB.BeginTx(ctx, nil)
	if err != nil {
		slog.ErrorContext(ctx, "update tracker progress: begin transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	defer tx.Rollback()
	qtx := h.q.WithTx(tx)
	task, err := qtx.GetProjectTrackerTaskByPublicID(ctx, db.GetProjectTrackerTaskByPublicIDParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, PublicID: taskBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "task")
			return
		}
		slog.ErrorContext(ctx, "update tracker progress: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	now := tenantToday()
	actualStart := task.ActualStart
	actualEnd := task.ActualEnd
	if req.Status == "in_progress" || req.Status == "blocked" || req.Status == "completed" {
		if !actualStart.Valid {
			actualStart = sql.NullTime{Time: now, Valid: true}
		}
	}
	switch req.Status {
	case "completed":
		if !actualEnd.Valid {
			actualEnd = sql.NullTime{Time: now, Valid: true}
		}
	case "not_started", "in_progress", "blocked":
		actualEnd = sql.NullTime{}
	}
	progress := strconv.FormatFloat(req.ProgressPercent, 'f', 2, 64)
	if err := qtx.UpdateProjectTrackerTaskProgress(ctx, db.UpdateProjectTrackerTaskProgressParams{
		Status: req.Status, ProgressPercent: progress, ActualStart: actualStart, ActualEnd: actualEnd,
		CompanyID: scope.CompanyID, ProjectID: project.ID, ID: task.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update tracker progress: task update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	note := sql.NullString{}
	if req.Note != "" {
		note = sql.NullString{String: req.Note, Valid: true}
	}
	if err := qtx.CreateProjectTrackerTaskUpdate(ctx, db.CreateProjectTrackerTaskUpdateParams{
		CompanyID: scope.CompanyID, TaskID: task.ID, Status: req.Status,
		ProgressPercent: progress, Note: note, RecordedByUserID: scope.UserID,
	}); err != nil {
		slog.ErrorContext(ctx, "update tracker progress: history insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if err := tx.Commit(); err != nil {
		slog.ErrorContext(ctx, "update tracker progress: commit failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionProjectTrackerTaskProgress, "project_tracker_task", publicID(task.PublicID), map[string]any{
		"status": req.Status, "progress_percent": progress,
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// ListProjectTrackerTaskUpdates GET /v1/projects/{public_id}/tracker/tasks/{task_public_id}/updates
func (h *ProjectsHandler) ListProjectTrackerTaskUpdates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.trackerProject(w, r, false)
	if !ok {
		return
	}
	taskBytes, ok := parsePublicID(w, r.PathValue("task_public_id"))
	if !ok {
		return
	}
	task, err := h.q.GetProjectTrackerTaskByPublicID(ctx, db.GetProjectTrackerTaskByPublicIDParams{
		CompanyID: scope.CompanyID, ProjectID: project.ID, PublicID: taskBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "task")
			return
		}
		slog.ErrorContext(ctx, "list tracker updates: task lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	rows, err := h.q.ListProjectTrackerTaskUpdates(ctx, db.ListProjectTrackerTaskUpdatesParams{
		CompanyID: scope.CompanyID, TaskID: task.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list tracker updates: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	updates := make([]trackerTaskUpdateView, 0, len(rows))
	for _, row := range rows {
		updates = append(updates, trackerTaskUpdateView{
			Status: row.Status, ProgressPercent: row.ProgressPercent,
			Note: nullStr(row.Note), RecordedBy: strings.TrimSpace(textAny(row.RecordedBy)),
			CreatedAt: row.CreatedAt,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"updates": updates})
}
