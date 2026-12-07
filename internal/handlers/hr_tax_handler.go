package handlers

// Statutory tax configuration and pay estimation.
//
// tax_tables/tax_table_bands are platform-wide reference data (no company_id):
// the brackets are set by MRA, not by the company, so this surface is read-only.
// ListTaxTables exposes what the payroll engine will apply; EstimatePay runs the
// same gross → PAYE → pension → net math as calculateEmployee for a single
// hypothetical pay setup so the pay form can show the check before saving.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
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
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req struct {
		BaseRate           string  `json:"base_rate"`
		PayBasis           string  `json:"pay_basis"`
		// "gross" reads base_rate as what the employee earns; "net" reads it as
		// the take-home target and grosses it up through PAYE and pension.
		RateBasis          string  `json:"rate_basis"`
		PayFrequency       string  `json:"pay_frequency"`
		IsPensionable      *bool   `json:"is_pensionable"`
		PensionFundID      string  `json:"pension_fund_id"`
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

	rateBasis := strings.ToLower(strings.TrimSpace(req.RateBasis))
	if rateBasis == "" {
		rateBasis = "gross"
	}
	if rateBasis != "gross" && rateBasis != "net" {
		httpx.WriteBadRequest(w, "rate_basis must be gross or net")
		return
	}

	// The tax table, its bands and the fund's pension terms are fetched before
	// the gross figure because a net rate has to be solved against them.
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
	payeFor := func(taxable float64) (float64, error) {
		var paye float64
		for _, b := range bands {
			from, err := strconv.ParseFloat(b.FromAmount, 64)
			if err != nil {
				return 0, errors.New("invalid tax band lower bound")
			}
			to := math.Inf(1)
			if b.ToAmount.Valid {
				to, err = strconv.ParseFloat(b.ToAmount.String, 64)
				if err != nil {
					return 0, errors.New("invalid tax band upper bound")
				}
			}
			rate, err := strconv.ParseFloat(b.Rate, 64)
			if err != nil || rate < 0 || rate > 1 {
				return 0, errors.New("invalid tax band rate")
			}
			if slice := math.Min(taxable, to) - from; slice > 0 {
				paye += slice * rate
			}
		}
		if paye < 0 {
			paye = 0
		}
		return roundPayrollMoney(paye), nil
	}

	// Pension mirrors calculateEmployee: the fund's rate version in force on the
	// effective date wins — a fixed monthly amount pays that amount prorated by
	// the period, a percentage applies to pensionable pay, and a side the
	// version leaves empty falls back to the statutory minimum rate.
	var empPension, erPension float64
	pensionMode := "none"
	var pensionFundName any
	var empAmt, empRate, erAmt, erRate sql.NullString
	var empStat, erStat float64
	if pensionable {
		fund, fundRate, err := h.pensionTermsForEstimate(ctx, scope.CompanyID, req.PensionFundID, effectiveOn)
		if err != nil {
			if errors.Is(err, errRef) {
				httpx.WriteBadRequest(w, err.Error())
				return
			}
			slog.ErrorContext(ctx, "estimate pay: pension fund", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if fund.Name != "" {
			pensionFundName = fund.Name
		}

		pensionMode = "percent"
		if fundRate != nil {
			if fundRate.EmployeeAmount.Valid || fundRate.EmployerAmount.Valid {
				pensionMode = "fixed_amount"
			}
			empAmt, empRate = fundRate.EmployeeAmount, fundRate.EmployeeRate
			erAmt, erRate = fundRate.EmployerAmount, fundRate.EmployerRate
		}

		// Statutory rates are only read for sides the version leaves empty, and
		// only once, so the solver below never queries per iteration.
		if !(empAmt.Valid || empRate.Valid) {
			empStat, err = h.statutoryRate(ctx, h.q, "EMP_PENSION_MIN", effectiveOn)
			if err != nil {
				slog.ErrorContext(ctx, "estimate pay: employee pension rate", "error", err)
				httpx.WriteError(w, http.StatusUnprocessableEntity, "employee pension rate is not configured for the effective date")
				return
			}
		}
		if !(erAmt.Valid || erRate.Valid) {
			erStat, err = h.statutoryRate(ctx, h.q, "ER_PENSION_MIN", effectiveOn)
			if err != nil {
				slog.ErrorContext(ctx, "estimate pay: employer pension rate", "error", err)
				httpx.WriteError(w, http.StatusUnprocessableEntity, "employer pension rate is not configured for the effective date")
				return
			}
		}
		// A stored term the parser rejects is a configuration error, surfaced
		// once here rather than inside the solver.
		if _, err := pensionContribution(empAmt, empRate, 0, 0, periodMonths); err != nil {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "the pension fund has invalid employee contribution terms")
			return
		}
		if _, err := pensionContribution(erAmt, erRate, 0, 0, periodMonths); err != nil {
			httpx.WriteError(w, http.StatusUnprocessableEntity, "the pension fund has invalid employer contribution terms")
			return
		}
	}
	sideFor := func(amount, rate sql.NullString, pensionablePay, statutory float64) float64 {
		if amount.Valid || rate.Valid {
			value, _ := pensionContribution(amount, rate, pensionablePay, 0, periodMonths)
			return value
		}
		return roundPayrollMoney(pensionablePay * statutory / 100)
	}

	// The units the standing rate multiplies into a period figure.
	var units float64
	switch req.PayBasis {
	case "monthly_salary":
		units = periodMonths
	case "daily_wage":
		units = daysPaid
	case "hourly":
		units = hoursPaid
	}

	// Net is monotonic in gross, so a net rate is solved by bisection - the same
	// approach calculateEmployee uses on the engine side.
	var gross float64
	if rateBasis == "net" {
		target := baseRate * units
		netFor := func(candidate float64) (float64, error) {
			paye, err := payeFor(candidate)
			if err != nil {
				return 0, err
			}
			pensionablePay := 0.0
			if pensionable {
				pensionablePay = candidate
			}
			return roundPayrollMoney(candidate - paye - sideFor(empAmt, empRate, pensionablePay, empStat)), nil
		}
		lo, hi := target, target*3+1000
		for i := 0; i < 10; i++ {
			n, err := netFor(hi)
			if err != nil {
				httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid tax configuration")
				return
			}
			if n >= target {
				break
			}
			hi *= 2
			if i == 9 {
				httpx.WriteError(w, http.StatusUnprocessableEntity,
					"the net rate cannot be reached - deductions consume the whole gross")
				return
			}
		}
		for i := 0; i < 50; i++ {
			mid := (lo + hi) / 2
			n, err := netFor(mid)
			if err != nil {
				httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid tax configuration")
				return
			}
			if n < target {
				lo = mid
			} else {
				hi = mid
			}
		}
		gross = hi
	} else {
		gross = baseRate * units
	}
	gross = roundPayrollMoney(gross)
	taxable := gross
	pensionablePay := 0.0
	if pensionable {
		pensionablePay = gross
	}

	paye, err := payeFor(taxable)
	if err != nil {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "invalid tax configuration")
		return
	}
	empPension = sideFor(empAmt, empRate, pensionablePay, empStat)
	erPension = sideFor(erAmt, erRate, pensionablePay, erStat)

	net := roundPayrollMoney(gross - paye - empPension)
	if net < 0 {
		net = 0
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"pay_basis":        req.PayBasis,
		"rate_basis":       rateBasis,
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
		"pension_mode":     pensionMode,
		"pension_fund":     pensionFundName,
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

// pensionTermsForEstimate resolves the fund a pay setup would use and the rate
// version in force on the estimate date. An empty fundPublicID means "the
// company default", matching what pay setup creation does when no fund is
// named. No fund — or a fund with no version covering the date — returns an
// empty rate, which leaves the estimate on statutory percentage mode.
func (h *HRHandler) pensionTermsForEstimate(ctx context.Context, companyID uint64, fundPublicID string, on time.Time) (db.PensionFund, *db.PensionFundRate, error) {
	raw := strings.TrimSpace(fundPublicID)
	var fund db.PensionFund
	var err error
	if raw != "" {
		pid, perr := db.UUIDBytes(raw)
		if perr != nil {
			return db.PensionFund{}, nil, fmt.Errorf("%w: pension_fund_id must be a valid identifier", errRef)
		}
		fund, err = h.q.GetPensionFundByPublicID(ctx, db.GetPensionFundByPublicIDParams{
			CompanyID: companyID, PublicID: pid,
		})
	} else {
		fund, err = h.q.GetDefaultPensionFund(ctx, companyID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return db.PensionFund{}, nil, nil
	}
	if err != nil {
		return db.PensionFund{}, nil, err
	}
	rate, err := h.q.GetEffectivePensionFundRate(ctx, db.GetEffectivePensionFundRateParams{
		CompanyID: companyID, PensionFundID: fund.ID,
		EffectiveFrom: on, EffectiveTo: sql.NullTime{Time: on, Valid: true},
	})
	if errors.Is(err, sql.ErrNoRows) {
		return fund, nil, nil
	}
	if err != nil {
		return db.PensionFund{}, nil, err
	}
	return fund, &rate, nil
}

// ---------------------------------------------------------------------------
// Writes: schedules are versioned, never edited in place
// ---------------------------------------------------------------------------
//
// A tax table is statutory history: payroll runs already calculated point at
// the row they used, so "editing" the brackets means publishing a new version
// with its own effective window. The predecessor is closed the day before the
// new version starts; both rows stay for the record.

type taxTableBandRequest struct {
	FromAmount decimalInput `json:"from_amount"`
	ToAmount   decimalInput `json:"to_amount"`
	Rate       decimalInput `json:"rate"`
}

type taxTableRequest struct {
	Code          string                `json:"code"`
	Name          string                `json:"name"`
	EffectiveFrom string                `json:"effective_from"`
	EffectiveTo   string                `json:"effective_to"`
	SourceNote    string                `json:"source_note"`
	Status        string                `json:"status"`
	Bands         []taxTableBandRequest `json:"bands"`
}

type validatedTaxBand struct {
	from string
	to   sql.NullString
	rate string
}

// parseTaxTableRequest validates the schedule fields shared by create and
// version. requireBands distinguishes the two: a brand-new schedule must carry
// its brackets, while a version may inherit the predecessor's.
func parseTaxTableRequest(w http.ResponseWriter, req taxTableRequest, requireBands bool) (
	name string, effectiveFrom time.Time, effectiveTo sql.NullTime,
	sourceNote sql.NullString, status string, bands []validatedTaxBand, ok bool) {

	name, nameOK := orgName(w, "name", req.Name, 200)
	if !nameOK {
		return
	}

	effectiveFrom, err := time.Parse("2006-01-02", strings.TrimSpace(req.EffectiveFrom))
	if err != nil {
		httpx.WriteBadRequest(w, "effective_from must be YYYY-MM-DD")
		return
	}
	effectiveTo = sql.NullTime{}
	if trimmed := strings.TrimSpace(req.EffectiveTo); trimmed != "" {
		to, err := time.Parse("2006-01-02", trimmed)
		if err != nil {
			httpx.WriteBadRequest(w, "effective_to must be YYYY-MM-DD")
			return
		}
		if to.Before(effectiveFrom) {
			httpx.WriteBadRequest(w, "effective_to cannot be before effective_from")
			return
		}
		effectiveTo = sql.NullTime{Time: to, Valid: true}
	}

	status = strings.TrimSpace(req.Status)
	if status == "" {
		status = "active"
	}
	switch status {
	case "draft", "active":
	default:
		httpx.WriteBadRequest(w, "status must be draft or active")
		return
	}

	if len(req.Bands) == 0 {
		if requireBands {
			httpx.WriteBadRequest(w, "at least one tax band is required")
			return
		}
		return name, effectiveFrom, effectiveTo, nullString(req.SourceNote), status, nil, true
	}

	bands = make([]validatedTaxBand, 0, len(req.Bands))
	var prevTo sql.NullString
	for i, b := range req.Bands {
		field := "bands[" + strconv.Itoa(i) + "]"
		bad := func(msg string) {
			httpx.WriteBadRequest(w, field+msg)
		}

		if !b.FromAmount.present || b.FromAmount.value == "" {
			bad(".from_amount is required")
			return
		}
		if err := checkMoney(field+".from_amount", b.FromAmount); err != nil {
			bad(": " + err.Error())
			return
		}
		if err := checkDecimalRange(field+".from_amount", b.FromAmount.value, "0", ""); err != nil {
			bad(": " + err.Error())
			return
		}
		from := b.FromAmount.value

		to := sql.NullString{}
		if b.ToAmount.present && b.ToAmount.value != "" {
			if err := checkMoney(field+".to_amount", b.ToAmount); err != nil {
				bad(": " + err.Error())
				return
			}
			if !decimalLess(from, b.ToAmount.value) {
				bad(".to_amount must be above from_amount")
				return
			}
			to = sql.NullString{String: b.ToAmount.value, Valid: true}
		}

		if !b.Rate.present || b.Rate.value == "" {
			bad(".rate is required")
			return
		}
		if err := checkDecimal(field+".rate", b.Rate); err != nil {
			bad(": " + err.Error())
			return
		}
		if err := checkDecimalRange(field+".rate", b.Rate.value, "0", "1"); err != nil {
			bad(": " + err.Error())
			return
		}

		if i == 0 {
			// A schedule that does not start at zero leaves low incomes untaxed
			// by accident, so the first band must cover from the bottom.
			if decimalLess(from, "0") || decimalLess("0", from) {
				bad(".from_amount must be 0 on the first band")
				return
			}
		} else {
			if !prevTo.Valid {
				bad(".from_amount: only the last band can have no upper limit")
				return
			}
			if decimalLess(from, prevTo.String) {
				bad(".from_amount overlaps the previous band")
				return
			}
		}
		prevTo = to

		bands = append(bands, validatedTaxBand{from: from, to: to, rate: b.Rate.value})
	}

	return name, effectiveFrom, effectiveTo, nullString(req.SourceNote), status, bands, true
}

func taxDateJSON(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.Format("2006-01-02")
}

func taxBandsJSON(bands []validatedTaxBand) []map[string]any {
	out := make([]map[string]any, 0, len(bands))
	for i, b := range bands {
		out = append(out, taxBandJSON(uint32(i+1), b.from, b.to, b.rate))
	}
	return out
}

func generateTaxTableCode(effectiveFrom time.Time) string {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "TAX-" + effectiveFrom.Format("20060102")
	}
	return "TAX-" + effectiveFrom.Format("20060102") + "-" + strings.ToUpper(hex.EncodeToString(suffix[:]))
}

// CreateTaxTable POST /v1/hr/tax-tables — a brand-new schedule version.
func (h *HRHandler) CreateTaxTable(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req taxTableRequest
	if !decodeBody(w, r, &req) {
		return
	}
	name, effectiveFrom, effectiveTo, sourceNote, status, bands, ok := parseTaxTableRequest(w, req, true)
	if !ok {
		return
	}
	code := strings.TrimSpace(req.Code)
	if code == "" {
		code = generateTaxTableCode(effectiveFrom)
	} else if len(code) > 50 {
		httpx.WriteBadRequest(w, "code must be at most 50 characters")
		return
	}

	var newID uint64
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.InsertTaxTable(ctx, db.InsertTaxTableParams{
			Code: code, Name: name, EffectiveFrom: effectiveFrom,
			EffectiveTo: effectiveTo, SourceNote: sourceNote, Status: status,
		})
		if err != nil {
			return err
		}
		id, err := lastInsertID(res)
		if err != nil {
			return err
		}
		newID = id
		for i, b := range bands {
			if err := q.InsertTaxTableBand(ctx, db.InsertTaxTableBandParams{
				TaxTableID: id, BandOrder: uint32(i + 1),
				FromAmount: b.from, ToAmount: b.to, Rate: b.rate,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "create tax table", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionTaxTableCreate, EntityTaxTable, strconv.FormatUint(newID, 10), map[string]interface{}{
		"code": code, "name": name, "effective_from": effectiveFrom.Format("2006-01-02"), "bands": len(bands),
	})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"id": newID, "code": code, "name": name,
		"effective_from": effectiveFrom.Format("2006-01-02"),
		"effective_to":   taxDateJSON(effectiveTo),
		"source_note":    nullStr(sourceNote), "status": status,
		"bands": taxBandsJSON(bands),
	})
}

// CreateTaxTableVersion POST /v1/hr/tax-tables/{id}/versions — publish edited
// brackets as a new schedule. The predecessor keeps its row and its window up
// to the day before the new version starts, so payroll history still resolves.
func (h *HRHandler) CreateTaxTableVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		httpx.WriteBadRequest(w, "id must be a number")
		return
	}
	prev, err := h.q.GetTaxTableByID(ctx, id)
	if err != nil {
		httpx.WriteNotFound(w, "tax table")
		return
	}

	var req taxTableRequest
	if !decodeBody(w, r, &req) {
		return
	}
	// A version inherits what the caller did not restate: the name, and the
	// bands when the edit only moved the effective window.
	if strings.TrimSpace(req.Name) == "" {
		req.Name = prev.Name
	}
	if strings.TrimSpace(req.EffectiveFrom) == "" {
		httpx.WriteBadRequest(w, "effective_from is required - it is what makes this a new version")
		return
	}
	if len(req.Bands) == 0 {
		prevBands, err := h.q.ListTaxTableBands(ctx, prev.ID)
		if err != nil {
			slog.ErrorContext(ctx, "tax table version: load bands", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		for _, b := range prevBands {
			req.Bands = append(req.Bands, taxTableBandRequest{
				FromAmount: decimalInput{value: b.FromAmount, present: true},
				ToAmount:   decimalInput{value: nullStrStr(b.ToAmount), present: b.ToAmount.Valid},
				Rate:       decimalInput{value: b.Rate, present: true},
			})
		}
	}

	name, effectiveFrom, effectiveTo, sourceNote, status, bands, ok := parseTaxTableRequest(w, req, true)
	if !ok {
		return
	}
	if effectiveFrom.Equal(prev.EffectiveFrom) {
		httpx.WriteError(w, http.StatusConflict,
			"a version needs a different effective_from than the schedule it supersedes")
		return
	}
	closeTo := sql.NullTime{Time: effectiveFrom.AddDate(0, 0, -1), Valid: true}

	var newID uint64
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.InsertTaxTable(ctx, db.InsertTaxTableParams{
			Code: prev.Code, Name: name, EffectiveFrom: effectiveFrom,
			EffectiveTo: effectiveTo, SourceNote: sourceNote, Status: status,
		})
		if err != nil {
			return err
		}
		id, err := lastInsertID(res)
		if err != nil {
			return err
		}
		newID = id
		for i, b := range bands {
			if err := q.InsertTaxTableBand(ctx, db.InsertTaxTableBandParams{
				TaxTableID: id, BandOrder: uint32(i + 1),
				FromAmount: b.from, ToAmount: b.to, Rate: b.rate,
			}); err != nil {
				return err
			}
		}
		return q.CloseTaxTable(ctx, db.CloseTaxTableParams{
			NewEffectiveTo:     closeTo,
			ID:                 prev.ID,
			CompareEffectiveTo: closeTo,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "create tax table version", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionTaxTableVersion, EntityTaxTable, strconv.FormatUint(newID, 10), map[string]interface{}{
		"code": prev.Code, "supersedes": prev.ID,
		"effective_from": effectiveFrom.Format("2006-01-02"), "bands": len(bands),
	})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"id": newID, "code": prev.Code, "name": name,
		"effective_from": effectiveFrom.Format("2006-01-02"),
		"effective_to":   taxDateJSON(effectiveTo),
		"source_note":    nullStr(sourceNote), "status": status,
		"supersedes":     prev.ID,
		"bands":          taxBandsJSON(bands),
	})
}
