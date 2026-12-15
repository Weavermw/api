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

// payrollAwaitingApproval reports whether the run's latest engine request of
// the given entity type is still pending, so the UI can badge the run and
// point at the Approvals inbox.
func (h *HRHandler) payrollAwaitingApproval(ctx context.Context, companyID, runID uint64, entityType string) (bool, string) {
	req, err := h.q.GetLatestApprovalRequestForEntity(ctx, db.GetLatestApprovalRequestForEntityParams{
		CompanyID:  companyID,
		EntityType: sql.NullString{String: entityType, Valid: true},
		EntityID:   runID,
	})
	if err != nil || req.Status != "pending" {
		return false, ""
	}
	return true, publicID(req.PublicID)
}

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
		FINDINSET: status,
		Limit:     int32(limit),
		Offset:    int32(offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list payroll runs", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountPayrollRuns(ctx, db.CountPayrollRunsParams{
		CompanyID: scope.CompanyID, Column2: status, FINDINSET: status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "count payroll runs", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		view := payrollRunJSON(row.PublicID, row.RunNumber, row.PayGroupName, row.PayGroupFrequency, row.RunType,
			row.PeriodStart, row.PeriodEnd, row.PayDate, row.TaxMonth, row.Status,
			row.EmployeeCount, row.TotalGross, row.TotalDeductions, row.TotalNet, row.TotalPaye, row.TotalPension, row.TotalEmployerCost,
			row.Warnings, row.CalculatedAt, row.ApprovedAt, row.PaidAt, row.CancelledAt,
			row.Notes, row.CreatedAt, row.PayGroupPublicID)
		switch row.Status {
		case "calculated":
			if awaiting, reqID := h.payrollAwaitingApproval(ctx, scope.CompanyID, row.ID, ApprovalEntityPayrollRun); awaiting {
				view["awaiting_approval"] = true
				view["approval_request_id"] = reqID
			}
		case "approved":
			if awaiting, reqID := h.payrollAwaitingApproval(ctx, scope.CompanyID, row.ID, ApprovalEntityPayrollPayment); awaiting {
				view["payment_awaiting_approval"] = true
				view["payment_request_id"] = reqID
			}
		}
		view["payment_bank_account_id"] = nullPublicID(row.PaymentBankAccountPublicID)
		view["payment_bank_account_name"] = nullStr(row.PaymentBankAccountName)
		view["scope_employee_count"] = row.ScopeEmployeeCount
		out = append(out, view)
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"payroll_runs": out}, httpx.Pagination{Limit: limit, Offset: offset, Total: total})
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
			"overtime_hours":      it.OvertimeHours,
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
			"payment_method":      nullStr(it.PaymentMethod),
			"mobile_operator":     nullStr(it.MobileOperator),
			"mobile_account_name": nullStr(it.MobileAccountName),
			"mobile_phone":        nullStr(it.MobilePhone),
			"bank_name":           nullStr(it.BankName),
			"bank_account_name":   nullStr(it.BankAccountName),
			"bank_account_number": nullStr(it.BankAccountNumber),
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
	switch run.Status {
	case "calculated":
		if awaiting, reqID := h.payrollAwaitingApproval(ctx, scope.CompanyID, run.ID, ApprovalEntityPayrollRun); awaiting {
			runView["awaiting_approval"] = true
			runView["approval_request_id"] = reqID
		}
	case "approved":
		if awaiting, reqID := h.payrollAwaitingApproval(ctx, scope.CompanyID, run.ID, ApprovalEntityPayrollPayment); awaiting {
			runView["payment_awaiting_approval"] = true
			runView["payment_request_id"] = reqID
		}
	}
	runView["payment_bank_account_id"] = nullPublicID(run.PaymentBankAccountPublicID)
	runView["payment_bank_account_name"] = nullStr(run.PaymentBankAccountName)
	scoped, err := h.q.ListPayrollRunEmployees(ctx, db.ListPayrollRunEmployeesParams{
		CompanyID: scope.CompanyID, RunID: run.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list run scope", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	scopedViews := make([]map[string]any, 0, len(scoped))
	for _, e := range scoped {
		scopedViews = append(scopedViews, map[string]any{
			"employee_public_id": e.EmployeePublicID,
			"employee_number":    e.EmployeeNumber,
			"employee_name":      e.EmployeeName,
		})
	}
	runView["scope_employee_count"] = len(scopedViews)
	runView["scoped_employees"] = scopedViews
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
		PayGroupID  string   `json:"pay_group_id"`
		RunType     string   `json:"run_type"`
		PeriodStart string   `json:"period_start"`
		PeriodEnd   string   `json:"period_end"`
		PayDate     string   `json:"pay_date"`
		TaxMonth    string   `json:"tax_month"`
		Notes       string   `json:"notes"`
		EmployeeIDs []string `json:"employee_ids"`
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

	// Employee scope: off_cycle and final_settlement exist precisely to pay a
	// chosen few, so an unscoped run of either would just be a second regular
	// run paying the whole group twice. regular and bonus may stay unscoped -
	// a company-wide bonus is a legitimate run.
	scopeEmployeeIDs := make([]uint64, 0, len(req.EmployeeIDs))
	seenScope := map[uint64]bool{}
	for _, raw := range req.EmployeeIDs {
		empPID, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		emp, err := h.q.GetEmployeeRecordByPublicID(ctx, db.GetEmployeeRecordByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: empPID,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "employee "+raw+" was not found in this company")
			return
		}
		if !seenScope[emp.ID] {
			seenScope[emp.ID] = true
			scopeEmployeeIDs = append(scopeEmployeeIDs, emp.ID)
		}
	}
	switch runType {
	case "off_cycle", "final_settlement":
		if len(scopeEmployeeIDs) == 0 {
			httpx.WriteBadRequest(w, runType+" runs must name the employees they pay")
			return
		}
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
	var runPK uint64
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.CreatePayrollRun(ctx, db.CreatePayrollRunParams{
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
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		runPK = uint64(id)
		for _, empID := range scopeEmployeeIDs {
			if err := q.InsertPayrollRunEmployee(ctx, db.InsertPayrollRunEmployeeParams{
				CompanyID: scope.CompanyID, RunID: runPK, EmployeeID: empID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "create payroll run", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"public_id": pubIDStr, "id": runPK, "run_number": runNumber, "status": "draft",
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
	var scopeSkipWarning string
	ph := &ProjectsHandler{store: h.store}
	var approvalReq db.ApprovalRequest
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

		// Scoped runs pay only the employees named at creation; an unscoped run
		// pays every active setup in the group. The scoped query is wider on
		// employee status so a final settlement can still pay somebody already
		// marked terminated.
		scopeEmployeeIDs, err := q.ListPayrollRunEmployeeIDs(ctx, db.ListPayrollRunEmployeeIDsParams{
			CompanyID: scope.CompanyID, RunID: run.ID,
		})
		if err != nil {
			return err
		}
		var setups []db.ListActivePaySetupsForGroupRow
		if len(scopeEmployeeIDs) == 0 {
			setups, err = q.ListActivePaySetupsForGroup(ctx, db.ListActivePaySetupsForGroupParams{
				CompanyID: scope.CompanyID, PayGroupID: run.PayGroupID,
				EffectiveFrom: run.PeriodStart, EffectiveTo: sql.NullTime{Time: run.PeriodEnd, Valid: true},
			})
		} else {
			scoped, serr := q.ListPaySetupsForScopedEmployees(ctx, db.ListPaySetupsForScopedEmployeesParams{
				CompanyID: scope.CompanyID, PayGroupID: run.PayGroupID,
				EffectiveFrom: run.PeriodStart, EffectiveTo: sql.NullTime{Time: run.PeriodEnd, Valid: true},
				EmployeeIds:   scopeEmployeeIDs,
			})
			if serr != nil {
				return serr
			}
			setups = make([]db.ListActivePaySetupsForGroupRow, 0, len(scoped))
			for _, row := range scoped {
				setups = append(setups, scopedSetupToGroupRow(row))
			}
		}
		if err != nil {
			return err
		}
		if len(setups) == 0 {
			return payrollCalculationError("no active employee pay setups for this pay group and period")
		}

		// Scoped employees with no setup in this group are named in the run's
		// warnings rather than silently dropped.
		if len(scopeEmployeeIDs) > 0 {
			scopedRows, serr := q.ListPayrollRunEmployees(ctx, db.ListPayrollRunEmployeesParams{
				CompanyID: scope.CompanyID, RunID: run.ID,
			})
			if serr != nil {
				return serr
			}
			paid := map[uint64]bool{}
			for _, s := range setups {
				paid[s.EmployeeID] = true
			}
			var skipped []string
			for _, row := range scopedRows {
				if !paid[row.EmployeeID] {
					skipped = append(skipped, row.EmployeeName)
				}
			}
			if len(skipped) > 0 {
				scopeSkipWarning = "Selected employees with no active pay setup in this group were skipped: " + strings.Join(skipped, ", ")
			}
		}

		settings, err := payrollSettingsFor(ctx, q, scope.CompanyID)
		if err != nil {
			return err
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

		periodMonths := payrollPeriodMonths(run.PayGroupFrequency, run.PeriodStart, run.PeriodEnd)
		info := payrollRunInfo{
			id: run.ID, runType: run.RunType,
			periodStart: run.PeriodStart, periodEnd: run.PeriodEnd,
			payDate: run.PayDate, taxMonth: run.TaxMonth,
		}
		warnings := []string{}
		if scopeSkipWarning != "" {
			warnings = append(warnings, scopeSkipWarning)
		}
		var totGross, totTaxable, totPensionable, totDeductions, totNet, totPaye, totPension, totEmployer float64
		itemCount := uint32(0)

		for _, s := range setups {
			calc, err := h.calculateEmployee(ctx, q, scope.CompanyID, s, info, settings, taxBands, pensionRate, erPensionRate, periodMonths)
			if err != nil {
				return err
			}
			warnings = append(warnings, calc.warnings...)
			// A bonus run pays only what was assigned for it; somebody with no
			// one-off earnings gets no payslip rather than an empty one.
			if calc.empty {
				continue
			}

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
				OvertimeHours:     strconv.FormatFloat(calc.overtimeHours, 'f', 2, 64),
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
				// Payout details are snapshotted from the employee record so the
				// payslip keeps the method that was true at calculation time.
				PaymentMethod:      s.PaymentMethod,
				MobileOperator:     s.MobileOperator,
				MobileAccountName:  s.MobileAccountName,
				MobilePhone:        s.MobilePhone,
				BankName:           s.EmpBankName,
				BankAccountName:    s.BankAccountName,
				BankAccountNumber:  s.BankAccountNumber,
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
		// Calculating a run opens its approval chain in the shared engine.
		// A company with no payroll_run rule keeps the legacy direct-approve
		// path: the run still lands on 'calculated' and HR approves it from
		// the Payroll tab.
		submitted, err := ph.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntityPayrollRun, run.ID, sql.NullInt64{}, dec(totNet))
		switch {
		case err == nil:
			approvalReq = submitted
		case errors.Is(err, errNoApprovalRule):
		default:
			return err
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
	if approvalReq.Status == "pending" {
		ph.notifyApprovalRequested(ctx, scope, approvalReq)
	}
	runStatus := "calculated"
	if approvalReq.Status == "approved" {
		runStatus = "approved"
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"status": runStatus, "employee_count": result.itemCount,
		"total_gross": result.totalGross, "total_net": result.totalNet,
		"approval_status": approvalReq.Status,
	})
}

// ApprovePayrollRun POST /v1/hr/payroll/runs/{public_id}/approve
func (h *HRHandler) ApprovePayrollRun(w http.ResponseWriter, r *http.Request) {
	h.transitionRun(w, r, "approve")
}

// payrollPaymentBankAccount resolves the bank or mobile-money account finance
// chose to fund a payroll payment. The account must be active and mapped to a
// ledger account - the payroll_payment posting credits that GL account, which
// is what actually reduces the account's balance.
func payrollPaymentBankAccount(ctx context.Context, q *db.Queries,
	companyID uint64, accountID sql.NullInt64) (db.BankAccount, error) {

	if !accountID.Valid {
		return db.BankAccount{}, errf("select the paying bank account before confirming this payment")
	}
	bank, err := q.GetBankAccountByID(ctx, db.GetBankAccountByIDParams{
		CompanyID: companyID, ID: uint64(accountID.Int64),
	})
	if err != nil {
		return db.BankAccount{}, err
	}
	if bank.Status != "active" {
		return db.BankAccount{}, errf("the paying account %q is inactive", bank.Name)
	}
	if !bank.GlAccountID.Valid {
		return db.BankAccount{}, errf("the paying account %q has no ledger account configured", bank.Name)
	}
	return bank, nil
}

// SetPayrollPaymentAccount POST /v1/hr/payroll/runs/{public_id}/payment-account
// {bank_account_public_id} — finance names the account that will fund the
// payment. This is the step that must happen before the payroll_payment
// approval is confirmed; the approval outcome refuses to pay without it.
func (h *HRHandler) SetPayrollPaymentAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req struct {
		BankAccountPublicID string `json:"bank_account_public_id"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	bankPID, ok := parsePublicID(w, req.BankAccountPublicID)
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
	if run.Status != "approved" {
		httpx.WriteError(w, http.StatusConflict, "only an approved payroll run awaiting payment can have its paying account set")
		return
	}
	bank, err := h.q.GetBankAccountByPublicID(ctx, db.GetBankAccountByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: bankPID,
	})
	if err != nil {
		httpx.WriteNotFound(w, "bank account")
		return
	}
	if bank.Status != "active" {
		httpx.WriteError(w, http.StatusConflict, "the paying account is inactive")
		return
	}
	if !bank.GlAccountID.Valid {
		httpx.WriteError(w, http.StatusConflict, "the paying account has no ledger account configured")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		locked, err := q.LockPayrollRunForUpdate(ctx, db.LockPayrollRunForUpdateParams{
			CompanyID: scope.CompanyID, ID: run.ID,
		})
		if err != nil {
			return err
		}
		if locked.Status != "approved" {
			return errf("only an approved payroll run awaiting payment can have its paying account set")
		}
		return q.SetPayrollRunPaymentBankAccount(ctx, db.SetPayrollRunPaymentBankAccountParams{
			PaymentBankAccountID: sql.NullInt64{Int64: int64(bank.ID), Valid: true},
			CompanyID:            scope.CompanyID,
			ID:                   run.ID,
		})
	})
	if err != nil {
		var userErr *boqUserError
		if errors.As(err, &userErr) {
			httpx.WriteError(w, http.StatusConflict, userErr.Error())
			return
		}
		slog.ErrorContext(ctx, "set payroll payment account", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"payment_bank_account_id":   publicID(bank.PublicID),
		"payment_bank_account_name": bank.Name,
	})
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
	// Segregation: the payer cannot be the person who calculated the run -
	// unless they hold the owner role (doc 16's informed exception).
	if run.CalculatedByUserID.Valid && uint64(run.CalculatedByUserID.Int64) == scope.UserID &&
		scope.RoleCode != "owner" {
		httpx.WriteError(w, http.StatusForbidden, "the person who calculated this run cannot mark it paid")
		return
	}
	// A run whose payment is in the approval engine is settled there; this
	// endpoint only serves runs finance pays directly.
	if latest, lerr := h.q.GetLatestApprovalRequestForEntity(ctx, db.GetLatestApprovalRequestForEntityParams{
		CompanyID:  scope.CompanyID,
		EntityType: sql.NullString{String: ApprovalEntityPayrollPayment, Valid: true},
		EntityID:   run.ID,
	}); lerr == nil && latest.Status == "pending" {
		httpx.WriteError(w, http.StatusConflict, "this run's payment is awaiting approval in the Approvals inbox")
		return
	}
	var req struct {
		Reference              string `json:"reference"`
		PaymentAccountPublicID string `json:"payment_account_public_id"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	req.Reference = strings.TrimSpace(req.Reference)
	if len(req.Reference) > 100 {
		httpx.WriteBadRequest(w, "payment reference must be 100 characters or fewer")
		return
	}
	// The paying account can be named on this call or pre-selected through the
	// payment-account endpoint; either way the payroll_payment posting credits
	// that account's ledger account.
	payAccountID := run.PaymentBankAccountID
	if pid := strings.TrimSpace(req.PaymentAccountPublicID); pid != "" {
		bankPID, ok := parsePublicID(w, pid)
		if !ok {
			return
		}
		bank, err := h.q.GetBankAccountByPublicID(ctx, db.GetBankAccountByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: bankPID,
		})
		if err != nil {
			httpx.WriteNotFound(w, "bank account")
			return
		}
		payAccountID = sql.NullInt64{Int64: int64(bank.ID), Valid: true}
	}
	if !payAccountID.Valid {
		httpx.WriteError(w, http.StatusConflict, "select the paying bank account before marking this run paid")
		return
	}
	var payBank db.BankAccount
	if payAccountID.Valid {
		var err error
		payBank, err = payrollPaymentBankAccount(ctx, h.q, scope.CompanyID, payAccountID)
		if err != nil {
			var userErr *boqUserError
			if errors.As(err, &userErr) {
				httpx.WriteError(w, http.StatusConflict, userErr.Error())
				return
			}
			slog.ErrorContext(ctx, "resolve payroll payment account", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}
	creditAccountID := uint64(0)
	if payBank.GlAccountID.Valid {
		creditAccountID = uint64(payBank.GlAccountID.Int64)
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if payAccountID.Valid {
			if err := q.SetPayrollRunPaymentBankAccount(ctx, db.SetPayrollRunPaymentBankAccountParams{
				PaymentBankAccountID: payAccountID,
				CompanyID:            scope.CompanyID,
				ID:                   run.ID,
			}); err != nil {
				return err
			}
		}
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
		if err := finalizePayrollRunSources(ctx, q, scope.CompanyID, run.ID,
			run.PayDate, run.TaxMonth, scope.UserID); err != nil {
			return err
		}
		description := "Payroll run " + run.RunNumber
		if payBank.Name != "" {
			description += " via " + payBank.Name
		}
		return enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "payroll_payment", "payroll_run",
			run.ID, decVal(run.TotalNet), run.PayDate, description,
			scope.UserID, 0, 0, creditAccountID)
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
	switch action {
	case "approve":
		// Segregation: approver cannot be the calculator, with the same owner
		// exception the rest of the engine applies (doc 16 rule 4).
		if run.CalculatedByUserID.Valid && uint64(run.CalculatedByUserID.Int64) == scope.UserID &&
			scope.RoleCode != "owner" {
			httpx.WriteError(w, http.StatusForbidden, "the person who calculated this run cannot approve it")
			return
		}
		// A run with a live approval request is decided in the Approvals
		// inbox; this endpoint only serves runs that never entered the engine.
		latest, lerr := h.q.GetLatestApprovalRequestForEntity(ctx, db.GetLatestApprovalRequestForEntityParams{
			CompanyID:  scope.CompanyID,
			EntityType: sql.NullString{String: ApprovalEntityPayrollRun, Valid: true},
			EntityID:   run.ID,
		})
		if lerr != nil && !errors.Is(lerr, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "payroll approve: approval lookup failed", "error", lerr)
			httpx.WriteInternalError(w)
			return
		}
		if lerr == nil && latest.Status == "pending" {
			httpx.WriteError(w, http.StatusConflict, "this run is awaiting approval in the Approvals inbox")
			return
		}
		ph := &ProjectsHandler{store: h.store}
		var payReq db.ApprovalRequest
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
			if err := enqueuePayrollPostingEvents(ctx, q, run, scope.UserID, false); err != nil {
				return err
			}
			// An approved final settlement ends the employment it pays out.
			if run.RunType == "final_settlement" {
				if err := settleFinalRunContracts(ctx, q, scope.CompanyID, run.ID, run.PeriodEnd); err != nil {
					return err
				}
			}
			// Escalate to finance in the same transaction: companies with a
			// payroll_payment rule get an Approvals inbox item for the
			// accountant; everyone else keeps the direct "Mark paid" path.
			if run.CalculatedByUserID.Valid {
				req, serr := ph.submitApproval(ctx, q, scope.CompanyID,
					uint64(run.CalculatedByUserID.Int64), ApprovalEntityPayrollPayment,
					run.ID, sql.NullInt64{}, run.TotalNet)
				switch {
				case serr == nil:
					payReq = req
				case errors.Is(serr, errNoApprovalRule):
				default:
					return serr
				}
			}
			return nil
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
		if payReq.Status == "pending" {
			ph.notifyApprovalRequested(ctx, scope, payReq)
		}
		httpx.WriteSuccess(w, http.StatusOK, map[string]any{"status": "approved"})
		return
	case "cancel":
		err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
			res, err := q.CancelPayrollRun(ctx, db.CancelPayrollRunParams{CompanyID: scope.CompanyID, ID: run.ID})
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return errf("run cannot be cancelled from status %s", run.Status)
			}
			// A calculated run can have a live approval request; cancel it in
			// the same transaction so the inbox does not keep a dead item.
			latest, err := q.GetLatestApprovalRequestForEntity(ctx, db.GetLatestApprovalRequestForEntityParams{
				CompanyID:  scope.CompanyID,
				EntityType: sql.NullString{String: ApprovalEntityPayrollRun, Valid: true},
				EntityID:   run.ID,
			})
			if errors.Is(err, sql.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if latest.Status != "pending" {
				return nil
			}
			if err := q.CancelApprovalRequest(ctx, db.CancelApprovalRequestParams{
				CompanyID: scope.CompanyID, ID: latest.ID,
			}); err != nil {
				return err
			}
			return q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
				CompanyID: scope.CompanyID, RequestID: latest.ID,
				EventType:   "cancelled",
				ActorUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			})
		})
	}
	if err != nil {
		var userErr *boqUserError
		if errors.As(err, &userErr) {
			httpx.WriteError(w, http.StatusConflict, userErr.Error())
			return
		}
		slog.ErrorContext(ctx, "payroll transition "+action, "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"status": "cancelled"})
}

// DeletePayrollRun DELETE /v1/hr/payroll/runs/{public_id}
// Only a draft may be deleted - it was never calculated, so nothing was
// frozen and no approval was opened. Once a run is calculated it may be sitting
// in the approval engine, and a cancelled run is a record; both are refused.
func (h *HRHandler) DeletePayrollRun(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	pid, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	res, err := h.q.DeletePayrollRunDraft(ctx, db.DeletePayrollRunDraftParams{
		CompanyID: scope.CompanyID, PublicID: pid,
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete payroll run", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if n, err := res.RowsAffected(); err != nil {
		slog.ErrorContext(ctx, "delete payroll run", "error", err)
		httpx.WriteInternalError(w)
		return
	} else if n == 0 {
		httpx.WriteError(w, http.StatusConflict, "only a draft payroll run can be deleted - calculated, approved, paid and cancelled runs are kept as records")
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"deleted": true})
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
	overtimeHours                    float64
	lines                            []payrollLine
	details                          json.RawMessage
	warnings                         []string
	empty                            bool // bonus run with nothing to pay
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

func payrollPeriodMonths(frequency string, periodStart, periodEnd time.Time) float64 {
	periodDays := float64(periodEnd.Sub(periodStart).Hours()/(24)) + 1
	if frequency == "monthly" && periodStart.Day() == 1 {
		lastDay := time.Date(periodStart.Year(), periodStart.Month()+1, 0, 0, 0, 0, 0, periodStart.Location())
		if periodEnd.Year() == lastDay.Year() && periodEnd.Month() == lastDay.Month() && periodEnd.Day() == lastDay.Day() {
			return 1
		}
	}
	return periodDays / 30
}

// payrollRunInfo carries the run fields the engine needs, decoupled from which
// sqlc row type the caller happened to lock.
type payrollRunInfo struct {
	id          uint64
	runType     string
	periodStart time.Time
	periodEnd   time.Time
	payDate     time.Time
	taxMonth    string
}

// payrollSettings is the hr_settings slice payroll actually reads, parsed once
// per run so overtime multipliers and the deduction cap are numbers, not strings.
type payrollSettings struct {
	prorationMethod     string
	otNormalMult        float64
	otRestMult          float64
	otHolidayMult       float64
	maxDeductionPercent float64 // 0 means no cap
	leaveYearStartMonth uint8
}

func payrollSettingsFor(ctx context.Context, q *db.Queries, companyID uint64) (payrollSettings, error) {
	s := payrollSettings{
		prorationMethod: "calendar_days",
		otNormalMult:    1.5, otRestMult: 2, otHolidayMult: 2,
	}
	row, err := q.GetHRSettings(ctx, companyID)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if row.ProrationMethod != "" {
		s.prorationMethod = row.ProrationMethod
	}
	parse := func(raw string, fallback float64) float64 {
		v, perr := strconv.ParseFloat(raw, 64)
		if perr != nil || v <= 0 {
			return fallback
		}
		return v
	}
	s.otNormalMult = parse(row.OvertimeNormalMult, s.otNormalMult)
	s.otRestMult = parse(row.OvertimeRestMult, s.otRestMult)
	s.otHolidayMult = parse(row.OvertimeHolidayMult, s.otHolidayMult)
	if row.MaxDeductionPercent.Valid {
		if v, perr := strconv.ParseFloat(row.MaxDeductionPercent.String, 64); perr == nil && v > 0 && v <= 100 {
			s.maxDeductionPercent = v
		}
	}
	s.leaveYearStartMonth = row.LeaveYearStartMonth
	return s, nil
}

// scopedSetupToGroupRow adapts the scoped-setups row to the shape the engine
// consumes. The two queries select identical columns; only the sqlc row type
// differs.
func scopedSetupToGroupRow(row db.ListPaySetupsForScopedEmployeesRow) db.ListActivePaySetupsForGroupRow {
	return db.ListActivePaySetupsForGroupRow{
		ID: row.ID, PublicID: row.PublicID, CompanyID: row.CompanyID,
		EmployeeID: row.EmployeeID, ContractID: row.ContractID, PayGroupID: row.PayGroupID,
		PayBasis: row.PayBasis, PayFrequency: row.PayFrequency, BaseRate: row.BaseRate,
		Currency: row.Currency, OvertimeEligible: row.OvertimeEligible,
		PaidPublicHolidays: row.PaidPublicHolidays, IsPensionable: row.IsPensionable,
		PensionFundID: row.PensionFundID, EffectiveFrom: row.EffectiveFrom,
		EffectiveTo: row.EffectiveTo, Status: row.Status, Reason: row.Reason,
		RequestedByUserID: row.RequestedByUserID, ApprovedByUserID: row.ApprovedByUserID,
		ApprovedAt: row.ApprovedAt, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		RateBasis: row.RateBasis,
		FirstName: row.FirstName, LastName: row.LastName,
		EmployeeNumber: row.EmployeeNumber, EmployeePublicID: row.EmployeePublicID,
		PaymentMethod: row.PaymentMethod, MobileOperator: row.MobileOperator,
		MobileAccountName: row.MobileAccountName, MobilePhone: row.MobilePhone,
		EmpBankName: row.EmpBankName, BankAccountName: row.BankAccountName,
		BankAccountNumber: row.BankAccountNumber,
		ContractRowID: row.ContractRowID, ContractNumber: row.ContractNumber,
		ContractWorkWeekDays: row.ContractWorkWeekDays,
		ContractStandardDailyHours: row.ContractStandardDailyHours,
		ContractStandardWeeklyHours: row.ContractStandardWeeklyHours,
	}
}

// payrollSources is everything the engine gathers for one employee before the
// arithmetic starts: attendance outcomes, loans, work payments, adjustments
// and - for a final settlement - the leave balances being cashed out.
type payrollSources struct {
	attendanceDays  map[string]float64 // status -> day count
	attendanceHours map[string]float64 // status -> summed hours_worked
	otHours         map[string]float64 // overtime_type -> approved hours
	draftAttendance int64
	hasAttendance   bool

	loans        []db.ListActiveEmployeeLoansRow
	piecework    []db.ListPayrollPieceworkRow
	taskPayments []db.ListPayrollTaskPaymentsRow
	adjustments  []db.ListApprovedPayrollAdjustmentsRow
	leaveTypes   []db.ListLeavePayoutBalancesRow
}

// payrollSourcesFor reads every input the calculation needs for one employee.
// A bonus run skips attendance entirely - it prices only what was assigned
// for it - but still honours loans and adjustments, which are deductions on
// any payment.
func (h *HRHandler) payrollSourcesFor(ctx context.Context, q *db.Queries, companyID uint64,
	s db.ListActivePaySetupsForGroupRow, info payrollRunInfo) (payrollSources, error) {

	src := payrollSources{
		attendanceDays:  map[string]float64{},
		attendanceHours: map[string]float64{},
		otHours:         map[string]float64{},
	}

	if info.runType != "bonus" {
		rows, err := q.SumAttendanceForPeriod(ctx, db.SumAttendanceForPeriodParams{
			CompanyID: companyID, EmployeeID: s.EmployeeID,
			FromWorkDate: info.periodStart, ToWorkDate: info.periodEnd,
		})
		if err != nil {
			return src, err
		}
		for _, r := range rows {
			src.attendanceDays[r.Status] = float64(r.Days)
			src.attendanceHours[r.Status] = r.Hours
			src.otHours["normal"] += r.OtNormal
			src.otHours["rest_day"] += r.OtRest
			src.otHours["holiday"] += r.OtHoliday
		}
		src.hasAttendance = len(rows) > 0
		draft, err := q.CountDraftAttendanceInPeriod(ctx, db.CountDraftAttendanceInPeriodParams{
			CompanyID: companyID, EmployeeID: s.EmployeeID,
			FromWorkDate: info.periodStart, ToWorkDate: info.periodEnd,
		})
		if err != nil {
			return src, err
		}
		src.draftAttendance = draft
	}

	loans, err := q.ListActiveEmployeeLoans(ctx, db.ListActiveEmployeeLoansParams{
		CompanyID: companyID, EmployeeID: s.EmployeeID,
		FirstDeductionPeriod: sql.NullString{String: info.taxMonth, Valid: true},
	})
	if err != nil {
		return src, err
	}
	src.loans = loans

	switch s.PayBasis {
	case "piece_rate":
		pw, err := q.ListPayrollPiecework(ctx, db.ListPayrollPieceworkParams{
			CompanyID: companyID, EmployeeID: s.EmployeeID,
			FromWorkDate: info.periodStart, ToWorkDate: info.periodEnd,
		})
		if err != nil {
			return src, err
		}
		src.piecework = pw
	case "task_based":
		tp, err := q.ListPayrollTaskPayments(ctx, db.ListPayrollTaskPaymentsParams{
			CompanyID: companyID, EmployeeID: s.EmployeeID,
			DueDate: sql.NullTime{Time: info.periodEnd, Valid: true},
		})
		if err != nil {
			return src, err
		}
		src.taskPayments = tp
	}

	adjs, err := q.ListApprovedPayrollAdjustments(ctx, db.ListApprovedPayrollAdjustmentsParams{
		CompanyID: companyID, EmployeeID: s.EmployeeID,
		AppliesToRunID: sql.NullInt64{Int64: int64(info.id), Valid: true},
	})
	if err != nil {
		return src, err
	}
	src.adjustments = adjs

	if info.runType == "final_settlement" {
		lt, err := q.ListLeavePayoutBalances(ctx, db.ListLeavePayoutBalancesParams{
			EmployeeID: s.EmployeeID, CompanyID: companyID,
		})
		if err != nil {
			return src, err
		}
		src.leaveTypes = lt
	}

	return src, nil
}

// countWorkdays counts the days in [start, end] that fall on a working day for
// a contract that works daysPerWeek days: five means Monday to Friday, six
// adds Saturday, seven is every day.
func countWorkdays(start, end time.Time, daysPerWeek int) float64 {
	count := 0.0
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		wd := int(d.Weekday()) // 0 = Sunday
		work := true
		switch daysPerWeek {
		case 5:
			work = wd >= 1 && wd <= 5
		case 6:
			work = wd != 0
		}
		if work {
			count++
		}
	}
	return count
}

// payrollLoanApplication records what one loan actually paid this run, both
// for the payslip detail snapshot and for the repayment row written when the
// run is marked paid.
type payrollLoanApplication struct {
	LoanID uint64  `json:"loan_id"`
	Amount float64 `json:"amount"`
}

func (h *HRHandler) calculateEmployee(ctx context.Context, q *db.Queries, companyID uint64,
	s db.ListActivePaySetupsForGroupRow, info payrollRunInfo, settings payrollSettings,
	bands []db.ListTaxTableBandsRow, pensionRate, erPensionRate, periodMonths float64) (employeeCalc, error) {

	isBonus := info.runType == "bonus"
	isSettlement := info.runType == "final_settlement"
	workBasis := s.PayBasis == "piece_rate" || s.PayBasis == "task_based"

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
	weeklyHours := 48.0
	if s.ContractStandardWeeklyHours.Valid {
		if v, perr := strconv.ParseFloat(s.ContractStandardWeeklyHours.String, 64); perr == nil && v > 0 {
			weeklyHours = v
		}
	}

	baseRate := 0.0
	if !workBasis {
		parsed, perr := strconv.ParseFloat(nullStrStr(s.BaseRate), 64)
		if perr != nil || parsed < 0 {
			return employeeCalc{}, payrollCalculationError("employee " + s.EmployeeNumber + " has an invalid base rate")
		}
		baseRate = parsed
	}

	// The assumed full-period figures stay the fallback when a period has no
	// approved attendance, and the display values for salaried staff.
	assumedDays := periodMonths * 30 / 7 * workWeekDays
	assumedHours := assumedDays * dailyHours

	src, err := h.payrollSourcesFor(ctx, q, companyID, s, info)
	if err != nil {
		return employeeCalc{}, err
	}

	var warnings []string
	daysWorked, daysPaid := assumedDays, assumedDays
	hoursWorked, hoursPaid := assumedHours, assumedHours
	unpaidDays := 0.0

	if !isBonus {
		if src.hasAttendance {
			worked := src.attendanceDays["present"] + 0.5*src.attendanceDays["half_day"]
			paidLeave := src.attendanceDays["paid_leave"]
			holiday := src.attendanceDays["public_holiday"]
			if !s.PaidPublicHolidays {
				holiday = 0
			}
			workedHours := src.attendanceHours["present"] + src.attendanceHours["half_day"]
			switch s.PayBasis {
			case "daily_wage":
				daysWorked, daysPaid = worked, worked+paidLeave+holiday
				hoursWorked, hoursPaid = workedHours, workedHours+dailyHours*(paidLeave+holiday)
			case "hourly":
				daysWorked, daysPaid = worked, worked+paidLeave+holiday
				hoursWorked = workedHours
				hoursPaid = workedHours + dailyHours*(paidLeave+holiday)
			case "monthly_salary":
				unpaidDays = src.attendanceDays["absent"] + src.attendanceDays["unpaid_leave"]
			case "piece_rate", "task_based":
				daysWorked, daysPaid = worked, worked
				hoursWorked, hoursPaid = workedHours, workedHours
			}
		} else if s.PayBasis == "daily_wage" || s.PayBasis == "hourly" {
			warnings = append(warnings, "employee "+s.EmployeeNumber+" has no approved attendance this period; paid as a full period")
		}
		if src.draftAttendance > 0 {
			warnings = append(warnings, fmt.Sprintf("employee %s has %d attendance day(s) still awaiting approval; they were ignored",
				s.EmployeeNumber, src.draftAttendance))
		}
	}
	if isBonus {
		daysWorked, daysPaid, hoursWorked, hoursPaid = 0, 0, 0, 0
	}
	if workBasis && !src.hasAttendance {
		// Piece-rate and task-based staff have no assumed period: without
		// approved attendance there are no days or hours to display, and the
		// settlement leave rate must not derive from an invented divisor.
		daysWorked, daysPaid, hoursWorked, hoursPaid = 0, 0, 0, 0
	}

	// Overtime: approved hours only, priced by contract type and the company's
	// multipliers. Salaried staff convert through the weekly-hours divisor;
	// daily staff through the standard day; hourly staff are already hourly.
	otHoursTotal := 0.0
	var extraEarnings []payrollLine
	if !isBonus && !workBasis && s.OvertimeEligible {
		otRate := 0.0
		switch s.PayBasis {
		case "hourly":
			otRate = baseRate
		case "daily_wage":
			if dailyHours > 0 {
				otRate = baseRate / dailyHours
			}
		case "monthly_salary":
			if weeklyHours > 0 {
				otRate = baseRate / (weeklyHours * 52 / 12)
			}
		}
		for otype, hours := range src.otHours {
			if hours <= 0 {
				continue
			}
			otHoursTotal += hours
			mult := settings.otNormalMult
			desc := "Overtime - normal"
			switch otype {
			case "rest_day":
				mult, desc = settings.otRestMult, "Overtime - rest day"
			case "holiday":
				mult, desc = settings.otHolidayMult, "Overtime - public holiday"
			}
			amt := roundPayrollMoney(hours * otRate * mult)
			if amt <= 0 {
				continue
			}
			extraEarnings = append(extraEarnings, payrollLine{
				lineType: "earning", code: "OVERTIME", description: desc, amount: amt,
				taxable: true, pensionable: s.IsPensionable, source: "overtime",
			})
		}
	} else if !isBonus {
		unpaidOT := 0.0
		for _, v := range src.otHours {
			unpaidOT += v
		}
		if unpaidOT > 0 {
			warnings = append(warnings, "employee "+s.EmployeeNumber+" has approved overtime but is not overtime-eligible; it was not paid")
		}
	}

	// Work-based pay: piece-rate and task-based employees earn the approved
	// work itself - there is no rate to multiply and no basic line.
	var workAmount float64
	switch s.PayBasis {
	case "piece_rate":
		for _, pw := range src.piecework {
			if amt, perr := strconv.ParseFloat(pw.Amount, 64); perr == nil {
				workAmount += amt
			}
		}
		if workAmount > 0 {
			extraEarnings = append([]payrollLine{{
				lineType: "earning", code: "PIECEWORK", description: "Piecework earnings",
				amount: roundPayrollMoney(workAmount), taxable: true,
				pensionable: s.IsPensionable, source: "piecework",
			}}, extraEarnings...)
		}
	case "task_based":
		for _, tp := range src.taskPayments {
			if amt, perr := strconv.ParseFloat(tp.Amount, 64); perr == nil {
				workAmount += amt
			}
		}
		if workAmount > 0 {
			extraEarnings = append([]payrollLine{{
				lineType: "earning", code: "TASK_PAYMENT", description: "Task agreement payments",
				amount: roundPayrollMoney(workAmount), taxable: true,
				pensionable: s.IsPensionable, source: "task",
			}}, extraEarnings...)
		}
	}

	// The proration denominator turns a period salary into a daily rate for
	// unpaid days and the final-settlement leave payout.
	periodCalendarDays := info.periodEnd.Sub(info.periodStart).Hours()/24 + 1
	divisorDays := periodCalendarDays
	switch settings.prorationMethod {
	case "working_days":
		divisorDays = countWorkdays(info.periodStart, info.periodEnd, int(workWeekDays))
	case "fixed_26":
		divisorDays = 26 * periodMonths
	case "fixed_30":
		divisorDays = 30 * periodMonths
	}
	dailyRate := 0.0
	switch s.PayBasis {
	case "monthly_salary":
		if divisorDays > 0 {
			dailyRate = baseRate * periodMonths / divisorDays
		}
	case "daily_wage":
		dailyRate = baseRate
	case "hourly":
		dailyRate = baseRate * dailyHours
	}

	// Unpaid days dock a salaried month; daily and hourly staff already had
	// the days priced out of days_paid/hours_paid above.
	if unpaidDays > 0 && dailyRate > 0 {
		if dock := roundPayrollMoney(unpaidDays * dailyRate); dock > 0 {
			extraEarnings = append([]payrollLine{{
				lineType: "earning", code: "UNPAID_DAYS",
				description: fmt.Sprintf("Unpaid absence - %.2f day(s)", unpaidDays),
				amount: -dock, taxable: true, pensionable: s.IsPensionable, source: "attendance",
			}}, extraEarnings...)
		}
	}

	// Final settlement: unused annual-leave balances are cashed out at the
	// same daily rate the unpaid-days dock uses.
	var leavePayoutRefs []map[string]any
	var extraEmployer []payrollLine
	var extraDeductions []payrollLine
	var adjustmentIDs []uint64
	if isSettlement && len(src.leaveTypes) > 0 {
		rate := dailyRate
		if workBasis {
			// A work-paid leaver has no rate; derive one from what the period
			// itself paid per day.
			if daysPaid > 0 {
				rate = workAmount / daysPaid
			} else {
				rate = 0
			}
		}
		if rate <= 0 {
			warnings = append(warnings, "employee "+s.EmployeeNumber+" leave payout skipped: no daily rate could be derived")
		} else {
			for _, lt := range src.leaveTypes {
				pct, perr := strconv.ParseFloat(lt.PayPercent, 64)
				if perr != nil {
					continue
				}
				amt := roundPayrollMoney(lt.BalanceDays * rate * pct / 100)
				if amt <= 0 {
					continue
				}
				leavePayoutRefs = append(leavePayoutRefs, map[string]any{
					"leave_type_id": lt.ID, "days": -lt.BalanceDays,
					"amount": amt, "leave_year": payrollLeaveYear(info.payDate, settings.leaveYearStartMonth),
				})
				extraEarnings = append(extraEarnings, payrollLine{
					lineType: "earning", code: "LEAVE_PAY",
					description: fmt.Sprintf("Leave payout - %s (%.2f days)", lt.Name, lt.BalanceDays),
					amount: amt, taxable: true, pensionable: false, source: "leave",
				})
			}
		}
	}

	// Approved adjustments: positive amounts are earnings priced by the
	// component's flags, negative ones and deduction-kind components come off
	// the net, employer-cost kinds land on the employer's bill.
	for _, adj := range src.adjustments {
		amt, aerr := strconv.ParseFloat(adj.Amount, 64)
		if aerr != nil {
			return employeeCalc{}, payrollCalculationError("pay adjustment " + adj.Code + " has an invalid amount")
		}
		adjustmentIDs = append(adjustmentIDs, adj.ID)
		switch adj.Kind {
		case "deduction":
			extraDeductions = append(extraDeductions, payrollLine{
				lineType: "deduction", code: adj.Code, description: adj.Name,
				amount: amt, taxable: false, pensionable: false, source: "adjustment",
			})
		case "employer_cost":
			extraEmployer = append(extraEmployer, payrollLine{
				lineType: "employer_cost", code: adj.Code, description: adj.Name,
				amount: amt, taxable: false, pensionable: false, source: "adjustment",
			})
		default:
			extraEarnings = append(extraEarnings, payrollLine{
				lineType: "earning", code: adj.Code, description: adj.Name,
				amount: amt, taxable: adj.IsTaxable, pensionable: adj.IsPensionable,
				source: "adjustment",
			})
		}
	}

	// Recurring pay components and the pension fund's rate version are fetched
	// once: neither depends on the gross figure, which a net-basis rate has to
	// solve for below.
	comps, err := q.ListPeriodPayComponents(ctx, db.ListPeriodPayComponentsParams{
		CompanyID: companyID, EmployeeID: s.EmployeeID,
		EffectiveFrom: info.periodStart,
		EffectiveTo:   sql.NullTime{Time: info.periodEnd, Valid: true},
	})
	if err != nil {
		return employeeCalc{}, err
	}
	var fundRate *db.PensionFundRate
	if s.IsPensionable && s.PensionFundID.Valid {
		row, err := q.GetEffectivePensionFundRate(ctx, db.GetEffectivePensionFundRateParams{
			CompanyID: companyID, PensionFundID: uint64(s.PensionFundID.Int64),
			EffectiveFrom: info.payDate, EffectiveTo: sql.NullTime{Time: info.payDate, Valid: true},
		})
		switch {
		case err == nil:
			fundRate = &row
		case errors.Is(err, sql.ErrNoRows):
		default:
			return employeeCalc{}, err
		}
	}

	// computeForBasic runs the whole deduction stack for one candidate period
	// gross. strictNet stays off while a net rate is being solved, because a
	// trial gross below the target legitimately nets negative.
	computeForBasic := func(basicPay float64, strictNet bool) (employeeCalc, error) {
		calc := employeeCalc{
			daysWorked: daysWorked, daysPaid: daysPaid,
			hoursWorked: hoursWorked, hoursPaid: hoursPaid,
			overtimeHours: otHoursTotal,
			warnings:      append([]string{}, warnings...),
		}
		calc.gross = roundPayrollMoney(basicPay)
		basicPay = calc.gross
		if !isBonus && !workBasis {
			calc.lines = append(calc.lines, payrollLine{lineType: "earning", code: "BASIC", description: "Basic pay", amount: calc.gross, taxable: true, pensionable: s.IsPensionable, source: "basic"})
			calc.taxable = calc.gross
			if s.IsPensionable {
				calc.pensionable = calc.gross
			}
		}

		for _, pc := range comps {
			// A bonus run prices only what was assigned for it: one-off
			// components. Recurring allowances and basic pay stay out.
			if isBonus && pc.IsRecurring {
				continue
			}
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

		// Overtime, work pay, leave payout, unpaid-day dock and adjustments all
		// arrive as ready lines; they accumulate exactly like component earnings.
		for _, ln := range extraEarnings {
			calc.gross += ln.amount
			if ln.taxable {
				calc.taxable += ln.amount
			}
			if ln.pensionable {
				calc.pensionable += ln.amount
			}
			calc.lines = append(calc.lines, ln)
		}
		for _, ln := range extraDeductions {
			calc.otherDed += ln.amount
			calc.lines = append(calc.lines, ln)
		}
		for _, ln := range extraEmployer {
			calc.erOther += ln.amount
			calc.lines = append(calc.lines, ln)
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

		// Loans: each active loan pays min(installment, balance), the total is
		// capped by the company's max_deduction_percent and - per doc 16 -
		// reduced first when deductions would take net below zero. Loans are
		// the only deduction the engine is allowed to shrink.
		loanApplied := []payrollLoanApplication{}
		installTotal := 0.0
		for _, ln := range src.loans {
			inst, _ := strconv.ParseFloat(ln.InstallmentAmount, 64)
			bal, _ := strconv.ParseFloat(ln.Balance, 64)
			if amt := math.Min(inst, bal); amt > 0 {
				installTotal += amt
			}
		}
		loanRoom := calc.gross - calc.paye - calc.empPension - calc.otherDed
		if loanRoom < 0 {
			loanRoom = 0
		}
		loanBudget := math.Min(installTotal, loanRoom)
		if settings.maxDeductionPercent > 0 && calc.gross > 0 {
			loanBudget = math.Min(loanBudget, calc.gross*settings.maxDeductionPercent/100)
		}
		if loanBudget < installTotal-0.005 {
			calc.warnings = append(calc.warnings, "employee "+s.EmployeeNumber+" loan deductions were reduced to keep net pay non-negative")
		}
		remaining := loanBudget
		for _, ln := range src.loans {
			if remaining <= 0 {
				break
			}
			inst, _ := strconv.ParseFloat(ln.InstallmentAmount, 64)
			bal, _ := strconv.ParseFloat(ln.Balance, 64)
			amt := roundPayrollMoney(math.Min(math.Min(inst, bal), remaining))
			if amt <= 0 {
				continue
			}
			remaining -= amt
			loanApplied = append(loanApplied, payrollLoanApplication{LoanID: ln.ID, Amount: amt})
			calc.otherDed += amt
			calc.lines = append(calc.lines, payrollLine{
				lineType: "deduction", code: "LOAN_REPAY", description: "Loan repayment",
				amount: amt, taxable: false, pensionable: false, source: "loan",
			})
		}
		calc.otherDed = roundPayrollMoney(calc.otherDed)

		calc.net = roundPayrollMoney(calc.gross - calc.paye - calc.empPension - calc.otherDed)
		if calc.net < 0 && strictNet {
			return calc, payrollCalculationError("employee " + s.EmployeeNumber + " has deductions greater than gross pay")
		}

		details, _ := json.Marshal(map[string]any{
			"basis": s.PayBasis, "rate_basis": s.RateBasis, "frequency": s.PayFrequency,
			"days_paid": calc.daysPaid, "unpaid_days": unpaidDays,
			"overtime_hours": calc.overtimeHours,
			"piecework_ids":  payrollPieceworkIDs(src.piecework),
			"task_payment_ids": payrollTaskPaymentIDs(src.taskPayments),
			"loan_repayments":  loanApplied,
			"adjustment_ids":   adjustmentIDs,
			"leave_payouts":    leavePayoutRefs,
		})
		calc.details = details
		return calc, nil
	}

	if workBasis || isBonus {
		// Piece-rate and task-based pay is the approved work itself; a bonus
		// run pays only its one-off components. Neither has a rate to gross up
		// and neither takes the net-basis solve.
		final, err := computeForBasic(0, true)
		if err != nil {
			return employeeCalc{}, err
		}
		if isBonus && final.gross <= 0 {
			final.empty = true
		}
		return final, nil
	}

	// The units the standing rate multiplies into a period figure: months for a
	// salary, days for a daily wage, hours for an hourly rate.
	var units float64
	switch s.PayBasis {
	case "monthly_salary":
		units = periodMonths
	case "daily_wage":
		units = daysPaid
	case "hourly":
		units = hoursPaid
	default:
		return employeeCalc{}, payrollCalculationError("employee " + s.EmployeeNumber + " has an unsupported pay basis")
	}

	if s.RateBasis != "net" {
		final, err := computeForBasic(baseRate*units, true)
		if err != nil {
			return employeeCalc{}, err
		}
		return final, nil
	}

	// Net basis: base_rate is the take-home target, so find the period gross
	// whose PAYE + pension + deductions leave exactly that much. Net is
	// monotonic in gross, which makes bisection exact rather than approximate.
	target := baseRate * units
	lo, hi := target, target*3+1000
	for i := 0; i < 10; i++ {
		probe, err := computeForBasic(hi, false)
		if err != nil {
			return employeeCalc{}, err
		}
		if probe.net >= target {
			break
		}
		hi *= 2
		if i == 9 {
			return employeeCalc{}, payrollCalculationError("employee " + s.EmployeeNumber +
				" cannot reach the net rate - deductions consume the whole gross")
		}
	}
	for i := 0; i < 50; i++ {
		mid := (lo + hi) / 2
		calc, err := computeForBasic(mid, false)
		if err != nil {
			return employeeCalc{}, err
		}
		if calc.net < target {
			lo = mid
		} else {
			hi = mid
		}
	}
	final, err := computeForBasic(hi, true)
	if err != nil {
		return employeeCalc{}, err
	}
	return final, nil
}

// payrollPieceworkIDs and payrollTaskPaymentIDs flatten the id-only rows the
// payment-time finalizer needs back out of calc_details.
func payrollPieceworkIDs(rows []db.ListPayrollPieceworkRow) []uint64 {
	ids := make([]uint64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

func payrollTaskPaymentIDs(rows []db.ListPayrollTaskPaymentsRow) []uint64 {
	ids := make([]uint64, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

// payrollLeaveYear resolves which leave year a payout belongs to: the leave
// year starts in leave_year_start_month, so a January settlement can still sit
// inside the previous year's balance.
func payrollLeaveYear(on time.Time, startMonth uint8) int {
	if startMonth < 1 || startMonth > 12 {
		startMonth = 1
	}
	year := on.Year()
	if int(on.Month()) < int(startMonth) {
		year--
	}
	return year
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

// ---------------------------------------------------------------------------
// Payment-time source finalization
// ---------------------------------------------------------------------------

// finalizePayrollRunSources marks everything a paid run consumed so it can
// never be paid twice: piecework entries and task payments flip to paid,
// loan repayments are written against the loans and applied to their
// balances, adjustments are stamped applied, and final-settlement leave
// payouts land in the leave ledger. It runs inside the same transaction as
// MarkPayrollItemsPaid, so a run is either fully settled or not at all.
func finalizePayrollRunSources(ctx context.Context, q *db.Queries, companyID, runID uint64,
	payDate time.Time, taxMonth string, actorUserID uint64) error {

	items, err := q.ListPayrollRunItemSources(ctx, db.ListPayrollRunItemSourcesParams{
		CompanyID: companyID, RunID: runID,
	})
	if err != nil {
		return err
	}
	actor := sql.NullInt64{Int64: int64(actorUserID), Valid: actorUserID != 0}
	for _, item := range items {
		if len(item.CalcDetails) == 0 {
			continue
		}
		var details struct {
			PieceworkIDs   []uint64                 `json:"piecework_ids"`
			TaskPaymentIDs []uint64                 `json:"task_payment_ids"`
			LoanRepayments []payrollLoanApplication `json:"loan_repayments"`
			AdjustmentIDs  []uint64                 `json:"adjustment_ids"`
			LeavePayouts   []struct {
				LeaveTypeID uint64  `json:"leave_type_id"`
				Days        float64 `json:"days"`
				Amount      float64 `json:"amount"`
				LeaveYear   int     `json:"leave_year"`
			} `json:"leave_payouts"`
		}
		if err := json.Unmarshal(item.CalcDetails, &details); err != nil {
			return err
		}
		itemID := sql.NullInt64{Int64: int64(item.ID), Valid: true}

		for _, id := range details.PieceworkIDs {
			if err := q.MarkPieceworkEntryPaid(ctx, db.MarkPieceworkEntryPaidParams{
				PayrollRunItemID: itemID, CompanyID: companyID, ID: id,
			}); err != nil {
				return err
			}
		}
		for _, id := range details.TaskPaymentIDs {
			if err := q.MarkTaskPaymentPaid(ctx, db.MarkTaskPaymentPaidParams{
				PayrollRunItemID: itemID, CompanyID: companyID, ID: id,
			}); err != nil {
				return err
			}
		}
		for _, lr := range details.LoanRepayments {
			pubID, _ := db.NewPublicID()
			if err := q.InsertLoanRepayment(ctx, db.InsertLoanRepaymentParams{
				PublicID: pubID, CompanyID: companyID, LoanID: lr.LoanID,
				PayrollRunItemID: itemID,
				Period:           sql.NullString{String: taxMonth, Valid: taxMonth != ""},
				Amount:           dec(lr.Amount),
				PaidOn:           payDate,
				RecordedByUserID: actor,
			}); err != nil {
				return err
			}
			if _, err := q.ApplyLoanRepayment(ctx, db.ApplyLoanRepaymentParams{
				Balance: dec(lr.Amount), Balance_2: dec(lr.Amount), Balance_3: dec(lr.Amount),
				CompanyID: companyID, ID: lr.LoanID,
			}); err != nil {
				return err
			}
		}
		for _, id := range details.AdjustmentIDs {
			if err := q.MarkPayrollAdjustmentApplied(ctx, db.MarkPayrollAdjustmentAppliedParams{
				AppliedRunItemID: itemID, CompanyID: companyID, ID: id,
			}); err != nil {
				return err
			}
		}
		for _, lp := range details.LeavePayouts {
			pubID, _ := db.NewPublicID()
			if err := q.InsertLeavePayoutLedger(ctx, db.InsertLeavePayoutLedgerParams{
				PublicID: pubID, CompanyID: companyID,
				EmployeeID: item.EmployeeID, LeaveTypeID: lp.LeaveTypeID,
				LeaveYear:       uint32(lp.LeaveYear),
				EntryDate:       payDate,
				Days:            dec(lp.Days),
				Note:            sql.NullString{String: fmt.Sprintf("Final settlement payout - %.2f day(s)", -lp.Days), Valid: true},
				CreatedByUserID: actor,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// settleFinalRunContracts ends the employment behind an approved
// final_settlement run: each item's contract is terminated effective the end
// of the settled period, and the employee record is terminated once no other
// active contract remains.
func settleFinalRunContracts(ctx context.Context, q *db.Queries, companyID, runID uint64,
	terminationDate time.Time) error {

	items, err := q.ListPayrollRunItemSources(ctx, db.ListPayrollRunItemSourcesParams{
		CompanyID: companyID, RunID: runID,
	})
	if err != nil {
		return err
	}
	for _, item := range items {
		if !item.ContractID.Valid {
			continue
		}
		if _, err := q.TerminateContractForSettlement(ctx, db.TerminateContractForSettlementParams{
			TerminationDate: sql.NullTime{Time: terminationDate, Valid: true},
			FinalPayRunID:   sql.NullInt64{Int64: int64(runID), Valid: true},
			CompanyID:       companyID,
			ID:              uint64(item.ContractID.Int64),
		}); err != nil {
			return err
		}
		others, err := q.CountOtherActiveContracts(ctx, db.CountOtherActiveContractsParams{
			CompanyID: companyID, EmployeeID: item.EmployeeID,
			ID: uint64(item.ContractID.Int64),
		})
		if err != nil {
			return err
		}
		if others == 0 {
			if err := q.TerminateEmployeeRecord(ctx, db.TerminateEmployeeRecordParams{
				CompanyID: companyID, ID: item.EmployeeID,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}
