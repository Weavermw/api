package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hrsec"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/numbering"
)

// HRHandler is the Phase 3 API (doc 11). One type, spread over the files that match
// the specification's own groupings: hr_org_handler.go for the structure a company
// sets up once, hr_employees_handler.go for the people, hr_contracts_handler.go for
// what they agreed, hr_pay_handler.go for what they are paid on and
// hr_leave_types_handler.go for the rules behind a leave balance.
//
// It stays a single type because routes.Handlers has one HR field and main.go wires
// one store: splitting Phase 3 into nine handlers would have meant nine places for
// the same dependencies and nine chances to forget one.
type HRHandler struct {
	store
}

// NewHRHandler wires the HR handler to its dependencies.
func NewHRHandler(s store) *HRHandler {
	return &HRHandler{store: s}
}

// The audit actions Phase 3 writes (doc 12). Section 12 names what must leave a row
// behind: a pay setup created or changed - with the old and new values - the reading
// of a sensitive field, a termination, a leave adjustment, a loan approval and
// payroll calculate/approve/pay. Viewing is in that list, which is why
// GetEmployee's sensitive branch has an action of its own rather than being folded
// into an update trail.
const (
	ActionEmployeeCreate         = "hr.employee.create"
	ActionEmployeeUpdate         = "hr.employee.update"
	ActionEmployeeTerminate      = "hr.employee.terminate"
	ActionEmployeeReactivate     = "hr.employee.reactivate"
	ActionEmployeeSensitiveRead  = "hr.employee.sensitive.read"
	ActionDepartmentCreate       = "hr.department.create"
	ActionDepartmentUpdate       = "hr.department.update"
	ActionPositionCreate         = "hr.position.create"
	ActionPositionUpdate         = "hr.position.update"
	ActionPayGroupCreate         = "hr.pay_group.create"
	ActionPayGroupUpdate         = "hr.pay_group.update"
	ActionPensionFundCreate      = "hr.pension_fund.create"
	ActionPensionFundUpdate      = "hr.pension_fund.update"
	ActionPensionFundRateCreate  = "hr.pension_fund_rate.create"
	ActionPensionFundRateVersion = "hr.pension_fund_rate.version"
	ActionHRSettingsUpdate       = "hr.settings.update"
	ActionContractCreate         = "hr.contract.create"
	ActionContractUpdate         = "hr.contract.update"
	ActionContractActivate       = "hr.contract.activate"
	ActionContractEnd            = "hr.contract.end"
	ActionContractDelete         = "hr.contract.delete"
	ActionPaySetupCreate         = "hr.pay_setup.create"
	ActionPaySetupApprove        = "hr.pay_setup.approve"
	ActionPaySetupCancel         = "hr.pay_setup.cancel"
	ActionPayComponentCreate     = "hr.pay_component.create"
	ActionPayComponentUpdate     = "hr.pay_component.update"
	ActionPayComponentAssignment = "hr.employee_pay_component.update"
	ActionLeaveTypeCreate        = "hr.leave_type.create"
	ActionLeaveTypeUpdate        = "hr.leave_type.update"
	ActionEmployeeDocumentAttach = "hr.employee_document.attach"
	ActionEmployeeDocumentDetach = "hr.employee_document.detach"
	ActionTaxTableCreate         = "hr.tax_table.create"
	ActionTaxTableVersion        = "hr.tax_table.version"
)

const (
	EntityEmployee             = "hr_employee"
	EntityDepartment           = "hr_department"
	EntityPosition             = "hr_position"
	EntityPayGroup             = "hr_pay_group"
	EntityPensionFund          = "hr_pension_fund"
	EntityHRSettings           = "hr_settings"
	EntityContract             = "hr_contract"
	EntityPaySetup             = "hr_pay_setup"
	EntityPayComponent         = "hr_pay_component"
	EntityEmployeePayComponent = "hr_employee_pay_component"
	EntityLeaveType            = "hr_leave_type"
	EntityEmployeeDocument     = "hr_employee_document"
	EntityTaxTable             = "hr_tax_table"
)

// hrDecimalPattern is the shape of anything that lands in a DECIMAL column. The
// database would accept a wider range of strings, but a stray letter or a second
// decimal point is a mistake worth refusing at the door rather than one the driver
// discovers mid-transaction.
var hrDecimalPattern = regexp.MustCompile(`^-?\d{1,15}(\.\d{1,6})?$`)

// decimalInput reads a money or rate field that a client may send either as a JSON
// number or as a string.
//
// Both forms have to work: a React number input produces 150000 and a form that
// posts what it displayed produces "150000.00", and a DECIMAL(18,2) column cannot be
// fed through float64 without the rounding drift doc 17 warns about. Decoding into a
// string keeps the exact text the caller sent, which is the only form that survives a
// round trip through the API unchanged.
type decimalInput struct {
	value   string
	present bool
}

func (d *decimalInput) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		d.value, d.present = "", true
		return nil
	}
	if len(raw) > 0 && raw[0] == '"' {
		var text string
		if err := json.Unmarshal(raw, &text); err != nil {
			return err
		}
		d.value, d.present = strings.TrimSpace(text), true
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return err
	}
	d.value, d.present = number.String(), true
	return nil
}

// Null returns the value as a nullable DECIMAL parameter. Blank and absent both mean
// NULL, which is what an unpriced pay component or an employee with no allowance
// needs.
func (d decimalInput) Null() sql.NullString {
	if !hrDecimalPattern.MatchString(d.value) {
		return sql.NullString{}
	}
	return sql.NullString{String: d.value, Valid: true}
}

func (d decimalInput) String() string { return d.value }

func (d decimalInput) IsZero() bool { return d.value == "" }

// checkDecimal reports whether an optional money field was sent in a form the
// database can hold. The caller stops on false, so the message is the only thing a
// user sees.
func checkDecimal(field string, d decimalInput) error {
	if d.present && d.value != "" && !hrDecimalPattern.MatchString(d.value) {
		return fmt.Errorf("%s must be a number, optionally with up to six decimal places", field)
	}
	return nil
}

// int32Input reads an optional whole number that a caller may also send as null to
// clear.
//
// A *int32 cannot do this job: encoding/json leaves the pointer nil for both an absent
// key and an explicit null, and the nullable settings columns (after how many sick
// days a certificate is required) need the two to mean different things - "leave the
// rule alone" and "there is no rule".
type int32Input struct {
	value   int32
	present bool
	null    bool
}

func (i *int32Input) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		i.value, i.present, i.null = 0, true, true
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return err
	}
	parsed, err := strconv.ParseInt(number.String(), 10, 32)
	if err != nil {
		return errors.New("a whole number is required")
	}
	i.value, i.present, i.null = int32(parsed), true, false
	return nil
}

// Null renders the value for a nullable INT column: an explicit null is NULL, and a
// value that was never sent is not an answer at all.
func (i int32Input) Null() sql.NullInt32 {
	if !i.present || i.null {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: i.value, Valid: true}
}

// moneyPattern is the shape of anything that lands in a DECIMAL(...,2) column, which
// is every money field in this module: a rate, an allowance amount, a base pay.
var moneyPattern = regexp.MustCompile(`^-?\d{1,15}(\.\d{1,2})?$`)

// checkMoney refuses a money value with more than two decimal places.
//
// The database would not reject it - MySQL rounds a DECIMAL(18,2) silently - and that
// is exactly the problem doc 17 rule 14 is about. A rate entered as 1234.567 becomes
// 1234.57 on file, so the payslip no longer shows what was agreed and the difference
// shows up in the PAYE schedule rather than here. Saying so at the door keeps the
// figure a company typed and the figure it pays identical.
func checkMoney(field string, d decimalInput) error {
	if d.present && d.value != "" && !moneyPattern.MatchString(d.value) {
		return fmt.Errorf("%s must be an amount with at most two decimal places", field)
	}
	return nil
}

// rateRangeError enforces chk_pos_rate_range: a pay band with both ends set has to
// have its top at or above its bottom.
func rateRangeError(field string, min, max sql.NullString) error {
	if !min.Valid || !max.Valid {
		return nil
	}
	if decimalLess(max.String, min.String) {
		return fmt.Errorf("%s cannot be lower than the minimum rate", field)
	}
	return nil
}

// dateOnlyInput parses a required YYYY-MM-DD date. The DATE columns are all stored as
// midnight in the tenant's own day, exactly as Phase 2 stores an expiry date, so the
// form and the ledger agree on what "the 1st" means.
func requiredDate(field, value string) (time.Time, error) {
	parsed, err := time.Parse("2006-01-02", strings.TrimSpace(value))
	if err != nil {
		return time.Time{}, fmt.Errorf("%s must be a date in YYYY-MM-DD form", field)
	}
	return parsed.In(tenantLocation()), nil
}

func optionalDate(field, value string) (sql.NullTime, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullTime{}, nil
	}
	parsed, err := requiredDate(field, value)
	if err != nil {
		return sql.NullTime{}, err
	}
	return sql.NullTime{Time: parsed, Valid: true}, nil
}

// found turns a lookup error into the response the caller deserves and reports
// whether the row is usable. Every HR read goes through it, so a missing tenant row
// is a 404 and a broken query is never a silent empty list.
func (h *HRHandler) found(ctx context.Context, w http.ResponseWriter, err error, entity string) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, sql.ErrNoRows):
		httpx.WriteNotFound(w, entity)
		return false
	default:
		slog.ErrorContext(ctx, entity+": lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return false
	}
}

// The loaders below all do the same job: turn a public_id from a request into the
// stored row, inside this company only. They are methods rather than free functions
// because the response is theirs to write, and they are separate from the list
// queries because a PATCH has to merge onto what is on file, not onto what a
// caller claims.

func (h *HRHandler) loadEmployee(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.Employee, bool) {
	row, err := h.q.GetEmployeeRecordByPublicID(ctx, db.GetEmployeeRecordByPublicIDParams{
		CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "employee") {
		return db.Employee{}, false
	}
	return row, true
}

func (h *HRHandler) loadDepartment(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.Department, bool) {
	row, err := h.q.GetDepartmentByPublicID(ctx, db.GetDepartmentByPublicIDParams{
		CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "department") {
		return db.Department{}, false
	}
	return row, true
}

func (h *HRHandler) loadPosition(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.JobPosition, bool) {
	row, err := h.q.GetPositionByPublicID(ctx, db.GetPositionByPublicIDParams{
		CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "position") {
		return db.JobPosition{}, false
	}
	return row, true
}

func (h *HRHandler) loadPayGroup(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.PayGroup, bool) {
	row, err := h.q.GetPayGroupByPublicID(ctx, db.GetPayGroupByPublicIDParams{
		CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "pay group") {
		return db.PayGroup{}, false
	}
	return row, true
}

func (h *HRHandler) loadPensionFund(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.PensionFund, bool) {
	row, err := h.q.GetPensionFundByPublicID(ctx, db.GetPensionFundByPublicIDParams{
		CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "pension fund") {
		return db.PensionFund{}, false
	}
	return row, true
}

func (h *HRHandler) loadPayComponent(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.PayComponent, bool) {
	row, err := h.q.GetPayComponent(ctx, db.GetPayComponentParams{
		CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "pay component") {
		return db.PayComponent{}, false
	}
	return row, true
}

func (h *HRHandler) loadLeaveType(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.LeaveType, bool) {
	row, err := h.q.GetLeaveType(ctx, db.GetLeaveTypeParams{CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "leave type") {
		return db.LeaveType{}, false
	}
	return row, true
}

func (h *HRHandler) loadContract(ctx context.Context, w http.ResponseWriter, companyID uint64, publicID []byte) (db.GetContractRow, bool) {
	row, err := h.q.GetContract(ctx, db.GetContractParams{CompanyID: companyID, PublicID: publicID})
	if !h.found(ctx, w, err, "contract") {
		return db.GetContractRow{}, false
	}
	return row, true
}

// The three HR numbering series (doc 5.7). The series code is the column value, and
// hr_settings holds the format each one is rendered with.
const (
	SeriesEmployee = "EMPLOYEE"
	SeriesContract = "CONTRACT"
	SeriesPayroll  = "PAYROLL"
)

// hrSeriesPeriodKey decides which counter a format writes to. Phase 2 stores the reset
// rule in a column on the document type; here it is read off the format itself,
// because a company that puts {MM} in its payroll format means the counter to restart
// each month, and there is no second setting that could contradict it.
func hrSeriesPeriodKey(format string, at time.Time) string {
	upper := strings.ToUpper(format)
	switch {
	case strings.Contains(upper, "{MM}"):
		return at.Format("2006-01")
	case strings.Contains(upper, "{YYYY}"), strings.Contains(upper, "{YY}"), strings.Contains(upper, "{FY}"):
		return at.Format("2006")
	default:
		return numbering.PeriodAll
	}
}

// hrSeriesReset states the same decision in the vocabulary numbering.ValidateFormat
// expects, so a format is checked against the counter it will actually write to. A
// format that shows {MM} without a year is refused for the reason doc 5.3 gives in
// Phase 2: two years would print the same number.
func hrSeriesReset(format string) string {
	upper := strings.ToUpper(format)
	switch {
	case strings.Contains(upper, "{MM}"):
		return "monthly"
	case strings.Contains(upper, "{YYYY}"), strings.Contains(upper, "{YY}"), strings.Contains(upper, "{FY}"):
		return "yearly"
	default:
		return "never"
	}
}

// nextHRNumber reserves and renders the next employee, contract or payroll number.
//
// It must run inside the caller's transaction: the three statements are a lock, not a
// read, and a number allocated outside the transaction that uses it would be burned
// by a create that then rolled back - the gap-free rule doc 5.3 states for documents
// applies here for the same reason.
func (h *store) nextHRNumber(ctx context.Context, q *db.Queries, companyID uint64, series, format string) (string, error) {
	at := tenantNow()
	period := hrSeriesPeriodKey(format, at)

	params := db.EnsureNumberSequenceRowParams{
		CompanyID:  companyID,
		SeriesCode: series,
		PeriodKey:  period,
	}
	if err := q.EnsureNumberSequenceRow(ctx, params); err != nil {
		return "", err
	}
	if err := q.BumpNumberSequence(ctx, db.BumpNumberSequenceParams(params)); err != nil {
		return "", err
	}
	seq, err := q.ReadNumberSequence(ctx, db.ReadNumberSequenceParams(params))
	if err != nil {
		return "", err
	}

	companyCode, fiscalStart := h.numberingContext(ctx, companyID)
	return numbering.Render(format, numbering.Vars{
		CompanyCode:          companyCode,
		Time:                 at,
		Seq:                  seq,
		FiscalYearStartMonth: fiscalStart,
	})
}

// sealIdentity turns a national ID into the three stored forms section 12 asks for.
// An empty value produces three NULLs rather than an encrypted empty string, so "no
// ID on file" stays distinguishable from a record that has one.
func (h *HRHandler) sealIdentity(value string) (enc, hash, last4 sql.NullString, err error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullString{}, sql.NullString{}, sql.NullString{}, nil
	}

	sealed, err := h.hrFields.Seal(value)
	if err != nil {
		return enc, hash, last4, err
	}
	digest := h.hrFields.Hash(value)
	if digest == "" {
		return enc, hash, last4, errors.New("national ID could not be indexed for duplicate checks")
	}

	return sql.NullString{String: sealed, Valid: true},
		sql.NullString{String: digest, Valid: true},
		nullIfBlank(hrsec.Last4(value)),
		nil
}

// openIdentity decrypts a stored national ID for the one caller with permission to
// read it. A value written before field encryption existed is reported as unreadable
// rather than as an empty string, because "nobody recorded it" and "it is here but I
// cannot open it" are different answers to give a person on the phone.
func (h *HRHandler) openIdentity(sealed sql.NullString) (string, error) {
	if !sealed.Valid || sealed.String == "" {
		return "", nil
	}
	return h.hrFields.Open(sealed.String)
}

// settings loads the company's HR rules. A missing row is a server-side problem, not
// the caller's: every path that creates a company or backfills an existing one writes
// it, so its absence means the migrations did not run.
func (h *HRHandler) settings(ctx context.Context, w http.ResponseWriter, companyID uint64) (db.HrSetting, bool) {
	row, err := h.q.GetHRSettings(ctx, companyID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "hr settings: no row for company; migrations missing", "company_id", companyID)
			httpx.WriteInternalError(w)
			return db.HrSetting{}, false
		}
		slog.ErrorContext(ctx, "hr settings: read failed", "error", err)
		httpx.WriteInternalError(w)
		return db.HrSetting{}, false
	}
	return row, true
}

// statusFilter validates the ?status= value shared by every org list, where an absent
// filter means "all rows, active and retired" and is what a historical record needs.
func statusFilter(raw string) (any, error) {
	switch raw {
	case "", "all":
		return nil, nil
	case "active", "inactive":
		return raw, nil
	}
	return nil, errors.New("status must be active, inactive or all")
}

// nullInt32 renders a nullable INT column for a response, where a stored NULL is null
// and not zero.
func nullInt32(i sql.NullInt32) any {
	if !i.Valid {
		return nil
	}
	return i.Int32
}

// auditValue unwraps the driver's nullable types into something a JSON audit metadata
// row can hold, so a change is recorded as "from": null rather than "from":
// {"Int32":0,"Valid":false}.
func auditValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case sql.NullString:
		if !typed.Valid {
			return nil
		}
		return typed.String
	case sql.NullInt32:
		if !typed.Valid {
			return nil
		}
		return typed.Int32
	case sql.NullInt64:
		if !typed.Valid {
			return nil
		}
		return typed.Int64
	case sql.NullTime:
		if !typed.Valid {
			return nil
		}
		return typed.Time.Format("2006-01-02")
	default:
		return value
	}
}

// lastInsertID turns an :execresult insert into the internal key the read-back needs.
// Every HR write statement is an insert, and a driver that cannot return the id is a
// server-side failure rather than something a caller can be told about.
func lastInsertID(result sql.Result) (uint64, error) {
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	if id <= 0 {
		return 0, errors.New("insert returned no identity")
	}
	return uint64(id), nil
}

// decimalLess reports whether a is strictly below b, comparing them as the exact
// decimal text both were stored as.
//
// big.Rat rather than float64: the only place this is used is a statutory floor, and
// a check that reads "10" as 9.999999999999998 would either reject a compliant company
// or accept one that is 0.000000000000002 short. Both are the kind of near miss nobody
// notices until the remittance schedule does not add up.
func decimalLess(a, b string) bool {
	x, okA := new(big.Rat).SetString(strings.TrimSpace(a))
	y, okB := new(big.Rat).SetString(strings.TrimSpace(b))
	if !okA || !okB {
		// Unparseable on either side: the caller's validation has already refused
		// the shape, so nothing is being quietly allowed here.
		return false
	}
	return x.Cmp(y) < 0
}

// checkDecimalFloor refuses a configured rate that sits below the figure the platform
// holds for the law (doc 16 rules 8 and 9). The floor is read from statutory_rates at
// the effective date, so raising it is a data change and not a code release.
func checkDecimalFloor(field, value, floor string) error {
	if floor == "" {
		return nil
	}
	if decimalLess(value, floor) {
		return fmt.Errorf("%s cannot be below the statutory minimum of %s", field, floor)
	}
	return nil
}

// checkDecimalRange bounds a rate the CHECK constraint bounds, such as a percentage
// that has to sit between 0 and 100.
func checkDecimalRange(field, value, min, max string) error {
	if min != "" && decimalLess(value, min) {
		return fmt.Errorf("%s cannot be below %s", field, min)
	}
	if max != "" && decimalLess(max, value) {
		return fmt.Errorf("%s cannot be above %s", field, max)
	}
	return nil
}

// errRef marks a reference the caller named that cannot be used: the wrong shape, or
// a row that is not in this company. Both are the caller's mistake and the message is
// written for them, so the handler answers 400 with it instead of the 500 a
// foreign-key failure would have produced.
var errRef = errors.New("invalid reference")

// lookupID reads one row by (company, public id) and returns its internal key. Empty
// input is "not set" and stays NULL.
func (h *HRHandler) lookupID(ctx context.Context, companyID uint64, field, raw string,
	get func(context.Context, uint64, []byte) (uint64, error)) (sql.NullInt64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sql.NullInt64{}, nil
	}

	id, err := db.UUIDBytes(raw)
	if err != nil {
		return sql.NullInt64{}, fmt.Errorf("%w: %s must be a valid identifier", errRef, field)
	}

	found, err := get(ctx, companyID, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sql.NullInt64{}, fmt.Errorf("%w: %s does not belong to this company", errRef, field)
		}
		return sql.NullInt64{}, err
	}
	return sql.NullInt64{Int64: int64(found), Valid: true}, nil
}

// The per-entity references. They differ only in which generated query reads the row,
// and keeping them as named methods is what lets a handler read as one line per field.

func (h *HRHandler) refEmployee(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		row, err := h.q.GetEmployeeRecordByPublicID(ctx, db.GetEmployeeRecordByPublicIDParams{CompanyID: companyID, PublicID: id})
		return row.ID, err
	})
}

func (h *HRHandler) refDepartment(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		row, err := h.q.GetDepartmentByPublicID(ctx, db.GetDepartmentByPublicIDParams{CompanyID: companyID, PublicID: id})
		return row.ID, err
	})
}

func (h *HRHandler) refPosition(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		row, err := h.q.GetPositionByPublicID(ctx, db.GetPositionByPublicIDParams{CompanyID: companyID, PublicID: id})
		return row.ID, err
	})
}

func (h *HRHandler) refPayGroup(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		row, err := h.q.GetPayGroupByPublicID(ctx, db.GetPayGroupByPublicIDParams{CompanyID: companyID, PublicID: id})
		return row.ID, err
	})
}

func (h *HRHandler) refPensionFund(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		row, err := h.q.GetPensionFundByPublicID(ctx, db.GetPensionFundByPublicIDParams{CompanyID: companyID, PublicID: id})
		return row.ID, err
	})
}

func (h *HRHandler) refPayComponent(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		row, err := h.q.GetPayComponent(ctx, db.GetPayComponentParams{CompanyID: companyID, PublicID: id})
		return row.ID, err
	})
}

func (h *HRHandler) refContract(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		row, err := h.q.GetContract(ctx, db.GetContractParams{CompanyID: companyID, PublicID: id})
		return row.ID, err
	})
}

// refCompanyUser resolves the user public_id a caller sends when linking an employee
// to a login. The lookup is the one documents already use, so a user_id from another
// tenant cannot resolve and a removed membership does not either - the caller is told
// the field is wrong rather than the insert failing on a foreign key.
func (h *HRHandler) refCompanyUser(ctx context.Context, companyID uint64, field, raw string) (sql.NullInt64, error) {
	return h.lookupID(ctx, companyID, field, raw, func(ctx context.Context, companyID uint64, id []byte) (uint64, error) {
		member, err := h.q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
			CompanyID: companyID, UserPublicID: id})
		return member.UserID, err
	})
}

// refPhoto resolves the Phase 2 file behind an employee's photograph. The employees
// column holds the file's public_id rather than a numeric key - Phase 2 made file
// identity a UUID across the whole API - which is why this one hands back a string.
func (h *HRHandler) refPhoto(ctx context.Context, companyID uint64, field, raw string) (sql.NullString, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return sql.NullString{}, nil
	}

	id, err := db.UUIDBytes(raw)
	if err != nil {
		return sql.NullString{}, fmt.Errorf("%w: %s must be a valid identifier", errRef, field)
	}

	file, err := h.q.GetFileByPublicID(ctx, db.GetFileByPublicIDParams{CompanyID: companyID, PublicID: id})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sql.NullString{}, fmt.Errorf("%w: %s does not belong to this company", errRef, field)
		}
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(file.PublicID), Valid: true}, nil
}

// refFailure writes the answer for a reference that could not be resolved: the reason
// when the caller named something unusable, a logged 500 when the database did.
func (h *HRHandler) refFailure(ctx context.Context, w http.ResponseWriter, err error) {
	if errors.Is(err, errRef) {
		httpx.WriteBadRequest(w, strings.TrimPrefix(err.Error(), errRef.Error()+": "))
		return
	}
	slog.ErrorContext(ctx, "reference lookup failed", "error", err)
	httpx.WriteInternalError(w)
}
