package handlers

// Payroll runs (doc 16): draft → calculated → approved → paid, with cancel
// from draft/calculated. Calculation freezes each employee's pay into run
// items + lines; approval and payment only move the header. A run cannot be
// approved or paid by whoever calculated it (segregation of duties).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// ---------------------------------------------------------------------------
// Views
// ---------------------------------------------------------------------------

// payrollRunJSON renders the shared run header fields from either row type.
func payrollRunJSON(runPID []byte, runNumber, payGroupName, payGroupFrequency, runType string,
	periodStart, periodEnd, payDate time.Time, taxMonth, status string,
	employeeCount uint32, totalGross, totalDeductions, totalNet, totalPaye, totalPension, totalEmployerCost string,
	warnings json.RawMessage, calculatedAt, approvedAt, paidAt, cancelledAt sql.NullTime,
	notes sql.NullString, createdAt time.Time, payGroupPublicID []byte) map[string]any {

	warn := any([]any{})
	if len(warnings) > 0 {
		var w any
		if json.Unmarshal(warnings, &w) == nil {
			warn = w
		}
	}
	return map[string]any{
		"public_id":           publicID(runPID),
		"run_number":          runNumber,
		"pay_group_id":        publicID(payGroupPublicID),
		"pay_group_name":      payGroupName,
		"pay_group_frequency": payGroupFrequency,
		"run_type":            runType,
		"period_start":        periodStart.Format("2006-01-02"),
		"period_end":          periodEnd.Format("2006-01-02"),
		"pay_date":            payDate.Format("2006-01-02"),
		"tax_month":           taxMonth,
		"status":              status,
		"employee_count":      employeeCount,
		"total_gross":         totalGross,
		"total_deductions":    totalDeductions,
		"total_net":           totalNet,
		"total_paye":          totalPaye,
		"total_pension":       totalPension,
		"total_employer_cost": totalEmployerCost,
		"warnings":            warn,
		"calculated_at":       nullTimeRFC3339(calculatedAt),
		"approved_at":         nullTimeRFC3339(approvedAt),
		"paid_at":             nullTimeRFC3339(paidAt),
		"cancelled_at":        nullTimeRFC3339(cancelledAt),
		"notes":               nullStr(notes),
		"created_at":          createdAt.Format(time.RFC3339),
	}
}

// ---------------------------------------------------------------------------
// Handlers
// ---------------------------------------------------------------------------

// ListPayrollRuns GET /v1/hr/payroll/runs?status=
func (h *HRHandler) ListPayrollRuns(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	limit, offset := page.Limit, page.Offset

	rows, err := h.q.ListPayrollRuns(ctx, db.ListPayrollRunsParams{
		CompanyID: scope.CompanyID,
		Column2:   status,
		Status:    status,
		Limit:     int32(limit),
		Offset:    int32(offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list payroll runs", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountPayrollRuns(ctx, db.CountPayrollRunsParams{
		CompanyID: scope.CompanyID, Column2: status, Status: status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count payroll runs", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, payrollRunJSON(row.PublicID, row.RunNumber, row.PayGroupName, row.PayGroupFrequency, row.RunType,
			row.PeriodStart, row.PeriodEnd, row.PayDate, row.TaxMonth, row.Status,
			row.EmployeeCount, row.TotalGross, row.TotalDeductions, row.TotalNet, row.TotalPaye, row.TotalPension, row.TotalEmployerCost,
			row.Warnings, row.CalculatedAt, row.ApprovedAt, row.PaidAt, row.CancelledAt,
			row.Notes, row.CreatedAt, row.PayGroupPublicID))
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.Pagination{Limit: limit, Offset: offset, Total: total})
}

// GetPayrollRun GET /v1/hr/payroll/runs/{public_id} — header + items + lines.
func (h *HRHandler) GetPayrollRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	run, err := h.q.GetPayrollRunByPublicID(ctx, db.GetPayrollRunByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: pid,
	})
	if err != nil {
		httpx.WriteNotFound(w, "payroll run")
		return
	}

	items, err := h.q.ListPayrollRunItems(ctx, db.ListPayrollRunItemsParams{
		CompanyID: scope.CompanyID, RunID: run.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list run items", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	itemViews := make([]map[string]any, 0, len(items))
	for _, it := range items {
		lines, err := h.q.ListPayrollItemLines(ctx, db.ListPayrollItemLinesParams{
			CompanyID: scope.CompanyID, RunItemID: it.ID,
		})
		if err != nil {
			slog.ErrorContext(ctx, "list item lines", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		lineViews := make([]map[string]any, 0, len(lines))
		for _, l := range lines {
			lineViews = append(lineViews, map[string]any{
				"line_type": l.LineType, "code": l.Code, "description": l.Description,
				"amount": l.Amount, "is_taxable": l.IsTaxable, "is_pensionable": l.IsPensionable,
				"source": l.Source,
			})
		}
		itemViews = append(itemViews, map[string]any{
			"public_id":           publicID(it.PublicID),
			"employee_public_id":  it.EmployeePublicID,
			"employee_name":       it.EmployeeName,
			"employee_number":     it.EmployeeNumber,
			"pay_basis":           it.PayBasis,
			"pay_frequency":       it.PayFrequency,
			"base_rate":           nullStr(it.BaseRate),
			"days_worked":         it.DaysWorked,
			"days_paid":           it.DaysPaid,
			"hours_worked":        it.HoursWorked,
			"hours_paid":          it.HoursPaid,
			"gross_pay":           it.GrossPay,
			"taxable_pay":         it.TaxablePay,
			"paye":                it.Paye,
			"employee_pension":    it.EmployeePension,
			"other_deductions":    it.OtherDeductions,
			"net_pay":             it.NetPay,
			"employer_pension":    it.EmployerPension,
			"total_employer_cost": it.TotalEmployerCost,
			"payment_status":      it.PaymentStatus,
			"payment_reference":   nullStr(it.PaymentReference),
			"paid_at":             nullTimeRFC3339(it.PaidAt),
			"lines":               lineViews,
		})
	}

	runView := payrollRunJSON(run.PublicID, run.RunNumber, run.PayGroupName, run.PayGroupFrequency, run.RunType,
		run.PeriodStart, run.PeriodEnd, run.PayDate, run.TaxMonth, run.Status,
		run.EmployeeCount, run.TotalGross, run.TotalDeductions, run.TotalNet, run.TotalPaye, run.TotalPension, run.TotalEmployerCost,
		run.Warnings, run.CalculatedAt, run.ApprovedAt, run.PaidAt, run.CancelledAt,
		run.Notes, run.CreatedAt, run.PayGroupPublicID)
	runView["calculated_by_current_user"] = run.CalculatedByUserID.Valid &&
		uint64(run.CalculatedByUserID.Int64) == scope.UserID
	runView["items"] = itemViews
	httpx.WriteSuccess(w, http.StatusOK, runView)
}

// CreatePayrollRun POST /v1/hr/payroll/runs — creates a draft for a pay group.
func (h *HRHandler) CreatePayrollRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req struct {
		PayGroupID  string `json:"pay_group_id"`
		RunType     string `json:"run_type"`
		PeriodStart string `json:"period_start"`
		PeriodEnd   string `json:"period_end"`
		PayDate     string `json:"pay_date"`
		TaxMonth    string `json:"tax_month"`
		Notes       string `json:"notes"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	groupPID, ok := parsePublicID(w, req.PayGroupID)
	if !ok {
		return
	}
	group, err := h.q.GetPayGroupByPublicID(ctx, db.GetPayGroupByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: groupPID,
	})
	if err != nil {
		httpx.WriteNotFound(w, "pay group")
		return
	}
	periodStart, err1 := time.Parse("2006-01-02", req.PeriodStart)
	periodEnd, err2 := time.Parse("2006-01-02", req.PeriodEnd)
	payDate, err3 := time.Parse("2006-01-02", req.PayDate)
	if err1 != nil || err2 != nil || err3 != nil || periodEnd.Before(periodStart) {
		httpx.WriteBadRequest(w, "valid period_start, period_end and pay_date are required")
		return
	}
	runType := req.RunType
	if runType == "" {
		runType = "regular"
	}
	switch runType {
	case "regular", "off_cycle", "final_settlement", "bonus":
	default:
		httpx.WriteBadRequest(w, "run_type must be regular, off_cycle, final_settlement or bonus")
		return
	}
	taxMonth := req.TaxMonth
	if taxMonth == "" {
		taxMonth = payDate.Format("2006-01")
	}

	n, err := h.q.NextPayrollRunNumber(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "next payroll run number", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	runNumber := "PR-" + strconv.FormatInt(int64(n), 10)
	pubID, pubIDStr := db.NewPublicID()
	res, err := h.q.CreatePayrollRun(ctx, db.CreatePayrollRunParams{
		PublicID:    pubID,
		CompanyID:   scope.CompanyID,
		RunNumber:   runNumber,
		PayGroupID:  group.ID,
		RunType:     runType,
		PeriodStart: periodStart,
		PeriodEnd:   periodEnd,
		PayDate:     payDate,
		TaxMonth:    taxMonth,
		Notes:       nullString(req.Notes),
	})
	if err != nil {
		slog.ErrorContext(ctx, "create payroll run", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	id, _ := res.LastInsertId()
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"public_id": pubIDStr, "id": id, "run_number": runNumber, "status": "draft",
	})
}

// CalculatePayrollRun POST /v1/hr/payroll/runs/{public_id}/calculate
func (h *HRHandler) CalculatePayrollRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	run, err := h.q.GetPayrollRunByPublicID(ctx, db.GetPayrollRunByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: pid,
	})
	if err != nil {
		httpx.WriteNotFound(w, "payroll run")
		return
	}
	var result struct {
		itemCount            uint32
		totalGross, totalNet string
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		lockedRun, err := q.LockPayrollRunForUpdate(ctx, db.LockPayrollRunForUpdateParams{
			CompanyID: scope.CompanyID, ID: run.ID,
		})
		if err != nil {
			return err
		}
		if lockedRun.Status != "draft" {
			return errf("only a draft run can be calculated")
		}

		setups, err := q.ListActivePaySetupsForGroup(ctx, db.ListActivePaySetupsForGroupParams{
			CompanyID: scope.CompanyID, PayGroupID: run.PayGroupID,
			EffectiveFrom: run.PeriodStart, EffectiveTo: sql.NullTime{Time: run.PeriodEnd, Valid: true},
		})
		if err != nil {
			return err
		}
		if len(setups) == 0 {
			return payrollCalculationError("no active employee pay setups for this pay group and period")
		}

		taxTable, err := q.GetActiveTaxTable(ctx, db.GetActiveTaxTableParams{
			EffectiveFrom: run.PayDate, EffectiveTo: sql.NullTime{Time: run.PayDate, Valid: true},
		})
		if errors.Is(err, sql.ErrNoRows) {
			return payrollCalculationError("no active tax table for the pay date")
		}
		if err != nil {
			return err
		}
		taxBands, err := q.ListTaxTableBands(ctx, taxTable.ID)
		if err != nil {
			return err
		}
		if len(taxBands) == 0 {
			return payrollCalculationError("the active tax table has no tax bands")
		}
		pensionRate, err := h.statutoryRate(ctx, q, "EMP_PENSION_MIN", run.PayDate)
		if errors.Is(err, sql.ErrNoRows) {
			return payrollCalculationError("employee pension rate is not configured for the pay date")
		}
		if err != nil {
			return err
		}
		erPensionRate, err := h.statutoryRate(ctx, q, "ER_PENSION_MIN", run.PayDate)
		if errors.Is(err, sql.ErrNoRows) {
			return payrollCalculationError("employer pension rate is not configured for the pay date")
		}
		if err != nil {
			return err
		}

		periodMonths := payrollPeriodMonths(run)
		warnings := []string{"Approved attendance/overtime, piecework/task payments, loans and one-off adjustments are not included in payroll calculations."}
		var totGross, totTaxable, totPensionable, totDeductions, totNet, totPaye, totPension, totEmployer float64
		itemCount := uint32(0)

		for _, s := range setups {
			calc, err := h.calculateEmployee(ctx, q, scope.CompanyID, s, run, taxBands, pensionRate, erPensionRate, periodMonths)
			if err != nil {
				return err
			}
			warnings = append(warnings, calc.warnings...)

			itemPubID, _ := db.NewPublicID()
			itemRes, err := q.InsertPayrollRunItem(ctx, db.InsertPayrollRunItemParams{
				PublicID:          itemPubID,
				CompanyID:         scope.CompanyID,
				RunID:             run.ID,
				EmployeeID:        s.EmployeeID,
				PaySetupID:        s.ID,
				ContractID:        s.ContractRowID,
				PayBasis:          s.PayBasis,
				PayFrequency:      s.PayFrequency,
				BaseRate:          s.BaseRate,
				DaysWorked:        strconv.FormatFloat(calc.daysWorked, 'f', 2, 64),
				DaysPaid:          strconv.FormatFloat(calc.daysPaid, 'f', 2, 64),
				HoursWorked:       strconv.FormatFloat(calc.hoursWorked, 'f', 2, 64),
				HoursPaid:         strconv.FormatFloat(calc.hoursPaid, 'f', 2, 64),
				GrossPay:          dec(calc.gross),
				TaxablePay:        dec(calc.taxable),
				PensionablePay:    dec(calc.pensionable),
				Paye:              dec(calc.paye),
				EmployeePension:   dec(calc.empPension),
				OtherDeductions:   dec(calc.otherDed),
				NetPay:            dec(calc.net),
				EmployerPension:   dec(calc.erPension),
				EmployerOtherCost: dec(calc.erOther),
				TotalEmployerCost: dec(calc.erTotal),
				CalcDetails:       calc.details,
			})
			if err != nil {
				return err
			}
			itemID, err := itemRes.LastInsertId()
			if err != nil {
				return err
			}
			for i, ln := range calc.lines {
				linePubID, _ := db.NewPublicID()
				pcID := sql.NullInt64{}
				if ln.componentID != 0 {
					pcID = sql.NullInt64{Int64: int64(ln.componentID), Valid: true}
				}
				if err := q.InsertPayrollItemLine(ctx, db.InsertPayrollItemLineParams{
					PublicID: linePubID, CompanyID: scope.CompanyID, RunItemID: uint64(itemID),
					PayComponentID: pcID, LineType: ln.lineType, Code: ln.code,
					Description: ln.description, Amount: dec(ln.amount),
					IsTaxable: ln.taxable, IsPensionable: ln.pensionable,
					Source: ln.source, SortOrder: int32(i),
				}); err != nil {
					return err
				}
			}

			itemCount++
			totGross += calc.gross
			totTaxable += calc.taxable
			totPensionable += calc.pensionable
			totDeductions += calc.paye + calc.empPension + calc.otherDed
			totNet += calc.net
			totPaye += calc.paye
			totPension += calc.empPension
			totEmployer += calc.erTotal
		}

		warnJSON, err := json.Marshal(warnings)
		if err != nil {
			return err
		}
		res, err := q.SetPayrollRunCalculated(ctx, db.SetPayrollRunCalculatedParams{
			EmployeeCount:      itemCount,
			TotalGross:         dec(totGross),
			TotalTaxable:       dec(totTaxable),
			TotalPensionable:   dec(totPensionable),
			TotalDeductions:    dec(totDeductions),
			TotalNet:           dec(totNet),
			TotalPaye:          dec(totPaye),
			TotalPension:       dec(totPension),
			TotalEmployerCost:  dec(totEmployer),
			TaxTableID:         sql.NullInt64{Int64: int64(taxTable.ID), Valid: true},
			Warnings:           warnJSON,
			CalculatedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
			CompanyID:          scope.CompanyID,
			ID:                 run.ID,
		})
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return errf("run can no longer be calculated")
		}
		result.itemCount = itemCount
		result.totalGross = dec(totGross)
		result.totalNet = dec(totNet)
		return nil
	})
	if err != nil {
		var calculationErr payrollCalculationError
		if errors.As(err, &calculationErr) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, calculationErr.Error())
			return
		}
		var userErr *boqUserError
		if errors.As(err, &userErr) {
			httpx.WriteError(w, http.StatusConflict, userErr.Error())
			return
		}
		slog.ErrorContext(ctx, "calculate payroll run", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"status": "calculated", "employee_count": result.itemCount,
		"total_gross": result.totalGross, "total_net": result.totalNet,
	})
}

// ApprovePayrollRun POST /v1/hr/payroll/runs/{public_id}/approve
func (h *HRHandler) ApprovePayrollRun(w http.ResponseWriter, r *http.Request) {
	h.transitionRun(w, r, "approve")
}

// MarkPayrollRunPaid POST /v1/hr/payroll/runs/{public_id}/pay {reference?}
func (h *HRHandler) MarkPayrollRunPaid(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	run, err := h.q.GetPayrollRunByPublicID(ctx, db.GetPayrollRunByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: pid,
	})
	if err != nil {
		httpx.WriteNotFound(w, "payroll run")
		return
	}
	// Segregation: the payer cannot be the person who calculated the run.
	if run.CalculatedByUserID.Valid && uint64(run.CalculatedByUserID.Int64) == scope.UserID {
		httpx.WriteError(w, http.StatusForbidden, "the person who calculated this run cannot mark it paid")
		return
	}
	var req struct {
		Reference string `json:"reference"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	req.Reference = strings.TrimSpace(req.Reference)
	if len(req.Reference) > 100 {
		httpx.WriteBadRequest(w, "payment reference must be 100 characters or fewer")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.MarkPayrollRunPaid(ctx, db.MarkPayrollRunPaidParams{
			CompanyID: scope.CompanyID, ID: run.ID,
		})
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return errf("only an approved run can be marked paid")
		}
		if err := q.MarkPayrollItemsPaid(ctx, db.MarkPayrollItemsPaidParams{
			PaymentReference: nullString(req.Reference),
			CompanyID:        scope.CompanyID, RunID: run.ID,
		}); err != nil {
			return err
		}
		return enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "payroll_payment", "payroll_run",
			run.ID, decVal(run.TotalNet), run.PayDate, "Payroll run "+run.RunNumber,
			scope.UserID, 0, 0, 0)
	})
	if err != nil {
		var userErr *boqUserError
		if errors.As(err, &userErr) {
			httpx.WriteError(w, http.StatusConflict, userErr.Error())
			return
		}
		slog.ErrorContext(ctx, "mark run paid", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"status": "paid"})
}

// CancelPayrollRun POST /v1/hr/payroll/runs/{public_id}/cancel
func (h *HRHandler) CancelPayrollRun(w http.ResponseWriter, r *http.Request) {
	h.transitionRun(w, r, "cancel")
}

func (h *HRHandler) transitionRun(w http.ResponseWriter, r *http.Request, action string) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	run, err := h.q.GetPayrollRunByPublicID(ctx, db.GetPayrollRunByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: pid,
	})
	if err != nil {
		httpx.WriteNotFound(w, "payroll run")
		return
	}
	var res sql.Result
	switch action {
	case "approve":
		// Segregation: approver cannot be the calculator.
		if run.CalculatedByUserID.Valid && uint64(run.CalculatedByUserID.Int64) == scope.UserID {
			httpx.WriteError(w, http.StatusForbidden, "the person who calculated this run cannot approve it")
			return
		}
		err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
			res, err := q.ApprovePayrollRun(ctx, db.ApprovePayrollRunParams{
				ApprovedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: scope.UserID != 0},
				CompanyID:        scope.CompanyID, ID: run.ID,
			})
			if err != nil {
				return err
			}
			affected, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if affected == 0 {
				return errf("run can no longer be approved")
			}
			return enqueuePayrollPostingEvents(ctx, q, run, scope.UserID, false)
		})
		if err != nil {
			var userErr *boqUserError
			if errors.As(err, &userErr) {
				httpx.WriteError(w, http.StatusConflict, userErr.Error())
				return
			}
			slog.ErrorContext(ctx, "payroll transition approve", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		httpx.WriteSuccess(w, http.StatusOK, map[string]any{"status": "approved"})
		return
	case "cancel":
		res, err = h.q.CancelPayrollRun(ctx, db.CancelPayrollRunParams{CompanyID: scope.CompanyID, ID: run.ID})
	}
	if err != nil {
		slog.ErrorContext(ctx, "payroll transition "+action, "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		httpx.WriteError(w, http.StatusConflict, "run cannot be "+action+"d from status "+run.Status)
		return
	}
	status := map[string]string{"approve": "approved", "cancel": "cancelled"}[action]
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"status": status})
}

// ---------------------------------------------------------------------------
// Calculation engine
// ---------------------------------------------------------------------------

type payrollLine struct {
	componentID uint64
	lineType    string
	code        string
	description string
	amount      float64
	taxable     bool
	pensionable bool
	source      string
}

type payrollCalculationError string

func (e payrollCalculationError) Error() string { return string(e) }

type employeeCalc struct {
	daysWorked, daysPaid             float64
	gross, taxable, pensionable      float64
	paye, empPension, otherDed       float64
	net, erPension, erOther, erTotal float64
	hoursWorked, hoursPaid           float64
	lines                            []payrollLine
	details                          json.RawMessage
	warnings                         []string
}

func (h *HRHandler) statutoryRate(ctx context.Context, q *db.Queries, code string, on time.Time) (float64, error) {
	v, err := q.GetStatutoryRate(ctx, db.GetStatutoryRateParams{
		Code: code, EffectiveFrom: on,
		EffectiveTo: sql.NullTime{Time: on, Valid: true},
	})
	if err != nil {
		return 0, err
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || f > 100 {
		return 0, errors.New("invalid statutory rate for " + code)
	}
	return f, nil
}

func payrollPeriodMonths(run db.GetPayrollRunByPublicIDRow) float64 {
	periodDays := float64(run.PeriodEnd.Sub(run.PeriodStart).Hours()/(24)) + 1
	if run.PayGroupFrequency == "monthly" && run.PeriodStart.Day() == 1 {
		lastDay := time.Date(run.PeriodStart.Year(), run.PeriodStart.Month()+1, 0, 0, 0, 0, 0, run.PeriodStart.Location())
		if run.PeriodEnd.Year() == lastDay.Year() && run.PeriodEnd.Month() == lastDay.Month() && run.PeriodEnd.Day() == lastDay.Day() {
			return 1
		}
	}
	return periodDays / 30
}

func (h *HRHandler) calculateEmployee(ctx context.Context, q *db.Queries, companyID uint64,
	s db.ListActivePaySetupsForGroupRow, run db.GetPayrollRunByPublicIDRow,
	bands []db.ListTaxTableBandsRow, pensionRate, erPensionRate, periodMonths float64) (employeeCalc, error) {

	workWeekDays := 6.0
	if s.ContractWorkWeekDays.Valid {
		workWeekDays = float64(s.ContractWorkWeekDays.Int16)
	}
	dailyHours := 8.0
	if s.ContractStandardDailyHours.Valid {
		parsedHours, err := strconv.ParseFloat(s.ContractStandardDailyHours.String, 64)
		if err != nil || parsedHours <= 0 {
			return employeeCalc{}, payrollCalculationError("employee " + s.EmployeeNumber + " has invalid standard daily hours")
		}
		dailyHours = parsedHours
	}
	c := employeeCalc{
		daysWorked:  periodMonths * 30 / 7 * workWeekDays,
		daysPaid:    periodMonths * 30 / 7 * workWeekDays,
		hoursWorked: periodMonths * 30 / 7 * workWeekDays * dailyHours,
		hoursPaid:   periodMonths * 30 / 7 * workWeekDays * dailyHours,
	}
	baseRate, err := strconv.ParseFloat(nullStrStr(s.BaseRate), 64)
	if err != nil || baseRate < 0 {
		return c, payrollCalculationError("employee " + s.EmployeeNumber + " has an invalid base rate")
	}

	// Recurring pay components and the pension fund's rate version are fetched
	// once: neither depends on the gross figure, which a net-basis rate has to
	// solve for below.
	comps, err := q.ListRecurringPayComponents(ctx, db.ListRecurringPayComponentsParams{
		CompanyID: companyID, EmployeeID: s.EmployeeID,
		EffectiveFrom: run.PeriodStart,
		EffectiveTo:   sql.NullTime{Time: run.PeriodEnd, Valid: true},
	})
	if err != nil {
		return c, err
	}
	var fundRate *db.PensionFundRate
	if s.IsPensionable && s.PensionFundID.Valid {
		row, err := q.GetEffectivePensionFundRate(ctx, db.GetEffectivePensionFundRateParams{
			CompanyID: companyID, PensionFundID: uint64(s.PensionFundID.Int64),
			EffectiveFrom: run.PayDate, EffectiveTo: sql.NullTime{Time: run.PayDate, Valid: true},
		})
		switch {
		case err == nil:
			fundRate = &row
		case errors.Is(err, sql.ErrNoRows):
		default:
			return c, err
		}
	}

	// computeForBasic runs the whole deduction stack for one candidate period
	// gross. strictNet stays off while a net rate is being solved, because a
	// trial gross below the target legitimately nets negative.
	computeForBasic := func(basicPay float64, strictNet bool) (employeeCalc, error) {
		calc := employeeCalc{
			daysWorked: c.daysWorked, daysPaid: c.daysPaid,
			hoursWorked: c.hoursWorked, hoursPaid: c.hoursPaid,
		}
		calc.gross = roundPayrollMoney(basicPay)
		basicPay = calc.gross
		calc.lines = append(calc.lines, payrollLine{lineType: "earning", code: "BASIC", description: "Basic pay", amount: calc.gross, taxable: true, pensionable: s.IsPensionable, source: "basic"})
		calc.taxable = calc.gross
		if s.IsPensionable {
			calc.pensionable = calc.gross
		}

		for _, pc := range comps {
			if pc.Kind == "benefit" {
				return calc, payrollCalculationError("pay component " + pc.Code + " is a benefit; benefit valuation is not implemented in payroll")
			}
			amount, amountErr := parsePayrollAmount(pc.Amount)
			if amountErr != nil {
				return calc, amountErr
			}
			percent, percentErr := parsePayrollAmount(pc.Percent)
			if percentErr != nil {
				return calc, percentErr
			}
			if percent > 100 {
				return calc, payrollCalculationError("pay component " + pc.Code + " has a percentage above 100")
			}
			amt := amount
			switch pc.CalcMethod {
			case "fixed", "manual":
				if !pc.Amount.Valid && !pc.Percent.Valid {
					return calc, payrollCalculationError("pay component " + pc.Code + " has no configured amount")
				}
				if !pc.Amount.Valid && pc.Percent.Valid {
					amt = basicPay * percent / 100
				}
			case "percent_of_basic":
				if !pc.Percent.Valid {
					return calc, payrollCalculationError("pay component " + pc.Code + " has no configured percentage")
				}
				amt = basicPay * percent / 100
			case "per_day_worked":
				if !pc.Amount.Valid {
					return calc, payrollCalculationError("pay component " + pc.Code + " has no configured daily rate")
				}
				amt = amount * calc.daysPaid
			case "per_hour":
				if !pc.Amount.Valid {
					return calc, payrollCalculationError("pay component " + pc.Code + " has no configured hourly rate")
				}
				amt = amount * calc.hoursPaid
			default:
				return calc, payrollCalculationError("pay component " + pc.Code + " has an unsupported calculation method")
			}
			if amt < 0 {
				return calc, payrollCalculationError("pay component " + pc.Code + " produced a negative amount")
			}
			amt = roundPayrollMoney(amt)
			if amt == 0 {
				continue
			}

			lineType := "earning"
			source := "allowance"
			switch pc.Kind {
			case "earning":
			case "deduction":
				lineType = "deduction"
				source = "adjustment"
			case "employer_cost":
				lineType = "employer_cost"
				source = "statutory"
			default:
				return calc, payrollCalculationError("pay component " + pc.Code + " has an unsupported kind")
			}
			calc.lines = append(calc.lines, payrollLine{
				componentID: uint64(pc.ID), lineType: lineType, code: pc.Code,
				description: pc.Name, amount: amt,
				taxable: pc.IsTaxable, pensionable: pc.IsPensionable, source: source,
			})
			switch pc.Kind {
			case "earning":
				calc.gross += amt
				if pc.IsTaxable {
					calc.taxable += amt
				}
				if pc.IsPensionable {
					calc.pensionable += amt
				}
			case "deduction":
				calc.otherDed += amt
			case "employer_cost":
				calc.erOther += amt
			}
		}
		calc.gross = roundPayrollMoney(calc.gross)
		calc.taxable = roundPayrollMoney(calc.taxable)
		calc.pensionable = roundPayrollMoney(calc.pensionable)
		calc.otherDed = roundPayrollMoney(calc.otherDed)

		// PAYE from tax bands on taxable pay.
		for _, b := range bands {
			from, err := strconv.ParseFloat(b.FromAmount, 64)
			if err != nil {
				return calc, errors.New("invalid tax band lower bound")
			}
			to := math.Inf(1)
			if b.ToAmount.Valid {
				to, err = strconv.ParseFloat(b.ToAmount.String, 64)
				if err != nil {
					return calc, errors.New("invalid tax band upper bound")
				}
			}
			rate, err := strconv.ParseFloat(b.Rate, 64)
			if err != nil || rate < 0 || rate > 1 {
				return calc, errors.New("invalid tax band rate")
			}
			taxable := math.Min(calc.taxable, to) - from
			if taxable > 0 {
				calc.paye += taxable * rate
			}
		}
		if calc.paye < 0 {
			calc.paye = 0
		}
		calc.paye = roundPayrollMoney(calc.paye)

		// Pension: employee + employer. The pay setup's fund resolves the rate
		// version in force on the pay date: a fixed monthly amount pays that amount
		// prorated across the period, a percentage applies to pensionable pay, and a
		// side the version leaves empty falls back to the statutory minimum rate.
		// Each side switches independently so a fund can fix one and leave the
		// other on rate.
		if s.IsPensionable {
			if fundRate == nil {
				calc.empPension = roundPayrollMoney(calc.pensionable * pensionRate / 100)
				calc.erPension = roundPayrollMoney(calc.pensionable * erPensionRate / 100)
			} else {
				var err error
				calc.empPension, err = pensionContribution(fundRate.EmployeeAmount, fundRate.EmployeeRate, calc.pensionable, pensionRate, periodMonths)
				if err != nil {
					return calc, payrollCalculationError("the pension fund on employee " + s.EmployeeNumber + " has invalid employee contribution terms")
				}
				calc.erPension, err = pensionContribution(fundRate.EmployerAmount, fundRate.EmployerRate, calc.pensionable, erPensionRate, periodMonths)
				if err != nil {
					return calc, payrollCalculationError("the pension fund on employee " + s.EmployeeNumber + " has invalid employer contribution terms")
				}
			}
		}
		calc.erOther = roundPayrollMoney(calc.erOther)
		calc.erTotal = roundPayrollMoney(calc.gross + calc.erPension + calc.erOther)
		if calc.paye > 0 {
			calc.lines = append(calc.lines, payrollLine{lineType: "statutory", code: "PAYE", description: "PAYE", amount: calc.paye, source: "statutory"})
		}
		if calc.empPension > 0 {
			calc.lines = append(calc.lines, payrollLine{lineType: "statutory", code: "EE_PENSION", description: "Employee pension", amount: calc.empPension, source: "statutory"})
		}
		if calc.erPension > 0 {
			calc.lines = append(calc.lines, payrollLine{lineType: "employer_cost", code: "ER_PENSION", description: "Employer pension", amount: calc.erPension, source: "statutory"})
		}

		calc.net = roundPayrollMoney(calc.gross - calc.paye - calc.empPension - calc.otherDed)
		if calc.net < 0 && strictNet {
			return calc, payrollCalculationError("employee " + s.EmployeeNumber + " has deductions greater than gross pay")
		}

		details, _ := json.Marshal(map[string]any{
			"basis": s.PayBasis, "rate_basis": s.RateBasis, "frequency": s.PayFrequency, "days_paid": calc.daysPaid,
		})
		calc.details = details
		return calc, nil
	}

	// The units the standing rate multiplies into a period figure: months for a
	// salary, days for a daily wage, hours for an hourly rate.
	var units float64
	switch s.PayBasis {
	case "monthly_salary":
		units = periodMonths
	case "daily_wage":
		units = c.daysPaid
	case "hourly":
		units = c.hoursPaid
	case "piece_rate", "task_based":
		return c, payrollCalculationError("employee " + s.EmployeeNumber + " uses a work-based pay basis that is not connected to payroll")
	default:
		return c, payrollCalculationError("employee " + s.EmployeeNumber + " has an unsupported pay basis")
	}

	if s.RateBasis != "net" {
		return computeForBasic(baseRate*units, true)
	}

	// Net basis: base_rate is the take-home target, so find the period gross
	// whose PAYE + pension + deductions leave exactly that much. Net is
	// monotonic in gross, which makes bisection exact rather than approximate.
	target := baseRate * units
	lo, hi := target, target*3+1000
	for i := 0; i < 10; i++ {
		probe, err := computeForBasic(hi, false)
		if err != nil {
			return c, err
		}
		if probe.net >= target {
			break
		}
		hi *= 2
		if i == 9 {
			return c, payrollCalculationError("employee " + s.EmployeeNumber +
				" cannot reach the net rate - deductions consume the whole gross")
		}
	}
	for i := 0; i < 50; i++ {
		mid := (lo + hi) / 2
		calc, err := computeForBasic(mid, false)
		if err != nil {
			return c, err
		}
		if calc.net < target {
			lo = mid
		} else {
			hi = mid
		}
	}
	return computeForBasic(hi, true)
}

func parsePayrollAmount(value sql.NullString) (float64, error) {
	if !value.Valid {
		return 0, nil
	}
	amount, err := strconv.ParseFloat(value.String, 64)
	if err != nil || amount < 0 {
		return 0, errors.New("invalid amount on recurring pay component")
	}
	return amount, nil
}

func roundPayrollMoney(amount float64) float64 {
	return math.Round(amount*100) / 100
}

// pensionContribution resolves one side of a fund's pension terms: a fixed
// monthly amount wins, then the version's own percentage, then the statutory
// minimum rate. Rates are stored as percents (7.5 means 7.5%).
func pensionContribution(amount sql.NullString, rate sql.NullString, pensionable, statutoryRate, periodMonths float64) (float64, error) {
	if amount.Valid {
		value, err := strconv.ParseFloat(amount.String, 64)
		if err != nil || value < 0 {
			return 0, errors.New("invalid fixed pension amount")
		}
		return roundPayrollMoney(value * periodMonths), nil
	}
	if rate.Valid {
		value, err := strconv.ParseFloat(rate.String, 64)
		if err != nil || value < 0 || value > 100 {
			return 0, errors.New("invalid pension rate")
		}
		return roundPayrollMoney(pensionable * value / 100), nil
	}
	return roundPayrollMoney(pensionable * statutoryRate / 100), nil
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func dec(f float64) string {
	return strconv.FormatFloat(math.Round(f*100)/100, 'f', 2, 64)
}
