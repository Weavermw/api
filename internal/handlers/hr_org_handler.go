package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hr"
	"github.com/konzani/buildflow/internal/httpx"
)

// This file and the two beside it are the "Settings" half of Phase 3 (doc 11, 14):
// the catalogues a company fills in once and then stops touching - departments, job
// positions, pay groups and pension funds - and the company's own HR rules.
//
// Two rules run through all of them.
//
// The first is that a row is never hard-deleted. The composite foreign keys from
// employees and contracts are RESTRICT by design (doc 5.2), so retiring something is
// setting is_active = 0, and every list keeps showing retired rows unless asked not
// to: a historical employee must still resolve to the department that employed them.
//
// The second is that a code is permanent once issued. It is the key the seed catalogue
// and the backfill migration both identify a row by, so renaming one is a different
// department wearing an old one's name. The PATCH endpoints therefore refuse a code
// change rather than check it.

// orgCodePattern is the shape of a department, position or pay group code: VARCHAR(20),
// upper case, and the seed list uses letters, digits and underscores.
var orgCodePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_]{1,19}$`)

const (
	orgNameMaxLen   = 100
	positionMaxLen  = 100
	gradeMaxLen     = 20
	fundNameMaxLen  = 120
	anchorMaxLen    = 30
	orgCodeMaxLen   = 20
	registrationMax = 60
	contactMaxLen   = 255
)

// orgCode reads and validates a code from a create body.
func orgCode(w http.ResponseWriter, field, raw string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if !orgCodePattern.MatchString(code) {
		httpx.WriteBadRequest(w, field+" must be 2 to 20 characters of A-Z, 0-9 and underscore, starting with a letter")
		return "", false
	}
	return code, true
}

// orgName reads and validates a display name.
func orgName(w http.ResponseWriter, field, value string, maxLen int) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		httpx.WriteBadRequest(w, field+" is required")
		return "", false
	}
	if len(value) > maxLen {
		httpx.WriteBadRequest(w, field+" must be a maximum of "+strconv.Itoa(maxLen)+" characters")
		return "", false
	}
	return value, true
}

// optionalText is the nullable short string every org row carries a variant of: grade,
// registration number, period anchor. An empty value clears the column, which is the
// one thing a PATCH has to be able to do and COALESCE cannot express.
func optionalText(w http.ResponseWriter, field, value string, maxLen int) (sql.NullString, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullString{}, true
	}
	if len(value) > maxLen {
		httpx.WriteBadRequest(w, field+" must be a maximum of "+strconv.Itoa(maxLen)+" characters")
		return sql.NullString{}, false
	}
	return sql.NullString{String: value, Valid: true}, true
}

// employeeName is the display form used across the HR screens. The middle name is
// included because Malawian staff records routinely carry one, and dropping it makes
// two people who share a first and last name indistinguishable on a picker.
func employeeName(first string, middle sql.NullString, last string) string {
	parts := make([]string, 0, 3)
	if first = strings.TrimSpace(first); first != "" {
		parts = append(parts, first)
	}
	if middle.Valid {
		if value := strings.TrimSpace(middle.String); value != "" {
			parts = append(parts, value)
		}
	}
	if last = strings.TrimSpace(last); last != "" {
		parts = append(parts, last)
	}
	return strings.Join(parts, " ")
}

// ---------------------------------------------------------------------------
// Departments (doc 5.2)
// ---------------------------------------------------------------------------

// DepartmentView is one department, as the settings screen and the employee form's
// department picker both need it.
type DepartmentView struct {
	PublicID       string `json:"public_id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	HeadEmployeeID any    `json:"head_employee_id"`
	HeadName       string `json:"head_name"`
	IsActive       bool   `json:"is_active"`
	EmployeeCount  int64  `json:"employee_count"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// ListDepartments GET /v1/hr/departments?status=&limit=&offset=
func (h *HRHandler) ListDepartments(w http.ResponseWriter, r *http.Request) {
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

	status, err := statusFilter(first(r.URL.Query(), "status"))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	rows, err := h.q.ListDepartments(ctx, db.ListDepartmentsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list departments: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountDepartments(ctx, db.CountDepartmentsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list departments: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]DepartmentView, 0, len(rows))
	for _, row := range rows {
		views = append(views, DepartmentView{
			PublicID:       publicID(row.PublicID),
			Code:           row.Code,
			Name:           row.Name,
			HeadEmployeeID: nullPublicID(row.HeadPublicID),
			HeadName:       strings.TrimSpace(row.HeadName),
			IsActive:       row.IsActive,
			EmployeeCount:  row.EmployeeCount,
			CreatedAt:      timeRFC3339(row.CreatedAt),
			UpdatedAt:      timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"departments": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreateDepartmentRequest is a new department. The head is optional because a company
// is normally registered before anybody has been appointed to lead anything.
type CreateDepartmentRequest struct {
	Code           string `json:"code"`
	Name           string `json:"name"`
	HeadEmployeeID string `json:"head_employee_id,omitempty"`
}

// CreateDepartment POST /v1/hr/departments
func (h *HRHandler) CreateDepartment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreateDepartmentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code, ok := orgCode(w, "code", req.Code)
	if !ok {
		return
	}
	name, ok := orgName(w, "name", req.Name, orgNameMaxLen)
	if !ok {
		return
	}

	head, err := h.refEmployee(ctx, scope.CompanyID, "head_employee_id", req.HeadEmployeeID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}

	if err := h.departmentCodeFree(ctx, w, scope.CompanyID, code); err != nil {
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	result, err := h.q.InsertDepartment(ctx, db.InsertDepartmentParams{
		PublicID:       publicIDBytes,
		CompanyID:      scope.CompanyID,
		Code:           code,
		Name:           name,
		HeadEmployeeID: head,
		IsActive:       true,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create department: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	id, err := lastInsertID(result)
	if err != nil {
		slog.ErrorContext(ctx, "create department: id unreadable", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	row, err := h.q.GetDepartmentByID(ctx, db.GetDepartmentByIDParams{
		CompanyID: scope.CompanyID, ID: id})
	if err != nil {
		slog.ErrorContext(ctx, "create department: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDepartmentCreate, EntityDepartment, publicID(publicIDBytes),
		map[string]interface{}{"code": code, "name": name})

	view, err := h.departmentView(ctx, row)
	if err != nil {
		slog.ErrorContext(ctx, "create department: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// UpdateDepartmentRequest patches a department. A field that is absent is left alone,
// and a head_employee_id sent empty clears the head - the distinction the merge is
// written in Go to make (see db/queries/hr_org.sql).
type UpdateDepartmentRequest struct {
	Name           *string `json:"name,omitempty"`
	HeadEmployeeID *string `json:"head_employee_id,omitempty"`
	IsActive       *bool   `json:"is_active,omitempty"`
}

// UpdateDepartment PATCH /v1/hr/departments/{public_id}
func (h *HRHandler) UpdateDepartment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadDepartment(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	var req UpdateDepartmentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	name := row.Name
	if req.Name != nil {
		next, ok := orgName(w, "name", *req.Name, orgNameMaxLen)
		if !ok {
			return
		}
		name = next
	}

	head := row.HeadEmployeeID
	if req.HeadEmployeeID != nil {
		resolved, err := h.refEmployee(ctx, scope.CompanyID, "head_employee_id", *req.HeadEmployeeID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		head = resolved
	}

	isActive := row.IsActive
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	if err := h.q.UpdateDepartment(ctx, db.UpdateDepartmentParams{
		Code:           row.Code,
		Name:           name,
		HeadEmployeeID: head,
		IsActive:       isActive,
		CompanyID:      scope.CompanyID,
		ID:             row.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update department: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDepartmentUpdate, EntityDepartment, publicID(row.PublicID), map[string]interface{}{
		"code":         row.Code,
		"name":         name,
		"is_active":    isActive,
		"cleared_head": req.HeadEmployeeID != nil && !head.Valid,
	})

	updated, err := h.q.GetDepartmentByID(ctx, db.GetDepartmentByIDParams{
		CompanyID: scope.CompanyID, ID: row.ID})
	if err != nil {
		slog.ErrorContext(ctx, "update department: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	view, err := h.departmentView(ctx, updated)
	if err != nil {
		slog.ErrorContext(ctx, "update department: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// departmentCodeFree answers the one question a create cannot avoid on its own: two
// departments cannot share a code, and the unique index will say so with a
// duplicate-key error that names nothing. This turns that into a sentence.
func (h *HRHandler) departmentCodeFree(ctx context.Context, w http.ResponseWriter, companyID uint64, code string) error {
	taken, err := h.q.CountDepartmentsNamedCode(ctx, db.CountDepartmentsNamedCodeParams{
		CompanyID: companyID, Code: code})
	if err != nil {
		slog.ErrorContext(ctx, "department: code check failed", "error", err)
		httpx.WriteInternalError(w)
		return err
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict, "a department called "+code+" already exists")
		return errors.New("code taken")
	}
	return nil
}

// departmentView renders one stored department with the two decorations the list row
// carries: who heads it and how many people are in it.
func (h *HRHandler) departmentView(ctx context.Context, row db.Department) (DepartmentView, error) {
	view := DepartmentView{
		PublicID:  publicID(row.PublicID),
		Code:      row.Code,
		Name:      row.Name,
		IsActive:  row.IsActive,
		CreatedAt: timeRFC3339(row.CreatedAt),
		UpdatedAt: timeRFC3339(row.UpdatedAt),
	}

	if row.HeadEmployeeID.Valid {
		head, err := h.q.GetEmployeeByID(ctx, db.GetEmployeeByIDParams{
			CompanyID: row.CompanyID, ID: uint64(row.HeadEmployeeID.Int64)})
		switch {
		case err == nil:
			view.HeadEmployeeID = publicID(head.PublicID)
			view.HeadName = employeeName(head.FirstName, head.MiddleName, head.LastName)
		case errors.Is(err, sql.ErrNoRows):
			// The head's record was withdrawn. The department is still the
			// department, and showing no head is the truth rather than a failure.
		default:
			return view, err
		}
	}

	count, err := h.q.CountEmployeesByDepartment(ctx, db.CountEmployeesByDepartmentParams{
		CompanyID:    row.CompanyID,
		DepartmentID: sql.NullInt64{Int64: int64(row.ID), Valid: true},
	})
	if err != nil {
		return view, err
	}
	view.EmployeeCount = count
	return view, nil
}

// ---------------------------------------------------------------------------
// Job positions (doc 5.2)
// ---------------------------------------------------------------------------

// PositionView is one job title, the department it sits in and the pay basis it is
// normally paid on. The basis is a default for the pay-setup form and not a rule: a
// mason paid monthly is still a mason.
type PositionView struct {
	PublicID        string `json:"public_id"`
	Code            string `json:"code"`
	Title           string `json:"title"`
	Grade           any    `json:"grade"`
	DepartmentID    any    `json:"department_id"`
	DepartmentCode  any    `json:"department_code"`
	DepartmentName  any    `json:"department_name"`
	DefaultPayBasis any    `json:"default_pay_basis"`
	MinRate         any    `json:"min_rate"`
	MaxRate         any    `json:"max_rate"`
	IsActive        bool   `json:"is_active"`
	EmployeeCount   int64  `json:"employee_count"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// ListPositions GET /v1/hr/positions?status=&department=&limit=&offset=
func (h *HRHandler) ListPositions(w http.ResponseWriter, r *http.Request) {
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

	status, err := statusFilter(first(r.URL.Query(), "status"))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	department := sql.NullInt64{}
	if raw := first(r.URL.Query(), "department"); raw != "" {
		resolved, err := h.refDepartment(ctx, scope.CompanyID, "department", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		department = resolved
	}

	rows, err := h.q.ListPositions(ctx, db.ListPositionsParams{
		CompanyID:    scope.CompanyID,
		Status:       status,
		DepartmentID: department,
		Limit:        int32(page.Limit),
		Offset:       int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list positions: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountPositions(ctx, db.CountPositionsParams{
		CompanyID:    scope.CompanyID,
		Status:       status,
		DepartmentID: department,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list positions: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]PositionView, 0, len(rows))
	for _, row := range rows {
		views = append(views, PositionView{
			PublicID:        publicID(row.PublicID),
			Code:            row.Code,
			Title:           row.Title,
			Grade:           nullStr(row.Grade),
			DepartmentID:    nullPublicID(row.DepartmentPublicID),
			DepartmentCode:  nullStr(row.DepartmentCode),
			DepartmentName:  nullStr(row.DepartmentName),
			DefaultPayBasis: nullStr(row.DefaultPayBasis),
			MinRate:         nullStr(row.MinRate),
			MaxRate:         nullStr(row.MaxRate),
			IsActive:        row.IsActive,
			EmployeeCount:   row.EmployeeCount,
			CreatedAt:       timeRFC3339(row.CreatedAt),
			UpdatedAt:       timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"positions": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreatePositionRequest is a new job title. The rate band is optional and only means
// something as a guard rail for whoever sets pay: nothing refuses a setup outside it.
type CreatePositionRequest struct {
	Code            string       `json:"code"`
	Title           string       `json:"title"`
	Grade           string       `json:"grade,omitempty"`
	DepartmentID    string       `json:"department_id,omitempty"`
	DefaultPayBasis string       `json:"default_pay_basis,omitempty"`
	MinRate         decimalInput `json:"min_rate"`
	MaxRate         decimalInput `json:"max_rate"`
}

// CreatePosition POST /v1/hr/positions
func (h *HRHandler) CreatePosition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreatePositionRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code, ok := orgCode(w, "code", req.Code)
	if !ok {
		return
	}
	title, ok := orgName(w, "title", req.Title, positionMaxLen)
	if !ok {
		return
	}

	grade, ok := optionalText(w, "grade", req.Grade, gradeMaxLen)
	if !ok {
		return
	}

	department, err := h.refDepartment(ctx, scope.CompanyID, "department_id", req.DepartmentID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}

	basis, err := payBasisField("default_pay_basis", req.DefaultPayBasis)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	if err := checkMoney("min_rate", req.MinRate); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if err := checkMoney("max_rate", req.MaxRate); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if err := rateRangeError("max_rate", req.MinRate.Null(), req.MaxRate.Null()); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	if err := h.positionCodeFree(ctx, w, scope.CompanyID, code); err != nil {
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	result, err := h.q.InsertPosition(ctx, db.InsertPositionParams{
		PublicID:        publicIDBytes,
		CompanyID:       scope.CompanyID,
		DepartmentID:    department,
		Code:            code,
		Title:           title,
		Grade:           grade,
		DefaultPayBasis: basis,
		MinRate:         req.MinRate.Null(),
		MaxRate:         req.MaxRate.Null(),
		IsActive:        true,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create position: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	id, err := lastInsertID(result)
	if err != nil {
		slog.ErrorContext(ctx, "create position: id unreadable", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	row, err := h.q.GetPositionByID(ctx, db.GetPositionByIDParams{
		CompanyID: scope.CompanyID, ID: id})
	if err != nil {
		slog.ErrorContext(ctx, "create position: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPositionCreate, EntityPosition, publicID(publicIDBytes),
		map[string]interface{}{"code": code, "title": title})

	view, err := h.positionView(ctx, row)
	if err != nil {
		slog.ErrorContext(ctx, "create position: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// UpdatePositionRequest patches a job title. The code is not a field, for the reason
// given at the top of this file.
type UpdatePositionRequest struct {
	Title           *string       `json:"title,omitempty"`
	Grade           *string       `json:"grade,omitempty"`
	DepartmentID    *string       `json:"department_id,omitempty"`
	DefaultPayBasis *string       `json:"default_pay_basis,omitempty"`
	MinRate         *decimalInput `json:"min_rate,omitempty"`
	MaxRate         *decimalInput `json:"max_rate,omitempty"`
	IsActive        *bool         `json:"is_active,omitempty"`
}

// UpdatePosition PATCH /v1/hr/positions/{public_id}
func (h *HRHandler) UpdatePosition(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadPosition(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	var req UpdatePositionRequest
	if !decodeBody(w, r, &req) {
		return
	}

	title := row.Title
	if req.Title != nil {
		next, ok := orgName(w, "title", *req.Title, positionMaxLen)
		if !ok {
			return
		}
		title = next
	}

	grade := row.Grade
	if req.Grade != nil {
		next, ok := optionalText(w, "grade", *req.Grade, gradeMaxLen)
		if !ok {
			return
		}
		grade = next
	}

	department := row.DepartmentID
	if req.DepartmentID != nil {
		resolved, err := h.refDepartment(ctx, scope.CompanyID, "department_id", *req.DepartmentID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		department = resolved
	}

	basis := row.DefaultPayBasis
	if req.DefaultPayBasis != nil {
		next, err := payBasisField("default_pay_basis", *req.DefaultPayBasis)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		basis = next
	}

	minRate, maxRate := row.MinRate, row.MaxRate
	if req.MinRate != nil {
		if err := checkMoney("min_rate", *req.MinRate); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		minRate = req.MinRate.Null()
	}
	if req.MaxRate != nil {
		if err := checkMoney("max_rate", *req.MaxRate); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		maxRate = req.MaxRate.Null()
	}
	if err := rateRangeError("max_rate", minRate, maxRate); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	isActive := row.IsActive
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	if err := h.q.UpdatePosition(ctx, db.UpdatePositionParams{
		DepartmentID:    department,
		Code:            row.Code,
		Title:           title,
		Grade:           grade,
		DefaultPayBasis: basis,
		MinRate:         minRate,
		MaxRate:         maxRate,
		IsActive:        isActive,
		CompanyID:       scope.CompanyID,
		ID:              row.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update position: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPositionUpdate, EntityPosition, publicID(row.PublicID), map[string]interface{}{
		"code":      row.Code,
		"title":     title,
		"is_active": isActive,
	})

	updated, err := h.q.GetPositionByID(ctx, db.GetPositionByIDParams{
		CompanyID: scope.CompanyID, ID: row.ID})
	if err != nil {
		slog.ErrorContext(ctx, "update position: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	view, err := h.positionView(ctx, updated)
	if err != nil {
		slog.ErrorContext(ctx, "update position: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// payBasisField validates an optional default pay basis. Empty is "no default", which
// the column allows, and anything the CHECK constraint does not list is refused here
// rather than by error 3819 later.
func payBasisField(field, value string) (sql.NullString, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullString{}, nil
	}
	if !hr.ValidPayBasis(value) {
		return sql.NullString{}, errors.New(field + " must be one of " + strings.Join(hr.PayBases(), ", "))
	}
	return sql.NullString{String: value, Valid: true}, nil
}

// positionCodeFree is the same courtesy the department check extends to its unique
// index.
func (h *HRHandler) positionCodeFree(ctx context.Context, w http.ResponseWriter, companyID uint64, code string) error {
	taken, err := h.q.CountPositionsNamedCode(ctx, db.CountPositionsNamedCodeParams{
		CompanyID: companyID, Code: code})
	if err != nil {
		slog.ErrorContext(ctx, "position: code check failed", "error", err)
		httpx.WriteInternalError(w)
		return err
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict, "a position called "+code+" already exists")
		return errors.New("code taken")
	}
	return nil
}

// positionView renders one stored position with its department and headcount.
func (h *HRHandler) positionView(ctx context.Context, row db.JobPosition) (PositionView, error) {
	view := PositionView{
		PublicID:        publicID(row.PublicID),
		Code:            row.Code,
		Title:           row.Title,
		Grade:           nullStr(row.Grade),
		DefaultPayBasis: nullStr(row.DefaultPayBasis),
		MinRate:         nullStr(row.MinRate),
		MaxRate:         nullStr(row.MaxRate),
		IsActive:        row.IsActive,
		CreatedAt:       timeRFC3339(row.CreatedAt),
		UpdatedAt:       timeRFC3339(row.UpdatedAt),
	}

	if row.DepartmentID.Valid {
		dept, err := h.q.GetDepartmentByID(ctx, db.GetDepartmentByIDParams{
			CompanyID: row.CompanyID, ID: uint64(row.DepartmentID.Int64)})
		switch {
		case err == nil:
			view.DepartmentID = publicID(dept.PublicID)
			view.DepartmentCode = dept.Code
			view.DepartmentName = dept.Name
		case errors.Is(err, sql.ErrNoRows):
			// Left null, which the screen shows as an unassigned position.
		default:
			return view, err
		}
	}

	count, err := h.q.CountEmployeesByPosition(ctx, db.CountEmployeesByPositionParams{
		CompanyID:  row.CompanyID,
		PositionID: sql.NullInt64{Int64: int64(row.ID), Valid: true},
	})
	if err != nil {
		return view, err
	}
	view.EmployeeCount = count
	return view, nil
}

// ---------------------------------------------------------------------------
// Pay groups (doc 5.2)
// ---------------------------------------------------------------------------

// payDayOffsetMax bounds how far after the end of a period money can be paid. The
// seed uses 0 and 1, and anything past a month is a mis-entry rather than a payroll
// convention - MySQL would have taken 2147483647 without complaint.
const payDayOffsetMax = 31

// PayGroupView is one pay calendar. employee_count is really "how many pay setups are
// currently drawing on this group", which is the number that decides whether retiring
// it is safe.
type PayGroupView struct {
	PublicID      string `json:"public_id"`
	Code          string `json:"code"`
	Name          string `json:"name"`
	Frequency     string `json:"frequency"`
	PeriodAnchor  any    `json:"period_anchor"`
	PayDayOffset  int32  `json:"pay_day_offset"`
	IsActive      bool   `json:"is_active"`
	EmployeeCount int64  `json:"employee_count"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// ListPayGroups GET /v1/hr/pay-groups?status=&limit=&offset=
func (h *HRHandler) ListPayGroups(w http.ResponseWriter, r *http.Request) {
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

	status, err := statusFilter(first(r.URL.Query(), "status"))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	rows, err := h.q.ListPayGroups(ctx, db.ListPayGroupsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pay groups: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountPayGroups(ctx, db.CountPayGroupsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pay groups: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]PayGroupView, 0, len(rows))
	for _, row := range rows {
		views = append(views, PayGroupView{
			PublicID:      publicID(row.PublicID),
			Code:          row.Code,
			Name:          row.Name,
			Frequency:     row.Frequency,
			PeriodAnchor:  nullStr(row.PeriodAnchor),
			PayDayOffset:  row.PayDayOffset,
			IsActive:      row.IsActive,
			EmployeeCount: row.EmployeeCount,
			CreatedAt:     timeRFC3339(row.CreatedAt),
			UpdatedAt:     timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"pay_groups": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreatePayGroupRequest is a new pay calendar.
type CreatePayGroupRequest struct {
	Code         string `json:"code"`
	Name         string `json:"name"`
	Frequency    string `json:"frequency"`
	PeriodAnchor string `json:"period_anchor,omitempty"`
	PayDayOffset *int32 `json:"pay_day_offset,omitempty"`
}

// CreatePayGroup POST /v1/hr/pay-groups
func (h *HRHandler) CreatePayGroup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreatePayGroupRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code, ok := orgCode(w, "code", req.Code)
	if !ok {
		return
	}
	name, ok := orgName(w, "name", req.Name, orgNameMaxLen)
	if !ok {
		return
	}
	frequency, ok := payFrequencyField(w, "frequency", req.Frequency)
	if !ok {
		return
	}
	anchor, ok := optionalText(w, "period_anchor", req.PeriodAnchor, anchorMaxLen)
	if !ok {
		return
	}
	offset, ok := payDayOffsetField(w, req.PayDayOffset)
	if !ok {
		return
	}

	if err := h.payGroupCodeFree(ctx, w, scope.CompanyID, code); err != nil {
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	result, err := h.q.InsertPayGroup(ctx, db.InsertPayGroupParams{
		PublicID:     publicIDBytes,
		CompanyID:    scope.CompanyID,
		Code:         code,
		Name:         name,
		Frequency:    frequency,
		PeriodAnchor: anchor,
		PayDayOffset: offset,
		IsActive:     true,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pay group: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	id, err := lastInsertID(result)
	if err != nil {
		slog.ErrorContext(ctx, "create pay group: id unreadable", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	row, err := h.q.GetPayGroupByID(ctx, db.GetPayGroupByIDParams{
		CompanyID: scope.CompanyID, ID: id})
	if err != nil {
		slog.ErrorContext(ctx, "create pay group: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPayGroupCreate, EntityPayGroup, publicID(publicIDBytes),
		map[string]interface{}{"code": code, "name": name, "frequency": frequency})

	view, err := h.payGroupView(ctx, row)
	if err != nil {
		slog.ErrorContext(ctx, "create pay group: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// UpdatePayGroupRequest patches a pay calendar; the code is permanent.
type UpdatePayGroupRequest struct {
	Name         *string `json:"name,omitempty"`
	Frequency    *string `json:"frequency,omitempty"`
	PeriodAnchor *string `json:"period_anchor,omitempty"`
	PayDayOffset *int32  `json:"pay_day_offset,omitempty"`
	IsActive     *bool   `json:"is_active,omitempty"`
}

// UpdatePayGroup PATCH /v1/hr/pay-groups/{public_id}
//
// Changing a group's frequency moves everybody on it into a different payroll
// calendar, so it is allowed and audited rather than refused: the alternative is a
// company deleting a group that a hundred payslips already point at. A group in use
// is retired with is_active rather than removed, for the same reason (doc 5.2).
func (h *HRHandler) UpdatePayGroup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadPayGroup(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	var req UpdatePayGroupRequest
	if !decodeBody(w, r, &req) {
		return
	}

	name := row.Name
	if req.Name != nil {
		next, ok := orgName(w, "name", *req.Name, orgNameMaxLen)
		if !ok {
			return
		}
		name = next
	}

	frequency := row.Frequency
	if req.Frequency != nil {
		next, ok := payFrequencyField(w, "frequency", *req.Frequency)
		if !ok {
			return
		}
		frequency = next
	}

	anchor := row.PeriodAnchor
	if req.PeriodAnchor != nil {
		next, ok := optionalText(w, "period_anchor", *req.PeriodAnchor, anchorMaxLen)
		if !ok {
			return
		}
		anchor = next
	}

	offset := row.PayDayOffset
	if req.PayDayOffset != nil {
		next, ok := payDayOffsetField(w, req.PayDayOffset)
		if !ok {
			return
		}
		offset = next
	}

	isActive := row.IsActive
	if req.IsActive != nil {
		isActive = *req.IsActive
	}

	if err := h.q.UpdatePayGroup(ctx, db.UpdatePayGroupParams{
		Code:         row.Code,
		Name:         name,
		Frequency:    frequency,
		PeriodAnchor: anchor,
		PayDayOffset: offset,
		IsActive:     isActive,
		CompanyID:    scope.CompanyID,
		ID:           row.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update pay group: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPayGroupUpdate, EntityPayGroup, publicID(row.PublicID), map[string]interface{}{
		"code":           row.Code,
		"name":           name,
		"frequency":      frequency,
		"old_frequency":  row.Frequency,
		"pay_day_offset": offset,
		"is_active":      isActive,
	})

	updated, err := h.q.GetPayGroupByID(ctx, db.GetPayGroupByIDParams{
		CompanyID: scope.CompanyID, ID: row.ID})
	if err != nil {
		slog.ErrorContext(ctx, "update pay group: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	view, err := h.payGroupView(ctx, updated)
	if err != nil {
		slog.ErrorContext(ctx, "update pay group: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// payFrequencyField validates a frequency against the same list the CHECK constraint
// and the pay-setup form use, so a pay group and the setups on it can never disagree
// about what a valid word is.
func payFrequencyField(w http.ResponseWriter, field, value string) (string, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	if !hr.ValidFrequency(value) {
		httpx.WriteBadRequest(w, field+" must be one of "+strings.Join(hr.ValidFrequencies, ", "))
		return "", false
	}
	return value, true
}

// payDayOffsetField reads the optional offset, where absent means the seeded default
// of zero: paid on the last day of the period.
func payDayOffsetField(w http.ResponseWriter, value *int32) (int32, bool) {
	if value == nil {
		return 0, true
	}
	if *value < 0 || *value > payDayOffsetMax {
		httpx.WriteBadRequest(w, "pay_day_offset must be between 0 and "+strconv.Itoa(payDayOffsetMax)+" days after the period ends")
		return 0, false
	}
	return *value, true
}

// payGroupCodeFree is the same duplicate-index courtesy the department and position
// checks extend.
func (h *HRHandler) payGroupCodeFree(ctx context.Context, w http.ResponseWriter, companyID uint64, code string) error {
	taken, err := h.q.CountPayGroupsNamedCode(ctx, db.CountPayGroupsNamedCodeParams{
		CompanyID: companyID, Code: code})
	if err != nil {
		slog.ErrorContext(ctx, "pay group: code check failed", "error", err)
		httpx.WriteInternalError(w)
		return err
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict, "a pay group called "+code+" already exists")
		return errors.New("code taken")
	}
	return nil
}

// payGroupView renders one stored pay group with how many people it is paying.
func (h *HRHandler) payGroupView(ctx context.Context, row db.PayGroup) (PayGroupView, error) {
	count, err := h.q.CountPaySetupsByGroup(ctx, db.CountPaySetupsByGroupParams{
		CompanyID:  row.CompanyID,
		PayGroupID: row.ID,
	})
	if err != nil {
		return PayGroupView{}, err
	}

	return PayGroupView{
		PublicID:      publicID(row.PublicID),
		Code:          row.Code,
		Name:          row.Name,
		Frequency:     row.Frequency,
		PeriodAnchor:  nullStr(row.PeriodAnchor),
		PayDayOffset:  row.PayDayOffset,
		IsActive:      row.IsActive,
		EmployeeCount: count,
		CreatedAt:     timeRFC3339(row.CreatedAt),
		UpdatedAt:     timeRFC3339(row.UpdatedAt),
	}, nil
}

// ---------------------------------------------------------------------------
// Pension funds (doc 5.2)
// ---------------------------------------------------------------------------

// PensionFundView is one fund the company remits to. There is no code column here, so
// the name is the natural key and the two are matched case-insensitively on create.
type PensionFundView struct {
	PublicID           string `json:"public_id"`
	Name               string `json:"name"`
	RegistrationNumber any    `json:"registration_number"`
	Contact            any    `json:"contact"`
	IsDefault          bool   `json:"is_default"`
	IsActive           bool   `json:"is_active"`
	MemberCount        int64  `json:"member_count"`
	CreatedAt                  string `json:"created_at"`
	UpdatedAt                  string `json:"updated_at"`
}

// ListPensionFunds GET /v1/hr/pension-funds?status=&limit=&offset=
func (h *HRHandler) ListPensionFunds(w http.ResponseWriter, r *http.Request) {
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

	status, err := statusFilter(first(r.URL.Query(), "status"))
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	rows, err := h.q.ListPensionFunds(ctx, db.ListPensionFundsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pension funds: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountPensionFunds(ctx, db.CountPensionFundsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pension funds: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]PensionFundView, 0, len(rows))
	for _, row := range rows {
		views = append(views, PensionFundView{
			PublicID:           publicID(row.PublicID),
			Name:               row.Name,
			RegistrationNumber: nullStr(row.RegistrationNumber),
			Contact:            nullStr(row.Contact),
			IsDefault:          row.IsDefault,
			IsActive:           row.IsActive,
			MemberCount:        row.MemberCount,
			CreatedAt:          timeRFC3339(row.CreatedAt),
			UpdatedAt:          timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"pension_funds": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreatePensionFundRequest is a new fund. IsDefault is accepted here as well as on
// PATCH because a company's first fund is always its default one.
type CreatePensionFundRequest struct {
	Name               string `json:"name"`
	RegistrationNumber string `json:"registration_number,omitempty"`
	Contact            string `json:"contact,omitempty"`
	IsDefault          bool   `json:"is_default,omitempty"`
}

// CreatePensionFund POST /v1/hr/pension-funds
func (h *HRHandler) CreatePensionFund(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreatePensionFundRequest
	if !decodeBody(w, r, &req) {
		return
	}

	name, ok := orgName(w, "name", req.Name, fundNameMaxLen)
	if !ok {
		return
	}
	registration, ok := optionalText(w, "registration_number", req.RegistrationNumber, registrationMax)
	if !ok {
		return
	}
	contact, ok := optionalText(w, "contact", req.Contact, contactMaxLen)
	if !ok {
		return
	}

	taken, err := h.q.CountPensionFundsNamed(ctx, db.CountPensionFundsNamedParams{
		CompanyID: scope.CompanyID, Name: name})
	if err != nil {
		slog.ErrorContext(ctx, "create pension fund: name check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict, "a pension fund called "+name+" already exists")
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	var row db.PensionFund
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.InsertPensionFund(ctx, db.InsertPensionFundParams{
			PublicID:           publicIDBytes,
			CompanyID:          scope.CompanyID,
			Name:               name,
			RegistrationNumber: registration,
			Contact:            contact,
			IsDefault:          req.IsDefault,
			IsActive:           true,
		})
		if err != nil {
			return err
		}
		id, err := lastInsertID(result)
		if err != nil {
			return err
		}
		if req.IsDefault {
			if err := q.ClearDefaultPensionFunds(ctx, db.ClearDefaultPensionFundsParams{
				CompanyID: scope.CompanyID, ExceptID: id}); err != nil {
				return err
			}
		}
		row, err = q.GetPensionFundByID(ctx, db.GetPensionFundByIDParams{
			CompanyID: scope.CompanyID, ID: id})
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pension fund: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPensionFundCreate, EntityPensionFund, publicID(publicIDBytes),
		map[string]interface{}{"name": name, "is_default": req.IsDefault})

	view, err := h.pensionFundView(ctx, row)
	if err != nil {
		slog.ErrorContext(ctx, "create pension fund: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// UpdatePensionFundRequest patches a fund.
type UpdatePensionFundRequest struct {
	Name               *string `json:"name,omitempty"`
	RegistrationNumber *string `json:"registration_number,omitempty"`
	Contact            *string `json:"contact,omitempty"`
	IsDefault          *bool   `json:"is_default,omitempty"`
	IsActive           *bool   `json:"is_active,omitempty"`
}

// UpdatePensionFund PATCH /v1/hr/pension-funds/{public_id}
//
// The default flag is the one field with a side effect on other rows: exactly one fund
// may hold it, so setting it here clears it on every other fund, in the same
// transaction as the write. Un-setting it here is refused outright rather than
// silently leaving the company with no fund pre-selected on the next pay setup -
// making a different fund the default is the way to move the flag.
func (h *HRHandler) UpdatePensionFund(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadPensionFund(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	var req UpdatePensionFundRequest
	if !decodeBody(w, r, &req) {
		return
	}

	name := row.Name
	if req.Name != nil {
		next, ok := orgName(w, "name", *req.Name, fundNameMaxLen)
		if !ok {
			return
		}
		name = next
	}

	registration := row.RegistrationNumber
	if req.RegistrationNumber != nil {
		next, ok := optionalText(w, "registration_number", *req.RegistrationNumber, registrationMax)
		if !ok {
			return
		}
		registration = next
	}

	contact := row.Contact
	if req.Contact != nil {
		next, ok := optionalText(w, "contact", *req.Contact, contactMaxLen)
		if !ok {
			return
		}
		contact = next
	}

	isDefault := row.IsDefault
	if req.IsDefault != nil {
		isDefault = *req.IsDefault
	}
	if row.IsDefault && !isDefault {
		httpx.WriteBadRequest(w, "another fund must be made the default before this one stops being it")
		return
	}

	isActive := row.IsActive
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	if row.IsActive && !isActive {
		members, err := h.q.CountPaySetupsByFund(ctx, db.CountPaySetupsByFundParams{
			CompanyID:     scope.CompanyID,
			PensionFundID: sql.NullInt64{Int64: int64(row.ID), Valid: true},
		})
		if err != nil {
			slog.ErrorContext(ctx, "update pension fund: member count failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if members > 0 {
			httpx.WriteError(w, http.StatusConflict,
				"this fund is still on "+strconv.FormatInt(members, 10)+" active pay setup(s); move them first")
			return
		}
	}

	var updated db.PensionFund
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpdatePensionFund(ctx, db.UpdatePensionFundParams{
			Name:               name,
			RegistrationNumber: registration,
			Contact:            contact,
			IsDefault:          isDefault,
			IsActive:           isActive,
			CompanyID:          scope.CompanyID,
			ID:                 row.ID,
		}); err != nil {
			return err
		}
		if isDefault {
			if err := q.ClearDefaultPensionFunds(ctx, db.ClearDefaultPensionFundsParams{
				CompanyID: scope.CompanyID, ExceptID: row.ID}); err != nil {
				return err
			}
		}
		var err error
		updated, err = q.GetPensionFundByID(ctx, db.GetPensionFundByIDParams{
			CompanyID: scope.CompanyID, ID: row.ID})
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "update pension fund: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPensionFundUpdate, EntityPensionFund, publicID(row.PublicID), map[string]interface{}{
		"name":        name,
		"is_default":  isDefault,
		"is_active":   isActive,
		"old_default": row.IsDefault,
	})

	view, err := h.pensionFundView(ctx, updated)
	if err != nil {
		slog.ErrorContext(ctx, "update pension fund: view failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// pensionFundView renders one stored fund with how many people it currently covers.
func (h *HRHandler) pensionFundView(ctx context.Context, row db.PensionFund) (PensionFundView, error) {
	count, err := h.q.CountPaySetupsByFund(ctx, db.CountPaySetupsByFundParams{
		CompanyID:     row.CompanyID,
		PensionFundID: sql.NullInt64{Int64: int64(row.ID), Valid: true},
	})
	if err != nil {
		return PensionFundView{}, err
	}

	return PensionFundView{
		PublicID:           publicID(row.PublicID),
		Name:               row.Name,
		RegistrationNumber: nullStr(row.RegistrationNumber),
		Contact:            nullStr(row.Contact),
		IsDefault:          row.IsDefault,
		IsActive:           row.IsActive,
		MemberCount:        count,
		CreatedAt:          timeRFC3339(row.CreatedAt),
		UpdatedAt:          timeRFC3339(row.UpdatedAt),
	}, nil
}

// pensionAmountField validates an optional fixed monthly contribution. Blank is
// NULL, which keeps the fund on percentage mode; a value must be money with at
// most two decimals and cannot be negative.
func pensionAmountField(w http.ResponseWriter, field string, d decimalInput) (sql.NullString, bool) {
	if d.present && d.value != "" {
		if err := checkMoney(field, d); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return sql.NullString{}, false
		}
		if err := checkDecimalRange(field, d.value, "0", ""); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return sql.NullString{}, false
		}
	}
	return d.Null(), true
}

// ---------------------------------------------------------------------------
// Pension contribution versions
// ---------------------------------------------------------------------------
//
// A fund's pension terms are effective-dated versions, the same pattern the tax
// tables use: publishing a change adds a row and closes the previous window,
// so a payroll run always resolves the terms in force on its pay date. Each
// version carries a percentage and/or a fixed monthly amount per side; the
// amount wins when both are set, and a side left empty falls back to the
// statutory minimum rate.

type pensionFundRateRequest struct {
	EffectiveFrom  string       `json:"effective_from"`
	EffectiveTo    string       `json:"effective_to"`
	EmployeeRate   decimalInput `json:"employee_rate"`
	EmployerRate   decimalInput `json:"employer_rate"`
	EmployeeAmount decimalInput `json:"employee_amount"`
	EmployerAmount decimalInput `json:"employer_amount"`
	SourceNote     string       `json:"source_note"`
	Status         string       `json:"status"`
}

type validatedPensionRate struct {
	effectiveFrom  time.Time
	effectiveTo    sql.NullTime
	employeeRate   sql.NullString
	employerRate   sql.NullString
	employeeAmount sql.NullString
	employerAmount sql.NullString
	sourceNote     sql.NullString
	status         string
}

// parsePensionFundRate validates one version's fields. Percentages must clear
// the statutory floor in force on the effective date, the same rule HR Rules
// applies to the company-wide rates.
func (h *HRHandler) parsePensionFundRate(ctx context.Context, w http.ResponseWriter, req pensionFundRateRequest) (validatedPensionRate, bool) {
	var out validatedPensionRate

	effectiveFrom, err := time.Parse("2006-01-02", strings.TrimSpace(req.EffectiveFrom))
	if err != nil {
		httpx.WriteBadRequest(w, "effective_from must be YYYY-MM-DD")
		return out, false
	}
	out.effectiveFrom = effectiveFrom
	out.effectiveTo = sql.NullTime{}
	if trimmed := strings.TrimSpace(req.EffectiveTo); trimmed != "" {
		to, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			httpx.WriteBadRequest(w, "effective_to must be YYYY-MM-DD")
			return out, false
		}
		if to.Before(effectiveFrom) {
			httpx.WriteBadRequest(w, "effective_to cannot be before effective_from")
			return out, false
		}
		out.effectiveTo = sql.NullTime{Time: to, Valid: true}
	}

	out.status = strings.TrimSpace(req.Status)
	if out.status == "" {
		out.status = "active"
	}
	switch out.status {
	case "draft", "active":
	default:
		httpx.WriteBadRequest(w, "status must be draft or active")
		return out, false
	}

	anyTerm := false
	checkRate := func(field string, d decimalInput, floorCode string) (sql.NullString, bool) {
		if !d.present || d.value == "" {
			return sql.NullString{}, true
		}
		if err := checkDecimalRange(field, d.value, "0", "100"); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return sql.NullString{}, false
		}
		if floor, err := h.statutoryRate(ctx, h.q, floorCode, effectiveFrom); err == nil {
			if rate, _ := strconv.ParseFloat(d.value, 64); rate < floor {
				httpx.WriteBadRequest(w, field+" cannot be below the statutory minimum of "+
					strconv.FormatFloat(floor, 'f', -1, 64)+"%")
				return sql.NullString{}, false
			}
		}
		anyTerm = true
		return d.Null(), true
	}

	var ok bool
	if out.employeeRate, ok = checkRate("employee_rate", req.EmployeeRate, "EMP_PENSION_MIN"); !ok {
		return out, false
	}
	if out.employerRate, ok = checkRate("employer_rate", req.EmployerRate, "ER_PENSION_MIN"); !ok {
		return out, false
	}

	checkAmount := func(field string, d decimalInput) (sql.NullString, bool) {
		if !d.present || d.value == "" {
			return sql.NullString{}, true
		}
		next, ok := pensionAmountField(w, field, d)
		if ok {
			anyTerm = true
		}
		return next, ok
	}
	if out.employeeAmount, ok = checkAmount("employee_amount", req.EmployeeAmount); !ok {
		return out, false
	}
	if out.employerAmount, ok = checkAmount("employer_amount", req.EmployerAmount); !ok {
		return out, false
	}

	if !anyTerm {
		httpx.WriteBadRequest(w, "at least one of employee_rate, employer_rate, employee_amount or employer_amount is required")
		return out, false
	}
	out.sourceNote = nullString(req.SourceNote)
	return out, true
}

func pensionFundRateView(row db.PensionFundRate, fundPublicID string) map[string]any {
	return map[string]any{
		"public_id":        publicID(row.PublicID),
		"pension_fund_id":  fundPublicID,
		"effective_from":   row.EffectiveFrom.Format("2006-01-02"),
		"effective_to":     taxDateJSON(row.EffectiveTo),
		"employee_rate":    nullStr(row.EmployeeRate),
		"employer_rate":    nullStr(row.EmployerRate),
		"employee_amount":  nullStr(row.EmployeeAmount),
		"employer_amount":  nullStr(row.EmployerAmount),
		"source_note":      nullStr(row.SourceNote),
		"status":           row.Status,
		"created_at":       row.CreatedAt.Format(time.RFC3339),
	}
}

func pensionFundRateListView(row db.ListPensionFundRatesRow) map[string]any {
	return map[string]any{
		"public_id":        publicID(row.PublicID),
		"pension_fund_id":  row.PensionFundPublicID,
		"effective_from":   row.EffectiveFrom.Format("2006-01-02"),
		"effective_to":     taxDateJSON(row.EffectiveTo),
		"employee_rate":    nullStr(row.EmployeeRate),
		"employer_rate":    nullStr(row.EmployerRate),
		"employee_amount":  nullStr(row.EmployeeAmount),
		"employer_amount":  nullStr(row.EmployerAmount),
		"source_note":      nullStr(row.SourceNote),
		"status":           row.Status,
		"created_at":       row.CreatedAt.Format(time.RFC3339),
	}
}

func insertPensionFundRate(ctx context.Context, q *db.Queries, companyID, fundID uint64, v validatedPensionRate) ([]byte, error) {
	publicIDBytes, _ := db.NewPublicID()
	res, err := q.InsertPensionFundRate(ctx, db.InsertPensionFundRateParams{
		PublicID:       publicIDBytes,
		CompanyID:      companyID,
		PensionFundID:  fundID,
		EffectiveFrom:  v.effectiveFrom,
		EffectiveTo:    v.effectiveTo,
		EmployeeRate:   v.employeeRate,
		EmployerRate:   v.employerRate,
		EmployeeAmount: v.employeeAmount,
		EmployerAmount: v.employerAmount,
		SourceNote:     v.sourceNote,
		Status:         v.status,
	})
	if err != nil {
		return nil, err
	}
	if _, err := lastInsertID(res); err != nil {
		return nil, err
	}
	return publicIDBytes, nil
}

// ListPensionFundRates GET /v1/hr/pension-funds/{public_id}/rates
func (h *HRHandler) ListPensionFundRates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	fund, ok := h.loadPensionFund(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	rows, err := h.q.ListPensionFundRates(ctx, db.ListPensionFundRatesParams{
		CompanyID: scope.CompanyID, PensionFundID: fund.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pension fund rates", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, pensionFundRateListView(row))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"pension_fund_rates": out})
}

// CreatePensionFundRate POST /v1/hr/pension-funds/{public_id}/rates — a first
// or standalone version. To supersede an existing version use the versions
// endpoint, which closes its window.
func (h *HRHandler) CreatePensionFundRate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	fund, ok := h.loadPensionFund(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	var req pensionFundRateRequest
	if !decodeBody(w, r, &req) {
		return
	}
	parsed, ok := h.parsePensionFundRate(ctx, w, req)
	if !ok {
		return
	}

	var newPublicID []byte
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		var err error
		newPublicID, err = insertPensionFundRate(ctx, q, scope.CompanyID, fund.ID, parsed)
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pension fund rate", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	row, err := h.q.GetPensionFundRateByPublicID(ctx, db.GetPensionFundRateByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: newPublicID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pension fund rate: reload", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPensionFundRateCreate, EntityPensionFund, publicID(fund.PublicID), map[string]interface{}{
		"rate_public_id": publicID(row.PublicID), "effective_from": parsed.effectiveFrom.Format("2006-01-02"),
	})
	httpx.WriteSuccess(w, http.StatusCreated, pensionFundRateView(row, publicID(fund.PublicID)))
}

// CreatePensionFundRateVersion POST /v1/hr/pension-fund-rates/{public_id}/versions
// — publish edited terms as a new version; the predecessor's window closes the
// day before the new one starts and both rows stay for payroll history.
func (h *HRHandler) CreatePensionFundRateVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	publicIDBytes, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	prev, err := h.q.GetPensionFundRateByPublicID(ctx, db.GetPensionFundRateByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: publicIDBytes,
	})
	if err != nil {
		httpx.WriteNotFound(w, "pension fund rate")
		return
	}
	fund, err := h.q.GetPensionFundByID(ctx, db.GetPensionFundByIDParams{
		CompanyID: scope.CompanyID, ID: prev.PensionFundID,
	})
	if err != nil {
		httpx.WriteNotFound(w, "pension fund")
		return
	}

	var req pensionFundRateRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.EffectiveFrom) == "" {
		httpx.WriteBadRequest(w, "effective_from is required - it is what makes this a new version")
		return
	}
	parsed, ok := h.parsePensionFundRate(ctx, w, req)
	if !ok {
		return
	}
	if parsed.effectiveFrom.Equal(prev.EffectiveFrom) {
		httpx.WriteError(w, http.StatusConflict,
			"a version needs a different effective_from than the terms it supersedes")
		return
	}
	closeTo := sql.NullTime{Time: parsed.effectiveFrom.AddDate(0, 0, -1), Valid: true}

	var newPublicID []byte
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		var err error
		newPublicID, err = insertPensionFundRate(ctx, q, scope.CompanyID, fund.ID, parsed)
		if err != nil {
			return err
		}
		return q.ClosePensionFundRate(ctx, db.ClosePensionFundRateParams{
			NewEffectiveTo:     closeTo,
			CompanyID:          scope.CompanyID,
			ID:                 prev.ID,
			CompareEffectiveTo: closeTo,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pension fund rate version", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	row, err := h.q.GetPensionFundRateByPublicID(ctx, db.GetPensionFundRateByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: newPublicID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pension fund rate version: reload", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionPensionFundRateVersion, EntityPensionFund, publicID(fund.PublicID), map[string]interface{}{
		"rate_public_id": publicID(row.PublicID), "supersedes": publicID(prev.PublicID),
		"effective_from": parsed.effectiveFrom.Format("2006-01-02"),
	})
	httpx.WriteSuccess(w, http.StatusCreated, pensionFundRateView(row, publicID(fund.PublicID)))
}
