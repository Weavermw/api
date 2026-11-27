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

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hr"
	"github.com/konzani/buildflow/internal/httpx"
)

// Leave types: the rules behind a leave balance (doc 5.6, 7, 11).
//
// A leave type is not a label, it is a small piece of payroll logic the company is
// allowed to own: whether the days are paid and at what percentage, whether the
// entitlement is a fixed number or read off the contract's working week, whether it
// accrues monthly or arrives whole at the start of the leave year, what length of
// absence has to be evidenced, and who is allowed to take it at all. The engine and the
// balance screen both read these columns rather than carrying the answers in code, so a
// company that agrees a better maternity arrangement with its staff changes a row instead
// of waiting for a release.
//
// Four rules shape this file.
//
// The four statutory types (ANNUAL, SICK_FULL, SICK_HALF, MATERNITY) carry
// is_statutory = 1, which is read here as "the Act sets the floor". Their entitlement and
// pay percentage may be raised above what the platform seeded and not below it, their
// entitlement rule may not be switched off (ANNUAL is 15 or 18 days because it is worked
// out from the contract, and a company cannot make that a fixed zero), and they cannot be
// deactivated - a business with no annual leave type on file cannot book annual leave,
// which is not a choice it gets to make. is_statutory is never a request field: a tenant
// cannot mint a type the law owes its staff.
//
// A type is never deleted. leave_requests point at it ON DELETE RESTRICT and a person's
// ledger has to keep making sense years after the rule was changed, so retiring one is
// is_active = false and that is the only option the API offers.
//
// The cross-column rules the CHECK constraints impose are refused here first, in words:
// a paid type must pay something (chk_lt_pay), an unpaid one must pay nothing rather than
// pretend to, a type with no entitlement rule cannot hold an entitlement, and a
// certificate requirement that is switched off cannot also be timed.
//
// Percentages and day counts are text all the way through. pay_percent is DECIMAL(5,2)
// and the two day columns DECIMAL(6,2), and a half-day of annual leave (15.50) is a
// figure the balance arithmetic depends on, so none of them may pass through float64 on
// the way in (doc 17 rule 14).

// leavePayPercentPattern is the shape DECIMAL(5,2) holds. chk_lt_pay_percent bounds it
// to 0-100; this bounds it to what the column can store at all.
var leavePayPercentPattern = regexp.MustCompile(`^\d{1,3}(\.\d{1,2})?$`)

// leaveDaysPattern is the shape DECIMAL(6,2) holds, which is what both annual leave
// entitlement and the carry-over ceiling are.
var leaveDaysPattern = regexp.MustCompile(`^\d{1,4}(\.\d{1,2})?$`)

const (
	leaveCodeMaxLen = 30
	leaveNameMaxLen = 100

	// The seed's own figures, restated only as the names the messages use.
	leavePercentMin  = "0"
	leavePercentMax  = "100"
	leavePercentFull = "100.00"
	leavePercentZero = "0.00"
	leaveDaysMin     = "0"
	serviceMonthsMax = 600
	documentDaysMax  = 365
)

// checkLeavePercent validates an optional pay percentage against both the column's
// scale and the CHECK constraint's range.
func checkLeavePercent(field string, d decimalInput) error {
	if !d.present || d.value == "" {
		return nil
	}
	if !leavePayPercentPattern.MatchString(d.value) {
		return fmt.Errorf("%s must be a percentage with at most two decimal places", field)
	}
	return checkDecimalRange(field, d.value, leavePercentMin, leavePercentMax)
}

// checkLeaveDays validates an optional day count. Half days are legitimate, so the
// scale is two and not zero.
func checkLeaveDays(field string, d decimalInput) error {
	if !d.present || d.value == "" {
		return nil
	}
	if !leaveDaysPattern.MatchString(d.value) {
		return fmt.Errorf("%s must be a number of days with at most two decimal places", field)
	}
	return checkDecimalRange(field, d.value, leaveDaysMin, "")
}

// leaveTypeCode reads and validates a leave code. It is the same shape as a pay
// component code because both are short upper-case identifiers a payslip and a leave
// form have to print without wrapping.
func leaveTypeCode(w http.ResponseWriter, field, raw string) (string, bool) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if !payCodePattern.MatchString(code) {
		httpx.WriteBadRequest(w, field+" must be 2 to "+strconv.Itoa(leaveCodeMaxLen)+
			" characters of A-Z, 0-9 and underscore, starting with a letter")
		return "", false
	}
	return code, true
}

func entitlementRuleField(w http.ResponseWriter, field, value string) (string, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "fixed", true
	}
	if !hr.ValidEntitlementRule(value) {
		httpx.WriteBadRequest(w, field+" must be one of "+strings.Join(hr.ValidEntitlementRules, ", "))
		return "", false
	}
	return value, true
}

func leaveAccrualField(w http.ResponseWriter, field, value string) (string, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "annual", true
	}
	if !hr.ValidAccrual(value) {
		httpx.WriteBadRequest(w, field+" must be one of "+strings.Join(hr.ValidAccruals, ", "))
		return "", false
	}
	return value, true
}

// genderRestrictionField reads the one column that decides who can book the type. An
// empty value means everybody, which is what seven of the eight seeded types are.
func genderRestrictionField(w http.ResponseWriter, value string) (sql.NullString, bool) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return sql.NullString{}, true
	}
	if !hr.ValidGenderRestriction(value) {
		httpx.WriteBadRequest(w, "gender_restriction must be one of "+
			strings.Join(hr.ValidGenderRestrictions, ", "))
		return sql.NullString{}, false
	}
	return sql.NullString{String: value, Valid: true}, true
}

// serviceMonthsField reads the qualifying period. Absent or zero both mean "no waiting",
// which is why zero collapses to NULL instead of storing a rule that says nothing.
func serviceMonthsField(w http.ResponseWriter, field string, value *int32) (sql.NullInt32, bool) {
	if value == nil {
		return sql.NullInt32{}, true
	}
	if *value < 0 || *value > serviceMonthsMax {
		httpx.WriteBadRequest(w, field+" must be between 0 and "+strconv.Itoa(serviceMonthsMax)+
			" months")
		return sql.NullInt32{}, false
	}
	if *value == 0 {
		return sql.NullInt32{}, true
	}
	return sql.NullInt32{Int32: *value, Valid: true}, true
}

// documentDaysField reads after how many days a certificate is demanded. A number on a
// type that asks for no certificate is a rule nobody can act on, so it is refused rather
// than quietly stored.
func documentDaysField(w http.ResponseWriter, field string, requires bool, value *int32) (sql.NullInt32, bool) {
	if value == nil {
		return sql.NullInt32{}, true
	}
	if !requires {
		httpx.WriteBadRequest(w, field+" only means something on a type that requires a document")
		return sql.NullInt32{}, false
	}
	if *value < 0 || *value > documentDaysMax {
		httpx.WriteBadRequest(w, field+" must be between 0 and "+strconv.Itoa(documentDaysMax)+
			" days")
		return sql.NullInt32{}, false
	}
	return sql.NullInt32{Int32: *value, Valid: true}, true
}

// ---------------------------------------------------------------------------
// The rules that span two columns
// ---------------------------------------------------------------------------

// leaveTypeFields is one whole set of the rule columns, gathered so the cross-column
// checks can be written once and shared by POST and PATCH. A PATCH merges onto the
// stored row and then runs the same check, which is what stops a two-request edit
// (set is_paid to false, then set pay_percent) from putting a row on file that the
// database would have refused.
type leaveTypeFields struct {
	IsPaid            bool
	PayPercent        string
	EntitlementDays   sql.NullString
	EntitlementRule   string
	Accrual           string
	MinServiceMonths  sql.NullInt32
	CarryOverMaxDays  sql.NullString
	CountWeekends     bool
	RequiresDocument  bool
	DocumentAfterDays sql.NullInt32
	GenderRestriction sql.NullString
	IsActive          bool
	SortOrder         int32
}

// leaveTypeRuleError is the CHECK constraint set spoken in user words.
//
// chk_lt_pay says an unpaid type cannot pay a percentage, which reads better as two
// instructions than as one constraint name: a paid type has to pay something, and an
// unpaid one has to pay nothing at all. The rest are the pairs that would otherwise
// store a rule nobody could act on - an entitlement with no rule to apply it, a
// certificate timer on a type that asks for no certificate, a carry-over ceiling on a
// balance that never accumulates.
func leaveTypeRuleError(f leaveTypeFields) error {
	if f.IsPaid && !decimalLess(leavePercentZero, f.PayPercent) {
		return errors.New("a paid leave type must pay something: set pay_percent above 0, or mark the type unpaid")
	}
	if !f.IsPaid && decimalLess(leavePercentZero, f.PayPercent) {
		return errors.New("an unpaid leave type cannot pay a percentage: set pay_percent to 0")
	}
	if f.EntitlementRule == "none" && f.EntitlementDays.Valid {
		return errors.New("annual_entitlement_days only means something when entitlement_rule is fixed or by_work_week")
	}
	if f.EntitlementRule != "none" && !f.EntitlementDays.Valid {
		return errors.New("annual_entitlement_days is required while entitlement_rule is " + f.EntitlementRule)
	}
	if !f.RequiresDocument && f.DocumentAfterDays.Valid {
		return errors.New("document_after_days only means something when requires_document is on")
	}
	if f.Accrual == "none" && f.CarryOverMaxDays.Valid {
		return errors.New("carry_over_max_days only means something on a type that accrues")
	}
	return nil
}

// statutoryLeaveFloor refuses a change that takes a type the Act sets a minimum for
// below what the platform seeded it with, and refuses the two structural changes that
// would stop the engine being able to work the entitlement out at all.
//
// The floor comes from hr.SeedLeaveTypes rather than being typed out again here, so the
// list of what the law gives stays in the one file that already had to write it down.
func statutoryLeaveFloor(code string, before db.LeaveType, after leaveTypeFields) error {
	seed, ok := hr.SeedLeaveType(code)
	if !ok {
		// A statutory row whose code is not in the seed list is a data problem, not
		// a user error, and refusing the write on a guess about the floor would be
		// the worse of the two mistakes.
		return nil
	}
	if after.EntitlementRule != before.EntitlementRule {
		return fmt.Errorf("%s is a statutory leave type: its entitlement_rule is set by the Act and cannot be changed", code)
	}
	if seed.PayPercent != "" && decimalLess(after.PayPercent, seed.PayPercent) {
		return fmt.Errorf("%s cannot pay below %s%% - that is what the Act gives", code, seed.PayPercent)
	}
	if seed.EntitlementDays != "" && after.EntitlementDays.Valid &&
		decimalLess(after.EntitlementDays.String, seed.EntitlementDays) {
		return fmt.Errorf("%s cannot be set below %s days - that is the statutory entitlement",
			code, seed.EntitlementDays)
	}
	if seed.EntitlementDays != "" && !after.EntitlementDays.Valid {
		return fmt.Errorf("%s must keep its "+seed.EntitlementDays+" day statutory entitlement", code)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Views
// ---------------------------------------------------------------------------

// LeaveTypeView is one leave rule. The count is what makes a row safe to retire, and
// the option lists travel on the collection response so a settings screen builds its
// pickers from what the database actually accepts rather than from its own copy.
type LeaveTypeView struct {
	PublicID              string `json:"public_id"`
	Code                  string `json:"code"`
	Name                  string `json:"name"`
	IsPaid                bool   `json:"is_paid"`
	PayPercent            string `json:"pay_percent"`
	AnnualEntitlementDays any    `json:"annual_entitlement_days"`
	EntitlementRule       string `json:"entitlement_rule"`
	Accrual               string `json:"accrual"`
	MinServiceMonths      any    `json:"min_service_months"`
	CarryOverMaxDays      any    `json:"carry_over_max_days"`
	CountWeekends         bool   `json:"count_weekends"`
	RequiresDocument      bool   `json:"requires_document"`
	DocumentAfterDays     any    `json:"document_after_days"`
	GenderRestriction     any    `json:"gender_restriction"`
	IsStatutory           bool   `json:"is_statutory"`
	IsActive              bool   `json:"is_active"`
	SortOrder             int32  `json:"sort_order"`
	ApprovedRequests      int64  `json:"approved_requests"`
	CreatedAt             string `json:"created_at"`
	UpdatedAt             string `json:"updated_at"`
}

// leaveTypeView renders a stored row with the one figure the list computes inline.
func leaveTypeView(row db.LeaveType, approvedRequests int64) LeaveTypeView {
	return LeaveTypeView{
		PublicID:              publicID(row.PublicID),
		Code:                  row.Code,
		Name:                  row.Name,
		IsPaid:                row.IsPaid,
		PayPercent:            row.PayPercent,
		AnnualEntitlementDays: nullStr(row.AnnualEntitlementDays),
		EntitlementRule:       row.EntitlementRule,
		Accrual:               row.Accrual,
		MinServiceMonths:      nullInt32(row.MinServiceMonths),
		CarryOverMaxDays:      nullStr(row.CarryOverMaxDays),
		CountWeekends:         row.CountWeekends,
		RequiresDocument:      row.RequiresDocument,
		DocumentAfterDays:     nullInt32(row.DocumentAfterDays),
		GenderRestriction:     nullStr(row.GenderRestriction),
		IsStatutory:           row.IsStatutory,
		IsActive:              row.IsActive,
		SortOrder:             row.SortOrder,
		ApprovedRequests:      approvedRequests,
		CreatedAt:             timeRFC3339(row.CreatedAt),
		UpdatedAt:             timeRFC3339(row.UpdatedAt),
	}
}

// leaveTypeFilterOptions is the picker contents for a leave rule form.
func leaveTypeFilterOptions() map[string][]string {
	return map[string][]string{
		"entitlement_rules":   hr.ValidEntitlementRules,
		"accruals":            hr.ValidAccruals,
		"gender_restrictions": hr.ValidGenderRestrictions,
	}
}

// ---------------------------------------------------------------------------
// Reading
// ---------------------------------------------------------------------------

// ListLeaveTypes GET /v1/hr/leave-types?status=&limit=&offset=
func (h *HRHandler) ListLeaveTypes(w http.ResponseWriter, r *http.Request) {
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

	total, err := h.q.CountLeaveTypes(ctx, db.CountLeaveTypesParams{
		CompanyID: scope.CompanyID,
		Status:    status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list leave types: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListLeaveTypes(ctx, db.ListLeaveTypesParams{
		CompanyID: scope.CompanyID,
		Status:    status,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list leave types: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]LeaveTypeView, 0, len(rows))
	for _, row := range rows {
		views = append(views, LeaveTypeView{
			PublicID:              publicID(row.PublicID),
			Code:                  row.Code,
			Name:                  row.Name,
			IsPaid:                row.IsPaid,
			PayPercent:            row.PayPercent,
			AnnualEntitlementDays: nullStr(row.AnnualEntitlementDays),
			EntitlementRule:       row.EntitlementRule,
			Accrual:               row.Accrual,
			MinServiceMonths:      nullInt32(row.MinServiceMonths),
			CarryOverMaxDays:      nullStr(row.CarryOverMaxDays),
			CountWeekends:         row.CountWeekends,
			RequiresDocument:      row.RequiresDocument,
			DocumentAfterDays:     nullInt32(row.DocumentAfterDays),
			GenderRestriction:     nullStr(row.GenderRestriction),
			IsStatutory:           row.IsStatutory,
			IsActive:              row.IsActive,
			SortOrder:             row.SortOrder,
			ApprovedRequests:      row.ApprovedRequests,
			CreatedAt:             timeRFC3339(row.CreatedAt),
			UpdatedAt:             timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{
		"leave_types": views,
		"options":     leaveTypeFilterOptions(),
	}, httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetLeaveType GET /v1/hr/leave-types/{public_id}
//
// The detail read is what a leave-request form needs rather than the list: the
// entitlement rule and the certificate requirement decide what the form asks for, and
// reading them straight after somebody picked the type is the only way the number of
// days shown is the number the balance will be written from.
func (h *HRHandler) GetLeaveType(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadLeaveType(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	h.writeLeaveType(ctx, w, http.StatusOK, row)
}

// writeLeaveType renders one stored type with its approved-request count, which is the
// only figure the stored row does not carry.
func (h *HRHandler) writeLeaveType(ctx context.Context, w http.ResponseWriter, status int, row db.LeaveType) {
	approved, err := h.q.CountLeaveTypeApprovedRequests(ctx, db.CountLeaveTypeApprovedRequestsParams{
		CompanyID: row.CompanyID, LeaveTypeID: row.ID})
	if err != nil {
		slog.ErrorContext(ctx, "leave type: request count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, status, leaveTypeView(row, approved))
}

// ---------------------------------------------------------------------------
// Writing
// ---------------------------------------------------------------------------

// CreateLeaveTypeRequest is a new leave rule. is_statutory is deliberately not a
// field, for the same reason is_system is not one on a pay component: a tenant cannot
// mint a type the law is responsible for, and the four it could mint are already seeded.
type CreateLeaveTypeRequest struct {
	Code              string       `json:"code"`
	Name              string       `json:"name"`
	IsPaid            *bool        `json:"is_paid,omitempty"`
	PayPercent        decimalInput `json:"pay_percent"`
	EntitlementDays   decimalInput `json:"annual_entitlement_days"`
	EntitlementRule   string       `json:"entitlement_rule,omitempty"`
	Accrual           string       `json:"accrual,omitempty"`
	MinServiceMonths  *int32       `json:"min_service_months,omitempty"`
	CarryOverMaxDays  decimalInput `json:"carry_over_max_days"`
	CountWeekends     bool         `json:"count_weekends,omitempty"`
	RequiresDocument  bool         `json:"requires_document,omitempty"`
	DocumentAfterDays *int32       `json:"document_after_days,omitempty"`
	GenderRestriction string       `json:"gender_restriction,omitempty"`
	SortOrder         *int32       `json:"sort_order,omitempty"`
}

// CreateLeaveType POST /v1/hr/leave-types
func (h *HRHandler) CreateLeaveType(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreateLeaveTypeRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code, ok := leaveTypeCode(w, "code", req.Code)
	if !ok {
		return
	}
	name, ok := orgName(w, "name", req.Name, leaveNameMaxLen)
	if !ok {
		return
	}
	rule, ok := entitlementRuleField(w, "entitlement_rule", req.EntitlementRule)
	if !ok {
		return
	}
	accrual, ok := leaveAccrualField(w, "accrual", req.Accrual)
	if !ok {
		return
	}
	if err := checkLeavePercent("pay_percent", req.PayPercent); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if err := checkLeaveDays("annual_entitlement_days", req.EntitlementDays); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	if err := checkLeaveDays("carry_over_max_days", req.CarryOverMaxDays); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	serviceMonths, ok := serviceMonthsField(w, "min_service_months", req.MinServiceMonths)
	if !ok {
		return
	}
	carryOver := req.CarryOverMaxDays.Null()
	documentDays, ok := documentDaysField(w, "document_after_days", req.RequiresDocument, req.DocumentAfterDays)
	if !ok {
		return
	}
	gender, ok := genderRestrictionField(w, req.GenderRestriction)
	if !ok {
		return
	}
	sortOrder, ok := componentSortOrderField(w, req.SortOrder)
	if !ok {
		return
	}

	// The two defaults the columns carry, restated here so the rule check below runs on
	// the row that is actually going to be written rather than on a half-filled one.
	isPaid := true
	if req.IsPaid != nil {
		isPaid = *req.IsPaid
	}
	payPercent := req.PayPercent.String()
	if payPercent == "" {
		if isPaid {
			payPercent = leavePercentFull
		} else {
			payPercent = leavePercentZero
		}
	}

	fields := leaveTypeFields{
		IsPaid:            isPaid,
		PayPercent:        payPercent,
		EntitlementDays:   req.EntitlementDays.Null(),
		EntitlementRule:   rule,
		Accrual:           accrual,
		MinServiceMonths:  serviceMonths,
		CarryOverMaxDays:  carryOver,
		CountWeekends:     req.CountWeekends,
		RequiresDocument:  req.RequiresDocument,
		DocumentAfterDays: documentDays,
		GenderRestriction: gender,
		IsActive:          true,
		SortOrder:         sortOrder,
	}
	if err := leaveTypeRuleError(fields); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	if err := h.leaveTypeCodeFree(ctx, w, scope.CompanyID, code); err != nil {
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	result, err := h.q.InsertLeaveType(ctx, db.InsertLeaveTypeParams{
		PublicID:              publicIDBytes,
		CompanyID:             scope.CompanyID,
		Code:                  code,
		Name:                  name,
		IsPaid:                fields.IsPaid,
		PayPercent:            fields.PayPercent,
		AnnualEntitlementDays: fields.EntitlementDays,
		EntitlementRule:       fields.EntitlementRule,
		Accrual:               fields.Accrual,
		MinServiceMonths:      fields.MinServiceMonths,
		CarryOverMaxDays:      fields.CarryOverMaxDays,
		CountWeekends:         fields.CountWeekends,
		RequiresDocument:      fields.RequiresDocument,
		DocumentAfterDays:     fields.DocumentAfterDays,
		GenderRestriction:     fields.GenderRestriction,
		IsStatutory:           false,
		IsActive:              fields.IsActive,
		SortOrder:             fields.SortOrder,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create leave type: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	id, err := lastInsertID(result)
	if err != nil {
		slog.ErrorContext(ctx, "create leave type: id unreadable", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionLeaveTypeCreate, EntityLeaveType, publicID(publicIDBytes),
		map[string]interface{}{
			"code":                    code,
			"name":                    name,
			"is_paid":                 fields.IsPaid,
			"pay_percent":             fields.PayPercent,
			"annual_entitlement_days": auditValue(fields.EntitlementDays),
			"entitlement_rule":        fields.EntitlementRule,
			"accrual":                 fields.Accrual,
		})

	row, err := h.q.GetLeaveTypeByID(ctx, db.GetLeaveTypeByIDParams{
		CompanyID: scope.CompanyID, ID: id})
	if err != nil {
		slog.ErrorContext(ctx, "create leave type: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.writeLeaveType(ctx, w, http.StatusCreated, row)
}

// UpdateLeaveTypeRequest patches a leave rule. As everywhere else in Phase 3 a code is
// permanent once issued - requests and ledger rows already point at the type it belongs
// to - so it is not a field.
type UpdateLeaveTypeRequest struct {
	Name              *string       `json:"name,omitempty"`
	IsPaid            *bool         `json:"is_paid,omitempty"`
	PayPercent        *decimalInput `json:"pay_percent,omitempty"`
	EntitlementDays   *decimalInput `json:"annual_entitlement_days,omitempty"`
	EntitlementRule   *string       `json:"entitlement_rule,omitempty"`
	Accrual           *string       `json:"accrual,omitempty"`
	MinServiceMonths  *int32Input   `json:"min_service_months,omitempty"`
	CarryOverMaxDays  *decimalInput `json:"carry_over_max_days,omitempty"`
	CountWeekends     *bool         `json:"count_weekends,omitempty"`
	RequiresDocument  *bool         `json:"requires_document,omitempty"`
	DocumentAfterDays *int32Input   `json:"document_after_days,omitempty"`
	GenderRestriction *string       `json:"gender_restriction,omitempty"`
	IsActive          *bool         `json:"is_active,omitempty"`
	SortOrder         *int32        `json:"sort_order,omitempty"`
}

// UpdateLeaveType PATCH /v1/hr/leave-types/{public_id}
//
// The write is a whole-row UPDATE: the handler loads the row, applies only what the
// caller sent, runs the cross-column rules over the result and writes all of it back.
// That order matters here more than anywhere else in Phase 3, because a leave rule is a
// set of columns that only make sense together - is_paid and pay_percent, entitlement_day
// and entitlement_rule, requires_document and document_after_days - and validating the
// patch on its own would let two separately legal requests add up to a row the database
// would refuse.
func (h *HRHandler) UpdateLeaveType(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, ok := h.loadLeaveType(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	var req UpdateLeaveTypeRequest
	if !decodeBody(w, r, &req) {
		return
	}

	fields := leaveTypeFields{
		IsPaid:            row.IsPaid,
		PayPercent:        row.PayPercent,
		EntitlementDays:   row.AnnualEntitlementDays,
		EntitlementRule:   row.EntitlementRule,
		Accrual:           row.Accrual,
		MinServiceMonths:  row.MinServiceMonths,
		CarryOverMaxDays:  row.CarryOverMaxDays,
		CountWeekends:     row.CountWeekends,
		RequiresDocument:  row.RequiresDocument,
		DocumentAfterDays: row.DocumentAfterDays,
		GenderRestriction: row.GenderRestriction,
		IsActive:          row.IsActive,
		SortOrder:         row.SortOrder,
	}
	name := row.Name

	if req.Name != nil {
		value, ok := orgName(w, "name", *req.Name, leaveNameMaxLen)
		if !ok {
			return
		}
		name = value
	}
	if req.IsPaid != nil {
		fields.IsPaid = *req.IsPaid
	}
	if req.PayPercent != nil {
		if err := checkLeavePercent("pay_percent", *req.PayPercent); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		if req.PayPercent.present && req.PayPercent.value != "" {
			fields.PayPercent = req.PayPercent.String()
		}
	}
	if req.EntitlementRule != nil {
		value, ok := entitlementRuleField(w, "entitlement_rule", *req.EntitlementRule)
		if !ok {
			return
		}
		fields.EntitlementRule = value
	}
	if req.EntitlementDays != nil {
		if err := checkLeaveDays("annual_entitlement_days", *req.EntitlementDays); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		fields.EntitlementDays = req.EntitlementDays.Null()
	}
	if req.Accrual != nil {
		value, ok := leaveAccrualField(w, "accrual", *req.Accrual)
		if !ok {
			return
		}
		fields.Accrual = value
	}
	if req.MinServiceMonths != nil {
		value, ok := patchServiceMonths(w, "min_service_months", *req.MinServiceMonths)
		if !ok {
			return
		}
		fields.MinServiceMonths = value
	}
	if req.CarryOverMaxDays != nil {
		if err := checkLeaveDays("carry_over_max_days", *req.CarryOverMaxDays); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		fields.CarryOverMaxDays = req.CarryOverMaxDays.Null()
	}
	if req.CountWeekends != nil {
		fields.CountWeekends = *req.CountWeekends
	}
	if req.RequiresDocument != nil {
		fields.RequiresDocument = *req.RequiresDocument
		if !fields.RequiresDocument {
			// Switching the requirement off takes its timer with it, or the row would
			// hold a number of days nobody is ever asked to prove.
			fields.DocumentAfterDays = sql.NullInt32{}
		}
	}
	if req.DocumentAfterDays != nil {
		value, ok := patchServiceMonths(w, "document_after_days", *req.DocumentAfterDays)
		if !ok {
			return
		}
		if value.Valid && !fields.RequiresDocument {
			httpx.WriteBadRequest(w,
				"document_after_days only means something when requires_document is on")
			return
		}
		fields.DocumentAfterDays = value
	}
	if req.GenderRestriction != nil {
		value, ok := genderRestrictionField(w, *req.GenderRestriction)
		if !ok {
			return
		}
		fields.GenderRestriction = value
	}
	if req.IsActive != nil {
		fields.IsActive = *req.IsActive
	}
	if req.SortOrder != nil {
		value, ok := componentSortOrderField(w, req.SortOrder)
		if !ok {
			return
		}
		fields.SortOrder = value
	}

	// An unpaid type that never had a percentage written on purpose: switching
	// is_paid is the common case, and the percentage has to follow it rather than
	// stay at whatever the row was born with.
	if req.IsPaid != nil && req.PayPercent == nil {
		if fields.IsPaid && !decimalLess(leavePercentZero, fields.PayPercent) {
			fields.PayPercent = leavePercentFull
		}
		if !fields.IsPaid {
			fields.PayPercent = leavePercentZero
		}
	}

	if err := leaveTypeRuleError(fields); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	if row.IsStatutory {
		if !fields.IsActive {
			httpx.WriteError(w, http.StatusConflict,
				row.Code+" is a statutory leave type and cannot be switched off; "+
					"set its entitlement to 0 days if the company grants more than the Act")
			return
		}
		if err := statutoryLeaveFloor(row.Code, row, fields); err != nil {
			httpx.WriteError(w, http.StatusConflict, err.Error())
			return
		}
	}

	if err := h.q.UpdateLeaveType(ctx, db.UpdateLeaveTypeParams{
		Code:                  row.Code,
		Name:                  name,
		IsPaid:                fields.IsPaid,
		PayPercent:            fields.PayPercent,
		AnnualEntitlementDays: fields.EntitlementDays,
		EntitlementRule:       fields.EntitlementRule,
		Accrual:               fields.Accrual,
		MinServiceMonths:      fields.MinServiceMonths,
		CarryOverMaxDays:      fields.CarryOverMaxDays,
		CountWeekends:         fields.CountWeekends,
		RequiresDocument:      fields.RequiresDocument,
		DocumentAfterDays:     fields.DocumentAfterDays,
		GenderRestriction:     fields.GenderRestriction,
		IsActive:              fields.IsActive,
		SortOrder:             fields.SortOrder,
		CompanyID:             scope.CompanyID,
		ID:                    row.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "update leave type: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionLeaveTypeUpdate, EntityLeaveType, publicID(row.PublicID),
		leaveTypeChanges(row, name, fields))

	updated, err := h.q.GetLeaveTypeByID(ctx, db.GetLeaveTypeByIDParams{
		CompanyID: scope.CompanyID, ID: row.ID})
	if err != nil {
		slog.ErrorContext(ctx, "update leave type: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.writeLeaveType(ctx, w, http.StatusOK, updated)
}

// patchServiceMonths reads an optional whole number that may be sent as null to clear.
// It bounds the value the same way the create path does, because a PATCH that stores
// 4 000 months of qualifying service is the same nonsense as a POST that tries it.
func patchServiceMonths(w http.ResponseWriter, field string, value int32Input) (sql.NullInt32, bool) {
	if !value.present || value.null {
		return sql.NullInt32{}, true
	}
	if value.value < 0 {
		httpx.WriteBadRequest(w, field+" cannot be negative")
		return sql.NullInt32{}, false
	}
	// min_service_months is INT UNSIGNED and document_after_days is too, but the two
	// numbers answer different questions and only one of them is ever large, so the
	// wider of the two bounds is the only one worth enforcing here.
	if field == "min_service_months" && value.value > serviceMonthsMax {
		httpx.WriteBadRequest(w, field+" must be between 0 and "+
			strconv.Itoa(serviceMonthsMax)+" months")
		return sql.NullInt32{}, false
	}
	if field == "document_after_days" && value.value > documentDaysMax {
		httpx.WriteBadRequest(w, field+" must be between 0 and "+
			strconv.Itoa(documentDaysMax)+" days")
		return sql.NullInt32{}, false
	}
	if value.value == 0 && field == "min_service_months" {
		return sql.NullInt32{}, true
	}
	return sql.NullInt32{Int32: value.value, Valid: true}, true
}

// leaveTypeCodeFree is the same courtesy the other lists extend to their unique
// (company_id, code) index: a duplicate is a sentence, not a driver error.
func (h *HRHandler) leaveTypeCodeFree(ctx context.Context, w http.ResponseWriter, companyID uint64, code string) error {
	taken, err := h.q.CountLeaveTypesNamedCode(ctx, db.CountLeaveTypesNamedCodeParams{
		CompanyID: companyID, Code: code})
	if err != nil {
		slog.ErrorContext(ctx, "leave type: code check failed", "error", err)
		httpx.WriteInternalError(w)
		return err
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict, "a leave type called "+code+" already exists")
		return errors.New("code taken")
	}
	return nil
}

// leaveTypeChanges is the audit diff. Every rule column is in it, because the difference
// between two balances at the end of a leave year is exactly the kind of thing somebody
// asks about six months later (doc 12).
func leaveTypeChanges(before db.LeaveType, name string, after leaveTypeFields) map[string]interface{} {
	changed := map[string]interface{}{}
	add := func(field string, oldValue, newValue interface{}) {
		from, to := auditValue(oldValue), auditValue(newValue)
		if fmt.Sprint(from) != fmt.Sprint(to) {
			changed[field] = map[string]interface{}{"from": from, "to": to}
		}
	}

	add("name", before.Name, name)
	add("is_paid", before.IsPaid, after.IsPaid)
	add("pay_percent", before.PayPercent, after.PayPercent)
	add("annual_entitlement_days", before.AnnualEntitlementDays, after.EntitlementDays)
	add("entitlement_rule", before.EntitlementRule, after.EntitlementRule)
	add("accrual", before.Accrual, after.Accrual)
	add("min_service_months", before.MinServiceMonths, after.MinServiceMonths)
	add("carry_over_max_days", before.CarryOverMaxDays, after.CarryOverMaxDays)
	add("count_weekends", before.CountWeekends, after.CountWeekends)
	add("requires_document", before.RequiresDocument, after.RequiresDocument)
	add("document_after_days", before.DocumentAfterDays, after.DocumentAfterDays)
	add("gender_restriction", before.GenderRestriction, after.GenderRestriction)
	add("is_active", before.IsActive, after.IsActive)
	add("sort_order", before.SortOrder, after.SortOrder)

	return changed
}
