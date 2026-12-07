package handlers

// Statutory tax configuration and pay estimation.
//
// tax_tables/tax_table_bands are platform-wide reference data (no company_id):
// the brackets are set by MRA, not by the company, so this surface is read-only.
// ListTaxTables exposes what the payroll engine will apply; EstimatePay runs the
// same gross → PAYE → pension → net math as calculateEmployee for a single
// hypothetical pay setup so the pay form can show the check before saving.

import (
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// taxBandJSON renders one band for the API. Rates are stored as fractions
// (0.30) but rate_percent is exposed too because that is how MRA publishes them.
func taxBandJSON(bandOrder uint32, fromAmount string, toAmount sql.NullString, rate string) map[string]any {
	parsed, _ := strconv.ParseFloat(rate, 64)
	return map[string]any{
		"band_order":    bandOrder,
		"from_amount":   fromAmount,
		"to_amount":     nullStr(toAmount),
		"rate":          rate,
		"rate_percent":  parsed * 100,
	}
}

// ListTaxTables GET /v1/hr/tax-tables — every configured tax table with bands.
func (h *HRHandler) ListTaxTables(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, ok := h.resolveScope(w, r); !ok {
		return
	}

	tables, err := h.q.ListTaxTables(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list tax tables", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	bands, err := h.q.ListAllTaxTableBands(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list tax table bands", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	byTable := make(map[uint64][]map[string]any, len(tables))
	for _, b := range bands {
		byTable[b.TaxTableID] = append(byTable[b.TaxTableID], taxBandJSON(b.BandOrder, b.FromAmount, b.ToAmount, b.Rate))
	}

	out := make([]map[string]any, 0, len(tables))
	for _, t := range tables {
		bb := byTable[t.ID]
		if bb == nil {
			bb = []map[string]any{}
		}
		effectiveTo := any(nil)
		if t.EffectiveTo.Valid {
			effectiveTo = t.EffectiveTo.Time.Format("2006-01-02")
		}
		out = append(out, map[string]any{
			"id":             t.ID,
			"code":           t.Code,
			"name":           t.Name,
			"effective_from": t.EffectiveFrom.Format("2006-01-02"),
			"effective_to":   effectiveTo,
			"source_note":    nullStr(t.SourceNote),
			"status":         t.Status,
			"bands":          bb,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"tax_tables": out})
}

// EstimatePay POST /v1/hr/pay-estimate — gross/PAYE/pension/net for one pay
// setup, using the same rules as payroll calculation. Nothing is persisted.
func (h *HRHandler) EstimatePay(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, ok := h.resolveScope(w, r); !ok {
		return
	}
	var req struct {
		BaseRate           string  `json:"base_rate"`
		PayBasis           string  `json:"pay_basis"`
		PayFrequency       string  `json:"pay_frequency"`
		IsPensionable      *bool   `json:"is_pensionable"`
		WorkWeekDays       float64 `json:"work_week_days"`
		StandardDailyHours float64 `json:"standard_daily_hours"`
		EffectiveFrom      string  `json:"effective_from"`
		Currency           string  `json:"currency"`
	}
	if !decodeBody(w, r, &req) {
		return
	}

	baseRate, err := strconv.ParseFloat(req.BaseRate, 64)
	if err != nil || baseRate < 0 {
		httpx.WriteBadRequest(w, "base_rate must be a non-negative decimal")
		return
	}
	switch req.PayBasis {
	case "monthly_salary", "daily_wage", "hourly":
	case "piece_rate", "task_based":
		httpx.WriteError(w, http.StatusUnprocessableEntity,
			"piece_rate and task_based pay is settled through piecework/task records, not payroll")
		return
	default:
		httpx.WriteBadRequest(w, "pay_basis must be monthly_salary, daily_wage or hourly")
		return
	}

	// periodMonths mirrors payrollPeriodMonths for the canonical length of the
	// pay frequency: a monthly run is one month, a fortnight is 14 days, a week
	// is 7. per_task has no fixed period, so it estimates one month.
	var periodMonths float64
	switch req.PayFrequency {
	case "monthly", "per_task", "":
		periodMonths = 1
	case "fortnightly":
		periodMonths = 14.0 / 30.0
	case "weekly":
		periodMonths = 7.0 / 30.0
	default:
		httpx.WriteBadRequest(w, "pay_frequency must be monthly, fortnightly, weekly or per_task")
		return
	}

	effectiveOn := time.Now()
	if req.EffectiveFrom != "" {
		parsed, err := time.Parse("2006-01-02", req.EffectiveFrom)
		if err != nil {
			httpx.WriteBadRequest(w, "effective_from must be YYYY-MM-DD")
			return
		}
		effectiveOn = parsed
	}

	pensionable := true
	if req.IsPensionable != nil {
		pensionable = *req.IsPensionable
	}
	workWeekDays := req.WorkWeekDays
	if workWeekDays <= 0 {
		workWeekDays = 6
	}
	dailyHours := req.StandardDailyHours
	if dailyHours <= 0 {
		dailyHours = 8
	}

	// Same math as calculateEmployee, minus pay components (a setup has none yet).
	daysPaid := periodMonths * 30 / 7 * workWeekDays
	hoursPaid := daysPaid * dailyHours
	var gross float64
	switch req.PayBasis {
	case "monthly_salary":
		gross = baseRate * periodMonths
	case "daily_wage":
		gross = baseRate * daysPaid
	case "hourly":
		gross = baseRate * hoursPaid
	}
	gross = roundPayrollMoney(gross)
	taxable := gross
	pensionablePay := 0.0
	if pensionable {
		pensionablePay = gross
	}

	taxTable, err := h.q.GetActiveTaxTable(ctx, db.GetActiveTaxTableParams{
		EffectiveFrom: effectiveOn,
		EffectiveTo:   sql.NullTime{Time: effectiveOn, Valid: true},
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "no active tax table for the effective date")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "estimate pay: tax table", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	bands, err := h.q.ListTaxTableBands(ctx, taxTable.ID)
	if err != nil {
		slog.ErrorContext(ctx, "estimate pay: tax bands", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	var paye float64
	for _, b := range bands {
		from, err := strconv.ParseFloat(b.FromAmount, 64)
		if err != nil {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid tax band lower bound")
			return
		}
		to := math.Inf(1)
		if b.ToAmount.Valid {
			to, err = strconv.ParseFloat(b.ToAmount.String, 64)
			if err != nil {
				httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid tax band upper bound")
				return
			}
		}
		rate, err := strconv.ParseFloat(b.Rate, 64)
		if err != nil || rate < 0 || rate > 1 {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid tax band rate")
			return
		}
		if slice := math.Min(taxable, to) - from; slice > 0 {
			paye += slice * rate
		}
	}
	if paye < 0 {
		paye = 0
	}
	paye = roundPayrollMoney(paye)

	var empPension, erPension float64
	if pensionable {
		pensionRate, err := h.statutoryRate(ctx, h.q, "EMP_PENSION_MIN", effectiveOn)
		if err != nil {
			slog.ErrorContext(ctx, "estimate pay: employee pension rate", "error", err)
			httpx.WriteError(w, http.StatusUnprocessableEntity, "employee pension rate is not configured for the effective date")
			return
		}
		erPensionRate, err := h.statutoryRate(ctx, h.q, "ER_PENSION_MIN", effectiveOn)
		if err != nil {
			slog.ErrorContext(ctx, "estimate pay: employer pension rate", "error", err)
			httpx.WriteError(w, http.StatusUnprocessableEntity, "employer pension rate is not configured for the effective date")
			return
		}
		empPension = roundPayrollMoney(pensionablePay * pensionRate / 100)
		erPension = roundPayrollMoney(pensionablePay * erPensionRate / 100)
	}

	net := roundPayrollMoney(gross - paye - empPension)
	if net < 0 {
		net = 0
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"pay_basis":        req.PayBasis,
		"pay_frequency":    req.PayFrequency,
		"period_months":    roundPayrollMoney(periodMonths),
		"days_paid":        roundPayrollMoney(daysPaid),
		"hours_paid":       roundPayrollMoney(hoursPaid),
		"gross_pay":        dec(gross),
		"taxable_pay":      dec(taxable),
		"pensionable_pay":  dec(pensionablePay),
		"paye":             dec(paye),
		"employee_pension": dec(empPension),
		"employer_pension": dec(erPension),
		"other_deductions": "0.00",
		"net_pay":          dec(net),
		"currency":         req.Currency,
		"effective_from":   effectiveOn.Format("2006-01-02"),
		"tax_table": map[string]any{
			"code":           taxTable.Code,
			"name":           taxTable.Name,
			"effective_from": effectiveOn.Format("2006-01-02"),
		},
	})
}
