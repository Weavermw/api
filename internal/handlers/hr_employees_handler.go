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

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hr"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Employee records (doc 5.3, 11, 12, 16 rule 12).
//
// Three things about this file are deliberate rather than incidental.
//
// Nothing here deletes. An employee is hired, amended and terminated; the row stays
// for the three years section 12 requires because a payslip has to keep resolving to
// the person it was calculated for. There is no DELETE statement in db/queries/
// hr_employees.sql for that reason.
//
// The national ID only exists in two forms on the way out. Every response carries
// national_id_last4, which is enough to tell two records apart on a payment list, and
// the full number is read by one call - GetEmployeeSensitive - which the handler makes
// only when the caller holds hr.employees.view_sensitive and which writes an audit
// row when it does. The stored ciphertext never appears in a response at all.
//
// Pay fields are not here. Not in the directory, not in the profile: section 12 says a
// directory must never carry them, and the profile is what the directory opens. Pay
// belongs to the pay-setup and payroll endpoints, which guard hr.pay.view.

// The column lengths the employees table declares, so a too-long value is a sentence
// and not MySQL's "Data too long for column 'phone'".
const (
	nameMaxLen       = 100
	phoneMaxLen      = 30
	emailMaxLen      = 255
	identityMaxLen   = 50
	tpinMaxLen       = 30
	addressMaxLen    = 255
	localityMaxLen   = 80
	reasonMaxLen     = 255
	employeeNotesLen = 5000
)

// employeeEmailPattern is a deliberately modest email check: an address is stored for
// payslip delivery and self-service invites, and the only thing worth refusing on sight
// is a value with no @ at all.
var employeeEmailPattern = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]+$`)

// EmployeeListView is one row of the directory. It carries the last four of a national
// ID and nothing more of the identity, and no pay field (doc 12).
type EmployeeListView struct {
	PublicID        string `json:"public_id"`
	EmployeeNumber  string `json:"employee_number"`
	Name            string `json:"name"`
	FirstName       string `json:"first_name"`
	MiddleName      any    `json:"middle_name"`
	LastName        string `json:"last_name"`
	PreferredName   any    `json:"preferred_name"`
	Gender          any    `json:"gender"`
	Phone           any    `json:"phone"`
	Email           any    `json:"email"`
	WorkerType      string `json:"worker_type"`
	Status          string `json:"status"`
	HireDate        string `json:"hire_date"`
	TerminationDate any    `json:"termination_date"`
	NationalIDLast4 any    `json:"national_id_last4"`
	DepartmentID    any    `json:"department_id"`
	DepartmentCode  any    `json:"department_code"`
	DepartmentName  any    `json:"department_name"`
	PositionID      any    `json:"position_id"`
	PositionCode    any    `json:"position_code"`
	PositionTitle   any    `json:"position_title"`
	ManagerID       any    `json:"line_manager_id"`
	ManagerName     string `json:"line_manager_name"`
}

// EmployeeView is the profile. It is the directory row plus the personal and
// employment detail, and national_id, which is only ever filled for a caller with
// hr.employees.view_sensitive.
type EmployeeView struct {
	EmployeeListView

	DateOfBirth       any    `json:"date_of_birth"`
	MaritalStatus     any    `json:"marital_status"`
	Nationality       any    `json:"nationality"`
	PassportNumber    any    `json:"passport_number"`
	Tpin              any    `json:"tpin"`
	AltPhone          any    `json:"alt_phone"`
	AddressLine       any    `json:"address_line"`
	City              any    `json:"city"`
	District          any    `json:"district"`
	Region            any    `json:"region"`
	PhotoFileID       any    `json:"photo_file_id"`
	UserID            any    `json:"user_id"`
	LinkedUserEmail   any    `json:"linked_user_email"`
	TerminationReason any    `json:"termination_reason"`
	Notes             any    `json:"notes"`
	NationalID        any    `json:"national_id"`
	PaymentMethod     any    `json:"payment_method"`
	MobileOperator    any    `json:"mobile_operator"`
	MobileAccountName any    `json:"mobile_account_name"`
	MobilePhone       any    `json:"mobile_phone"`
	BankName          any    `json:"bank_name"`
	BankAccountName   any    `json:"bank_account_name"`
	BankAccountNumber any    `json:"bank_account_number"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

// ListEmployees GET /v1/hr/employees?status=&worker_type=&department=&position=&manager=&q=&limit=&offset=
func (h *HRHandler) ListEmployees(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	query := r.URL.Query()

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	status := nullIfBlank(strings.ToLower(strings.TrimSpace(first(query, "status"))))
	if status.Valid && !hr.ValidEmployeeStatus(status.String) {
		httpx.WriteBadRequest(w, "status must be one of "+strings.Join(hr.ValidEmployeeStatuses, ", "))
		return
	}

	workerType := nullIfBlank(strings.ToLower(strings.TrimSpace(first(query, "worker_type"))))
	if workerType.Valid && !hr.ValidWorkerType(workerType.String) {
		httpx.WriteBadRequest(w, "worker_type must be one of "+strings.Join(hr.ValidWorkerTypes, ", "))
		return
	}

	filters := db.CountEmployeesParams{
		CompanyID:  scope.CompanyID,
		Status:     status,
		WorkerType: workerType,
		Search:     nilIfEmpty(strings.TrimSpace(first(query, "q"))),
	}
	if raw := first(query, "department"); raw != "" {
		id, err := h.refDepartment(ctx, scope.CompanyID, "department", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		filters.DepartmentID = id
	}
	if raw := first(query, "position"); raw != "" {
		id, err := h.refPosition(ctx, scope.CompanyID, "position", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		filters.PositionID = id
	}
	if raw := first(query, "manager"); raw != "" {
		id, err := h.refEmployee(ctx, scope.CompanyID, "manager", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		filters.LineManagerID = id
	}

	total, err := h.q.CountEmployees(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list employees: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListEmployees(ctx, db.ListEmployeesParams{
		CompanyID:     filters.CompanyID,
		Status:        filters.Status,
		WorkerType:    filters.WorkerType,
		DepartmentID:  filters.DepartmentID,
		PositionID:    filters.PositionID,
		LineManagerID: filters.LineManagerID,
		Search:        filters.Search,
		Limit:         int32(page.Limit),
		Offset:        int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list employees: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]EmployeeListView, 0, len(rows))
	for _, row := range rows {
		views = append(views, EmployeeListView{
			PublicID:        publicID(row.PublicID),
			EmployeeNumber:  row.EmployeeNumber,
			Name:            employeeName(row.FirstName, row.MiddleName, row.LastName),
			FirstName:       row.FirstName,
			MiddleName:      nullStr(row.MiddleName),
			LastName:        row.LastName,
			PreferredName:   nullStr(row.PreferredName),
			Gender:          nullStr(row.Gender),
			Phone:           nullStr(row.Phone),
			Email:           nullStr(row.Email),
			WorkerType:      row.WorkerType,
			Status:          row.Status,
			HireDate:        dateOnly(row.HireDate),
			TerminationDate: nullDateOnly(row.TerminationDate),
			NationalIDLast4: nullStr(row.NationalIDLast4),
			DepartmentID:    nullPublicID(row.DepartmentPublicID),
			DepartmentCode:  nullStr(row.DepartmentCode),
			DepartmentName:  nullStr(row.DepartmentName),
			PositionID:      nullPublicID(row.PositionPublicID),
			PositionCode:    nullStr(row.PositionCode),
			PositionTitle:   nullStr(row.PositionTitle),
			ManagerID:       nullPublicID(row.ManagerPublicID),
			ManagerName:     strings.TrimSpace(row.ManagerName),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"employees": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetEmployee GET /v1/hr/employees/{public_id}
//
// The one endpoint that can return a national ID, and only for a caller who holds the
// sensitive permission. Reading it is audited whether or not the row has one, because
// the request itself is the event section 12 asks to be recorded.
func (h *HRHandler) GetEmployee(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}

	row, err := h.q.GetEmployee(ctx, db.GetEmployeeParams{CompanyID: scope.CompanyID, PublicID: id})
	if !h.found(ctx, w, err, "employee") {
		return
	}

	view := h.employeeView(ctx, r, w, scope, row)
	if view == nil {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// CreateEmployeeRequest is a new employee. The employee number is not a field: it is
// issued from the company's own format, gap-free, in the same transaction as the row.
type CreateEmployeeRequest struct {
	FirstName      string `json:"first_name"`
	MiddleName     string `json:"middle_name,omitempty"`
	LastName       string `json:"last_name"`
	PreferredName  string `json:"preferred_name,omitempty"`
	Gender         string `json:"gender,omitempty"`
	DateOfBirth    string `json:"date_of_birth,omitempty"`
	MaritalStatus  string `json:"marital_status,omitempty"`
	Nationality    string `json:"nationality,omitempty"`
	NationalID     string `json:"national_id,omitempty"`
	PassportNumber string `json:"passport_number,omitempty"`
	Tpin           string `json:"tpin,omitempty"`
	Phone          string `json:"phone,omitempty"`
	AltPhone       string `json:"alt_phone,omitempty"`
	Email          string `json:"email,omitempty"`
	AddressLine    string `json:"address_line,omitempty"`
	City           string `json:"city,omitempty"`
	District       string `json:"district,omitempty"`
	Region         string `json:"region,omitempty"`
	PhotoFileID    string `json:"photo_file_id,omitempty"`
	UserID         string `json:"user_id,omitempty"`
	LineManagerID  string `json:"line_manager_id,omitempty"`
	DepartmentID   string `json:"department_id,omitempty"`
	PositionID     string `json:"position_id,omitempty"`
	WorkerType     string `json:"worker_type"`
	HireDate       string `json:"hire_date"`
	Notes          string `json:"notes,omitempty"`
	PaymentMethod  string `json:"payment_method,omitempty"`
	MobileOperator string `json:"mobile_operator,omitempty"`
	MobileAccountName string `json:"mobile_account_name,omitempty"`
	MobilePhone    string `json:"mobile_phone,omitempty"`
	BankName       string `json:"bank_name,omitempty"`
	BankAccountName string `json:"bank_account_name,omitempty"`
	BankAccountNumber string `json:"bank_account_number,omitempty"`
}

// CreateEmployee POST /v1/hr/employees
func (h *HRHandler) CreateEmployee(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	settings, ok := h.settings(ctx, w, scope.CompanyID)
	if !ok {
		return
	}

	var req CreateEmployeeRequest
	if !decodeBody(w, r, &req) {
		return
	}

	firstName, ok := orgName(w, "first_name", req.FirstName, nameMaxLen)
	if !ok {
		return
	}
	lastName, ok := orgName(w, "last_name", req.LastName, nameMaxLen)
	if !ok {
		return
	}
	middleName, ok := optionalText(w, "middle_name", req.MiddleName, nameMaxLen)
	if !ok {
		return
	}
	preferredName, ok := optionalText(w, "preferred_name", req.PreferredName, nameMaxLen)
	if !ok {
		return
	}
	workerType, ok := employeeWorkerType(w, req.WorkerType)
	if !ok {
		return
	}
	hireDate, err := requiredDate("hire_date", req.HireDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	dateOfBirth, err := optionalDate("date_of_birth", req.DateOfBirth)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	gender := sql.NullString{}
	if value := strings.ToLower(strings.TrimSpace(req.Gender)); value != "" {
		if value != "male" && value != "female" && value != "other" {
			httpx.WriteBadRequest(w, "gender must be male, female or other")
			return
		}
		gender = sql.NullString{String: value, Valid: true}
	}

	email, ok := optionalEmail(w, req.Email)
	if !ok {
		return
	}

	sealed, digest, last4, err := h.sealIdentity(req.NationalID)
	if err != nil {
		slog.ErrorContext(ctx, "create employee: identity could not be sealed", "error", err)
		httpx.WriteInternalError(w)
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
	manager, err := h.refEmployee(ctx, scope.CompanyID, "line_manager_id", req.LineManagerID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}
	userID, err := h.refCompanyUser(ctx, scope.CompanyID, "user_id", req.UserID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}

	photo, err := h.refPhoto(ctx, scope.CompanyID, "photo_file_id", req.PhotoFileID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}

	// The remaining free-text columns are read through optionalText, because an
	// over-long value has to be named as a field rather than arrive as MySQL's
	// "Data too long for column 'city'".
	maritalStatus, ok := optionalText(w, "marital_status", req.MaritalStatus, 20)
	if !ok {
		return
	}
	nationality, ok := optionalText(w, "nationality", req.Nationality, identityMaxLen)
	if !ok {
		return
	}
	passportNumber, ok := optionalText(w, "passport_number", req.PassportNumber, identityMaxLen)
	if !ok {
		return
	}
	tpin, ok := optionalText(w, "tpin", req.Tpin, tpinMaxLen)
	if !ok {
		return
	}
	phone, ok := optionalText(w, "phone", req.Phone, phoneMaxLen)
	if !ok {
		return
	}
	altPhone, ok := optionalText(w, "alt_phone", req.AltPhone, phoneMaxLen)
	if !ok {
		return
	}
	addressLine, ok := optionalText(w, "address_line", req.AddressLine, addressMaxLen)
	if !ok {
		return
	}
	city, ok := optionalText(w, "city", req.City, localityMaxLen)
	if !ok {
		return
	}
	district, ok := optionalText(w, "district", req.District, localityMaxLen)
	if !ok {
		return
	}
	region, ok := optionalText(w, "region", req.Region, localityMaxLen)
	if !ok {
		return
	}
	notes, ok := optionalText(w, "notes", req.Notes, employeeNotesLen)
	if !ok {
		return
	}

	payment, ok := parseEmployeePayment(w, req.PaymentMethod, req.MobileOperator,
		req.MobileAccountName, req.MobilePhone, req.BankName,
		req.BankAccountName, req.BankAccountNumber)
	if !ok {
		return
	}

	params := db.InsertEmployeeParams{
		CompanyID:       scope.CompanyID,
		FirstName:       firstName,
		MiddleName:      middleName,
		LastName:        lastName,
		PreferredName:   preferredName,
		Gender:          gender,
		DateOfBirth:     dateOfBirth,
		MaritalStatus:   maritalStatus,
		Nationality:     nationality,
		NationalIDEnc:   sealed,
		NationalIDHash:  digest,
		NationalIDLast4: last4,
		PassportNumber:  passportNumber,
		Tpin:            tpin,
		Phone:           phone,
		AltPhone:        altPhone,
		Email:           email,
		AddressLine:     addressLine,
		City:            city,
		District:        district,
		Region:          region,
		PhotoFileID:     photo,
		UserID:          userID,
		LineManagerID:   manager,
		DepartmentID:    department,
		PositionID:      position,
		WorkerType:      workerType,
		Status:          "active",
		HireDate:        hireDate,
		Notes:           notes,
		PaymentMethod:   payment.Method,
		MobileOperator:  payment.MobileOperator,
		MobileAccountName: payment.MobileAccountName,
		MobilePhone:     payment.MobilePhone,
		BankName:        payment.BankName,
		BankAccountName: payment.BankAccountName,
		BankAccountNumber: payment.BankAccountNumber,
		CreatedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
	}

	publicIDBytes, idString := db.NewPublicID()
	params.PublicID = publicIDBytes

	employeeNumber, ok := h.createEmployee(ctx, w, params, settings.EmployeeNumberFormat)
	if !ok {
		// createEmployee has already written the answer: a 409 naming the employee
		// that already holds this national ID, or the reason the insert failed.
		return
	}

	row, err := h.q.GetEmployee(ctx, db.GetEmployeeParams{
		CompanyID: scope.CompanyID, PublicID: publicIDBytes})
	if err != nil {
		slog.ErrorContext(ctx, "create employee: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionEmployeeCreate, EntityEmployee, idString, map[string]interface{}{
		"employee_number": employeeNumber,
		"worker_type":     workerType,
		"hire_date":       dateOnly(hireDate),
		"has_national_id": params.NationalIDHash.Valid,
	})

	view := h.employeeView(ctx, r, w, scope, row)
	if view == nil {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// createEmployee issues the number and writes the row in one transaction, so a burned
// number is impossible and the duplicate checks race nothing (doc 5.3). It reports the
// number it issued, and false once it has written the response itself.
func (h *HRHandler) createEmployee(ctx context.Context, w http.ResponseWriter,
	params db.InsertEmployeeParams, format string) (string, bool) {

	var issued string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if params.NationalIDHash.Valid {
			dupe, err := q.GetEmployeeByNationalIDHash(ctx, db.GetEmployeeByNationalIDHashParams{
				CompanyID:      params.CompanyID,
				NationalIDHash: params.NationalIDHash,
			})
			switch {
			case err == nil:
				// The unique index on (company_id, national_id_hash) is the authority;
				// this is the version of the answer that names the person already on
				// file, which a duplicate-key error cannot do.
				httpx.WriteError(w, http.StatusConflict,
					"that national ID is already on file for "+dupe.FirstName+" "+dupe.LastName+
						" ("+dupe.EmployeeNumber+")")
				return errWriteResponded
			case errors.Is(err, sql.ErrNoRows):
				// Free, which is the answer wanted.
			default:
				return err
			}
		}

		if params.UserID.Valid {
			linked, err := q.CountEmployeesByUser(ctx, db.CountEmployeesByUserParams{
				CompanyID: params.CompanyID, UserID: params.UserID})
			if err != nil {
				return err
			}
			if linked > 0 {
				httpx.WriteError(w, http.StatusConflict,
					"that user is already linked to an employee record")
				return errWriteResponded
			}
		}

		number, err := h.nextHRNumber(ctx, q, params.CompanyID, SeriesEmployee, format)
		if err != nil {
			return err
		}
		params.EmployeeNumber = number
		issued = number

		if _, err := q.InsertEmployee(ctx, params); err != nil {
			return err
		}
		return nil
	})
	switch {
	case errors.Is(err, errWriteResponded):
		return "", false
	case err != nil:
		slog.ErrorContext(ctx, "create employee: write failed", "error", err)
		httpx.WriteInternalError(w)
		return "", false
	}
	return issued, true
}

// errWriteResponded aborts a transaction after the caller has been told why, so the
// rollback cannot overwrite a 409 with a 500.
var errWriteResponded = errors.New("response already written")

// UpdateEmployeeRequest patches an employee.
//
// Employee number, status, hire date and the termination pair are not fields here:
// the number is issued once, and the other three only move through terminate and
// reactivate, which audit the transition. UpdateEmployee deliberately has no column
// for them so a PATCH body cannot reach them.
type UpdateEmployeeRequest struct {
	FirstName      *string `json:"first_name,omitempty"`
	MiddleName     *string `json:"middle_name,omitempty"`
	LastName       *string `json:"last_name,omitempty"`
	PreferredName  *string `json:"preferred_name,omitempty"`
	Gender         *string `json:"gender,omitempty"`
	DateOfBirth    *string `json:"date_of_birth,omitempty"`
	MaritalStatus  *string `json:"marital_status,omitempty"`
	Nationality    *string `json:"nationality,omitempty"`
	NationalID     *string `json:"national_id,omitempty"`
	PassportNumber *string `json:"passport_number,omitempty"`
	Tpin           *string `json:"tpin,omitempty"`
	Phone          *string `json:"phone,omitempty"`
	AltPhone       *string `json:"alt_phone,omitempty"`
	Email          *string `json:"email,omitempty"`
	AddressLine    *string `json:"address_line,omitempty"`
	City           *string `json:"city,omitempty"`
	District       *string `json:"district,omitempty"`
	Region         *string `json:"region,omitempty"`
	PhotoFileID    *string `json:"photo_file_id,omitempty"`
	UserID         *string `json:"user_id,omitempty"`
	LineManagerID  *string `json:"line_manager_id,omitempty"`
	DepartmentID   *string `json:"department_id,omitempty"`
	PositionID     *string `json:"position_id,omitempty"`
	WorkerType     *string `json:"worker_type,omitempty"`
	Notes          *string `json:"notes,omitempty"`
	PaymentMethod  *string `json:"payment_method,omitempty"`
	MobileOperator *string `json:"mobile_operator,omitempty"`
	MobileAccountName *string `json:"mobile_account_name,omitempty"`
	MobilePhone    *string `json:"mobile_phone,omitempty"`
	BankName       *string `json:"bank_name,omitempty"`
	BankAccountName *string `json:"bank_account_name,omitempty"`
	BankAccountNumber *string `json:"bank_account_number,omitempty"`
}

// UpdateEmployee PATCH /v1/hr/employees/{public_id}
func (h *HRHandler) UpdateEmployee(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	current, ok := h.loadEmployee(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	var req UpdateEmployeeRequest
	if !decodeBody(w, r, &req) {
		return
	}

	next := current

	if req.FirstName != nil {
		value, ok := orgName(w, "first_name", *req.FirstName, nameMaxLen)
		if !ok {
			return
		}
		next.FirstName = value
	}
	if req.LastName != nil {
		value, ok := orgName(w, "last_name", *req.LastName, nameMaxLen)
		if !ok {
			return
		}
		next.LastName = value
	}
	if req.MiddleName != nil {
		value, ok := optionalText(w, "middle_name", *req.MiddleName, nameMaxLen)
		if !ok {
			return
		}
		next.MiddleName = value
	}
	if req.PreferredName != nil {
		value, ok := optionalText(w, "preferred_name", *req.PreferredName, nameMaxLen)
		if !ok {
			return
		}
		next.PreferredName = value
	}
	if req.Gender != nil {
		value := strings.ToLower(strings.TrimSpace(*req.Gender))
		if value == "" {
			next.Gender = sql.NullString{}
		} else {
			if value != "male" && value != "female" && value != "other" {
				httpx.WriteBadRequest(w, "gender must be male, female or other")
				return
			}
			next.Gender = sql.NullString{String: value, Valid: true}
		}
	}
	if req.DateOfBirth != nil {
		value, err := optionalDate("date_of_birth", *req.DateOfBirth)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		next.DateOfBirth = value
	}
	if req.MaritalStatus != nil {
		value, ok := optionalText(w, "marital_status", *req.MaritalStatus, 20)
		if !ok {
			return
		}
		next.MaritalStatus = value
	}
	if req.Nationality != nil {
		value, ok := optionalText(w, "nationality", *req.Nationality, 50)
		if !ok {
			return
		}
		next.Nationality = value
	}
	if req.PassportNumber != nil {
		value, ok := optionalText(w, "passport_number", *req.PassportNumber, identityMaxLen)
		if !ok {
			return
		}
		next.PassportNumber = value
	}
	if req.Tpin != nil {
		value, ok := optionalText(w, "tpin", *req.Tpin, tpinMaxLen)
		if !ok {
			return
		}
		next.Tpin = value
	}
	if req.Phone != nil {
		value, ok := optionalText(w, "phone", *req.Phone, phoneMaxLen)
		if !ok {
			return
		}
		next.Phone = value
	}
	if req.AltPhone != nil {
		value, ok := optionalText(w, "alt_phone", *req.AltPhone, phoneMaxLen)
		if !ok {
			return
		}
		next.AltPhone = value
	}
	if req.Email != nil {
		value, ok := optionalEmail(w, *req.Email)
		if !ok {
			return
		}
		next.Email = value
	}
	if req.AddressLine != nil {
		value, ok := optionalText(w, "address_line", *req.AddressLine, addressMaxLen)
		if !ok {
			return
		}
		next.AddressLine = value
	}
	if req.City != nil {
		value, ok := optionalText(w, "city", *req.City, localityMaxLen)
		if !ok {
			return
		}
		next.City = value
	}
	if req.District != nil {
		value, ok := optionalText(w, "district", *req.District, localityMaxLen)
		if !ok {
			return
		}
		next.District = value
	}
	if req.Region != nil {
		value, ok := optionalText(w, "region", *req.Region, localityMaxLen)
		if !ok {
			return
		}
		next.Region = value
	}
	if req.Notes != nil {
		value, ok := optionalText(w, "notes", *req.Notes, employeeNotesLen)
		if !ok {
			return
		}
		next.Notes = value
	}
	if req.WorkerType != nil {
		value, ok := employeeWorkerType(w, *req.WorkerType)
		if !ok {
			return
		}
		next.WorkerType = value
	}

	// Payment fields merge like every other column, then the combination is
	// validated once against the resulting record - a PATCH that switches the
	// method without the matching details is refused here, not at payroll.
	if req.PaymentMethod != nil {
		value, ok := optionalText(w, "payment_method", *req.PaymentMethod, 20)
		if !ok {
			return
		}
		value.String = strings.ToLower(value.String)
		next.PaymentMethod = value
	}
	if req.MobileOperator != nil {
		value, ok := optionalText(w, "mobile_operator", *req.MobileOperator, 20)
		if !ok {
			return
		}
		value.String = strings.ToLower(value.String)
		next.MobileOperator = value
	}
	if req.MobileAccountName != nil {
		value, ok := optionalText(w, "mobile_account_name", *req.MobileAccountName, 150)
		if !ok {
			return
		}
		next.MobileAccountName = value
	}
	if req.MobilePhone != nil {
		value, ok := optionalText(w, "mobile_phone", *req.MobilePhone, phoneMaxLen)
		if !ok {
			return
		}
		next.MobilePhone = value
	}
	if req.BankName != nil {
		value, ok := optionalText(w, "bank_name", *req.BankName, 100)
		if !ok {
			return
		}
		next.BankName = value
	}
	if req.BankAccountName != nil {
		value, ok := optionalText(w, "bank_account_name", *req.BankAccountName, 150)
		if !ok {
			return
		}
		next.BankAccountName = value
	}
	if req.BankAccountNumber != nil {
		value, ok := optionalText(w, "bank_account_number", *req.BankAccountNumber, 50)
		if !ok {
			return
		}
		next.BankAccountNumber = value
	}
	if !validateEmployeePayment(w, employeePaymentCols{
		Method: next.PaymentMethod, MobileOperator: next.MobileOperator,
		MobileAccountName: next.MobileAccountName, MobilePhone: next.MobilePhone,
		BankName: next.BankName, BankAccountName: next.BankAccountName,
		BankAccountNumber: next.BankAccountNumber,
	}) {
		return
	}

	if req.NationalID != nil {
		sealed, digest, last4, err := h.sealIdentity(*req.NationalID)
		if err != nil {
			slog.ErrorContext(ctx, "update employee: identity could not be sealed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if digest.Valid && (!current.NationalIDHash.Valid || current.NationalIDHash.String != digest.String) {
			dupe, err := h.q.GetEmployeeByNationalIDHash(ctx, db.GetEmployeeByNationalIDHashParams{
				CompanyID: scope.CompanyID, NationalIDHash: digest})
			if err == nil && dupe.ID != current.ID {
				httpx.WriteError(w, http.StatusConflict,
					"national ID is already on file for "+dupe.FirstName+" "+dupe.LastName+
						" ("+dupe.EmployeeNumber+")")
				return
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				slog.ErrorContext(ctx, "update employee: duplicate check failed", "error", err)
				httpx.WriteInternalError(w)
				return
			}
		}
		next.NationalIDEnc, next.NationalIDHash, next.NationalIDLast4 = sealed, digest, last4
	}

	if req.PhotoFileID != nil {
		photo, err := h.refPhoto(ctx, scope.CompanyID, "photo_file_id", *req.PhotoFileID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		next.PhotoFileID = photo
	}
	if req.UserID != nil {
		userID, err := h.refCompanyUser(ctx, scope.CompanyID, "user_id", *req.UserID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		if userID.Valid && (!current.UserID.Valid || current.UserID.Int64 != userID.Int64) {
			linked, err := h.q.CountEmployeesByUser(ctx, db.CountEmployeesByUserParams{
				CompanyID: scope.CompanyID, UserID: userID})
			if err != nil {
				slog.ErrorContext(ctx, "update employee: link check failed", "error", err)
				httpx.WriteInternalError(w)
				return
			}
			if linked > 0 {
				httpx.WriteError(w, http.StatusConflict, "that user is already linked to an employee record")
				return
			}
		}
		next.UserID = userID
	}
	if req.LineManagerID != nil {
		manager, err := h.refEmployee(ctx, scope.CompanyID, "line_manager_id", *req.LineManagerID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		if manager.Valid && uint64(manager.Int64) == current.ID {
			httpx.WriteBadRequest(w, "an employee cannot be their own line manager")
			return
		}
		next.LineManagerID = manager
	}
	if req.DepartmentID != nil {
		department, err := h.refDepartment(ctx, scope.CompanyID, "department_id", *req.DepartmentID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		next.DepartmentID = department
	}
	if req.PositionID != nil {
		position, err := h.refPosition(ctx, scope.CompanyID, "position_id", *req.PositionID)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		next.PositionID = position
	}

	if err := h.q.UpdateEmployee(ctx, db.UpdateEmployeeParams{
		FirstName:       next.FirstName,
		MiddleName:      next.MiddleName,
		LastName:        next.LastName,
		PreferredName:   next.PreferredName,
		Gender:          next.Gender,
		DateOfBirth:     next.DateOfBirth,
		MaritalStatus:   next.MaritalStatus,
		Nationality:     next.Nationality,
		NationalIDEnc:   next.NationalIDEnc,
		NationalIDHash:  next.NationalIDHash,
		NationalIDLast4: next.NationalIDLast4,
		PassportNumber:  next.PassportNumber,
		Tpin:            next.Tpin,
		Phone:           next.Phone,
		AltPhone:        next.AltPhone,
		Email:           next.Email,
		AddressLine:     next.AddressLine,
		City:            next.City,
		District:        next.District,
		Region:          next.Region,
		PhotoFileID:     next.PhotoFileID,
		UserID:          next.UserID,
		LineManagerID:   next.LineManagerID,
		DepartmentID:    next.DepartmentID,
		PositionID:      next.PositionID,
		WorkerType:      next.WorkerType,
		PaymentMethod:   next.PaymentMethod,
		MobileOperator:  next.MobileOperator,
		MobileAccountName: next.MobileAccountName,
		MobilePhone:     next.MobilePhone,
		BankName:        next.BankName,
		BankAccountName: next.BankAccountName,
		BankAccountNumber: next.BankAccountNumber,
		Notes:           next.Notes,
		CompanyID:       scope.CompanyID,
		ID:              current.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update employee: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// The audit row records which fields moved and never what they moved from for the
	// sealed ones: an old national ID does not belong in a log table that a broader
	// set of people can read than can read the employee profile.
	h.auditOf(r, scope, ActionEmployeeUpdate, EntityEmployee, publicID(current.PublicID),
		employeeChanges(req))

	row, err := h.q.GetEmployee(ctx, db.GetEmployeeParams{
		CompanyID: scope.CompanyID, PublicID: current.PublicID})
	if err != nil {
		slog.ErrorContext(ctx, "update employee: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	view := h.employeeView(ctx, r, w, scope, row)
	if view == nil {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// TerminateEmployeeRequest ends an employment.
type TerminateEmployeeRequest struct {
	TerminationDate string `json:"termination_date"`
	Reason          string `json:"reason,omitempty"`
}

// TerminateEmployee POST /v1/hr/employees/{public_id}/terminate
//
// Termination is a status transition, not a delete (doc 16 rule 12): the record and
// every payslip on it stay resolvable. The date must not precede the hire date, which
// chk_emp_dates also holds, and the final settlement itself is a payroll concern in
// slice 4 rather than something this endpoint pretends to do.
func (h *HRHandler) TerminateEmployee(w http.ResponseWriter, r *http.Request) {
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

	var req TerminateEmployeeRequest
	if !decodeBody(w, r, &req) {
		return
	}

	terminationDate, err := requiredDate("termination_date", req.TerminationDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if terminationDate.Before(employee.HireDate) {
		httpx.WriteBadRequest(w, "termination_date cannot be before the hire date of "+dateOnly(employee.HireDate))
		return
	}
	reason, ok := optionalText(w, "reason", req.Reason, reasonMaxLen)
	if !ok {
		return
	}

	if employee.Status == "terminated" {
		httpx.WriteError(w, http.StatusConflict, "this employee is already terminated")
		return
	}

	// One transaction, because a person who has left with a contract still marked
	// active is a record nobody will ever correct: the contract says they were employed
	// on terms that the payroll keeps reading. The contracts take the same reason and
	// the same date, which is what makes a back-dated exit read correctly (doc 5.4).
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.TerminateEmployee(ctx, db.TerminateEmployeeParams{
			TerminationDate:   sql.NullTime{Time: terminationDate, Valid: true},
			TerminationReason: reason,
			CompanyID:         scope.CompanyID,
			ID:                employee.ID,
		}); err != nil {
			return err
		}
		return q.TerminateEmployeeContracts(ctx, db.TerminateEmployeeContractsParams{
			TerminationDate:   sql.NullTime{Time: terminationDate, Valid: true},
			TerminationReason: reason,
			CompanyID:         scope.CompanyID,
			EmployeeID:        employee.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "terminate employee: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionEmployeeTerminate, EntityEmployee, publicID(employee.PublicID), map[string]interface{}{
		"employee_number":  employee.EmployeeNumber,
		"termination_date": dateOnly(terminationDate),
		"reason":           auditValue(reason),
	})

	row, err := h.q.GetEmployee(ctx, db.GetEmployeeParams{
		CompanyID: scope.CompanyID, PublicID: employee.PublicID})
	if err != nil {
		slog.ErrorContext(ctx, "terminate employee: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	view := h.employeeView(ctx, r, w, scope, row)
	if view == nil {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// ReactivateEmployee POST /v1/hr/employees/{public_id}/reactivate
//
// Rehiring the same person reactivates their record rather than creating a new one:
// the employee number, the pay history and the leave balances have to stay attached to
// one identity (doc 5.3).
func (h *HRHandler) ReactivateEmployee(w http.ResponseWriter, r *http.Request) {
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
	if employee.Status != "terminated" {
		httpx.WriteError(w, http.StatusConflict, "only a terminated employee can be reactivated")
		return
	}

	if err := h.q.ReactivateEmployee(ctx, db.ReactivateEmployeeParams{
		CompanyID: scope.CompanyID, ID: employee.ID}); err != nil {
		slog.ErrorContext(ctx, "reactivate employee: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionEmployeeReactivate, EntityEmployee, publicID(employee.PublicID),
		map[string]interface{}{"employee_number": employee.EmployeeNumber})

	row, err := h.q.GetEmployee(ctx, db.GetEmployeeParams{
		CompanyID: scope.CompanyID, PublicID: employee.PublicID})
	if err != nil {
		slog.ErrorContext(ctx, "reactivate employee: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	view := h.employeeView(ctx, r, w, scope, row)
	if view == nil {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// employeeView renders a profile and, for a caller with the sensitive permission, the
// national ID behind it. It returns nil when it has already written a response.
func (h *HRHandler) employeeView(ctx context.Context, r *http.Request, w http.ResponseWriter, scope Scope, row db.GetEmployeeRow) *EmployeeView {
	view := &EmployeeView{
		EmployeeListView: EmployeeListView{
			PublicID:        publicID(row.PublicID),
			EmployeeNumber:  row.EmployeeNumber,
			Name:            employeeName(row.FirstName, row.MiddleName, row.LastName),
			FirstName:       row.FirstName,
			MiddleName:      nullStr(row.MiddleName),
			LastName:        row.LastName,
			PreferredName:   nullStr(row.PreferredName),
			Gender:          nullStr(row.Gender),
			Phone:           nullStr(row.Phone),
			Email:           nullStr(row.Email),
			WorkerType:      row.WorkerType,
			Status:          row.Status,
			HireDate:        dateOnly(row.HireDate),
			TerminationDate: nullDateOnly(row.TerminationDate),
			NationalIDLast4: nullStr(row.NationalIDLast4),
			DepartmentID:    nullPublicID(row.DepartmentPublicID),
			DepartmentCode:  nullStr(row.DepartmentCode),
			DepartmentName:  nullStr(row.DepartmentName),
			PositionID:      nullPublicID(row.PositionPublicID),
			PositionCode:    nullStr(row.PositionCode),
			PositionTitle:   nullStr(row.PositionTitle),
			ManagerID:       nullPublicID(row.ManagerPublicID),
			ManagerName:     strings.TrimSpace(row.ManagerName),
		},
		DateOfBirth:       nullDateOnly(row.DateOfBirth),
		MaritalStatus:     nullStr(row.MaritalStatus),
		Nationality:       nullStr(row.Nationality),
		PassportNumber:    nullStr(row.PassportNumber),
		Tpin:              nullStr(row.Tpin),
		AltPhone:          nullStr(row.AltPhone),
		AddressLine:       nullStr(row.AddressLine),
		City:              nullStr(row.City),
		District:          nullStr(row.District),
		Region:            nullStr(row.Region),
		PhotoFileID:       publicIDOrEmpty(row.PhotoFileID),
		TerminationReason: nullStr(row.TerminationReason),
		Notes:             nullStr(row.Notes),
		PaymentMethod:     nullStr(row.PaymentMethod),
		MobileOperator:    nullStr(row.MobileOperator),
		MobileAccountName: nullStr(row.MobileAccountName),
		MobilePhone:       nullStr(row.MobilePhone),
		BankName:          nullStr(row.BankName),
		BankAccountName:   nullStr(row.BankAccountName),
		BankAccountNumber: nullStr(row.BankAccountNumber),
		CreatedAt:         timeRFC3339(row.CreatedAt),
		UpdatedAt:         timeRFC3339(row.UpdatedAt),
	}

	if row.UserID.Valid {
		view.UserID = nullPublicID(row.UserPublicID)
		view.LinkedUserEmail = nullStr(row.LinkedUserEmail)
	}

	if !h.callerHas(ctx, rbac.HREmployeesViewSensitive) {
		return view
	}

	sensitive, err := h.q.GetEmployeeSensitive(ctx, db.GetEmployeeSensitiveParams{
		CompanyID: scope.CompanyID, ID: row.ID})
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "employee view: sensitive read failed", "error", err)
			httpx.WriteInternalError(w)
			return nil
		}
		return view
	}

	value, err := h.openIdentity(sensitive.NationalIDEnc)
	if err != nil {
		slog.ErrorContext(ctx, "employee view: national ID could not be opened", "error", err)
		view.NationalID = nil
	} else {
		view.NationalID = value
	}

	// Section 12 asks for the read itself to be logged, so it is logged whether or not
	// the row carried a number: "somebody with the permission looked" is the fact.
	h.auditOf(r, scope, ActionEmployeeSensitiveRead, EntityEmployee,
		publicID(row.PublicID), map[string]interface{}{
			"employee_number": row.EmployeeNumber,
			"requested_field": "national_id",
			"available":       sensitive.NationalIDEnc.Valid,
		})
	return view
}

// employeePaymentCols groups the payout fields so create and update share one
// validation pass.
type employeePaymentCols struct {
	Method            sql.NullString
	MobileOperator    sql.NullString
	MobileAccountName sql.NullString
	MobilePhone       sql.NullString
	BankName          sql.NullString
	BankAccountName   sql.NullString
	BankAccountNumber sql.NullString
}

// parseEmployeePayment reads the payout fields off a create body. Blank means
// unset; the combination is then checked by validateEmployeePayment.
func parseEmployeePayment(w http.ResponseWriter, method, operator, accountName,
	mobilePhone, bankName, bankAccountName, bankAccountNumber string) (employeePaymentCols, bool) {

	var p employeePaymentCols
	var ok bool
	if p.Method, ok = optionalText(w, "payment_method", method, 20); !ok {
		return p, false
	}
	if p.Method.Valid {
		p.Method.String = strings.ToLower(p.Method.String)
	}
	if p.MobileOperator, ok = optionalText(w, "mobile_operator", operator, 20); !ok {
		return p, false
	}
	if p.MobileOperator.Valid {
		p.MobileOperator.String = strings.ToLower(p.MobileOperator.String)
	}
	if p.MobileAccountName, ok = optionalText(w, "mobile_account_name", accountName, 150); !ok {
		return p, false
	}
	if p.MobilePhone, ok = optionalText(w, "mobile_phone", mobilePhone, phoneMaxLen); !ok {
		return p, false
	}
	if p.BankName, ok = optionalText(w, "bank_name", bankName, 100); !ok {
		return p, false
	}
	if p.BankAccountName, ok = optionalText(w, "bank_account_name", bankAccountName, 150); !ok {
		return p, false
	}
	if p.BankAccountNumber, ok = optionalText(w, "bank_account_number", bankAccountNumber, 50); !ok {
		return p, false
	}
	if !validateEmployeePayment(w, p) {
		return p, false
	}
	return p, true
}

// validateEmployeePayment enforces the shape each method needs: mobile money
// pays to an operator wallet, bank pays to an account, cash needs nothing.
// A record with no method set is valid - payroll simply reports it unpaid-via.
func validateEmployeePayment(w http.ResponseWriter, p employeePaymentCols) bool {
	if p.Method.Valid {
		switch p.Method.String {
		case "cash":
		case "mobile_money":
			if !p.MobileOperator.Valid || (p.MobileOperator.String != "airtel" && p.MobileOperator.String != "tnm") {
				httpx.WriteBadRequest(w, "mobile money payment needs mobile_operator airtel or tnm")
				return false
			}
			if !p.MobileAccountName.Valid {
				httpx.WriteBadRequest(w, "mobile money payment needs the account name")
				return false
			}
			if !p.MobilePhone.Valid {
				httpx.WriteBadRequest(w, "mobile money payment needs the mobile money phone number")
				return false
			}
		case "bank":
			if !p.BankName.Valid {
				httpx.WriteBadRequest(w, "bank payment needs the bank name")
				return false
			}
			if !p.BankAccountName.Valid {
				httpx.WriteBadRequest(w, "bank payment needs the account name")
				return false
			}
			if !p.BankAccountNumber.Valid {
				httpx.WriteBadRequest(w, "bank payment needs the account number")
				return false
			}
		default:
			httpx.WriteBadRequest(w, "payment_method must be cash, mobile_money or bank")
			return false
		}
	}
	if p.MobileOperator.Valid && p.MobileOperator.String != "" &&
		p.MobileOperator.String != "airtel" && p.MobileOperator.String != "tnm" {
		httpx.WriteBadRequest(w, "mobile_operator must be airtel or tnm")
		return false
	}
	return true
}

// employeeWorkerType validates a worker type against the CHECK list.
func employeeWorkerType(w http.ResponseWriter, value string) (string, bool) {
	workerType := strings.ToLower(strings.TrimSpace(value))
	if !hr.ValidWorkerType(workerType) {
		httpx.WriteBadRequest(w, "worker_type must be one of "+strings.Join(hr.ValidWorkerTypes, ", "))
		return "", false
	}
	return workerType, true
}

// optionalEmail reads an optional email address, where blank means none rather than
// invalid.
func optionalEmail(w http.ResponseWriter, value string) (sql.NullString, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullString{}, true
	}
	if len(value) > emailMaxLen {
		httpx.WriteBadRequest(w, "email must be a maximum of "+strconv.Itoa(emailMaxLen)+" characters")
		return sql.NullString{}, false
	}
	if !employeeEmailPattern.MatchString(value) {
		httpx.WriteBadRequest(w, "email is not a valid address")
		return sql.NullString{}, false
	}
	return sql.NullString{String: value, Valid: true}, true
}

// employeeChanges names the fields a PATCH touched, without their sealed contents.
func employeeChanges(req UpdateEmployeeRequest) map[string]interface{} {
	fields := make([]string, 0, 24)
	add := func(name string, sent bool) {
		if sent {
			fields = append(fields, name)
		}
	}
	add("first_name", req.FirstName != nil)
	add("middle_name", req.MiddleName != nil)
	add("last_name", req.LastName != nil)
	add("preferred_name", req.PreferredName != nil)
	add("gender", req.Gender != nil)
	add("date_of_birth", req.DateOfBirth != nil)
	add("marital_status", req.MaritalStatus != nil)
	add("nationality", req.Nationality != nil)
	add("national_id", req.NationalID != nil)
	add("passport_number", req.PassportNumber != nil)
	add("tpin", req.Tpin != nil)
	add("phone", req.Phone != nil)
	add("alt_phone", req.AltPhone != nil)
	add("email", req.Email != nil)
	add("address_line", req.AddressLine != nil)
	add("city", req.City != nil)
	add("district", req.District != nil)
	add("region", req.Region != nil)
	add("photo_file_id", req.PhotoFileID != nil)
	add("user_id", req.UserID != nil)
	add("line_manager_id", req.LineManagerID != nil)
	add("department_id", req.DepartmentID != nil)
	add("position_id", req.PositionID != nil)
	add("worker_type", req.WorkerType != nil)
	add("payment_method", req.PaymentMethod != nil)
	add("mobile_operator", req.MobileOperator != nil)
	add("mobile_account_name", req.MobileAccountName != nil)
	add("mobile_phone", req.MobilePhone != nil)
	add("bank_name", req.BankName != nil)
	add("bank_account_name", req.BankAccountName != nil)
	add("bank_account_number", req.BankAccountNumber != nil)
	add("notes", req.Notes != nil)
	return map[string]interface{}{"changed_fields": fields}
}
