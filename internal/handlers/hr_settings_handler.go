package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/numbering"
)

// HR settings (doc 5.7, 11): the company's own payroll and leave rules, one row per
// company, created with the company and edited from the Settings screen.
//
// The row is written whole - UpdateHRSettings sets every column - because a settings
// row that can hold NULL in a NOT NULL column is a row the payroll engine has to
// defend itself against on every read. So a PATCH loads the stored row first, applies
// only the fields the caller sent, validates the result, and writes it back. The
// caller never has to resend what it did not change, and the database never sees a
// half-populated row.
//
// Two kinds of limit sit on these values, and they come from different places:
//
//   - The CHECK constraints in 20261104100100 bound the shape (a percentage is
//     0-100, an overtime multiplier is at least 1, an enum is one of four words). The
//     handler restates them as sentences, because error 3819 names a constraint and
//     not a field.
//   - The statutory floors (doc 16 rules 8 and 9) come from statutory_rates at
//     today's date. A pension rate or an overtime multiplier cannot be set below the
//     figure the platform holds for the law, and that figure is data, so raising it
//     after a budget is a row insert and not a release.

// HRSettingsView is the stored row as the API presents it. Money and rates are strings,
// which is the only form a DECIMAL survives a round trip through JSON in, and a
// nullable column is rendered as null rather than as an empty string so the form can
// tell "no cap set" from "cap is zero".
type HRSettingsView struct {
	EmployeeNumberFormat         string `json:"employee_number_format"`
	ContractNumberFormat         string `json:"contract_number_format"`
	PayrollRunNumberFormat       string `json:"payroll_run_number_format"`
	ProrationMethod              string `json:"proration_method"`
	HourlyRateDivisor            any    `json:"hourly_rate_divisor"`
	EmployerPensionRate          string `json:"employer_pension_rate"`
	EmployeePensionRate          string `json:"employee_pension_rate"`
	EmployeePensionReducesPaye   bool   `json:"employee_pension_reduces_paye"`
	PayeRounding                 string `json:"paye_rounding"`
	OvertimeNormalMult           string `json:"overtime_normal_mult"`
	OvertimeRestMult             string `json:"overtime_rest_mult"`
	OvertimeHolidayMult          string `json:"overtime_holiday_mult"`
	PayChangesNeedApproval       bool   `json:"pay_changes_need_approval"`
	EnforceMinimumWage           string `json:"enforce_minimum_wage"`
	MaxDeductionPercent          any    `json:"max_deduction_percent"`
	LeaveYearStartMonth          uint8  `json:"leave_year_start_month"`
	SickLeaveDocumentAfterDays   any    `json:"sick_leave_document_after_days"`
	TaxMonthBasis                string `json:"tax_month_basis"`
	PaidPublicHolidaysForCasuals bool   `json:"paid_public_holidays_for_casuals"`
	NegativeLeaveAllowed         bool   `json:"negative_leave_allowed"`
	CreatedAt                    string `json:"created_at"`
	UpdatedAt                    string `json:"updated_at"`
}

// StatutoryFloor is one figure the platform holds for the law, with the date it
// applies from. It is returned beside the settings so the form can label the minimum
// instead of letting somebody discover it by being refused.
type StatutoryFloor struct {
	Value         string `json:"value"`
	Unit          any    `json:"unit"`
	EffectiveFrom string `json:"effective_from"`
	Notes         any    `json:"notes"`
}

// The five floors this screen can refuse a value over, keyed by the settings field
// they bound.
var hrStatutoryFloors = []struct {
	Field string
	Code  string
}{
	{"employer_pension_rate", "ER_PENSION_MIN"},
	{"employee_pension_rate", "EMP_PENSION_MIN"},
	{"overtime_normal_mult", "OT_NORMAL"},
	{"overtime_rest_mult", "OT_REST_DAY"},
	{"overtime_holiday_mult", "OT_HOLIDAY"},
}

// GetSettings GET /v1/hr/settings
func (h *HRHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	row, ok := h.settings(ctx, w, scope.CompanyID)
	if !ok {
		return
	}

	floors, ok := h.statutoryFloors(ctx, w)
	if !ok {
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"settings":           hrSettingsView(row),
		"statutory_minimums": floors,
		"options": map[string][]string{
			"proration_methods":    {"calendar_days", "working_days", "fixed_26", "fixed_30"},
			"paye_rounding":        {"none", "nearest_kwacha"},
			"enforce_minimum_wage": {"warn", "block", "off"},
			"tax_month_basis":      {"pay_date", "period_end"},
		},
	})
}

// UpdateHRSettingsRequest patches the company's HR rules. Every field is optional, and
// the two number formats are checked against the counter they will actually write to
// (see hrSeriesReset).
type UpdateHRSettingsRequest struct {
	EmployeeNumberFormat         *string       `json:"employee_number_format,omitempty"`
	ContractNumberFormat         *string       `json:"contract_number_format,omitempty"`
	PayrollRunNumberFormat       *string       `json:"payroll_run_number_format,omitempty"`
	ProrationMethod              *string       `json:"proration_method,omitempty"`
	HourlyRateDivisor            *decimalInput `json:"hourly_rate_divisor,omitempty"`
	EmployerPensionRate          *decimalInput `json:"employer_pension_rate,omitempty"`
	EmployeePensionRate          *decimalInput `json:"employee_pension_rate,omitempty"`
	EmployeePensionReducesPaye   *bool         `json:"employee_pension_reduces_paye,omitempty"`
	PayeRounding                 *string       `json:"paye_rounding,omitempty"`
	OvertimeNormalMult           *decimalInput `json:"overtime_normal_mult,omitempty"`
	OvertimeRestMult             *decimalInput `json:"overtime_rest_mult,omitempty"`
	OvertimeHolidayMult          *decimalInput `json:"overtime_holiday_mult,omitempty"`
	PayChangesNeedApproval       *bool         `json:"pay_changes_need_approval,omitempty"`
	EnforceMinimumWage           *string       `json:"enforce_minimum_wage,omitempty"`
	MaxDeductionPercent          *decimalInput `json:"max_deduction_percent,omitempty"`
	LeaveYearStartMonth          *int32        `json:"leave_year_start_month,omitempty"`
	SickLeaveDocumentAfterDays   *int32Input   `json:"sick_leave_document_after_days,omitempty"`
	TaxMonthBasis                *string       `json:"tax_month_basis,omitempty"`
	PaidPublicHolidaysForCasuals *bool         `json:"paid_public_holidays_for_casuals,omitempty"`
	NegativeLeaveAllowed         *bool         `json:"negative_leave_allowed,omitempty"`
}

// UpdateSettings PATCH /v1/hr/settings
func (h *HRHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	current, ok := h.settings(ctx, w, scope.CompanyID)
	if !ok {
		return
	}

	var req UpdateHRSettingsRequest
	if !decodeBody(w, r, &req) {
		return
	}

	next := current

	if req.EmployeeNumberFormat != nil {
		value, ok := h.numberFormatField(w, "employee_number_format", *req.EmployeeNumberFormat)
		if !ok {
			return
		}
		next.EmployeeNumberFormat = value
	}
	if req.ContractNumberFormat != nil {
		value, ok := h.numberFormatField(w, "contract_number_format", *req.ContractNumberFormat)
		if !ok {
			return
		}
		next.ContractNumberFormat = value
	}
	if req.PayrollRunNumberFormat != nil {
		value, ok := h.numberFormatField(w, "payroll_run_number_format", *req.PayrollRunNumberFormat)
		if !ok {
			return
		}
		next.PayrollRunNumberFormat = value
	}

	if req.ProrationMethod != nil {
		value, ok := enumField(w, "proration_method", *req.ProrationMethod,
			[]string{"calendar_days", "working_days", "fixed_26", "fixed_30"})
		if !ok {
			return
		}
		next.ProrationMethod = value
	}
	if req.PayeRounding != nil {
		value, ok := enumField(w, "paye_rounding", *req.PayeRounding,
			[]string{"none", "nearest_kwacha"})
		if !ok {
			return
		}
		next.PayeRounding = value
	}
	if req.EnforceMinimumWage != nil {
		value, ok := enumField(w, "enforce_minimum_wage", *req.EnforceMinimumWage,
			[]string{"warn", "block", "off"})
		if !ok {
			return
		}
		next.EnforceMinimumWage = value
	}
	if req.TaxMonthBasis != nil {
		value, ok := enumField(w, "tax_month_basis", *req.TaxMonthBasis,
			[]string{"pay_date", "period_end"})
		if !ok {
			return
		}
		next.TaxMonthBasis = value
	}

	if req.HourlyRateDivisor != nil {
		if req.HourlyRateDivisor.present && req.HourlyRateDivisor.value != "" {
			if err := checkMoney("hourly_rate_divisor", *req.HourlyRateDivisor); err != nil {
				httpx.WriteBadRequest(w, err.Error())
				return
			}
			if err := checkDecimalRange("hourly_rate_divisor",
				req.HourlyRateDivisor.value, "1", "500"); err != nil {
				httpx.WriteBadRequest(w, err.Error()+
					" - it is the hours a monthly salary is divided by, so around 208")
				return
			}
			next.HourlyRateDivisor = req.HourlyRateDivisor.Null()
		} else {
			// NULL is a real answer here and not a missing one: it sends the engine
			// back to deriving the divisor from the contract's weekly hours.
			next.HourlyRateDivisor = sql.NullString{}
		}
	}

	if req.EmployerPensionRate != nil {
		value, ok := h.rateField(ctx, w, "employer_pension_rate", *req.EmployerPensionRate, "ER_PENSION_MIN", "0", "100")
		if !ok {
			return
		}
		next.EmployerPensionRate = value
	}
	if req.EmployeePensionRate != nil {
		value, ok := h.rateField(ctx, w, "employee_pension_rate", *req.EmployeePensionRate, "EMP_PENSION_MIN", "0", "100")
		if !ok {
			return
		}
		next.EmployeePensionRate = value
	}
	if req.OvertimeNormalMult != nil {
		value, ok := h.rateField(ctx, w, "overtime_normal_mult", *req.OvertimeNormalMult, "OT_NORMAL", "1", "100")
		if !ok {
			return
		}
		next.OvertimeNormalMult = value
	}
	if req.OvertimeRestMult != nil {
		value, ok := h.rateField(ctx, w, "overtime_rest_mult", *req.OvertimeRestMult, "OT_REST_DAY", "1", "100")
		if !ok {
			return
		}
		next.OvertimeRestMult = value
	}
	if req.OvertimeHolidayMult != nil {
		value, ok := h.rateField(ctx, w, "overtime_holiday_mult", *req.OvertimeHolidayMult, "OT_HOLIDAY", "1", "100")
		if !ok {
			return
		}
		next.OvertimeHolidayMult = value
	}

	if req.MaxDeductionPercent != nil {
		if req.MaxDeductionPercent.present && req.MaxDeductionPercent.value != "" {
			if err := checkMoney("max_deduction_percent", *req.MaxDeductionPercent); err != nil {
				httpx.WriteBadRequest(w, err.Error())
				return
			}
			// chk_hs_deduction_cap is open at the bottom: 0 means "no deduction is
			// ever allowed", which is a different thing from having no cap.
			if err := checkDecimalRange("max_deduction_percent",
				req.MaxDeductionPercent.value, "0.01", "100"); err != nil {
				httpx.WriteBadRequest(w, err.Error())
				return
			}
			next.MaxDeductionPercent = req.MaxDeductionPercent.Null()
		} else {
			next.MaxDeductionPercent = sql.NullString{}
		}
	}

	if req.LeaveYearStartMonth != nil {
		if *req.LeaveYearStartMonth < 1 || *req.LeaveYearStartMonth > 12 {
			httpx.WriteBadRequest(w, "leave_year_start_month must be between 1 (January) and 12 (December)")
			return
		}
		next.LeaveYearStartMonth = uint8(*req.LeaveYearStartMonth)
	}

	if req.SickLeaveDocumentAfterDays != nil {
		// An explicit null means "a certificate is never required", which is a rule
		// of its own and not the absence of one.
		if req.SickLeaveDocumentAfterDays.null {
			next.SickLeaveDocumentAfterDays = sql.NullInt32{}
		} else {
			value := req.SickLeaveDocumentAfterDays.value
			if value < 1 || value > 365 {
				httpx.WriteBadRequest(w, "sick_leave_document_after_days must be between 1 and 365 days")
				return
			}
			next.SickLeaveDocumentAfterDays = sql.NullInt32{Int32: value, Valid: true}
		}
	}

	if req.EmployeePensionReducesPaye != nil {
		next.EmployeePensionReducesPaye = *req.EmployeePensionReducesPaye
	}
	if req.PayChangesNeedApproval != nil {
		next.PayChangesNeedApproval = *req.PayChangesNeedApproval
	}
	if req.PaidPublicHolidaysForCasuals != nil {
		next.PaidPublicHolidaysForCasuals = *req.PaidPublicHolidaysForCasuals
	}
	if req.NegativeLeaveAllowed != nil {
		next.NegativeLeaveAllowed = *req.NegativeLeaveAllowed
	}

	params := db.UpdateHRSettingsParams{
		EmployeeNumberFormat:         next.EmployeeNumberFormat,
		ContractNumberFormat:         next.ContractNumberFormat,
		PayrollRunNumberFormat:       next.PayrollRunNumberFormat,
		ProrationMethod:              next.ProrationMethod,
		HourlyRateDivisor:            next.HourlyRateDivisor,
		EmployerPensionRate:          next.EmployerPensionRate,
		EmployeePensionRate:          next.EmployeePensionRate,
		EmployeePensionReducesPaye:   next.EmployeePensionReducesPaye,
		PayeRounding:                 next.PayeRounding,
		OvertimeNormalMult:           next.OvertimeNormalMult,
		OvertimeRestMult:             next.OvertimeRestMult,
		OvertimeHolidayMult:          next.OvertimeHolidayMult,
		PayChangesNeedApproval:       next.PayChangesNeedApproval,
		EnforceMinimumWage:           next.EnforceMinimumWage,
		MaxDeductionPercent:          next.MaxDeductionPercent,
		LeaveYearStartMonth:          next.LeaveYearStartMonth,
		SickLeaveDocumentAfterDays:   next.SickLeaveDocumentAfterDays,
		TaxMonthBasis:                next.TaxMonthBasis,
		PaidPublicHolidaysForCasuals: next.PaidPublicHolidaysForCasuals,
		NegativeLeaveAllowed:         next.NegativeLeaveAllowed,
		CompanyID:                    scope.CompanyID,
	}
	if err := h.q.UpdateHRSettings(ctx, params); err != nil {
		slog.ErrorContext(ctx, "update hr settings: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	updated, ok := h.settings(ctx, w, scope.CompanyID)
	if !ok {
		return
	}

	h.auditOf(r, scope, ActionHRSettingsUpdate, EntityHRSettings,
		scope.CompanyPublicID.String(), hrSettingsChanges(current, updated))

	floors, ok := h.statutoryFloors(ctx, w)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"settings":           hrSettingsView(updated),
		"statutory_minimums": floors,
	})
}

// numberFormatField validates one of the three numbering formats.
//
// The format is checked against the counter it writes to rather than against a fixed
// reset rule, so a payroll format containing {MM} is only accepted if it also carries
// a year token - otherwise two years would print the same run number, which is the
// gap-free rule doc 5.3 states for documents applied to payslips. Changing a format
// does not renumber anything already issued: the old numbers stay on the old rows and
// the unique index on each table is what actually guarantees a repeat never happens.
func (h *HRHandler) numberFormatField(w http.ResponseWriter, field, value string) (string, bool) {
	value = strings.TrimSpace(value)
	if len(value) > 50 {
		httpx.WriteBadRequest(w, field+" must be a maximum of 50 characters")
		return "", false
	}
	if err := numbering.ValidateFormat(value, hrSeriesReset(value)); err != nil {
		httpx.WriteBadRequest(w, field+" is not a usable format: "+err.Error())
		return "", false
	}
	return value, true
}

// rateField validates a percentage or multiplier the settings row holds: the shape,
// then the CHECK bounds, then the statutory floor.
func (h *HRHandler) rateField(ctx context.Context, w http.ResponseWriter,
	field string, value decimalInput, floorCode, min, max string) (string, bool) {

	if !value.present || value.value == "" {
		httpx.WriteBadRequest(w, field+" is required")
		return "", false
	}
	if err := checkMoney(field, value); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return "", false
	}
	if err := checkDecimalRange(field, value.value, min, max); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return "", false
	}

	floor, err := h.statutoryFloorValue(ctx, floorCode)
	if err != nil {
		slog.ErrorContext(ctx, "hr settings: statutory floor read failed", "code", floorCode, "error", err)
		httpx.WriteInternalError(w)
		return "", false
	}
	if err := checkDecimalFloor(field, value.value, floor); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return "", false
	}
	return value.value, true
}

// statutoryFloorValue reads one effective-dated figure. A code with no row yet means
// the platform has not published a minimum, which is not the same as a minimum of
// zero, so it is reported as no floor and the CHECK bound still applies.
func (h *HRHandler) statutoryFloorValue(ctx context.Context, code string) (string, error) {
	row, err := h.q.GetEffectiveStatutoryRate(ctx, db.GetEffectiveStatutoryRateParams{
		Code: code, AsOf: tenantToday()})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.Value, nil
}

// statutoryFloors reads all five, for the GET body and for the response a PATCH
// echoes back so the form does not have to ask twice.
func (h *HRHandler) statutoryFloors(ctx context.Context, w http.ResponseWriter) (map[string]StatutoryFloor, bool) {
	floors := make(map[string]StatutoryFloor, len(hrStatutoryFloors))
	for _, f := range hrStatutoryFloors {
		row, err := h.q.GetEffectiveStatutoryRate(ctx, db.GetEffectiveStatutoryRateParams{
			Code: f.Code, AsOf: tenantToday()})
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			slog.ErrorContext(ctx, "hr settings: statutory rates read failed", "code", f.Code, "error", err)
			httpx.WriteInternalError(w)
			return nil, false
		}
		floors[f.Field] = StatutoryFloor{
			Value:         row.Value,
			Unit:          nullStr(row.Unit),
			EffectiveFrom: dateOnly(row.EffectiveFrom),
			Notes:         nullStr(row.Notes),
		}
	}
	return floors, true
}

// enumField validates one of the four settings enums, against the same list the CHECK
// constraint holds.
func enumField(w http.ResponseWriter, field, value string, allowed []string) (string, bool) {
	value = strings.TrimSpace(strings.ToLower(value))
	for _, option := range allowed {
		if value == option {
			return value, true
		}
	}
	httpx.WriteBadRequest(w, field+" must be one of "+strings.Join(allowed, ", "))
	return "", false
}

// hrSettingsView renders the stored row.
func hrSettingsView(s db.HrSetting) HRSettingsView {
	return HRSettingsView{
		EmployeeNumberFormat:         s.EmployeeNumberFormat,
		ContractNumberFormat:         s.ContractNumberFormat,
		PayrollRunNumberFormat:       s.PayrollRunNumberFormat,
		ProrationMethod:              s.ProrationMethod,
		HourlyRateDivisor:            nullStr(s.HourlyRateDivisor),
		EmployerPensionRate:          s.EmployerPensionRate,
		EmployeePensionRate:          s.EmployeePensionRate,
		EmployeePensionReducesPaye:   s.EmployeePensionReducesPaye,
		PayeRounding:                 s.PayeRounding,
		OvertimeNormalMult:           s.OvertimeNormalMult,
		OvertimeRestMult:             s.OvertimeRestMult,
		OvertimeHolidayMult:          s.OvertimeHolidayMult,
		PayChangesNeedApproval:       s.PayChangesNeedApproval,
		EnforceMinimumWage:           s.EnforceMinimumWage,
		MaxDeductionPercent:          nullStr(s.MaxDeductionPercent),
		LeaveYearStartMonth:          s.LeaveYearStartMonth,
		SickLeaveDocumentAfterDays:   nullInt32(s.SickLeaveDocumentAfterDays),
		TaxMonthBasis:                s.TaxMonthBasis,
		PaidPublicHolidaysForCasuals: s.PaidPublicHolidaysForCasuals,
		NegativeLeaveAllowed:         s.NegativeLeaveAllowed,
		CreatedAt:                    timeRFC3339(s.CreatedAt),
		UpdatedAt:                    timeRFC3339(s.UpdatedAt),
	}
}

// hrSettingsChanges is the audit metadata: only the fields that actually moved, old
// and new. A settings row is edited rarely and read by an auditor rarely, and the
// second of those wants the diff rather than a snapshot of the whole row.
func hrSettingsChanges(before, after db.HrSetting) map[string]interface{} {
	changed := map[string]interface{}{}
	add := func(field string, oldValue, newValue interface{}) {
		from, to := auditValue(oldValue), auditValue(newValue)
		if fmt.Sprint(from) != fmt.Sprint(to) {
			changed[field] = map[string]interface{}{"from": from, "to": to}
		}
	}

	add("employee_number_format", before.EmployeeNumberFormat, after.EmployeeNumberFormat)
	add("contract_number_format", before.ContractNumberFormat, after.ContractNumberFormat)
	add("payroll_run_number_format", before.PayrollRunNumberFormat, after.PayrollRunNumberFormat)
	add("proration_method", before.ProrationMethod, after.ProrationMethod)
	add("hourly_rate_divisor", before.HourlyRateDivisor, after.HourlyRateDivisor)
	add("employer_pension_rate", before.EmployerPensionRate, after.EmployerPensionRate)
	add("employee_pension_rate", before.EmployeePensionRate, after.EmployeePensionRate)
	add("employee_pension_reduces_paye", before.EmployeePensionReducesPaye, after.EmployeePensionReducesPaye)
	add("paye_rounding", before.PayeRounding, after.PayeRounding)
	add("overtime_normal_mult", before.OvertimeNormalMult, after.OvertimeNormalMult)
	add("overtime_rest_mult", before.OvertimeRestMult, after.OvertimeRestMult)
	add("overtime_holiday_mult", before.OvertimeHolidayMult, after.OvertimeHolidayMult)
	add("pay_changes_need_approval", before.PayChangesNeedApproval, after.PayChangesNeedApproval)
	add("enforce_minimum_wage", before.EnforceMinimumWage, after.EnforceMinimumWage)
	add("max_deduction_percent", before.MaxDeductionPercent, after.MaxDeductionPercent)
	add("leave_year_start_month", before.LeaveYearStartMonth, after.LeaveYearStartMonth)
	add("sick_leave_document_after_days", before.SickLeaveDocumentAfterDays, after.SickLeaveDocumentAfterDays)
	add("tax_month_basis", before.TaxMonthBasis, after.TaxMonthBasis)
	add("paid_public_holidays_for_casuals", before.PaidPublicHolidaysForCasuals, after.PaidPublicHolidaysForCasuals)
	add("negative_leave_allowed", before.NegativeLeaveAllowed, after.NegativeLeaveAllowed)

	return changed
}
