package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hr"
	"github.com/konzani/buildflow/internal/httpx"
)

// Employment contracts (doc 5.4, 11).
//
// A contract is the working-hours and dates half of an employment. The money half is
// the pay setup, and the two stay apart because a raise repeats the contract's dates
// far more often than the contract itself changes - which is why a pay setup cannot
// be created before its contract has been activated.
//
// Status moves one way: draft, active, then ended or terminated. Nothing here edits
// an active contract. Doc 5.4 is explicit that a rehired person gets a new contract on
// the same employee record, and the same logic applies to a change of terms: the row
// that was signed stays as it was, and the new one points back at it through
// supersedes_contract_id. That is what makes an audit of "what was this person employed
// on in March" answerable, which a mutable contract row is not.
//
// The contract number is issued from the company's own format inside the same
// transaction as the row, exactly as the employee number is, so a burned number is
// impossible.

const (
	contractReasonMaxLen = 255
	noticePeriodMaxValue = 3650

	// The working-week bounds chk_contract_week_days allows, and the defaults the
	// column carries. 48 hours over six days is the Malawian standard week in the
	// construction sector, which is what the seed sets and what a blank form shows.
	workWeekDaysDefault = 6
	hoursMin            = "0.01"
	weeklyHoursMax      = "168.00"
	dailyHoursMax       = "24.00"
	defaultWeeklyHours  = "48.00"
	defaultDailyHours   = "8.00"
)

// contractStatuses mirrors chk_contract_status. It is a list rather than a set of
// comparisons so the refusal message can state every value the column accepts.
var contractStatuses = []string{"draft", "active", "ended", "terminated"}

// noticePeriodUnits mirrors chk_contract_notice_unit.
var noticePeriodUnits = []string{"days", "weeks", "months"}

// ContractListView is one row of the contracts screen. The employee is named and
// identified by UUID because the screen is reached from both directions - a list of
// every contract in the company, and the contracts tab on one person's profile.
type ContractListView struct {
	PublicID            string `json:"public_id"`
	ContractNumber      string `json:"contract_number"`
	ContractType        string `json:"contract_type"`
	Status              string `json:"status"`
	EmployeeID          string `json:"employee_id"`
	EmployeeNumber      string `json:"employee_number"`
	EmployeeName        string `json:"employee_name"`
	DepartmentID        any    `json:"department_id"`
	DepartmentName      any    `json:"department_name"`
	PositionID          any    `json:"position_id"`
	PositionTitle       any    `json:"position_title"`
	StartDate           string `json:"start_date"`
	EndDate             any    `json:"end_date"`
	ProbationEndDate    any    `json:"probation_end_date"`
	WorkWeekDays        int32  `json:"work_week_days"`
	StandardWeeklyHours string `json:"standard_weekly_hours"`
	StandardDailyHours  string `json:"standard_daily_hours"`
	NoticePeriodValue   any    `json:"notice_period_value"`
	NoticePeriodUnit    any    `json:"notice_period_unit"`
	TerminationDate     any    `json:"termination_date"`
	TerminationReason   any    `json:"termination_reason"`
	DocumentID          any    `json:"document_id"`
	CreatedAt           string `json:"created_at"`
	UpdatedAt           string `json:"updated_at"`
}

// ContractView is one contract in full: the list row plus the people behind it and the
// renewal chain. Final pay run is not here because that link is written by the payroll
// engine in slice 4, and an endpoint that cannot yet fill a field should not show one.
type ContractView struct {
	ContractListView

	FirstName            string `json:"first_name"`
	LastName             string `json:"last_name"`
	SupersedesContractID any    `json:"supersedes_contract_id"`
	SupersedesNumber     any    `json:"supersedes_contract_number"`
}

// listContracts answers both contract lists. The nested route under an employee passes
// that employee's resolved id and ignores anything in the query string; the flat route
// takes it as a filter. One statement serves both, which is why it is written once.
func (h *HRHandler) listContracts(w http.ResponseWriter, r *http.Request, scope Scope, forcedEmployee sql.NullInt64) {
	ctx := r.Context()
	query := r.URL.Query()

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	filters := db.CountContractsParams{CompanyID: scope.CompanyID, EmployeeID: forcedEmployee}

	if forcedEmployee.Valid {
		filters.EmployeeID = forcedEmployee
	} else if raw := first(query, "employee"); raw != "" {
		id, err := h.refEmployee(ctx, scope.CompanyID, "employee", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		filters.EmployeeID = id
	}

	if raw := strings.ToLower(strings.TrimSpace(first(query, "status"))); raw != "" && raw != "all" {
		if !slices.Contains(contractStatuses, raw) {
			httpx.WriteBadRequest(w, "status must be one of "+strings.Join(contractStatuses, ", ")+" or all")
			return
		}
		filters.Status = sql.NullString{String: raw, Valid: true}
	}

	if raw := strings.ToLower(strings.TrimSpace(first(query, "type"))); raw != "" {
		if !hr.ValidContractType(raw) {
			httpx.WriteBadRequest(w, "type must be one of "+strings.Join(hr.ValidContractTypes, ", "))
			return
		}
		filters.ContractType = sql.NullString{String: raw, Valid: true}
	}

	if raw := first(query, "department"); raw != "" {
		id, err := h.refDepartment(ctx, scope.CompanyID, "department", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		filters.DepartmentID = id
	}

	total, err := h.q.CountContracts(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list contracts: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListContracts(ctx, db.ListContractsParams{
		CompanyID:    filters.CompanyID,
		EmployeeID:   filters.EmployeeID,
		Status:       filters.Status,
		ContractType: filters.ContractType,
		DepartmentID: filters.DepartmentID,
		Limit:        int32(page.Limit),
		Offset:       int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list contracts: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]ContractListView, 0, len(rows))
	for _, row := range rows {
		views = append(views, ContractListView{
			PublicID:            publicID(row.PublicID),
			ContractNumber:      row.ContractNumber,
			ContractType:        row.ContractType,
			Status:              row.Status,
			EmployeeID:          publicID(row.EmployeePublicID),
			EmployeeNumber:      row.EmployeeNumber,
			EmployeeName:        row.EmployeeName,
			DepartmentID:        nullPublicID(row.DepartmentPublicID),
			DepartmentName:      nullStr(row.DepartmentName),
			PositionID:          nullPublicID(row.PositionPublicID),
			PositionTitle:       nullStr(row.PositionTitle),
			StartDate:           dateOnly(row.StartDate),
			EndDate:             nullDateOnly(row.EndDate),
			ProbationEndDate:    nullDateOnly(row.ProbationEndDate),
			WorkWeekDays:        int32(row.WorkWeekDays),
			StandardWeeklyHours: row.StandardWeeklyHours,
			StandardDailyHours:  row.StandardDailyHours,
			NoticePeriodValue:   nullInt32(row.NoticePeriodValue),
			NoticePeriodUnit:    nullStr(row.NoticePeriodUnit),
			TerminationDate:     nullDateOnly(row.TerminationDate),
			TerminationReason:   nullStr(row.TerminationReason),
			DocumentID:          nullPublicID(row.DocumentID),
			CreatedAt:           timeRFC3339(row.CreatedAt),
			UpdatedAt:           timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"contracts": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// ListContracts GET /v1/hr/contracts?employee=&status=&type=&department=&limit=&offset=
func (h *HRHandler) ListContracts(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	h.listContracts(w, r, scope, sql.NullInt64{})
}

// ListEmployeeContracts GET /v1/hr/employees/{public_id}/contracts
//
// The same list, addressed from the person. The employee in the path is the filter and
// a second ?employee= is not read, so a screen cannot be shown one employee's contracts
// under another employee's heading.
func (h *HRHandler) ListEmployeeContracts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	employee, ok := h.loadEmployee(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	h.listContracts(w, r, scope, sql.NullInt64{Int64: int64(employee.ID), Valid: true})
}

// GetContract GET /v1/hr/contracts/{public_id}
func (h *HRHandler) GetContract(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadContract(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, contractDetailView(row))
}

// CreateContractRequest is a new contract. The employee is in the path and the number
// is issued by the server, so neither is a field.
type CreateContractRequest struct {
	ContractType         string       `json:"contract_type"`
	PositionID           string       `json:"position_id,omitempty"`
	DepartmentID         string       `json:"department_id,omitempty"`
	StartDate            string       `json:"start_date"`
	EndDate              string       `json:"end_date,omitempty"`
	ProbationEndDate     string       `json:"probation_end_date,omitempty"`
	WorkWeekDays         *int32       `json:"work_week_days,omitempty"`
	StandardWeeklyHours  decimalInput `json:"standard_weekly_hours,omitempty"`
	StandardDailyHours   decimalInput `json:"standard_daily_hours,omitempty"`
	NoticePeriodValue    int32Input   `json:"notice_period_value,omitempty"`
	NoticePeriodUnit     string       `json:"notice_period_unit,omitempty"`
	DocumentID           string       `json:"document_id,omitempty"`
	SupersedesContractID string       `json:"supersedes_contract_id,omitempty"`
}

// CreateEmployeeContract POST /v1/hr/employees/{public_id}/contracts
//
// Always a draft. Activation is a separate call with its own checks, because the thing
// that makes a contract live - "this person is employed on these terms from today" - is
// the moment a company signs, and it should not be a side effect of typing in a form.
func (h *HRHandler) CreateEmployeeContract(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	employee, ok := h.loadEmployee(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	if employee.Status == "terminated" {
		httpx.WriteError(w, http.StatusConflict,
			"cannot raise a contract for a terminated employee; reactivate them first")
		return
	}

	settings, ok := h.settings(ctx, w, scope.CompanyID)
	if !ok {
		return
	}

	var req CreateContractRequest
	if !decodeBody(w, r, &req) {
		return
	}

	contractType, ok := contractTypeField(w, req.ContractType)
	if !ok {
		return
	}
	startDate, err := requiredDate("start_date", req.StartDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	endDate, err := optionalDate("end_date", req.EndDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	probationEnd, err := optionalDate("probation_end_date", req.ProbationEndDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if !checkContractDates(w, contractType, startDate, endDate, probationEnd) {
		return
	}
	weekDays, ok := workWeekDaysField(w, req.WorkWeekDays)
	if !ok {
		return
	}
	weeklyHours, ok := hoursField(w, "standard_weekly_hours", req.StandardWeeklyHours, defaultWeeklyHours, weeklyHoursMax)
	if !ok {
		return
	}
	dailyHours, ok := hoursField(w, "standard_daily_hours", req.StandardDailyHours, defaultDailyHours, dailyHoursMax)
	if !ok {
		return
	}
	noticeValue, noticeUnit, ok := noticePeriodField(w, req.NoticePeriodValue, req.NoticePeriodUnit)
	if !ok {
		return
	}

	department, err := h.refDepartment(ctx, scope.CompanyID, "department_id", req.DepartmentID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}
	position, err := h.refPosition(ctx, scope.CompanyID, "position_id", req.PositionID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}
	document, err := h.refHRDocument(ctx, scope.CompanyID, "document_id", req.DocumentID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}
	supersedes, err := h.refContract(ctx, scope.CompanyID, "supersedes_contract_id", req.SupersedesContractID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}

	publicIDBytes, idString := db.NewPublicID()

	params := db.InsertContractParams{
		PublicID:             publicIDBytes,
		CompanyID:            scope.CompanyID,
		EmployeeID:           employee.ID,
		ContractType:         contractType,
		PositionID:           position,
		DepartmentID:         department,
		StartDate:            startDate,
		EndDate:              endDate,
		ProbationEndDate:     probationEnd,
		WorkWeekDays:         weekDays,
		StandardWeeklyHours:  weeklyHours,
		StandardDailyHours:   dailyHours,
		NoticePeriodValue:    noticeValue,
		NoticePeriodUnit:     noticeUnit,
		Status:               "draft",
		DocumentID:           document,
		SupersedesContractID: supersedes,
		CreatedByUserID:      sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
	}

	contractNumber, ok := h.createContract(ctx, w, scope, params, settings.ContractNumberFormat)
	if !ok {
		return
	}

	row, err := h.q.GetContract(ctx, db.GetContractParams{
		CompanyID: scope.CompanyID, PublicID: publicIDBytes})
	if err != nil {
		slog.ErrorContext(ctx, "create contract: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionContractCreate, EntityContract, idString, map[string]interface{}{
		"contract_number": contractNumber,
		"employee_id":     publicID(employee.PublicID),
		"employee_number": employee.EmployeeNumber,
		"contract_type":   contractType,
		"start_date":      dateOnly(startDate),
		"end_date":        nullDateOnly(endDate),
	})

	httpx.WriteSuccess(w, http.StatusCreated, contractDetailView(row))
}

// createContract issues the number and writes the row in one transaction, so the
// counter and the record cannot disagree (doc 5.3). It reports the number it issued and
// false once it has written the response itself.
func (h *HRHandler) createContract(ctx context.Context, w http.ResponseWriter, scope Scope,
	params db.InsertContractParams, format string) (string, bool) {

	var issued string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// The superseded contract has to be this employee's own and has to be in this
		// company, which the foreign key proves only as far as the company. A renewal
		// chain that jumps between two people would read as a rehire that never was.
		if params.SupersedesContractID.Valid {
			previous, err := q.GetContractByID(ctx, db.GetContractByIDParams{
				CompanyID: scope.CompanyID, ID: uint64(params.SupersedesContractID.Int64)})
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteBadRequest(w, "supersedes_contract_id does not belong to this company")
				return errWriteResponded
			} else if err != nil {
				return err
			}
			if previous.EmployeeID != params.EmployeeID {
				httpx.WriteBadRequest(w, "supersedes_contract_id must name a contract of this employee")
				return errWriteResponded
			}
		}

		number, err := h.nextHRNumber(ctx, q, scope.CompanyID, SeriesContract, format)
		if err != nil {
			return err
		}
		params.ContractNumber = number
		issued = number

		if _, err := q.InsertContract(ctx, params); err != nil {
			return err
		}
		return nil
	})
	switch {
	case errors.Is(err, errWriteResponded):
		return "", false
	case err != nil:
		slog.ErrorContext(ctx, "create contract: write failed", "error", err)
		httpx.WriteInternalError(w)
		return "", false
	}
	return issued, true
}

// UpdateContractRequest edits a draft. Position, department, dates and hours only:
// status, employee, number and the termination pair are not reachable from a PATCH,
// because each has its own endpoint that audits the transition.
type UpdateContractRequest struct {
	ContractType        *string       `json:"contract_type,omitempty"`
	PositionID          *string       `json:"position_id,omitempty"`
	DepartmentID        *string       `json:"department_id,omitempty"`
	StartDate           *string       `json:"start_date,omitempty"`
	EndDate             *string       `json:"end_date,omitempty"`
	ProbationEndDate    *string       `json:"probation_end_date,omitempty"`
	WorkWeekDays        *int32        `json:"work_week_days,omitempty"`
	StandardWeeklyHours *decimalInput `json:"standard_weekly_hours,omitempty"`
	StandardDailyHours  *decimalInput `json:"standard_daily_hours,omitempty"`
	NoticePeriodValue   int32Input    `json:"notice_period_value,omitempty"`
	NoticePeriodUnit    *string       `json:"notice_period_unit,omitempty"`
	DocumentID          *string       `json:"document_id,omitempty"`
}

// UpdateContract PATCH /v1/hr/contracts/{public_id}
func (h *HRHandler) UpdateContract(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	current, ok := h.loadContract(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	if current.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict,
			"a contract that is "+current.Status+" cannot be edited; raise a new contract to supersede it")
		return
	}

	var req UpdateContractRequest
	if !decodeBody(w, r, &req) {
		return
	}

	contractType := current.ContractType
	if req.ContractType != nil {
		value, ok := contractTypeField(w, *req.ContractType)
		if !ok {
			return
		}
		contractType = value
	}

	startDate := current.StartDate
	if req.StartDate != nil {
		value, err := requiredDate("start_date", *req.StartDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		startDate = value
	}

	endDate := current.EndDate
	if req.EndDate != nil {
		value, err := optionalDate("end_date", *req.EndDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		endDate = value
	}

	probationEnd := current.ProbationEndDate
	if req.ProbationEndDate != nil {
		value, err := optionalDate("probation_end_date", *req.ProbationEndDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		probationEnd = value
	}

	// The dates are checked against the merged row rather than against the fields that
	// arrived, because a PATCH that moves only the start date can still break the
	// relationship with an end date that was set weeks ago.
	if !checkContractDates(w, contractType, startDate, endDate, probationEnd) {
		return
	}

	weekDays := uint8(current.WorkWeekDays)
	if req.WorkWeekDays != nil {
		value, ok := workWeekDaysField(w, req.WorkWeekDays)
		if !ok {
			return
		}
		weekDays = value
	}

	weeklyHours := current.StandardWeeklyHours
	if req.StandardWeeklyHours != nil {
		value, ok := hoursField(w, "standard_weekly_hours", *req.StandardWeeklyHours, defaultWeeklyHours, weeklyHoursMax)
		if !ok {
			return
		}
		weeklyHours = value
	}

	dailyHours := current.StandardDailyHours
	if req.StandardDailyHours != nil {
		value, ok := hoursField(w, "standard_daily_hours", *req.StandardDailyHours, defaultDailyHours, dailyHoursMax)
		if !ok {
			return
		}
		dailyHours = value
	}

	// The pair is merged before it is checked, so changing one half of a notice period
	// that already has both does not force the other half to be resent.
	noticeValue := current.NoticePeriodValue
	if req.NoticePeriodValue.present {
		if !noticeRangeOK(w, req.NoticePeriodValue) {
			return
		}
		noticeValue = req.NoticePeriodValue.Null()
	}
	noticeUnit := current.NoticePeriodUnit
	if req.NoticePeriodUnit != nil {
		value, ok := noticePeriodUnitField(w, *req.NoticePeriodUnit)
		if !ok {
			return
		}
		noticeUnit = value
	}
	if !checkNoticePair(w, noticeValue, noticeUnit) {
		return
	}

	department := current.DepartmentID
	if req.DepartmentID != nil {
		value, err := h.refDepartment(ctx, scope.CompanyID, "department_id", *req.DepartmentID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		department = value
	}
	position := current.PositionID
	if req.PositionID != nil {
		value, err := h.refPosition(ctx, scope.CompanyID, "position_id", *req.PositionID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		position = value
	}
	document := current.DocumentID
	if req.DocumentID != nil {
		value, err := h.refHRDocument(ctx, scope.CompanyID, "document_id", *req.DocumentID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		document = value
	}

	if err := h.q.UpdateContract(ctx, db.UpdateContractParams{
		ContractType:        contractType,
		PositionID:          position,
		DepartmentID:        department,
		StartDate:           startDate,
		EndDate:             endDate,
		ProbationEndDate:    probationEnd,
		WorkWeekDays:        weekDays,
		StandardWeeklyHours: weeklyHours,
		StandardDailyHours:  dailyHours,
		NoticePeriodValue:   noticeValue,
		NoticePeriodUnit:    noticeUnit,
		DocumentID:          document,
		CompanyID:           scope.CompanyID,
		ID:                  current.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update contract: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionContractUpdate, EntityContract, publicID(current.PublicID),
		contractChanges(req))

	row, err := h.q.GetContract(ctx, db.GetContractParams{
		CompanyID: scope.CompanyID, PublicID: current.PublicID})
	if err != nil {
		slog.ErrorContext(ctx, "update contract: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, contractDetailView(row))
}

// ActivateContract POST /v1/hr/contracts/{public_id}/activate
//
// The one endpoint that can put a person on the payroll, which is why it checks three
// things the draft did not need: the employee is still employed, the contract has not
// already run out, and nothing else is live for that person (doc 5.4 - one active
// contract per employee, enforced here rather than in a CHECK that cannot see other
// rows). All of it runs in one transaction so two activations pressed twice cannot both
// see an empty field.
func (h *HRHandler) ActivateContract(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	current, ok := h.loadContract(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	if current.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict,
			"only a draft contract can be activated, and this one is "+current.Status)
		return
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		employee, err := q.GetEmployeeByID(ctx, db.GetEmployeeByIDParams{
			CompanyID: scope.CompanyID, ID: current.EmployeeID})
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "employee")
			return errWriteResponded
		} else if err != nil {
			return err
		}
		if employee.Status == "terminated" {
			httpx.WriteError(w, http.StatusConflict,
				"cannot activate a contract for a terminated employee")
			return errWriteResponded
		}

		if current.EndDate.Valid && current.EndDate.Time.Before(tenantToday()) {
			httpx.WriteError(w, http.StatusConflict,
				"this contract ran to its end date on "+dateOnly(current.EndDate.Time)+
					"; raise a renewal instead of activating it")
			return errWriteResponded
		}

		live, err := q.CountActiveEmployeeContracts(ctx, db.CountActiveEmployeeContractsParams{
			CompanyID: scope.CompanyID, EmployeeID: current.EmployeeID})
		if err != nil {
			return err
		}
		if live > 0 {
			httpx.WriteError(w, http.StatusConflict,
				"this employee already has an active contract; end it before activating another")
			return errWriteResponded
		}

		return q.ActivateContract(ctx, db.ActivateContractParams{
			CompanyID: scope.CompanyID, ID: current.ID})
	})
	switch {
	case errors.Is(err, errWriteResponded):
		return
	case err != nil:
		slog.ErrorContext(ctx, "activate contract: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionContractActivate, EntityContract, publicID(current.PublicID), map[string]interface{}{
		"contract_number": current.ContractNumber,
		"employee_number": current.EmployeeNumber,
		"start_date":      dateOnly(current.StartDate),
	})

	row, err := h.q.GetContract(ctx, db.GetContractParams{
		CompanyID: scope.CompanyID, PublicID: current.PublicID})
	if err != nil {
		slog.ErrorContext(ctx, "activate contract: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, contractDetailView(row))
}

// EndContractRequest closes a contract.
type EndContractRequest struct {
	EndDate string `json:"end_date,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// EndContract POST /v1/hr/contracts/{public_id}/end
//
// The renewal path: a fixed-term contract reaching its date, or an employer choosing to
// stop one early. Status is 'ended' here and 'terminated' is written when the person
// leaves, so a contract can be finished without anybody having left the company - the
// difference matters on the contracts-expiring report.
func (h *HRHandler) EndContract(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	current, ok := h.loadContract(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	if current.Status != "draft" && current.Status != "active" {
		httpx.WriteError(w, http.StatusConflict, "this contract is already "+current.Status)
		return
	}

	var req EndContractRequest
	if !decodeBody(w, r, &req) {
		return
	}

	endDate := sql.NullTime{Time: tenantToday(), Valid: true}
	if strings.TrimSpace(req.EndDate) != "" {
		value, err := requiredDate("end_date", req.EndDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		endDate = sql.NullTime{Time: value, Valid: true}
	}
	if endDate.Time.Before(current.StartDate) {
		httpx.WriteBadRequest(w, "end_date cannot be before the contract start date of "+
			dateOnly(current.StartDate))
		return
	}
	reason, ok := optionalText(w, "reason", req.Reason, contractReasonMaxLen)
	if !ok {
		return
	}

	if err := h.q.EndContract(ctx, db.EndContractParams{
		TerminationDate:   endDate,
		TerminationReason: reason,
		CompanyID:         scope.CompanyID,
		ID:                current.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "end contract: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionContractEnd, EntityContract, publicID(current.PublicID), map[string]interface{}{
		"contract_number": current.ContractNumber,
		"employee_number": current.EmployeeNumber,
		"previous_status": current.Status,
		"end_date":        dateOnly(endDate.Time),
		"reason":          auditValue(reason),
	})

	row, err := h.q.GetContract(ctx, db.GetContractParams{
		CompanyID: scope.CompanyID, PublicID: current.PublicID})
	if err != nil {
		slog.ErrorContext(ctx, "end contract: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, contractDetailView(row))
}

// DeleteContract DELETE /v1/hr/contracts/{public_id}
//
// Drafts only, and the statement itself carries the status guard so a delete racing an
// activation loses rather than destroying an issued record. Everything past draft is
// kept: an ended contract is the evidence of what a person was employed on (doc 12).
func (h *HRHandler) DeleteContract(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	current, ok := h.loadContract(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	if current.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict,
			"only a draft contract can be deleted, and this one is "+current.Status)
		return
	}

	if err := h.q.DeleteDraftContract(ctx, db.DeleteDraftContractParams{
		CompanyID: scope.CompanyID, ID: current.ID}); err != nil {
		slog.ErrorContext(ctx, "delete contract: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionContractDelete, EntityContract, publicID(current.PublicID), map[string]interface{}{
		"contract_number": current.ContractNumber,
		"employee_number": current.EmployeeNumber,
	})

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"deleted": true})
}

// contractDetailView renders one contract in full.
func contractDetailView(row db.GetContractRow) ContractView {
	return ContractView{
		ContractListView: ContractListView{
			PublicID:            publicID(row.PublicID),
			ContractNumber:      row.ContractNumber,
			ContractType:        row.ContractType,
			Status:              row.Status,
			EmployeeID:          publicID(row.EmployeePublicID),
			EmployeeNumber:      row.EmployeeNumber,
			EmployeeName:        strings.TrimSpace(row.FirstName + " " + row.LastName),
			DepartmentID:        nullPublicID(row.DepartmentPublicID),
			DepartmentName:      nullStr(row.DepartmentName),
			PositionID:          nullPublicID(row.PositionPublicID),
			PositionTitle:       nullStr(row.PositionTitle),
			StartDate:           dateOnly(row.StartDate),
			EndDate:             nullDateOnly(row.EndDate),
			ProbationEndDate:    nullDateOnly(row.ProbationEndDate),
			WorkWeekDays:        int32(row.WorkWeekDays),
			StandardWeeklyHours: row.StandardWeeklyHours,
			StandardDailyHours:  row.StandardDailyHours,
			NoticePeriodValue:   nullInt32(row.NoticePeriodValue),
			NoticePeriodUnit:    nullStr(row.NoticePeriodUnit),
			TerminationDate:     nullDateOnly(row.TerminationDate),
			TerminationReason:   nullStr(row.TerminationReason),
			DocumentID:          nullPublicID(row.DocumentID),
			CreatedAt:           timeRFC3339(row.CreatedAt),
			UpdatedAt:           timeRFC3339(row.UpdatedAt),
		},
		FirstName:            row.FirstName,
		LastName:             row.LastName,
		SupersedesContractID: nullPublicID(row.SupersedesPublicID),
		SupersedesNumber:     nullStr(row.SupersedesNumber),
	}
}

// contractTypeField validates against chk_contract_type, whose six values are the same
// list internal/hr publishes.
func contractTypeField(w http.ResponseWriter, value string) (string, bool) {
	contractType := strings.ToLower(strings.TrimSpace(value))
	if !hr.ValidContractType(contractType) {
		httpx.WriteBadRequest(w, "contract_type must be one of "+strings.Join(hr.ValidContractTypes, ", "))
		return "", false
	}
	return contractType, true
}

// checkContractDates enforces the three date rules the table and doc 5.4 together
// state: end and probation cannot precede the start, a permanent contract has no end
// date, and a fixed-term one must have one.
func checkContractDates(w http.ResponseWriter, contractType string,
	startDate time.Time, endDate, probationEnd sql.NullTime) bool {

	if endDate.Valid && endDate.Time.Before(startDate) {
		httpx.WriteBadRequest(w, "end_date cannot be before the start date of "+dateOnly(startDate))
		return false
	}
	if probationEnd.Valid && probationEnd.Time.Before(startDate) {
		httpx.WriteBadRequest(w, "probation_end_date cannot be before the start date of "+dateOnly(startDate))
		return false
	}
	if contractType == "permanent" && endDate.Valid {
		httpx.WriteBadRequest(w, "a permanent contract cannot carry an end_date")
		return false
	}
	if contractType == "fixed_term" && !endDate.Valid {
		httpx.WriteBadRequest(w, "a fixed_term contract must carry an end_date")
		return false
	}
	return true
}

// workWeekDaysField reads the working week. Absent means the column default of six
// days, which is also what decides a 15-day versus 18-day leave entitlement (doc 5.4),
// so it is worth a form showing rather than a caller guessing.
func workWeekDaysField(w http.ResponseWriter, value *int32) (uint8, bool) {
	days := int32(workWeekDaysDefault)
	if value != nil {
		days = *value
	}
	if days != 5 && days != 6 && days != 7 {
		httpx.WriteBadRequest(w, "work_week_days must be 5, 6 or 7")
		return 0, false
	}
	return uint8(days), true
}

// hoursField reads one of the two DECIMAL(5,2) hour columns. The bound is the sane one
// rather than the column's: 168 hours is a week and 24 is a day, and a form that sends
// 1680 as weekly hours is a mistake worth naming before it becomes an overtime
// calculation.
func hoursField(w http.ResponseWriter, field string, value decimalInput, def, max string) (string, bool) {
	if !value.present || value.value == "" {
		return def, true
	}
	if err := checkDecimal(field, value); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return "", false
	}
	if err := checkDecimalRange(field, value.value, hoursMin, max); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return "", false
	}
	return value.value, true
}

// noticePeriodField reads the notice pair on a create. Value and unit are nullable in
// the table but meaningless apart from each other - "30" with no unit and "months" with
// no number are both answers nobody can act on - so they are required together.
func noticePeriodField(w http.ResponseWriter, value int32Input, unit string) (sql.NullInt32, sql.NullString, bool) {
	parsedUnit, ok := noticePeriodUnitField(w, unit)
	if !ok {
		return sql.NullInt32{}, sql.NullString{}, false
	}
	if !noticeRangeOK(w, value) {
		return sql.NullInt32{}, sql.NullString{}, false
	}
	noticeValue := value.Null()
	if !checkNoticePair(w, noticeValue, parsedUnit) {
		return sql.NullInt32{}, sql.NullString{}, false
	}
	return noticeValue, parsedUnit, true
}

// noticeRangeOK bounds a notice period that was actually sent. An explicit null clears
// the pair and is not a number to be checked.
func noticeRangeOK(w http.ResponseWriter, value int32Input) bool {
	if !value.present || value.null {
		return true
	}
	if value.value < 1 || value.value > noticePeriodMaxValue {
		httpx.WriteBadRequest(w, "notice_period_value must be between 1 and "+
			strconv.Itoa(noticePeriodMaxValue))
		return false
	}
	return true
}

// checkNoticePair is the one-active-shape rule for the two columns.
func checkNoticePair(w http.ResponseWriter, value sql.NullInt32, unit sql.NullString) bool {
	if value.Valid == unit.Valid {
		return true
	}
	httpx.WriteBadRequest(w, "notice_period_value and notice_period_unit must be sent together")
	return false
}

func noticePeriodUnitField(w http.ResponseWriter, value string) (sql.NullString, bool) {
	unit := strings.ToLower(strings.TrimSpace(value))
	if unit == "" {
		return sql.NullString{}, true
	}
	if !slices.Contains(noticePeriodUnits, unit) {
		httpx.WriteBadRequest(w, "notice_period_unit must be one of "+strings.Join(noticePeriodUnits, ", "))
		return sql.NullString{}, false
	}
	return sql.NullString{String: unit, Valid: true}, true
}

// refHRDocument resolves a Phase 2 document attached to an HR record - the signed
// contract, a certificate - by its public_id, inside this company only.
func (h *HRHandler) refHRDocument(ctx context.Context, companyID uint64, field, raw string) (sql.NullString, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sql.NullString{}, nil
	}

	id, err := db.UUIDBytes(raw)
	if err != nil {
		return sql.NullString{}, fmt.Errorf("%w: %s must be a valid identifier", errRef, field)
	}
	doc, err := h.q.GetHRDocumentRef(ctx, db.GetHRDocumentRefParams{CompanyID: companyID, PublicID: id})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sql.NullString{}, fmt.Errorf("%w: %s does not belong to this company", errRef, field)
		}
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(doc.PublicID), Valid: true}, nil
}

// contractChanges names the fields a PATCH touched, the same way the employee PATCH
// does: an audit row that says which box moved is readable years later, and one that
// repeats the whole record is not.
func contractChanges(req UpdateContractRequest) map[string]interface{} {
	fields := make([]string, 0, 12)
	add := func(name string, sent bool) {
		if sent {
			fields = append(fields, name)
		}
	}
	add("contract_type", req.ContractType != nil)
	add("position_id", req.PositionID != nil)
	add("department_id", req.DepartmentID != nil)
	add("start_date", req.StartDate != nil)
	add("end_date", req.EndDate != nil)
	add("probation_end_date", req.ProbationEndDate != nil)
	add("work_week_days", req.WorkWeekDays != nil)
	add("standard_weekly_hours", req.StandardWeeklyHours != nil)
	add("standard_daily_hours", req.StandardDailyHours != nil)
	add("notice_period_value", req.NoticePeriodValue.present)
	add("notice_period_unit", req.NoticePeriodUnit != nil)
	add("document_id", req.DocumentID != nil)
	return map[string]interface{}{"changed_fields": fields}
}
