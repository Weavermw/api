package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hr"
	"github.com/konzani/buildflow/internal/httpx"
)

// Pay setups (doc 5.4, 6, 11, 12) - the rate a person is paid on and the period it
// applies to.
//
// This is the most heavily guarded write in Phase 3, because it is the one that decides
// what people earn. Five rules shape it.
//
// One setup per employee per start date. The database enforces it (uq_ps_emp_from) and
// CountOverlappingPaySetups turns that into a sentence before the insert. What the
// database cannot express is "one active at a time across dates", so approval closes the
// previous setup the day before the new one starts, in the same transaction as the
// approval. There is never a moment where two setups both claim a period.
//
// Frequency comes from the pay group, never from the caller (doc line 66). A request
// body that carried its own frequency could disagree with the calendar its group is on,
// and the payroll run built from that group would be wrong. So there is no
// pay_frequency field: it is read off the group.
//
// A setup cannot exist before its contract. The contract carries the working week and
// the hours, which are what turn a daily or hourly rate into a monthly figure and what
// the leave entitlement is computed from. Paying somebody against a draft contract
// would mean guessing at both.
//
// Money is exact and never rounded on the way in. A base rate is DECIMAL(18,2) and is
// refused if it has more than two decimal places, and the minimum-wage comparison is
// done in big.Rat, because "150000.00" read as a float is the sort of near-miss that
// only shows up on the remittance schedule.
//
// Separation of duties (doc 16 rule 4). The person who asked for a pay change cannot be
// the person who approves it. chk_ps_not_self_approved cannot hold the same id twice,
// so the one permitted exception - a company whose Owner is also its only approver - is
// recorded with approved_by_user_id NULL and a self_approved note on the audit row,
// which says what actually happened instead of inventing an approver.

// defaultCurrency is what a Malawian payroll is denominated in. The column is CHAR(3)
// NOT NULL and the schema has no reason to accept anything else by default.
const defaultCurrency = "MWK"

// The gazetted floor is looked up by sector, area and period. There is no sector or
// area column on companies (doc 19 leaves that as an open decision), so the pair the
// seed and the platform document both assume for a construction employer is used, and
// the figures come from minimum_wage_rates rather than being written into this file.
const (
	minimumWageSector = "Construction"
	minimumWageArea   = "Urban"
	minimumWagePeriod = "monthly"
)

const (
	payReasonMaxLen = 255
	baseRateMin     = "0.01"

	// The system role allowed to approve its own pay request (see the note above).
	systemRoleOwner = "owner"
)

var currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)

// paySetupStatuses mirrors chk_ps_status. A superseded row is written only by an
// approval and a cancelled one only by this file, so a caller can read the whole
// lifecycle from these four words.
var paySetupStatuses = []string{"pending", "active", "superseded", "cancelled"}

// PaySetupListView is one row of the pay screen. base_rate is the highest-value field
// in the module, which is why this endpoint is guarded by hr.pay.view and why the
// employee directory never carries it (doc 12).
type PaySetupListView struct {
	PublicID           string `json:"public_id"`
	EmployeeID         string `json:"employee_id"`
	EmployeeNumber     string `json:"employee_number"`
	EmployeeName       string `json:"employee_name"`
	ContractID         any    `json:"contract_id"`
	ContractNumber     any    `json:"contract_number"`
	PayGroupID         string `json:"pay_group_id"`
	PayGroupCode       string `json:"pay_group_code"`
	PayGroupName       string `json:"pay_group_name"`
	PayBasis           string `json:"pay_basis"`
	RateBasis          string `json:"rate_basis"`
	PayFrequency       string `json:"pay_frequency"`
	BaseRate           any    `json:"base_rate"`
	Currency           string `json:"currency"`
	OvertimeEligible   bool   `json:"overtime_eligible"`
	PaidPublicHolidays bool   `json:"paid_public_holidays"`
	IsPensionable      bool   `json:"is_pensionable"`
	PensionFundID      any    `json:"pension_fund_id"`
	PensionFundName    any    `json:"pension_fund_name"`
	EffectiveFrom      string `json:"effective_from"`
	EffectiveTo        any    `json:"effective_to"`
	Status             string `json:"status"`
	Reason             any    `json:"reason"`
	RequestedByEmail   any    `json:"requested_by_email"`
	ApprovedByEmail    any    `json:"approved_by_email"`
	ApprovedAt         any    `json:"approved_at"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

// MinimumWageNotice is the advisory doc line 74 asks for: the floor the rate was
// measured against and what the entered rate actually yields over a month. It is
// present only on the response that ran the check, because the check belongs to saving
// a setup and not to reading one.
type MinimumWageNotice struct {
	Enforcement   string `json:"enforcement"`
	Period        string `json:"period"`
	Floor         string `json:"floor"`
	Actual        string `json:"actual"`
	EffectiveFrom string `json:"effective_from"`
	GazetteRef    any    `json:"gazette_ref"`
}

// PaySetupView is one setup in full, with the two extra things only the detail screen
// needs: who the person is by name, and the pay group's period anchor, which is what
// decides which start dates the form may offer.
type PaySetupView struct {
	PaySetupListView

	FirstName       string             `json:"first_name"`
	LastName        string             `json:"last_name"`
	PayPeriodAnchor any                `json:"pay_period_anchor"`
	MinimumWage     *MinimumWageNotice `json:"minimum_wage,omitempty"`
}

// ---------------------------------------------------------------------------
// Reads
// ---------------------------------------------------------------------------

// listPaySetups answers both pay lists, the company-wide one and the one hanging off an
// employee, the same way the contract list does.
func (h *HRHandler) listPaySetups(w http.ResponseWriter, r *http.Request, scope Scope, forcedEmployee sql.NullInt64) {
	ctx := r.Context()
	query := r.URL.Query()

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	filters := db.CountPaySetupsParams{CompanyID: scope.CompanyID, EmployeeID: forcedEmployee}

	if raw := strings.ToLower(strings.TrimSpace(first(query, "status"))); raw != "" && raw != "all" {
		if !slices.Contains(paySetupStatuses, raw) {
			httpx.WriteBadRequest(w, "status must be one of "+strings.Join(paySetupStatuses, ", ")+" or all")
			return
		}
		filters.Status = sql.NullString{String: raw, Valid: true}
	}

	if raw := strings.ToLower(strings.TrimSpace(first(query, "pay_basis"))); raw != "" {
		if !hr.ValidPayBasis(raw) {
			httpx.WriteBadRequest(w, "pay_basis must be one of "+strings.Join(hr.PayBases(), ", "))
			return
		}
		filters.PayBasis = sql.NullString{String: raw, Valid: true}
	}

	if raw := first(query, "pay_group"); raw != "" {
		id, err := h.refPayGroup(ctx, scope.CompanyID, "pay_group", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		filters.PayGroupID = id
	}

	// The employee filter is a public id like every other reference in this API.
	// The dedicated /employees/{id}/pay-setups route forces it server-side; the
	// generic list honours the same parameter so callers get one behaviour.
	if raw := first(query, "employee"); raw != "" && !forcedEmployee.Valid {
		id, err := h.refEmployee(ctx, scope.CompanyID, "employee", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return
		}
		filters.EmployeeID = id
	}

	total, err := h.q.CountPaySetups(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list pay setups: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListPaySetups(ctx, db.ListPaySetupsParams{
		CompanyID:  filters.CompanyID,
		EmployeeID: filters.EmployeeID,
		PayGroupID: filters.PayGroupID,
		Status:     filters.Status,
		PayBasis:   filters.PayBasis,
		Limit:      int32(page.Limit),
		Offset:     int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list pay setups: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]PaySetupListView, 0, len(rows))
	for _, row := range rows {
		views = append(views, PaySetupListView{
			PublicID:           publicID(row.PublicID),
			EmployeeID:         publicID(row.EmployeePublicID),
			EmployeeNumber:     row.EmployeeNumber,
			EmployeeName:       strings.TrimSpace(row.EmployeeName),
			ContractID:         nullPublicID(row.ContractPublicID),
			ContractNumber:     nullStr(row.ContractNumber),
			PayGroupID:         publicID(row.PayGroupPublicID),
			PayGroupCode:       row.PayGroupCode,
			PayGroupName:       row.PayGroupName,
			PayBasis:           row.PayBasis,
			RateBasis:          row.RateBasis,
			PayFrequency:       row.PayFrequency,
			BaseRate:           nullStr(row.BaseRate),
			Currency:           row.Currency,
			OvertimeEligible:   row.OvertimeEligible,
			PaidPublicHolidays: row.PaidPublicHolidays,
			IsPensionable:      row.IsPensionable,
			PensionFundID:      nullPublicID(row.PensionFundPublicID),
			PensionFundName:    nullStr(row.PensionFundName),
			EffectiveFrom:      dateOnly(row.EffectiveFrom),
			EffectiveTo:        nullDateOnly(row.EffectiveTo),
			Status:             row.Status,
			Reason:             nullStr(row.Reason),
			RequestedByEmail:   nullStr(row.RequestedByEmail),
			ApprovedByEmail:    nullStr(row.ApprovedByEmail),
			ApprovedAt:         nullTimeRFC3339(row.ApprovedAt),
			CreatedAt:          timeRFC3339(row.CreatedAt),
			UpdatedAt:          timeRFC3339(row.UpdatedAt),
		})
	}

	body := map[string]any{"pay_setups": views}

	// The badge on the HR home screen asks how many pay changes are waiting. It is a
	// queue and not a list, so it is reported beside the page rather than as a filter
	// the caller has to know to ask for.
	if !forcedEmployee.Valid {
		pending, err := h.q.CountPendingPaySetups(ctx, scope.CompanyID)
		if err != nil {
			slog.ErrorContext(ctx, "list pay setups: pending count failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		body["pending_changes"] = pending
	}

	httpx.WriteList(w, http.StatusOK, body, httpx.NewPagination(page.Limit, page.Offset, total))
}

// ListPaySetups GET /v1/hr/pay-setups?employee=&pay_group=&status=&pay_basis=&limit=&offset=
func (h *HRHandler) ListPaySetups(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	h.listPaySetups(w, r, scope, sql.NullInt64{})
}

// ListEmployeePaySetups GET /v1/hr/employees/{public_id}/pay-setups
func (h *HRHandler) ListEmployeePaySetups(w http.ResponseWriter, r *http.Request) {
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

	h.listPaySetups(w, r, scope, sql.NullInt64{Int64: int64(employee.ID), Valid: true})
}

// GetPaySetup GET /v1/hr/pay-setups/{public_id}
func (h *HRHandler) GetPaySetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}

	row, ok := h.loadPaySetupDetail(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, paySetupView(row, nil))
}

// ---------------------------------------------------------------------------
// Creating a setup
// ---------------------------------------------------------------------------

// CreatePaySetupRequest is a new pay arrangement. There is no pay_frequency field: the
// pay group decides it (doc line 66). There is no status field either - whether this
// lands as pending or active is the company's approval rule and not the caller's choice.
type CreatePaySetupRequest struct {
	EmployeeID         string       `json:"employee_id,omitempty"`
	ContractID         string       `json:"contract_id,omitempty"`
	PayGroupID         string       `json:"pay_group_id"`
	PayBasis           string       `json:"pay_basis"`
	// Whether base_rate is the gross figure or the net take-home target. Only the
	// three time-based bases carry a rate, so 'net' is refused on the work-based
	// ones where there is nothing to gross up.
	RateBasis          string       `json:"rate_basis,omitempty"`
	BaseRate           decimalInput `json:"base_rate"`
	EffectiveFrom      string       `json:"effective_from"`
	Currency           string       `json:"currency,omitempty"`
	Reason             string       `json:"reason,omitempty"`
	OvertimeEligible   *bool        `json:"overtime_eligible,omitempty"`
	PaidPublicHolidays *bool        `json:"paid_public_holidays,omitempty"`
	IsPensionable      *bool        `json:"is_pensionable,omitempty"`
	PensionFundID      string       `json:"pension_fund_id,omitempty"`
}

// CreatePaySetup POST /v1/hr/pay-setups
func (h *HRHandler) CreatePaySetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreatePaySetupRequest
	if !decodeBody(w, r, &req) {
		return
	}

	employee, err := h.refEmployee(ctx, scope.CompanyID, "employee_id", req.EmployeeID)
	if err != nil {
		h.refFailure(ctx, w, err)
		return
	}
	if !employee.Valid {
		httpx.WriteBadRequest(w, "employee_id is required")
		return
	}

	h.createPaySetup(ctx, r, w, scope, req, uint64(employee.Int64))
}

// CreateEmployeePaySetup POST /v1/hr/employees/{public_id}/pay-setups
//
// The same write addressed from the person, which is how the pay tab on a profile works.
// An employee_id in the body is not read, so one employee's screen cannot save onto
// another's record.
func (h *HRHandler) CreateEmployeePaySetup(w http.ResponseWriter, r *http.Request) {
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

	var req CreatePaySetupRequest
	if !decodeBody(w, r, &req) {
		return
	}

	h.createPaySetup(ctx, r, w, scope, req, employee.ID)
}

// createPaySetup is the whole of doc section 6's rule list, in order. Each refusal names
// the field or the row that caused it, because a pay clerk working through a rejected
// change should not have to guess which of six rules they hit.
func (h *HRHandler) createPaySetup(ctx context.Context, r *http.Request, w http.ResponseWriter,
	scope Scope, req CreatePaySetupRequest, employeeID uint64) {

	employee, err := h.q.GetEmployeeByID(ctx, db.GetEmployeeByIDParams{
		CompanyID: scope.CompanyID, ID: employeeID})
	if err != nil {
		if !h.found(ctx, w, err, "employee") {
			return
		}
		slog.ErrorContext(ctx, "create pay setup: employee read failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if employee.Status == "terminated" || employee.Status == "inactive" {
		httpx.WriteError(w, http.StatusConflict,
			"pay cannot be set up for an employee who is not currently employed")
		return
	}

	settings, ok := h.settings(ctx, w, scope.CompanyID)
	if !ok {
		return
	}

	// --- the pay group, and with it the frequency --------------------------------
	group, ok := h.payGroupForSetup(ctx, w, scope.CompanyID, req.PayGroupID)
	if !ok {
		return
	}

	// --- the contract, which is where the working week comes from -----------------
	contract, ok := h.contractForSetup(ctx, w, scope.CompanyID, employee, req.ContractID)
	if !ok {
		return
	}

	// --- basis and rate ------------------------------------------------------------
	basis := strings.ToLower(strings.TrimSpace(req.PayBasis))
	if !hr.ValidPayBasis(basis) {
		httpx.WriteBadRequest(w, "pay_basis must be one of "+strings.Join(hr.PayBases(), ", "))
		return
	}
	baseRate, ok := baseRateField(w, basis, req.BaseRate)
	if !ok {
		return
	}
	rateBasis := strings.ToLower(strings.TrimSpace(req.RateBasis))
	if rateBasis == "" {
		rateBasis = "gross"
	}
	if rateBasis != "gross" && rateBasis != "net" {
		httpx.WriteBadRequest(w, "rate_basis must be gross or net")
		return
	}
	if rateBasis == "net" && !hr.BasisNeedsRate(basis) {
		httpx.WriteBadRequest(w, "rate_basis net only applies to a standing rate; "+basis+" is paid from approved work items")
		return
	}
	currency, ok := currencyField(w, req.Currency)
	if !ok {
		return
	}

	effectiveFrom, err := requiredDate("effective_from", req.EffectiveFrom)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if dateOnly(effectiveFrom) < dateOnly(contract.StartDate) {
		httpx.WriteBadRequest(w, "effective_from cannot be before the contract started on "+
			dateOnly(contract.StartDate))
		return
	}
	if contract.EndDate.Valid && dateOnly(effectiveFrom) > dateOnly(contract.EndDate.Time) {
		httpx.WriteBadRequest(w, "effective_from cannot be after the contract ends on "+
			dateOnly(contract.EndDate.Time))
		return
	}
	if err := periodStartError(group, effectiveFrom, contract.StartDate); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	// One row per start date, whatever its status - that is what uq_ps_emp_from is.
	clash, err := h.q.CountOverlappingPaySetups(ctx, db.CountOverlappingPaySetupsParams{
		CompanyID: scope.CompanyID, EmployeeID: employee.ID, EffectiveFrom: effectiveFrom})
	if err != nil {
		slog.ErrorContext(ctx, "create pay setup: overlap check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if clash > 0 {
		httpx.WriteError(w, http.StatusConflict,
			"this employee already has a pay setup starting on "+dateOnly(effectiveFrom)+
				"; use a different effective_from")
		return
	}

	// --- the flags and the fund ----------------------------------------------------
	overtimeEligible := false
	if req.OvertimeEligible != nil {
		overtimeEligible = *req.OvertimeEligible
	}
	paidPublicHolidays := true
	if req.PaidPublicHolidays != nil {
		paidPublicHolidays = *req.PaidPublicHolidays
	}
	isPensionable := true
	if req.IsPensionable != nil {
		isPensionable = *req.IsPensionable
	}

	fund, ok := h.pensionFundForSetup(ctx, w, scope.CompanyID, isPensionable, req.PensionFundID)
	if !ok {
		return
	}

	reason, ok := optionalText(w, "reason", req.Reason, payReasonMaxLen)
	if !ok {
		return
	}

	// --- the gazetted floor --------------------------------------------------------
	notice, blocked, err := h.minimumWageNotice(ctx, settings.EnforceMinimumWage, basis,
		baseRate.String, int64(contract.WorkWeekDays), contract.StandardWeeklyHours, effectiveFrom)
	if err != nil {
		slog.ErrorContext(ctx, "create pay setup: minimum wage check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if blocked {
		httpx.WriteError(w, http.StatusConflict,
			"this rate works out at "+notice.Actual+" a month, below the gazetted minimum of "+
				notice.Floor+" for "+minimumWageArea+" "+strings.ToLower(minimumWageSector)+
				" from "+notice.EffectiveFrom+
				". The company enforces the minimum wage, so the setup cannot be saved as it is")
		return
	}

	// A company that turns the switch on makes every pay change wait for a second pair
	// of hands, including the first one. That is the point of the switch.
	status := "active"
	if settings.PayChangesNeedApproval {
		status = "pending"
	}

	// Doc 12 asks for the old and the new value of a pay change. The new one is the row
	// itself; the old one is whatever an immediately-active setup is about to displace,
	// so it has to be read before the supersede runs - afterwards it is no longer the
	// setup in force and the audit would record a change that appears to have had no
	// predecessor at all.
	var replaces db.EmployeePaySetup
	if status == "active" {
		previous, err := h.q.GetActivePaySetup(ctx, db.GetActivePaySetupParams{
			CompanyID: scope.CompanyID, EmployeeID: employee.ID,
			AsOf:    dayBefore(effectiveFrom),
			AsOfEnd: sql.NullTime{Time: dayBefore(effectiveFrom), Valid: true}})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "create pay setup: previous setup read failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		replaces = previous
	}

	publicIDBytes, _ := db.NewPublicID()
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// An immediately-active setup closes whatever it replaces, in the same
		// transaction, so there is never a day on which two setups both claim the
		// employee. A pending one must not: it is not a decision yet.
		if status == "active" {
			if err := q.SupersedePaySetupsBefore(ctx, db.SupersedePaySetupsBeforeParams{
				EffectiveTo:      sql.NullTime{Time: dayBefore(effectiveFrom), Valid: true},
				CompanyID:        scope.CompanyID,
				EmployeeID:       employee.ID,
				NewEffectiveFrom: effectiveFrom,
			}); err != nil {
				return err
			}
		}
		_, err := q.InsertPaySetup(ctx, db.InsertPaySetupParams{
			PublicID:           publicIDBytes,
			CompanyID:          scope.CompanyID,
			EmployeeID:         employee.ID,
			ContractID:         contract.ID,
			PayGroupID:         group.ID,
			PayBasis:           basis,
			RateBasis:          rateBasis,
			PayFrequency:       group.Frequency,
			BaseRate:           baseRate,
			Currency:           currency,
			OvertimeEligible:   overtimeEligible,
			PaidPublicHolidays: paidPublicHolidays,
			IsPensionable:      isPensionable,
			PensionFundID:      fund,
			EffectiveFrom:      effectiveFrom,
			Status:             status,
			Reason:             reason,
			RequestedByUserID:  scope.UserID,
		})
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "create pay setup: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPaySetupCreate, EntityPaySetup, publicID(publicIDBytes),
		map[string]interface{}{
			"employee_id":    publicID(employee.PublicID),
			"pay_basis":      basis,
			"rate_basis":     rateBasis,
			"base_rate":      auditValue(baseRate),
			"currency":       currency,
			"effective_from": dateOnly(effectiveFrom),
			"status":         status,
			"needs_approval": settings.PayChangesNeedApproval,
			"replaces":       paySetupSnapshot(replaces),
		})

	row, err := h.q.GetPaySetupDetail(ctx, db.GetPaySetupDetailParams{
		CompanyID: scope.CompanyID, PublicID: publicIDBytes})
	if err != nil {
		slog.ErrorContext(ctx, "create pay setup: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, paySetupView(row, notice))
}

// payGroupForSetup resolves the group a setup is paid through and refuses a retired one:
// a group that has been taken out of service cannot be the calendar a new payroll runs
// on, and accepting it would put a person on a schedule nobody maintains.
func (h *HRHandler) payGroupForSetup(ctx context.Context, w http.ResponseWriter,
	companyID uint64, raw string) (db.PayGroup, bool) {

	id, err := h.refPayGroup(ctx, companyID, "pay_group_id", raw)
	if err != nil {
		h.refFailure(ctx, w, err)
		return db.PayGroup{}, false
	}
	if !id.Valid {
		httpx.WriteBadRequest(w, "pay_group_id is required")
		return db.PayGroup{}, false
	}

	group, err := h.q.GetPayGroupByID(ctx, db.GetPayGroupByIDParams{
		CompanyID: companyID, ID: uint64(id.Int64)})
	if err != nil {
		slog.ErrorContext(ctx, "pay setup: pay group read failed", "error", err)
		httpx.WriteInternalError(w)
		return db.PayGroup{}, false
	}
	if !group.IsActive {
		httpx.WriteError(w, http.StatusConflict,
			"the pay group "+group.Code+" has been retired; pick one that is still running")
		return db.PayGroup{}, false
	}
	return group, true
}

// contractForSetup finds the contract a pay arrangement sits on. When the caller does not
// name one it takes the employee's current active contract, because that is the only
// honest reading of "the contract this pay belongs to" - and when there is none it says
// so rather than creating pay with no working week behind it.
func (h *HRHandler) contractForSetup(ctx context.Context, w http.ResponseWriter,
	companyID uint64, employee db.Employee, raw string) (db.EmploymentContract, bool) {

	if strings.TrimSpace(raw) != "" {
		id, err := h.refContract(ctx, companyID, "contract_id", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return db.EmploymentContract{}, false
		}
		contract, err := h.q.GetContractByID(ctx, db.GetContractByIDParams{
			CompanyID: companyID, ID: uint64(id.Int64)})
		if err != nil {
			slog.ErrorContext(ctx, "pay setup: contract read failed", "error", err)
			httpx.WriteInternalError(w)
			return db.EmploymentContract{}, false
		}
		if contract.EmployeeID != employee.ID {
			httpx.WriteBadRequest(w, "contract_id belongs to another employee")
			return db.EmploymentContract{}, false
		}
		if contract.Status != "active" {
			httpx.WriteError(w, http.StatusConflict,
				"contract "+contract.ContractNumber+" is "+contract.Status+
					"; pay can only be set up against an active contract")
			return db.EmploymentContract{}, false
		}
		return contract, true
	}

	current, err := h.q.GetCurrentContract(ctx, db.GetCurrentContractParams{
		CompanyID: companyID, EmployeeID: employee.ID,
		AsOf: sql.NullTime{Time: tenantToday(), Valid: true}})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteError(w, http.StatusConflict,
			"this employee has no active contract; activate one before setting up pay")
		return db.EmploymentContract{}, false
	}
	if err != nil {
		slog.ErrorContext(ctx, "pay setup: current contract read failed", "error", err)
		httpx.WriteInternalError(w)
		return db.EmploymentContract{}, false
	}
	return current, true
}

// pensionFundForSetup resolves the fund a pensionable setup remits to. A named fund is
// checked for life; an unnamed one falls back to the company's default, which is what
// lets a pay form ask one question about pension instead of two.
func (h *HRHandler) pensionFundForSetup(ctx context.Context, w http.ResponseWriter,
	companyID uint64, pensionable bool, raw string) (sql.NullInt64, bool) {

	raw = strings.TrimSpace(raw)
	if !pensionable {
		if raw != "" {
			httpx.WriteBadRequest(w,
				"pension_fund_id cannot be set on a setup that is not pensionable")
			return sql.NullInt64{}, false
		}
		return sql.NullInt64{}, true
	}

	if raw != "" {
		id, err := h.refPensionFund(ctx, companyID, "pension_fund_id", raw)
		if err != nil {
			h.refFailure(ctx, w, err)
			return sql.NullInt64{}, false
		}
		fund, err := h.q.GetPensionFundByID(ctx, db.GetPensionFundByIDParams{
			CompanyID: companyID, ID: uint64(id.Int64)})
		if err != nil {
			slog.ErrorContext(ctx, "pay setup: pension fund read failed", "error", err)
			httpx.WriteInternalError(w)
			return sql.NullInt64{}, false
		}
		if !fund.IsActive {
			httpx.WriteError(w, http.StatusConflict,
				"the pension fund "+fund.Name+" has been retired")
			return sql.NullInt64{}, false
		}
		return id, true
	}

	fund, err := h.q.GetDefaultPensionFund(ctx, companyID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteBadRequest(w,
			"this setup is pensionable: register a pension fund, name one, or mark the employee non-pensionable")
		return sql.NullInt64{}, false
	}
	if err != nil {
		slog.ErrorContext(ctx, "pay setup: default pension fund read failed", "error", err)
		httpx.WriteInternalError(w)
		return sql.NullInt64{}, false
	}
	return sql.NullInt64{Int64: int64(fund.ID), Valid: true}, true
}

// ---------------------------------------------------------------------------
// Approving and cancelling
// ---------------------------------------------------------------------------

// ApprovePaySetup POST /v1/hr/pay-setups/{public_id}/approve
//
// Approval is the moment a pay change becomes real, so it is the moment the previous
// setup is closed: the two writes are one transaction, and the guard on the UPDATE
// (status is still 'pending') is what stops two approvers both thinking they decided.
func (h *HRHandler) ApprovePaySetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadPaySetupDetail(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	if row.Status != "pending" {
		httpx.WriteError(w, http.StatusConflict,
			"only a pending pay change can be approved; this one is "+row.Status)
		return
	}

	// The person who asked cannot be the person who says yes (doc 16 rule 4). The one
	// permitted exception is the Owner of a one-person company, and because
	// chk_ps_not_self_approved forbids storing that user id twice, the approval is
	// recorded as NULL with the reason on the audit row.
	approver := sql.NullInt64{Int64: int64(scope.UserID), Valid: true}
	selfApproved := false
	if row.RequestedByUserID == scope.UserID {
		if scope.RoleCode != systemRoleOwner {
			httpx.WriteError(w, http.StatusConflict,
				"the person who requested a pay change cannot approve it; ask somebody else with hr.pay.approve")
			return
		}
		approver = sql.NullInt64{}
		selfApproved = true
	}

	employee, err := h.q.GetEmployeeByID(ctx, db.GetEmployeeByIDParams{
		CompanyID: scope.CompanyID, ID: row.EmployeeID})
	if err != nil {
		slog.ErrorContext(ctx, "approve pay setup: employee read failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if employee.Status == "terminated" || employee.Status == "inactive" {
		httpx.WriteError(w, http.StatusConflict,
			"this employee is no longer employed, so the change cannot be approved")
		return
	}

	// Read what approval is about to close before it is closed, so the audit line can
	// carry both ends of the change (doc 12).
	replaces, err := h.q.GetActivePaySetup(ctx, db.GetActivePaySetupParams{
		CompanyID: scope.CompanyID, EmployeeID: row.EmployeeID,
		AsOf:    dayBefore(row.EffectiveFrom),
		AsOfEnd: sql.NullTime{Time: dayBefore(row.EffectiveFrom), Valid: true}})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		slog.ErrorContext(ctx, "approve pay setup: previous setup read failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.SupersedePaySetupsBefore(ctx, db.SupersedePaySetupsBeforeParams{
			EffectiveTo:      sql.NullTime{Time: dayBefore(row.EffectiveFrom), Valid: true},
			CompanyID:        scope.CompanyID,
			EmployeeID:       row.EmployeeID,
			NewEffectiveFrom: row.EffectiveFrom,
		}); err != nil {
			return err
		}
		return q.ApprovePaySetup(ctx, db.ApprovePaySetupParams{
			ApprovedByUserID: approver,
			CompanyID:        scope.CompanyID,
			ID:               row.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "approve pay setup: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	updated, err := h.q.GetPaySetupDetail(ctx, db.GetPaySetupDetailParams{
		CompanyID: scope.CompanyID, PublicID: id})
	if err != nil {
		slog.ErrorContext(ctx, "approve pay setup: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	// A second approver who got here first wins and this one changes nothing, which is
	// exactly what it should look like from the outside: a conflict, not a success.
	if updated.Status != "active" {
		httpx.WriteError(w, http.StatusConflict,
			"this pay change has already been decided by somebody else")
		return
	}

	h.auditOf(r, scope, ActionPaySetupApprove, EntityPaySetup, publicID(row.PublicID),
		map[string]interface{}{
			"employee_id":    publicID(row.EmployeePublicID),
			"pay_basis":      row.PayBasis,
			"rate_basis":     row.RateBasis,
			"base_rate":      auditValue(row.BaseRate),
			"effective_from": dateOnly(row.EffectiveFrom),
			"status":         "pending -> active",
			"replaces":       paySetupSnapshot(replaces),
			"self_approved":  selfApproved,
		})

	httpx.WriteSuccess(w, http.StatusOK, paySetupView(updated, nil))
}

// CancelPaySetupRequest explains the withdrawal. It is optional: a pending change that
// was simply a mistake does not need a story invented for it.
type CancelPaySetupRequest struct {
	Reason string `json:"reason,omitempty"`
}

// CancelPaySetup POST /v1/hr/pay-setups/{public_id}/cancel
//
// A pending change is withdrawn and nothing else happens. An active one can only be
// withdrawn if no payslip has been built from it yet, and then the setup it superseded is
// reopened in the same transaction, because an employee cannot be left with no rate at
// all. Once a run item points at the row it is a record of what was paid, and the answer
// is a newer setup (doc 12).
func (h *HRHandler) CancelPaySetup(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadPaySetupDetail(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	if row.Status != "pending" && row.Status != "active" {
		httpx.WriteError(w, http.StatusConflict,
			"a pay setup that is "+row.Status+" cannot be cancelled")
		return
	}

	var req CancelPaySetupRequest
	if !decodeBody(w, r, &req) {
		return
	}
	reason, ok := optionalText(w, "reason", req.Reason, payReasonMaxLen)
	if !ok {
		return
	}

	// The reason column is written by CancelPaySetup's statement in the repo's existing
	// shape, which sets status and clears the end date. Cancelling an active row also
	// has to hand the employee back their previous rate, so both writes are one
	// transaction and a failure anywhere leaves the payroll exactly as it was.
	var reinstated uint64
	if row.Status == "active" {
		used, err := h.q.CountPaySetupRunItems(ctx, db.CountPaySetupRunItemsParams{
			CompanyID: scope.CompanyID, PaySetupID: row.ID})
		if err != nil {
			slog.ErrorContext(ctx, "cancel pay setup: run item count failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if used > 0 {
			httpx.WriteError(w, http.StatusConflict,
				"this rate has already been paid on "+strconv.FormatInt(used, 10)+
					" payslip(s); issue a new pay setup instead of cancelling this one")
			return
		}
		previous, err := h.q.GetPrecedingSupersededPaySetup(ctx, db.GetPrecedingSupersededPaySetupParams{
			CompanyID: scope.CompanyID, EmployeeID: row.EmployeeID})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "cancel pay setup: predecessor read failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if previous.ID != 0 {
			reinstated = previous.ID
		}
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.CancelPaySetup(ctx, db.CancelPaySetupParams{
			CompanyID: scope.CompanyID, ID: row.ID}); err != nil {
			return err
		}
		if reinstated != 0 {
			return q.ReinstatePaySetup(ctx, db.ReinstatePaySetupParams{
				CompanyID: scope.CompanyID, ID: reinstated})
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "cancel pay setup: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionPaySetupCancel, EntityPaySetup, publicID(row.PublicID),
		map[string]interface{}{
			"employee_id":        publicID(row.EmployeePublicID),
			"pay_basis":          row.PayBasis,
			"rate_basis":         row.RateBasis,
			"base_rate":          auditValue(row.BaseRate),
			"effective_from":     dateOnly(row.EffectiveFrom),
			"status":             row.Status + " -> cancelled",
			"reason":             auditValue(reason),
			"reinstate_setup_id": reinstated,
		})

	updated, err := h.q.GetPaySetupDetail(ctx, db.GetPaySetupDetailParams{
		CompanyID: scope.CompanyID, PublicID: id})
	if err != nil {
		slog.ErrorContext(ctx, "cancel pay setup: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, paySetupView(updated, nil))
}

// ---------------------------------------------------------------------------
// Field checks and rendering
// ---------------------------------------------------------------------------

// baseRateField enforces chk_ps_rate: a rate is required on the three time-based bases
// and is refused on the two work-measured ones, where the money comes from approved
// piecework entries or task milestones and a standing figure would be paid twice.
func baseRateField(w http.ResponseWriter, basis string, d decimalInput) (sql.NullString, bool) {
	if !hr.BasisNeedsRate(basis) {
		if d.present && d.value != "" {
			httpx.WriteBadRequest(w, "base_rate is not used when pay_basis is "+basis+
				" - the amount comes from approved work items, not a standing rate")
			return sql.NullString{}, false
		}
		return sql.NullString{}, true
	}
	if !d.present || d.value == "" {
		httpx.WriteBadRequest(w, "base_rate is required when pay_basis is "+basis)
		return sql.NullString{}, false
	}
	if err := checkMoney("base_rate", d); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return sql.NullString{}, false
	}
	if err := checkDecimalRange("base_rate", d.value, baseRateMin, ""); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return sql.NullString{}, false
	}
	return d.Null(), true
}

// currencyField reads the three-letter code. Anything else is a typo in a field that
// ends up on a bank payment file.
func currencyField(w http.ResponseWriter, value string) (string, bool) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if value == "" {
		return defaultCurrency, true
	}
	if !currencyPattern.MatchString(value) {
		httpx.WriteBadRequest(w, "currency must be a three-letter code such as MWK")
		return "", false
	}
	return value, true
}

// dayBefore is the last day a setup can cover when its replacement starts on from. It is
// computed in Go and not with DATE_SUB in the statement because the payroll engine and
// the API must agree on one arithmetic, written down in one place (doc 6).
func dayBefore(from time.Time) time.Time {
	return from.In(tenantLocation()).AddDate(0, 0, -1)
}

// periodStartError enforces doc line 72: a setup begins on the first day of a pay
// period, or on the day the contract itself began. The pay group's period_anchor is free
// text, so it is interpreted by prefix and an anchor this file does not understand is
// refused rather than waved through - accepting any date because the anchor was
// unrecognisable would be the rule silently not existing.
func periodStartError(group db.PayGroup, from, contractStart time.Time) error {
	local := from.In(tenantLocation())

	if dateOnly(from) == dateOnly(contractStart) {
		return nil
	}
	if group.Frequency == "per_task" {
		// A task is paid on the agreement's own schedule and has no period to start in.
		return nil
	}

	anchor := strings.ToLower(strings.TrimSpace(group.PeriodAnchor.String))
	if anchor == "" {
		return fmt.Errorf("effective_from has to be the first day of a pay period, but the pay group %s "+
			"has no period anchor recorded - set one on the pay group, or start this setup on the "+
			"contract's first day (%s)", group.Code, dateOnly(contractStart))
	}

	switch {
	case strings.HasPrefix(anchor, "month_start"):
		switch group.Frequency {
		case "fortnightly":
			if local.Day() == 1 || local.Day() == 15 {
				return nil
			}
			return fmt.Errorf("the pay group %s runs fortnightly from the start of the month, so "+
				"effective_from has to fall on the 1st or the 15th (not %s)",
				group.Code, dateOnly(from))
		default:
			if local.Day() == 1 {
				return nil
			}
			return fmt.Errorf("the pay group %s pays monthly from the first of the month, "+
				"so effective_from has to be the 1st (not %s)", group.Code, dateOnly(from))
		}
	case strings.HasPrefix(anchor, "week_"):
		want, ok := weekdayFromName(strings.TrimPrefix(anchor, "week_"))
		if !ok {
			return fmt.Errorf("the pay group %s has an unrecognised period anchor %q - "+
				"expected week_monday through week_sunday", group.Code, anchor)
		}
		if local.Weekday() == want {
			return nil
		}
		return fmt.Errorf("the pay group %s pays on a %s, so effective_from has to fall on a %s (not a %s)",
			group.Code, want, want, local.Weekday())
	}

	return fmt.Errorf("the pay group %s has an unrecognised period anchor %q - "+
		"expected month_start or week_monday through week_sunday", group.Code, anchor)
}

// weekdayFromName reads the weekday out of a period anchor. The seed writes
// week_monday, and the three-letter form is accepted because it is what a person types
// into a free-text field.
func weekdayFromName(name string) (time.Weekday, bool) {
	switch name {
	case "monday", "mon":
		return time.Monday, true
	case "tuesday", "tue":
		return time.Tuesday, true
	case "wednesday", "wed":
		return time.Wednesday, true
	case "thursday", "thu":
		return time.Thursday, true
	case "friday", "fri":
		return time.Friday, true
	case "saturday", "sat":
		return time.Saturday, true
	case "sunday", "sun":
		return time.Sunday, true
	}
	return time.Sunday, false
}

// monthlyEquivalent scales a rate to what it pays over a calendar month, which is the
// only basis on which a monthly salary, a daily wage and an hourly rate can be compared
// with one gazetted figure.
//
// The arithmetic is exact (big.Rat) for the same reason doc 17 rule 14 refuses a rounded
// rate: a minimum-wage test that rounds down can pass a setup that is short. Days and
// hours per month come from the contract, and 52/12 is the divisor doc line 476 gives
// for turning a week into a month.
func monthlyEquivalent(basis, rate string, workWeekDays int64, weeklyHours string) (*big.Rat, bool) {
	value, ok := new(big.Rat).SetString(strings.TrimSpace(rate))
	if !ok || workWeekDays <= 0 {
		return nil, false
	}

	switch basis {
	case hr.BasisMonthlySalary:
		return value, true
	case hr.BasisDailyWage:
		value.Mul(value, new(big.Rat).SetInt64(workWeekDays*52))
		value.Quo(value, new(big.Rat).SetInt64(12))
		return value, true
	case hr.BasisHourly:
		hours, ok := new(big.Rat).SetString(strings.TrimSpace(weeklyHours))
		if !ok {
			return nil, false
		}
		value.Mul(value, hours)
		value.Mul(value, new(big.Rat).SetInt64(52))
		value.Quo(value, new(big.Rat).SetInt64(12))
		return value, true
	}
	return nil, false
}

// minimumWageNotice measures a new setup against the floor in force on its first day.
//
// It returns the notice whenever the rate falls short, and blocked reports whether the
// company's setting refuses that outright or lets it through with a warning. 'off' and
// piece-rate and task-based pay are skipped here - doc line 74 puts those two checks at
// calculation time, when the work items are known. A floor with no published row is not
// a floor of zero, so it produces no notice either.
func (h *HRHandler) minimumWageNotice(ctx context.Context, enforce, basis, rate string,
	workWeekDays int64, weeklyHours string, effectiveFrom time.Time) (*MinimumWageNotice, bool, error) {

	if enforce == "off" || !hr.BasisNeedsRate(basis) {
		return nil, false, nil
	}
	actual, ok := monthlyEquivalent(basis, rate, workWeekDays, weeklyHours)
	if !ok {
		return nil, false, nil
	}

	row, err := h.q.GetEffectiveMinimumWage(ctx, db.GetEffectiveMinimumWageParams{
		Sector:  minimumWageSector,
		Area:    minimumWageArea,
		Period:  minimumWagePeriod,
		AsOf:    effectiveFrom,
		AsOfEnd: sql.NullTime{Time: effectiveFrom, Valid: true},
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}

	floor, ok := new(big.Rat).SetString(row.Amount)
	if !ok {
		return nil, false, nil
	}
	if actual.Cmp(floor) >= 0 {
		return nil, false, nil
	}

	return &MinimumWageNotice{
		Enforcement:   enforce,
		Period:        row.Period,
		Floor:         row.Amount,
		Actual:        actual.FloatString(2),
		EffectiveFrom: dateOnly(effectiveFrom),
		GazetteRef:    nullStr(row.GazetteRef),
	}, enforce == "block", nil
}

// loadPaySetupDetail reads one setup with the rows behind its foreign keys resolved.
func (h *HRHandler) loadPaySetupDetail(ctx context.Context, w http.ResponseWriter,
	companyID uint64, publicID []byte) (db.GetPaySetupDetailRow, bool) {

	row, err := h.q.GetPaySetupDetail(ctx, db.GetPaySetupDetailParams{
		CompanyID: companyID, PublicID: publicID})
	if err != nil {
		if !h.found(ctx, w, err, "pay setup") {
			return db.GetPaySetupDetailRow{}, false
		}
		slog.ErrorContext(ctx, "pay setup: read failed", "error", err)
		httpx.WriteInternalError(w)
		return db.GetPaySetupDetailRow{}, false
	}
	return row, true
}

// paySetupView renders one resolved setup.
func paySetupView(row db.GetPaySetupDetailRow, notice *MinimumWageNotice) PaySetupView {
	return PaySetupView{
		PaySetupListView: PaySetupListView{
			PublicID:           publicID(row.PublicID),
			EmployeeID:         publicID(row.EmployeePublicID),
			EmployeeNumber:     row.EmployeeNumber,
			EmployeeName:       employeeName(row.FirstName, sql.NullString{}, row.LastName),
			ContractID:         nullPublicID(row.ContractPublicID),
			ContractNumber:     nullStr(row.ContractNumber),
			PayGroupID:         publicID(row.PayGroupPublicID),
			PayGroupCode:       row.PayGroupCode,
			PayGroupName:       row.PayGroupName,
			PayBasis:           row.PayBasis,
			RateBasis:          row.RateBasis,
			PayFrequency:       row.PayFrequency,
			BaseRate:           nullStr(row.BaseRate),
			Currency:           row.Currency,
			OvertimeEligible:   row.OvertimeEligible,
			PaidPublicHolidays: row.PaidPublicHolidays,
			IsPensionable:      row.IsPensionable,
			PensionFundID:      nullPublicID(row.PensionFundPublicID),
			PensionFundName:    nullStr(row.PensionFundName),
			EffectiveFrom:      dateOnly(row.EffectiveFrom),
			EffectiveTo:        nullDateOnly(row.EffectiveTo),
			Status:             row.Status,
			Reason:             nullStr(row.Reason),
			RequestedByEmail:   nullStr(row.RequestedByEmail),
			ApprovedByEmail:    nullStr(row.ApprovedByEmail),
			ApprovedAt:         nullTimeRFC3339(row.ApprovedAt),
			CreatedAt:          timeRFC3339(row.CreatedAt),
			UpdatedAt:          timeRFC3339(row.UpdatedAt),
		},
		FirstName:       row.FirstName,
		LastName:        row.LastName,
		PayPeriodAnchor: nullStr(row.PayGroupPeriodAnchor),
		MinimumWage:     notice,
	}
}

// paySetupSnapshot is the "old value" half of the pay-change audit row (doc 12). An
// employee's first setup has nothing to report, which is why the zero row renders as
// nil and not as a pile of empty fields.
func paySetupSnapshot(row db.EmployeePaySetup) interface{} {
	if row.ID == 0 {
		return nil
	}
	return map[string]interface{}{
		"pay_basis":      row.PayBasis,
		"rate_basis":     row.RateBasis,
		"base_rate":      auditValue(row.BaseRate),
		"effective_from": dateOnly(row.EffectiveFrom),
		"effective_to":   auditValue(nullDateOnly(row.EffectiveTo)),
	}
}
