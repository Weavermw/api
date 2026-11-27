package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hr"
	"github.com/konzani/buildflow/internal/httpx"
)

// The pay component catalogue and what each employee draws from it (doc 5.4, 7, 11).
//
// A component is one line on a payslip: a housing allowance, a transport allowance, a
// union deduction. The company keeps the catalogue, and an employee is attached to
// catalogue rows with their own amount and their own effective dates. That split is
// what lets the payroll engine produce the same slip layout for everybody while still
// paying thirteen different housing allowances.
//
// Three rules shape this file.
//
// The six `is_system` rows are not the company's to change. The engine writes them
// itself (BASIC, OVERTIME, PAYE, the two pension lines, LOAN_REPAY, LEAVE_PAY) and the
// slip layout and the statutory schedules assume they mean what the seed said, so both
// the UPDATE statement (which is guarded `AND is_system = 0`) and the handler refuse
// them outright. Attaching one to an employee is refused for the same reason in the
// other direction: the engine already writes that line, and a standing BASIC entry
// would pay basic salary twice.
//
// Nothing here is hard-deleted from an employee once a run has used it. Doc 12 sets
// retention at three years, so DELETE checks the payslip lines first and tells the
// caller to close the entry with an end date instead.
//
// Percentages are entered to four decimal places because that is the column
// (DECIMAL(7,4)), and a figure the database would silently round is the exact bug
// doc 17 rule 14 is written against. A 33.3333% deduction entered as a two-decimal
// money value would be refused here rather than rounded on file.

// payCodePattern is a component or entry code: VARCHAR(30), upper case. It is wider
// than the org codes (20) because the seed catalogue needs words like
// REMOTE_LOCATION_ALLOWANCE.
var payCodePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_]{1,29}$`)

// payPercentPattern is the shape DECIMAL(7,4) holds. The CHECK constraint bounds it to
// 0-100; this bounds it to what the column can actually store.
var payPercentPattern = regexp.MustCompile(`^\d{1,3}(\.\d{1,4})?$`)

const (
	componentCodeMaxLen = 30
	componentNameMaxLen = 100
	glCodeMaxLen        = 30
	entryNotesMaxLen    = 255

	// sort_order is a plain INT, and the seed uses 1-14. A company can put a component
	// anywhere it likes on the slip; it cannot need five digits to say so.
	sortOrderMin = -9999
	sortOrderMax = 9999

	// A component amount is DECIMAL(18,2) like every other money column here, so the
	// floor is zero (chk_pc_amount) and there is no ceiling worth naming.
	amountMin  = "0"
	percentMin = "0"
	percentMax = "100"
)

// checkPayPercent validates an optional percentage against both the column's scale and
// the CHECK constraint's range.
func checkPayPercent(field string, d decimalInput) error {
	if !d.present || d.value == "" {
		return nil
	}
	if !payPercentPattern.MatchString(d.value) {
		return fmt.Errorf("%s must be a percentage with at most four decimal places", field)
	}
	return checkDecimalRange(field, d.value, percentMin, percentMax)
}

// checkPayAmount validates an optional component amount. Shape first, then the
// constraint, because error 3819 names a CHECK and not a field.
func checkPayAmount(field string, d decimalInput) error {
	if !d.present || d.value == "" {
		return nil
	}
	if err := checkMoney(field, d); err != nil {
		return err
	}
	return checkDecimalFloor(field, d.value, amountMin)
}

// payComponentCode reads and validates a component code.
func payComponentCode(w http.ResponseWriter, field, raw string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if !payCodePattern.MatchString(code) {
		httpx.WriteBadRequest(w, field+" must be 2 to "+strconv.Itoa(componentCodeMaxLen)+
			" characters of A-Z, 0-9 and underscore, starting with a letter")
		return "", false
	}
	return code, true
}

// componentKindField validates the one column that decides which side of the payslip a
// line lands on.
func componentKindField(w http.ResponseWriter, field, value string) (string, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	if !hr.ValidComponentKind(value) {
		httpx.WriteBadRequest(w, field+" must be one of "+strings.Join(hr.ValidComponentKinds, ", "))
		return "", false
	}
	return value, true
}

func componentCalcMethodField(w http.ResponseWriter, field, value string) (string, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "fixed", true
	}
	if !hr.ValidCalcMethod(value) {
		httpx.WriteBadRequest(w, field+" must be one of "+strings.Join(hr.ValidCalcMethods, ", "))
		return "", false
	}
	return value, true
}

// componentSortOrderField bounds the display position. Absent means the end of the
// list, which is what a company adding its first allowance wants.
func componentSortOrderField(w http.ResponseWriter, value *int32) (int32, bool) {
	if value == nil {
		return 0, true
	}
	if *value < sortOrderMin || *value > sortOrderMax {
		httpx.WriteBadRequest(w, "sort_order must be between "+
			strconv.Itoa(sortOrderMin)+" and "+strconv.Itoa(sortOrderMax))
		return 0, false
	}
	return *value, true
}

// glCodeField reads the Finance chart-of-accounts reference. It is stored for the day
// the ledger is built (doc 5.4) and is not interpreted here.
func glCodeField(w http.ResponseWriter, value string) (sql.NullString, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullString{}, true
	}
	if len(value) > glCodeMaxLen {
		httpx.WriteBadRequest(w, "gl_code must be a maximum of "+strconv.Itoa(glCodeMaxLen)+" characters")
		return sql.NullString{}, false
	}
	return sql.NullString{String: value, Valid: true}, true
}

// ---------------------------------------------------------------------------
// The catalogue
// ---------------------------------------------------------------------------

// PayComponentView is one payslip line the company defines. The two counts are what
// makes a row safe to rename or retire, and they come along on the list so a settings
// screen can show them without asking per row.
type PayComponentView struct {
	PublicID        string `json:"public_id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	CalcMethod      string `json:"calc_method"`
	DefaultAmount   any    `json:"default_amount"`
	DefaultPercent  any    `json:"default_percent"`
	IsTaxable       bool   `json:"is_taxable"`
	IsPensionable   bool   `json:"is_pensionable"`
	IsFringeBenefit bool   `json:"is_fringe_benefit"`
	IsSystem        bool   `json:"is_system"`
	IsActive        bool   `json:"is_active"`
	GlCode          any    `json:"gl_code"`
	SortOrder       int32  `json:"sort_order"`
	EmployeeCount   int64  `json:"employee_count"`
	PaidOutCount    int64  `json:"paid_out_count"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// ListPayComponents GET /v1/hr/pay-components?kind=&status=&limit=&offset=
func (h *HRHandler) ListPayComponents(w http.ResponseWriter, r *http.Request) {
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

	kind := sql.NullString{}
	if raw := strings.ToLower(strings.TrimSpace(first(r.URL.Query(), "kind"))); raw != "" {
		if !hr.ValidComponentKind(raw) {
			httpx.WriteBadRequest(w, "kind must be one of "+strings.Join(hr.ValidComponentKinds, ", "))
			return
		}
		kind = sql.NullString{String: raw, Valid: true}
	}

	total, err := h.q.CountPayComponents(ctx, db.CountPayComponentsParams{
		CompanyID: scope.CompanyID,
		Kind:      kind,
		Status:    status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pay components: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListPayComponents(ctx, db.ListPayComponentsParams{
		CompanyID: scope.CompanyID,
		Kind:      kind,
		Status:    status,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pay components: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]PayComponentView, 0, len(rows))
	for _, row := range rows {
		views = append(views, PayComponentView{
			PublicID:        publicID(row.PublicID),
			Code:            row.Code,
			Name:            row.Name,
			Kind:            row.Kind,
			CalcMethod:      row.CalcMethod,
			DefaultAmount:   nullStr(row.DefaultAmount),
			DefaultPercent:  nullStr(row.DefaultPercent),
			IsTaxable:       row.IsTaxable,
			IsPensionable:   row.IsPensionable,
			IsFringeBenefit: row.IsFringeBenefit,
			IsSystem:        row.IsSystem,
			IsActive:        row.IsActive,
			GlCode:          nullStr(row.GlCode),
			SortOrder:       row.SortOrder,
			EmployeeCount:   row.EmployeeCount,
			PaidOutCount:    row.PaidOutCount,
			CreatedAt:       timeRFC3339(row.CreatedAt),
			UpdatedAt:       timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{
		"pay_components": views,
		// The picker contents, so the frontend never keeps its own copy of what the
		// database accepts - the enum lives in internal/hr and reaches the screen here.
		"options": componentFilterOptions(),
	}, httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreatePayComponentRequest is a new payslip line. is_system is deliberately not a
// field: a tenant cannot mint a row the payroll engine owns.
type CreatePayComponentRequest struct {
	Code            string       `json:"code"`
	Name            string       `json:"name"`
	Kind            string       `json:"kind"`
	CalcMethod      string       `json:"calc_method,omitempty"`
	DefaultAmount   decimalInput `json:"default_amount"`
	DefaultPercent  decimalInput `json:"default_percent"`
	IsTaxable       bool         `json:"is_taxable,omitempty"`
	IsPensionable   bool         `json:"is_pensionable,omitempty"`
	IsFringeBenefit bool         `json:"is_fringe_benefit,omitempty"`
	GlCode          string       `json:"gl_code,omitempty"`
	SortOrder       *int32       `json:"sort_order,omitempty"`
}

// CreatePayComponent POST /v1/hr/pay-components
func (h *HRHandler) CreatePayComponent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreatePayComponentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code, ok := payComponentCode(w, "code", req.Code)
	if !ok {
		return
	}
	name, ok := orgName(w, "name", req.Name, componentNameMaxLen)
	if !ok {
		return
	}
	kind, ok := componentKindField(w, "kind", req.Kind)
	if !ok {
		return
	}
	calcMethod, ok := componentCalcMethodField(w, "calc_method", req.CalcMethod)
	if !ok {
		return
	}
	if err := checkPayAmount("default_amount", req.DefaultAmount); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if err := checkPayPercent("default_percent", req.DefaultPercent); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	glCode, ok := glCodeField(w, req.GlCode)
	if !ok {
		return
	}
	sortOrder, ok := componentSortOrderField(w, req.SortOrder)
	if !ok {
		return
	}

	if err := h.payComponentCodeFree(ctx, w, scope.CompanyID, code); err != nil {
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	result, err := h.q.InsertPayComponent(ctx, db.InsertPayComponentParams{
		PublicID:        publicIDBytes,
		CompanyID:       scope.CompanyID,
		Code:            code,
		Name:            name,
		Kind:            kind,
		CalcMethod:      calcMethod,
		DefaultAmount:   req.DefaultAmount.Null(),
		DefaultPercent:  req.DefaultPercent.Null(),
		IsTaxable:       req.IsTaxable,
		IsPensionable:   req.IsPensionable,
		IsFringeBenefit: req.IsFringeBenefit,
		IsSystem:        false,
		IsActive:        true,
		GlCode:          glCode,
		SortOrder:       sortOrder,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pay component: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	id, err := lastInsertID(result)
	if err != nil {
		slog.ErrorContext(ctx, "create pay component: id unreadable", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPayComponentCreate, EntityPayComponent, publicID(publicIDBytes),
		map[string]interface{}{
			"code":        code,
			"name":        name,
			"kind":        kind,
			"calc_method": calcMethod,
			"amount":      auditValue(req.DefaultAmount.Null()),
			"percent":     auditValue(req.DefaultPercent.Null()),
		})

	row, err := h.q.GetPayComponentByID(ctx, db.GetPayComponentByIDParams{
		CompanyID: scope.CompanyID, ID: id})
	if err != nil {
		slog.ErrorContext(ctx, "create pay component: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.writePayComponent(ctx, w, http.StatusCreated, row)
}

// UpdatePayComponentRequest patches a catalogue row. As everywhere else in Phase 3 a
// code is permanent once issued, so it is not a field.
type UpdatePayComponentRequest struct {
	Name            *string       `json:"name,omitempty"`
	Kind            *string       `json:"kind,omitempty"`
	CalcMethod      *string       `json:"calc_method,omitempty"`
	DefaultAmount   *decimalInput `json:"default_amount,omitempty"`
	DefaultPercent  *decimalInput `json:"default_percent,omitempty"`
	IsTaxable       *bool         `json:"is_taxable,omitempty"`
	IsPensionable   *bool         `json:"is_pensionable,omitempty"`
	IsFringeBenefit *bool         `json:"is_fringe_benefit,omitempty"`
	IsActive        *bool         `json:"is_active,omitempty"`
	GlCode          *string       `json:"gl_code,omitempty"`
	SortOrder       *int32        `json:"sort_order,omitempty"`
}

// UpdatePayComponent PATCH /v1/hr/pay-components/{public_id}
//
// The write is a whole-row UPDATE (the same shape as the settings row: a column this
// statement does not mention keeps its stored value because the merge happened in Go
// first), so the handler loads the row, applies only what the caller sent, validates
// the result and writes it back.
//
// A system component is refused before any of that: the three flags on BASIC decide
// whether pension and PAYE are computed on the right base, and the statement that
// writes them is guarded `AND is_system = 0` anyway. Saying so here is the difference
// between a 409 that explains itself and a 200 that changed nothing.
func (h *HRHandler) UpdatePayComponent(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadPayComponent(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	if row.IsSystem {
		httpx.WriteError(w, http.StatusConflict,
			row.Code+" is written by the payroll engine and cannot be changed")
		return
	}

	var req UpdatePayComponentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	next := row

	if req.Name != nil {
		value, ok := orgName(w, "name", *req.Name, componentNameMaxLen)
		if !ok {
			return
		}
		next.Name = value
	}
	if req.Kind != nil {
		value, ok := componentKindField(w, "kind", *req.Kind)
		if !ok {
			return
		}
		next.Kind = value
	}
	if req.CalcMethod != nil {
		value, ok := componentCalcMethodField(w, "calc_method", *req.CalcMethod)
		if !ok {
			return
		}
		next.CalcMethod = value
	}
	if req.GlCode != nil {
		value, ok := glCodeField(w, *req.GlCode)
		if !ok {
			return
		}
		next.GlCode = value
	}
	if req.SortOrder != nil {
		value, ok := componentSortOrderField(w, req.SortOrder)
		if !ok {
			return
		}
		next.SortOrder = value
	}
	if req.DefaultAmount != nil {
		if err := checkPayAmount("default_amount", *req.DefaultAmount); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		next.DefaultAmount = req.DefaultAmount.Null()
	}
	if req.DefaultPercent != nil {
		if err := checkPayPercent("default_percent", *req.DefaultPercent); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		next.DefaultPercent = req.DefaultPercent.Null()
	}
	if req.IsTaxable != nil {
		next.IsTaxable = *req.IsTaxable
	}
	if req.IsPensionable != nil {
		next.IsPensionable = *req.IsPensionable
	}
	if req.IsFringeBenefit != nil {
		next.IsFringeBenefit = *req.IsFringeBenefit
	}
	if req.IsActive != nil {
		next.IsActive = *req.IsActive
	}

	if err := h.q.UpdatePayComponent(ctx, db.UpdatePayComponentParams{
		Code:            row.Code,
		Name:            next.Name,
		Kind:            next.Kind,
		CalcMethod:      next.CalcMethod,
		DefaultAmount:   next.DefaultAmount,
		DefaultPercent:  next.DefaultPercent,
		IsTaxable:       next.IsTaxable,
		IsPensionable:   next.IsPensionable,
		IsFringeBenefit: next.IsFringeBenefit,
		IsActive:        next.IsActive,
		GlCode:          next.GlCode,
		SortOrder:       next.SortOrder,
		CompanyID:       scope.CompanyID,
		ID:              row.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update pay component: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPayComponentUpdate, EntityPayComponent, publicID(row.PublicID),
		componentChanges(row, next))

	updated, err := h.q.GetPayComponentByID(ctx, db.GetPayComponentByIDParams{
		CompanyID: scope.CompanyID, ID: row.ID})
	if err != nil {
		slog.ErrorContext(ctx, "update pay component: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.writePayComponent(ctx, w, http.StatusOK, updated)
}

// writePayComponent renders one stored component with its two counts. Both are reads in
// their own right, which is why the list carries them inline instead.
func (h *HRHandler) writePayComponent(ctx context.Context, w http.ResponseWriter,
	status int, row db.PayComponent) {

	view := PayComponentView{
		PublicID:        publicID(row.PublicID),
		Code:            row.Code,
		Name:            row.Name,
		Kind:            row.Kind,
		CalcMethod:      row.CalcMethod,
		DefaultAmount:   nullStr(row.DefaultAmount),
		DefaultPercent:  nullStr(row.DefaultPercent),
		IsTaxable:       row.IsTaxable,
		IsPensionable:   row.IsPensionable,
		IsFringeBenefit: row.IsFringeBenefit,
		IsSystem:        row.IsSystem,
		IsActive:        row.IsActive,
		GlCode:          nullStr(row.GlCode),
		SortOrder:       row.SortOrder,
		CreatedAt:       timeRFC3339(row.CreatedAt),
		UpdatedAt:       timeRFC3339(row.UpdatedAt),
	}

	count, err := h.q.CountEmployeesOnComponent(ctx, db.CountEmployeesOnComponentParams{
		CompanyID: row.CompanyID, PayComponentID: row.ID})
	if err != nil {
		slog.ErrorContext(ctx, "pay component: employee count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	view.EmployeeCount = count

	paidOut, err := h.q.CountPayComponentUsage(ctx, db.CountPayComponentUsageParams{
		CompanyID: row.CompanyID, PayComponentID: sql.NullInt64{Int64: int64(row.ID), Valid: true}})
	if err != nil {
		slog.ErrorContext(ctx, "pay component: usage count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	view.PaidOutCount = paidOut

	httpx.WriteSuccess(w, status, view)
}

// payComponentCodeFree is the same courtesy the org lists extend to their unique
// (company_id, code) index: a duplicate is a sentence, not a driver error.
func (h *HRHandler) payComponentCodeFree(ctx context.Context, w http.ResponseWriter, companyID uint64, code string) error {
	taken, err := h.q.CountPayComponentsNamedCode(ctx, db.CountPayComponentsNamedCodeParams{
		CompanyID: companyID, Code: code})
	if err != nil {
		slog.ErrorContext(ctx, "pay component: code check failed", "error", err)
		httpx.WriteInternalError(w)
		return err
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict, "a pay component called "+code+" already exists")
		return errors.New("code taken")
	}
	return nil
}

// componentChanges is the audit diff. Flags and rates are what the engine reads, so
// they are what an auditor wants to see move.
func componentChanges(before, after db.PayComponent) map[string]interface{} {
	changed := map[string]interface{}{}
	add := func(field string, oldValue, newValue interface{}) {
		from, to := auditValue(oldValue), auditValue(newValue)
		if fmt.Sprint(from) != fmt.Sprint(to) {
			changed[field] = map[string]interface{}{"from": from, "to": to}
		}
	}

	add("name", before.Name, after.Name)
	add("kind", before.Kind, after.Kind)
	add("calc_method", before.CalcMethod, after.CalcMethod)
	add("default_amount", before.DefaultAmount, after.DefaultAmount)
	add("default_percent", before.DefaultPercent, after.DefaultPercent)
	add("is_taxable", before.IsTaxable, after.IsTaxable)
	add("is_pensionable", before.IsPensionable, after.IsPensionable)
	add("is_fringe_benefit", before.IsFringeBenefit, after.IsFringeBenefit)
	add("is_active", before.IsActive, after.IsActive)
	add("gl_code", before.GlCode, after.GlCode)
	add("sort_order", before.SortOrder, after.SortOrder)

	return changed
}

// ---------------------------------------------------------------------------
// What one employee draws
// ---------------------------------------------------------------------------

// EmployeePayComponentView is one entry on one person's slip. The component's flags
// travel with it because the screen that shows the list is the screen that has to say
// "this is taxable" without a second request per row.
type EmployeePayComponentView struct {
	PublicID        string `json:"public_id"`
	ComponentID     string `json:"component_id"`
	ComponentCode   string `json:"component_code"`
	ComponentName   string `json:"component_name"`
	Kind            string `json:"kind"`
	CalcMethod      string `json:"calc_method"`
	Amount          any    `json:"amount"`
	Percent         any    `json:"percent"`
	EffectiveFrom   string `json:"effective_from"`
	EffectiveTo     any    `json:"effective_to"`
	IsRecurring     bool   `json:"is_recurring"`
	Notes           any    `json:"notes"`
	IsTaxable       bool   `json:"is_taxable"`
	IsPensionable   bool   `json:"is_pensionable"`
	IsFringeBenefit bool   `json:"is_fringe_benefit"`
	PaidOutCount    int64  `json:"paid_out_count"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

// ListEmployeePayComponents GET /v1/hr/employees/{public_id}/pay-components?limit=&offset=
func (h *HRHandler) ListEmployeePayComponents(w http.ResponseWriter, r *http.Request) {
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

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	total, err := h.q.CountEmployeePayComponents(ctx, db.CountEmployeePayComponentsParams{
		CompanyID: scope.CompanyID, EmployeeID: employee.ID})
	if err != nil {
		slog.ErrorContext(ctx, "list employee pay components: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListEmployeePayComponents(ctx, db.ListEmployeePayComponentsParams{
		CompanyID:  scope.CompanyID,
		EmployeeID: employee.ID,
		Limit:      int32(page.Limit),
		Offset:     int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list employee pay components: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]EmployeePayComponentView, 0, len(rows))
	for _, row := range rows {
		views = append(views, EmployeePayComponentView{
			PublicID:        publicID(row.PublicID),
			ComponentID:     publicID(row.ComponentPublicID),
			ComponentCode:   row.ComponentCode,
			ComponentName:   row.ComponentName,
			Kind:            row.Kind,
			CalcMethod:      row.CalcMethod,
			Amount:          nullStr(row.Amount),
			Percent:         nullStr(row.Percent),
			EffectiveFrom:   dateOnly(row.EffectiveFrom),
			EffectiveTo:     nullDateOnly(row.EffectiveTo),
			IsRecurring:     row.IsRecurring,
			Notes:           nullStr(row.Notes),
			IsTaxable:       row.IsTaxable,
			IsPensionable:   row.IsPensionable,
			IsFringeBenefit: row.IsFringeBenefit,
			CreatedAt:       timeRFC3339(row.CreatedAt),
			UpdatedAt:       timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{
		"employee_id":             publicID(employee.PublicID),
		"employee_number":         employee.EmployeeNumber,
		"employee_pay_components": views,
	}, httpx.NewPagination(page.Limit, page.Offset, total))
}

// PutEmployeePayComponentRequest writes one entry. The same body creates or replaces
// it, because the natural key is the person, the component and the start date, and a
// screen editing next month's housing allowance knows exactly those three things.
type PutEmployeePayComponentRequest struct {
	ComponentID   string       `json:"component_id"`
	Amount        decimalInput `json:"amount"`
	Percent       decimalInput `json:"percent"`
	EffectiveFrom string       `json:"effective_from"`
	EffectiveTo   string       `json:"effective_to,omitempty"`
	IsRecurring   *bool        `json:"is_recurring,omitempty"`
	Notes         string       `json:"notes,omitempty"`
}

// PutEmployeePayComponent PUT /v1/hr/employees/{public_id}/pay-components
func (h *HRHandler) PutEmployeePayComponent(w http.ResponseWriter, r *http.Request) {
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

	var req PutEmployeePayComponentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	component, err := h.refPayComponent(ctx, scope.CompanyID, "component_id", req.ComponentID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}
	if !component.Valid {
		httpx.WriteBadRequest(w, "component_id is required")
		return
	}

	stored, err := h.q.GetPayComponentByID(ctx, db.GetPayComponentByIDParams{
		CompanyID: scope.CompanyID, ID: uint64(component.Int64)})
	if err != nil {
		slog.ErrorContext(ctx, "employee pay component: component read failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	// A component the engine writes itself must not also be a standing entry, or the
	// slip pays it twice, and a retired one cannot be attached to a live employee.
	if stored.IsSystem {
		httpx.WriteError(w, http.StatusConflict,
			stored.Code+" is written by the payroll engine and cannot be assigned directly")
		return
	}
	if !stored.IsActive {
		httpx.WriteError(w, http.StatusConflict,
			stored.Code+" has been retired and cannot be assigned to an employee")
		return
	}

	if employee.Status == "terminated" || employee.Status == "inactive" {
		httpx.WriteError(w, http.StatusConflict,
			"an employee who is not employed cannot be given a standing allowance")
		return
	}

	if err := checkPayAmount("amount", req.Amount); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if err := checkPayPercent("percent", req.Percent); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	// chk_epc_value: at least one of the two has to be there, or the engine has no
	// figure to put on the line.
	amount := req.Amount.Null()
	percent := req.Percent.Null()
	if !amount.Valid && !percent.Valid {
		httpx.WriteBadRequest(w, "either amount or percent is required")
		return
	}

	effectiveFrom, err := requiredDate("effective_from", req.EffectiveFrom)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	effectiveTo, err := optionalDate("effective_to", req.EffectiveTo)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	// chk_epc_dates, stated as a field name rather than as error 3819.
	if effectiveTo.Valid && effectiveTo.Time.Before(effectiveFrom) {
		httpx.WriteBadRequest(w, "effective_to cannot be before effective_from")
		return
	}

	notes, ok := optionalText(w, "notes", req.Notes, entryNotesMaxLen)
	if !ok {
		return
	}
	isRecurring := true
	if req.IsRecurring != nil {
		isRecurring = *req.IsRecurring
	}

	existing, err := h.q.GetEmployeePayComponentByEntry(ctx, db.GetEmployeePayComponentByEntryParams{
		CompanyID:      scope.CompanyID,
		EmployeeID:     employee.ID,
		PayComponentID: uint64(component.Int64),
		EffectiveFrom:  effectiveFrom,
	})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.ErrorContext(ctx, "employee pay component: entry lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// An entry a payslip has already been built from is history (doc 12). Rewriting it
	// would change what a signed slip says was paid.
	if existing.ID != 0 {
		used, err := h.q.CountPayComponentEntryLines(ctx, db.CountPayComponentEntryLinesParams{
			CompanyID:   scope.CompanyID,
			SourceRefID: sql.NullInt64{Int64: int64(existing.ID), Valid: true},
		})
		if err != nil {
			slog.ErrorContext(ctx, "employee pay component: usage count failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if used > 0 {
			httpx.WriteError(w, http.StatusConflict,
				"this entry has already been paid on "+strconv.FormatInt(used, 10)+
					" payslip(s); close it with an effective_to date and start a new one")
			return
		}
	}

	if existing.ID == 0 {
		publicIDBytes, _ := db.NewPublicID()
		if _, err := h.q.UpsertEmployeePayComponent(ctx, db.UpsertEmployeePayComponentParams{
			PublicID:       publicIDBytes,
			CompanyID:      scope.CompanyID,
			EmployeeID:     employee.ID,
			PayComponentID: uint64(component.Int64),
			Amount:         amount,
			Percent:        percent,
			EffectiveFrom:  effectiveFrom,
			EffectiveTo:    effectiveTo,
			IsRecurring:    isRecurring,
			Notes:          notes,
		}); err != nil {
			slog.ErrorContext(ctx, "employee pay component: insert failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}

		h.auditOf(r, scope, ActionPayComponentAssignment, EntityEmployeePayComponent,
			publicID(publicIDBytes), map[string]interface{}{
				"employee_id":    publicID(employee.PublicID),
				"component_code": stored.Code,
				"amount":         auditValue(amount),
				"percent":        auditValue(percent),
				"effective_from": dateOnly(effectiveFrom),
				"action":         "assigned",
			})

		created, err := h.q.GetEmployeePayComponentByEntry(ctx, db.GetEmployeePayComponentByEntryParams{
			CompanyID:      scope.CompanyID,
			EmployeeID:     employee.ID,
			PayComponentID: uint64(component.Int64),
			EffectiveFrom:  effectiveFrom,
		})
		if err != nil {
			slog.ErrorContext(ctx, "employee pay component: read-back failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		h.writeEmployeePayComponent(ctx, w, http.StatusCreated, created, stored)
		return
	}

	previous := existing
	if err := h.q.UpdateEmployeePayComponent(ctx, db.UpdateEmployeePayComponentParams{
		Amount:        amount,
		Percent:       percent,
		EffectiveFrom: effectiveFrom,
		EffectiveTo:   effectiveTo,
		IsRecurring:   isRecurring,
		Notes:         notes,
		CompanyID:     scope.CompanyID,
		ID:            existing.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "employee pay component: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPayComponentAssignment, EntityEmployeePayComponent,
		publicID(existing.PublicID), map[string]interface{}{
			"employee_id":    publicID(employee.PublicID),
			"component_code": stored.Code,
			"from": map[string]interface{}{
				"amount":       auditValue(previous.Amount),
				"percent":      auditValue(previous.Percent),
				"effective_to": auditValue(nullDateOnly(previous.EffectiveTo)),
			},
			"to": map[string]interface{}{
				"amount":       auditValue(amount),
				"percent":      auditValue(percent),
				"effective_to": auditValue(nullDateOnly(effectiveTo)),
			},
			"action": "changed",
		})

	updated, err := h.q.GetEmployeePayComponentByID(ctx, db.GetEmployeePayComponentByIDParams{
		CompanyID: scope.CompanyID, ID: existing.ID})
	if err != nil {
		slog.ErrorContext(ctx, "employee pay component: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.writeEmployeePayComponent(ctx, w, http.StatusOK, updated, stored)
}

// DeleteEmployeePayComponent removes an entry that has never been paid out. Once a
// payslip has used it the row is history and the answer is an effective_to date.
// DELETE /v1/hr/employees/{public_id}/pay-components/{entry_public_id}
func (h *HRHandler) DeleteEmployeePayComponent(w http.ResponseWriter, r *http.Request) {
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
	entryID, ok := pathPublicID(w, r, "entry_public_id")
	if !ok {
		return
	}

	entry, err := h.q.GetEmployeePayComponent(ctx, db.GetEmployeePayComponentParams{
		CompanyID: scope.CompanyID, PublicID: entryID})
	if !h.found(ctx, w, err, "pay component entry") {
		return
	}
	if entry.EmployeeID != employee.ID {
		httpx.WriteNotFound(w, "pay component entry")
		return
	}

	used, err := h.q.CountPayComponentEntryLines(ctx, db.CountPayComponentEntryLinesParams{
		CompanyID:   scope.CompanyID,
		SourceRefID: sql.NullInt64{Int64: int64(entry.ID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "employee pay component: usage count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if used > 0 {
		httpx.WriteError(w, http.StatusConflict,
			"this entry has already been paid on "+strconv.FormatInt(used, 10)+
				" payslip(s); close it with an effective_to date instead of deleting it")
		return
	}

	if err := h.q.DeleteEmployeePayComponent(ctx, db.DeleteEmployeePayComponentParams{
		CompanyID: scope.CompanyID, ID: entry.ID}); err != nil {
		slog.ErrorContext(ctx, "employee pay component: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	componentCode := ""
	if component, err := h.q.GetPayComponentByID(ctx, db.GetPayComponentByIDParams{
		CompanyID: scope.CompanyID, ID: entry.PayComponentID}); err == nil {
		componentCode = component.Code
	}

	h.auditOf(r, scope, ActionPayComponentAssignment, EntityEmployeePayComponent,
		publicID(entry.PublicID), map[string]interface{}{
			"employee_id":    publicID(employee.PublicID),
			"component_code": componentCode,
			"amount":         auditValue(entry.Amount),
			"percent":        auditValue(entry.Percent),
			"action":         "removed",
		})

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"deleted": true})
}

// writeEmployeePayComponent renders one stored entry. The component row is already in
// hand from the caller's own checks, so this costs one extra read for the payslip-line
// count and nothing else.
func (h *HRHandler) writeEmployeePayComponent(ctx context.Context, w http.ResponseWriter,
	status int, entry db.EmployeePayComponent, component db.PayComponent) {

	view := EmployeePayComponentView{
		PublicID:        publicID(entry.PublicID),
		ComponentID:     publicID(component.PublicID),
		ComponentCode:   component.Code,
		ComponentName:   component.Name,
		Kind:            component.Kind,
		CalcMethod:      component.CalcMethod,
		Amount:          nullStr(entry.Amount),
		Percent:         nullStr(entry.Percent),
		EffectiveFrom:   dateOnly(entry.EffectiveFrom),
		EffectiveTo:     nullDateOnly(entry.EffectiveTo),
		IsRecurring:     entry.IsRecurring,
		Notes:           nullStr(entry.Notes),
		IsTaxable:       component.IsTaxable,
		IsPensionable:   component.IsPensionable,
		IsFringeBenefit: component.IsFringeBenefit,
		CreatedAt:       timeRFC3339(entry.CreatedAt),
		UpdatedAt:       timeRFC3339(entry.UpdatedAt),
	}

	used, err := h.q.CountPayComponentEntryLines(ctx, db.CountPayComponentEntryLinesParams{
		CompanyID:   entry.CompanyID,
		SourceRefID: sql.NullInt64{Int64: int64(entry.ID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "employee pay component: usage count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	view.PaidOutCount = used

	httpx.WriteSuccess(w, status, view)
}

// componentFilterOptions is what the catalogue screen's kind picker is built from, so
// the list of legal kinds exists in one place (internal/hr) instead of being retyped
// into the frontend.
func componentFilterOptions() map[string][]string {
	kinds := slices.Clone(hr.ValidComponentKinds)
	methods := slices.Clone(hr.ValidCalcMethods)
	return map[string][]string{"kinds": kinds, "calc_methods": methods}
}
