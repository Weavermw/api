package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/shopspring/decimal"
	"strconv"
)

// Finance endpoints (Phase 7, doc section 5). The ledger is double-entry and
// immutable once posted; business documents post through posting_events.
// This file covers the administration and manual-journal surface plus the
// payables/receivables document endpoints; the posting worker lands next.

// --- Chart of accounts -------------------------------------------------------

type accountView struct {
	PublicID        string `json:"public_id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	AccountType     string `json:"account_type"`
	AccountSubtype  any    `json:"account_subtype"`
	ParentCode      any    `json:"parent_code"`
	ParentName      any    `json:"parent_name"`
	NormalBalance   string `json:"normal_balance"`
	ReportGroup     any    `json:"report_group"`
	IsControl       bool   `json:"is_control_account"`
	ControlType     any    `json:"control_type"`
	AllowManual     bool   `json:"allow_manual_posting"`
	RequiresProject bool   `json:"requires_project"`
	IsActive        bool   `json:"is_active"`
	Currency        any    `json:"currency"`
}

func accountToView(a db.ListAccountsRow) accountView {
	return accountView{
		PublicID: publicID(a.PublicID), Code: a.Code, Name: a.Name,
		AccountType: a.AccountType, AccountSubtype: nullStr(a.AccountSubtype),
		ParentCode: nullStr(a.ParentCode), ParentName: nullStr(a.ParentName),
		NormalBalance: a.NormalBalance, ReportGroup: nullStr(a.ReportGroup),
		IsControl: a.IsControlAccount, ControlType: nullStr(a.ControlType),
		AllowManual: a.AllowManualPosting, RequiresProject: a.RequiresProject,
		IsActive: a.IsActive, Currency: nullStr(a.Currency),
	}
}

// ListAccounts GET /v1/finance/accounts?account_type=
func (h *ProjectsHandler) ListAccounts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListAccounts(ctx, db.ListAccountsParams{
		CompanyID:   scope.CompanyID,
		AccountType: first(r.URL.Query(), "account_type"),
		IsActive:    first(r.URL.Query(), "is_active") == "1" || first(r.URL.Query(), "is_active") == "true",
	})
	if err != nil {
		slog.ErrorContext(ctx, "accounts: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]accountView, 0, len(rows))
	for _, a := range rows {
		out = append(out, accountToView(a))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"accounts": out})
}

type accountRequest struct {
	Code            string `json:"code"`
	Name            string `json:"name"`
	AccountType     string `json:"account_type"`
	AccountSubtype  string `json:"account_subtype"`
	ParentID        string `json:"parent_public_id"`
	NormalBalance   string `json:"normal_balance"`
	ReportGroup     string `json:"report_group"`
	IsControl       *bool  `json:"is_control_account"`
	ControlType     string `json:"control_type"`
	AllowManual     *bool  `json:"allow_manual_posting"`
	RequiresProject *bool  `json:"requires_project"`
	IsActive        *bool  `json:"is_active"`
	Currency        string `json:"currency"`
}

func validAccountType(t string) bool {
	switch t {
	case "asset", "liability", "equity", "income", "cost_of_sales", "expense":
		return true
	}
	return false
}

func (h *ProjectsHandler) resolveAccountParent(ctx context.Context, scope Scope, raw string) (sql.NullInt64, string) {
	if strings.TrimSpace(raw) == "" {
		return sql.NullInt64{}, ""
	}
	idBytes, ok := parsePublicIDValue(raw)
	if !ok {
		return sql.NullInt64{}, "parent_public_id is not a public id"
	}
	parent, err := h.q.GetAccountByPublicID(ctx, db.GetAccountByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		return sql.NullInt64{}, "parent account is not known"
	}
	return sql.NullInt64{Int64: int64(parent.ID), Valid: true}, ""
}

// CreateAccount POST /v1/finance/accounts
func (h *ProjectsHandler) CreateAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req accountRequest
	if !decodeBody(w, r, &req) {
		return
	}
	code := strings.TrimSpace(req.Code)
	name := strings.TrimSpace(req.Name)
	if code == "" || name == "" {
		httpx.WriteBadRequest(w, "code and name are required")
		return
	}
	if !validAccountType(req.AccountType) {
		httpx.WriteBadRequest(w, "account_type must be asset, liability, equity, income, cost_of_sales or expense")
		return
	}
	normal := req.NormalBalance
	if normal == "" {
		// Sensible default: balance-sheet debit accounts debit, the rest credit.
		if req.AccountType == "asset" || req.AccountType == "cost_of_sales" || req.AccountType == "expense" {
			normal = "debit"
		} else {
			normal = "credit"
		}
	}
	if normal != "debit" && normal != "credit" {
		httpx.WriteBadRequest(w, "normal_balance must be debit or credit")
		return
	}
	parentID, problem := h.resolveAccountParent(ctx, scope, req.ParentID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	isControl := req.IsControl != nil && *req.IsControl
	allowManual := true
	if req.AllowManual != nil {
		allowManual = *req.AllowManual
	}
	requiresProject := req.RequiresProject != nil && *req.RequiresProject
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	var currency sql.NullString
	if raw := strings.TrimSpace(req.Currency); raw != "" {
		if len(raw) != 3 {
			httpx.WriteBadRequest(w, "currency must be a three-letter code")
			return
		}
		currency = sql.NullString{String: strings.ToUpper(raw), Valid: true}
	}
	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateAccount(ctx, db.CreateAccountParams{
		PublicID: buf, CompanyID: scope.CompanyID, Code: code, Name: name,
		AccountType: req.AccountType, AccountSubtype: ns(req.AccountSubtype),
		ParentID: parentID, NormalBalance: normal,
		ReportGroup:      ns(req.ReportGroup),
		IsControlAccount: isControl, ControlType: ns(req.ControlType),
		AllowManualPosting: allowManual, RequiresProject: requiresProject,
		IsActive: isActive, Currency: currency,
	}); err != nil {
		slog.ErrorContext(ctx, "account: create failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "an account with that code already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateAccount PATCH /v1/finance/accounts/{public_id}
func (h *ProjectsHandler) UpdateAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	stored, err := h.q.GetAccountByPublicID(ctx, db.GetAccountByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "account")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	var req accountRequest
	if !decodeBody(w, r, &req) {
		return
	}
	// Control accounts are the ledger's integrity points: they cannot become
	// manual-posting or be deactivated while postings reference them.
	if stored.IsControlAccount && req.IsActive != nil && !*req.IsActive {
		httpx.WriteBadRequest(w, "a control account cannot be deactivated")
		return
	}
	code := stored.Code
	if strings.TrimSpace(req.Code) != "" {
		code = strings.TrimSpace(req.Code)
	}
	name := stored.Name
	if strings.TrimSpace(req.Name) != "" {
		name = strings.TrimSpace(req.Name)
	}
	accountType := stored.AccountType
	if req.AccountType != "" {
		if !validAccountType(req.AccountType) {
			httpx.WriteBadRequest(w, "account_type must be asset, liability, equity, income, cost_of_sales or expense")
			return
		}
		accountType = req.AccountType
	}
	normal := stored.NormalBalance
	if req.NormalBalance != "" {
		if req.NormalBalance != "debit" && req.NormalBalance != "credit" {
			httpx.WriteBadRequest(w, "normal_balance must be debit or credit")
			return
		}
		normal = req.NormalBalance
	}
	parentID := stored.ParentID
	if req.ParentID != "" {
		resolved, problem := h.resolveAccountParent(ctx, scope, req.ParentID)
		if problem != "" {
			httpx.WriteBadRequest(w, problem)
			return
		}
		parentID = resolved
	}
	isControl := stored.IsControlAccount
	if req.IsControl != nil {
		isControl = *req.IsControl
	}
	allowManual := stored.AllowManualPosting
	if req.AllowManual != nil {
		allowManual = *req.AllowManual
	}
	requiresProject := stored.RequiresProject
	if req.RequiresProject != nil {
		requiresProject = *req.RequiresProject
	}
	isActive := stored.IsActive
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	subtype := stored.AccountSubtype
	if req.AccountSubtype != "" {
		subtype = ns(req.AccountSubtype)
	}
	reportGroup := stored.ReportGroup
	if req.ReportGroup != "" {
		reportGroup = ns(req.ReportGroup)
	}
	controlType := stored.ControlType
	if req.ControlType != "" {
		controlType = ns(req.ControlType)
	}
	currency := stored.Currency
	if strings.TrimSpace(req.Currency) != "" {
		if len(req.Currency) != 3 {
			httpx.WriteBadRequest(w, "currency must be a three-letter code")
			return
		}
		currency = sql.NullString{String: strings.ToUpper(req.Currency), Valid: true}
	}
	if err := h.q.UpdateAccount(ctx, db.UpdateAccountParams{
		Code: code, Name: name, AccountType: accountType,
		AccountSubtype: subtype, ParentID: parentID, NormalBalance: normal,
		ReportGroup: reportGroup, IsControlAccount: isControl,
		ControlType: controlType, AllowManualPosting: allowManual,
		RequiresProject: requiresProject, IsActive: isActive, Currency: currency,
		CompanyID: scope.CompanyID, ID: stored.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "account: update failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "an account with that code already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// --- Fiscal years and periods -------------------------------------------------

// ListFiscalYears GET /v1/finance/fiscal-years
func (h *ProjectsHandler) ListFiscalYears(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListFiscalYears(ctx, scope.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		ID        uint64 `json:"id"`
		Name      string `json:"name"`
		StartDate string `json:"start_date"`
		EndDate   string `json:"end_date"`
		Status    string `json:"status"`
	}
	out := make([]row, 0, len(rows))
	for _, fy := range rows {
		out = append(out, row{
			ID: fy.ID, Name: fy.Name,
			StartDate: fy.StartDate.Format("2006-01-02"),
			EndDate:   fy.EndDate.Format("2006-01-02"),
			Status:    fy.Status,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"fiscal_years": out})
}

// CreateFiscalYear POST /v1/finance/fiscal-years {name,start_date,end_date}
// Creates the year and its monthly periods in one transaction (doc 5.2).
func (h *ProjectsHandler) CreateFiscalYear(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req struct {
		Name      string `json:"name"`
		StartDate string `json:"start_date"`
		EndDate   string `json:"end_date"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	start, err := time.Parse("2006-01-02", strings.TrimSpace(req.StartDate))
	if err != nil {
		httpx.WriteBadRequest(w, "start_date must be YYYY-MM-DD")
		return
	}
	end, err := time.Parse("2006-01-02", strings.TrimSpace(req.EndDate))
	if err != nil {
		httpx.WriteBadRequest(w, "end_date must be YYYY-MM-DD")
		return
	}
	if !end.After(start) {
		httpx.WriteBadRequest(w, "end_date must be after start_date")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "FY " + start.Format("2006")
	}
	var fyID uint64
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateFiscalYear(ctx, db.CreateFiscalYearParams{
			CompanyID: scope.CompanyID, Name: name,
			StartDate: start, EndDate: end, Status: "open",
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		fyID = uint64(id)
		// Monthly periods covering the year.
		periodStart := start
		periodNo := 1
		for !periodStart.After(end) {
			periodEnd := time.Date(periodStart.Year(), periodStart.Month()+1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
			if periodEnd.After(end) {
				periodEnd = end
			}
			if _, err := q.CreateAccountingPeriod(ctx, db.CreateAccountingPeriodParams{
				CompanyID: scope.CompanyID, FiscalYearID: fyID,
				PeriodNo: int32(periodNo), StartDate: periodStart,
				EndDate: periodEnd, Status: "open",
			}); err != nil {
				return err
			}
			periodStart = periodEnd.AddDate(0, 0, 1)
			periodNo++
		}
		// A new fiscal year is often exactly what failed posting events were
		// waiting for ("no open accounting period covers the posting date") -
		// send them back through the outbox.
		return q.RetryAllFailedPostingEventsForCompany(ctx, scope.CompanyID)
	})
	if err != nil {
		slog.ErrorContext(ctx, "fiscal year: create failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{"id": fyID})
}

// ListAccountingPeriods GET /v1/finance/periods?fiscal_year_id=
func (h *ProjectsHandler) ListAccountingPeriods(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var fyID uint64
	if raw := strings.TrimSpace(first(r.URL.Query(), "fiscal_year_id")); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 64)
		if err != nil {
			httpx.WriteBadRequest(w, "fiscal_year_id must be a number")
			return
		}
		fyID = n
	}
	rows, err := h.q.ListAccountingPeriods(ctx, db.ListAccountingPeriodsParams{
		CompanyID: scope.CompanyID, FiscalYearID: fyID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		ID             uint64 `json:"id"`
		FiscalYearName string `json:"fiscal_year_name"`
		PeriodNo       int32  `json:"period_no"`
		StartDate      string `json:"start_date"`
		EndDate        string `json:"end_date"`
		Status         string `json:"status"`
	}
	out := make([]row, 0, len(rows))
	for _, ap := range rows {
		out = append(out, row{
			ID: ap.ID, FiscalYearName: ap.FiscalYearName, PeriodNo: ap.PeriodNo,
			StartDate: ap.StartDate.Format("2006-01-02"),
			EndDate:   ap.EndDate.Format("2006-01-02"),
			Status:    ap.Status,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"periods": out})
}

// SetPeriodStatus POST /v1/finance/periods/{id}/status {status: open|soft_closed|closed}
// Closing is a reserved matter (doc 5.9); reopening needs period_close too.
func (h *ProjectsHandler) SetPeriodStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil {
		httpx.WriteBadRequest(w, "id must be a number")
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	switch req.Status {
	case "open", "soft_closed", "closed":
	default:
		httpx.WriteBadRequest(w, "status must be open, soft_closed or closed")
		return
	}
	// Refuse to close a period that still has unposted posting events? Posting
	// events post journals dated in their source period; a hard close blocks
	// new postings via the period check in journal posting.
	if err := h.q.SetPeriodStatus(ctx, db.SetPeriodStatusParams{
		Status: req.Status, CompanyID: scope.CompanyID, ID: id,
	}); err != nil {
		httpx.WriteInternalError(w)
		return
	}
	// Reopening a period can unblock events that failed on the closed-period
	// check; nudge the outbox so they retry without waiting for a rule edit.
	if req.Status == "open" {
		if err := h.q.RetryAllFailedPostingEventsForCompany(ctx, scope.CompanyID); err != nil {
			slog.ErrorContext(ctx, "period reopen: posting event retry failed", "error", err)
		}
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": req.Status})
}

// --- Journals -----------------------------------------------------------------

type journalLineInput struct {
	AccountID   string `json:"account_public_id"`
	Debit       string `json:"debit"`
	Credit      string `json:"credit"`
	ProjectID   string `json:"project_public_id"`
	CostCodeID  string `json:"cost_code_public_id"`
	SupplierID  string `json:"supplier_public_id"`
	Description string `json:"description"`
}

type journalRequest struct {
	EntryDate   string             `json:"entry_date"`
	JournalType string             `json:"journal_type"`
	Description string             `json:"description"`
	Lines       []journalLineInput `json:"lines"`
}

type journalLineView struct {
	AccountCode string `json:"account_code"`
	AccountName string `json:"account_name"`
	Debit       string `json:"debit"`
	Credit      string `json:"credit"`
	Description any    `json:"description"`
}

// ListJournalEntries GET /v1/finance/journals?status=&journal_type=&search=
func (h *ProjectsHandler) ListJournalEntries(w http.ResponseWriter, r *http.Request) {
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
	status := first(r.URL.Query(), "status")
	journalType := first(r.URL.Query(), "journal_type")
	search := first(r.URL.Query(), "search")
	rows, err := h.q.ListJournalEntries(ctx, db.ListJournalEntriesParams{
		CompanyID: scope.CompanyID, Status: status, JournalType: journalType,
		Search: search, Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "journals: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountJournalEntries(ctx, db.CountJournalEntriesParams{
		CompanyID: scope.CompanyID, Status: status, JournalType: journalType,
		Search: search,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		PublicID    string `json:"public_id"`
		EntryNumber string `json:"entry_number"`
		EntryDate   string `json:"entry_date"`
		JournalType string `json:"journal_type"`
		Description string `json:"description"`
		Status      string `json:"status"`
		TotalDebit  string `json:"total_debit"`
		TotalCredit string `json:"total_credit"`
		CreatedBy   string `json:"created_by_name"`
	}
	out := make([]row, 0, len(rows))
	for _, je := range rows {
		out = append(out, row{
			PublicID: publicID(je.PublicID), EntryNumber: je.EntryNumber,
			EntryDate:   je.EntryDate.Format("2006-01-02"),
			JournalType: je.JournalType, Description: je.Description,
			Status: je.Status, TotalDebit: je.TotalDebit, TotalCredit: je.TotalCredit,
			CreatedBy: strings.TrimSpace(je.CreatedByName),
		})
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetJournalEntry GET /v1/finance/journals/{public_id}
func (h *ProjectsHandler) GetJournalEntry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	je, err := h.q.GetJournalByPublicID(ctx, db.GetJournalByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "journal entry")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	lines, err := h.q.ListJournalLines(ctx, db.ListJournalLinesParams{
		CompanyID: scope.CompanyID, EntryID: je.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	lineViews := make([]journalLineView, 0, len(lines))
	for _, l := range lines {
		lineViews = append(lineViews, journalLineView{
			AccountCode: l.AccountCode, AccountName: l.AccountName,
			Debit: l.Debit, Credit: l.Credit, Description: nullStr(l.Description),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"public_id":    publicID(je.PublicID),
		"entry_number": je.EntryNumber,
		"entry_date":   je.EntryDate.Format("2006-01-02"),
		"journal_type": je.JournalType,
		"description":  je.Description,
		"status":       je.Status,
		"total_debit":  je.TotalDebit,
		"total_credit": je.TotalCredit,
		"lines":        lineViews,
	})
}

// resolveJournalLine turns one wire line into insert params.
func (h *ProjectsHandler) resolveJournalLine(ctx context.Context, scope Scope,
	in journalLineInput, lineNo int32) (db.AddJournalLineParams, string) {

	params := db.AddJournalLineParams{CompanyID: scope.CompanyID, LineNo: lineNo}
	idBytes, ok := parsePublicIDValue(in.AccountID)
	if !ok {
		return params, "line " + itoa(int(lineNo)) + ": account_public_id is not a public id"
	}
	account, err := h.q.GetAccountByPublicID(ctx, db.GetAccountByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		return params, "line " + itoa(int(lineNo)) + ": account is not known"
	}
	if !account.IsActive {
		return params, "line " + itoa(int(lineNo)) + ": account is inactive"
	}
	if account.IsControlAccount && !account.AllowManualPosting {
		return params, "line " + itoa(int(lineNo)) + ": " + account.Code + " is a control account and cannot be posted manually"
	}
	params.AccountID = account.ID

	debit := decVal(in.Debit)
	credit := decVal(in.Credit)
	if debit.IsNegative() || credit.IsNegative() {
		return params, "line " + itoa(int(lineNo)) + ": amounts cannot be negative"
	}
	if debit.IsPositive() == credit.IsPositive() {
		return params, "line " + itoa(int(lineNo)) + ": exactly one of debit or credit must be positive"
	}
	params.Debit = moneyStr(debit)
	params.Credit = moneyStr(credit)

	if raw := strings.TrimSpace(in.ProjectID); raw != "" {
		pBytes, ok := parsePublicIDValue(raw)
		if !ok {
			return params, "line " + itoa(int(lineNo)) + ": project_public_id is not a public id"
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: pBytes,
		})
		if err != nil {
			return params, "line " + itoa(int(lineNo)) + ": project is not known"
		}
		params.ProjectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	params.Description = ns(in.Description)
	return params, ""
}

// CreateJournalEntry POST /v1/finance/journals
// Manual journals land as drafts; posting happens through the approve flow
// (journal_approve posts them) or the posting worker for system entries.
func (h *ProjectsHandler) CreateJournalEntry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req journalRequest
	if !decodeBody(w, r, &req) {
		return
	}
	entryDate, err := time.Parse("2006-01-02", strings.TrimSpace(req.EntryDate))
	if err != nil {
		httpx.WriteBadRequest(w, "entry_date must be YYYY-MM-DD")
		return
	}
	journalType := req.JournalType
	if journalType == "" {
		journalType = "general"
	}
	switch journalType {
	case "general", "adjustment", "closing", "opening":
	default:
		httpx.WriteBadRequest(w, "journal_type must be general, adjustment, closing or opening")
		return
	}
	if strings.TrimSpace(req.Description) == "" {
		httpx.WriteBadRequest(w, "description is required")
		return
	}
	if len(req.Lines) < 2 {
		httpx.WriteBadRequest(w, "a journal needs at least two lines")
		return
	}

	var resolved []db.AddJournalLineParams
	var totalDebit, totalCredit decimal.Decimal
	for i, in := range req.Lines {
		params, problem := h.resolveJournalLine(ctx, scope, in, int32(i+1))
		if problem != "" {
			httpx.WriteBadRequest(w, problem)
			return
		}
		params.EntryID = 0 // set after insert
		resolved = append(resolved, params)
		totalDebit = totalDebit.Add(decVal(params.Debit))
		totalCredit = totalCredit.Add(decVal(params.Credit))
	}
	if !totalDebit.Equal(totalCredit) {
		httpx.WriteBadRequest(w, "journal is not balanced: debits "+totalDebit.StringFixed(2)+" != credits "+totalCredit.StringFixed(2))
		return
	}
	if !totalDebit.IsPositive() {
		httpx.WriteBadRequest(w, "journal total must be positive")
		return
	}

	// The entry date must land inside an open period.
	period, err := h.q.GetPeriodForDate(ctx, db.GetPeriodForDateParams{
		CompanyID: scope.CompanyID, EntryDate: entryDate,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "no accounting period covers that date; create the fiscal year first")
		return
	}
	if period.Status == "closed" {
		httpx.WriteBadRequest(w, "the period for that date is closed")
		return
	}

	entryNumber, err := h.nextSeriesNumber(ctx, h.q, scope.CompanyID, "JE", "")
	if err != nil {
		slog.ErrorContext(ctx, "journal: numbering failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	buf, _ := db.NewPublicID()
	var entryID uint64
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateJournalEntry(ctx, db.CreateJournalEntryParams{
			PublicID: buf, CompanyID: scope.CompanyID, JournalType: journalType,
			EntryNumber: entryNumber, EntryDate: entryDate,
			PeriodID: period.ID, Description: req.Description,
			Currency: "MWK", ExchangeRate: "1",
			Status:     "draft",
			TotalDebit: moneyStr(totalDebit), TotalCredit: moneyStr(totalCredit),
			CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		entryID = uint64(id)
		for _, line := range resolved {
			line.EntryID = entryID
			if _, err := q.AddJournalLine(ctx, line); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "journal: create failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "could not create the journal")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{
		"public_id": publicID(buf), "entry_number": entryNumber,
	})
}

// PostJournalEntry POST /v1/finance/journals/{public_id}/post
// Approval-gated: only finance.journal_approve holders post (route guard);
// posting re-validates balance and period inside the transaction.
func (h *ProjectsHandler) PostJournalEntry(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	je, err := h.q.GetJournalByPublicID(ctx, db.GetJournalByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "journal entry")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if je.Status != "draft" && je.Status != "pending_approval" {
		httpx.WriteError(w, http.StatusConflict, "only a draft or pending journal can be posted")
		return
	}
	// Separation of duties: the preparer cannot post their own journal unless
	// owner (same rule the approval engine applies).
	if je.CreatedByUserID == scope.UserID && scope.RoleCode != "owner" {
		httpx.WriteForbidden(w, "posting this journal")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		period, err := q.GetPeriodForDate(ctx, db.GetPeriodForDateParams{
			CompanyID: scope.CompanyID, EntryDate: je.EntryDate,
		})
		if err != nil {
			return errf("no open period covers the entry date")
		}
		if period.Status == "closed" {
			return errf("the period is closed")
		}
		lines, err := q.ListJournalLines(ctx, db.ListJournalLinesParams{
			CompanyID: scope.CompanyID, EntryID: je.ID,
		})
		if err != nil {
			return err
		}
		var debit, credit decimal.Decimal
		for _, l := range lines {
			debit = debit.Add(decVal(l.Debit))
			credit = credit.Add(decVal(l.Credit))
		}
		if !debit.Equal(credit) || !debit.IsPositive() {
			return errf("journal is not balanced")
		}
		if err := q.SetJournalStatus(ctx, db.SetJournalStatusParams{
			Status:         "posted",
			PostedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			PostedAt:       sql.NullTime{Time: tenantNow(), Valid: true},
			CompanyID:      scope.CompanyID, ID: je.ID,
		}); err != nil {
			return err
		}
		if je.SourceType.Valid && je.SourceType.String == "posting_event" && je.SourceID.Valid {
			return q.SetPostingEventStatus(ctx, db.SetPostingEventStatusParams{
				Status: "posted", JournalEntryID: sql.NullInt64{Int64: int64(je.ID), Valid: true},
				Error: sql.NullString{}, Column4: "posted", ID: uint64(je.SourceID.Int64),
			})
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "journal: post failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "posted"})
}

// TrialBalance GET /v1/finance/trial-balance?from=&to=
func (h *ProjectsHandler) TrialBalance(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	from := strings.TrimSpace(first(r.URL.Query(), "from"))
	to := strings.TrimSpace(first(r.URL.Query(), "to"))
	if from == "" || to == "" {
		httpx.WriteBadRequest(w, "from and to dates are required (YYYY-MM-DD)")
		return
	}
	fromDate, err := time.Parse("2006-01-02", from)
	if err != nil {
		httpx.WriteBadRequest(w, "from must be YYYY-MM-DD")
		return
	}
	toDate, err := time.Parse("2006-01-02", to)
	if err != nil {
		httpx.WriteBadRequest(w, "to must be YYYY-MM-DD")
		return
	}
	rows, err := h.q.TrialBalance(ctx, db.TrialBalanceParams{
		FromEntryDate: fromDate, ToEntryDate: toDate, CompanyID: scope.CompanyID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "trial balance: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		Code          string `json:"code"`
		Name          string `json:"name"`
		AccountType   string `json:"account_type"`
		NormalBalance string `json:"normal_balance"`
		Debit         string `json:"debit"`
		Credit        string `json:"credit"`
		Balance       string `json:"balance"`
	}
	out := make([]row, 0, len(rows))
	for _, a := range rows {
		debit := decVal(textOrEmpty(a.TotalDebit))
		credit := decVal(textOrEmpty(a.TotalCredit))
		balance := debit.Sub(credit)
		if a.NormalBalance == "credit" {
			balance = balance.Neg()
		}
		out = append(out, row{
			Code: a.Code, Name: a.Name, AccountType: a.AccountType,
			NormalBalance: a.NormalBalance,
			Debit:         textOrEmpty(a.TotalDebit), Credit: textOrEmpty(a.TotalCredit),
			Balance: moneyStr(balance),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"trial_balance": out})
}

// --- Bank accounts -------------------------------------------------------------

type bankAccountView struct {
	PublicID       string `json:"public_id"`
	Kind           string `json:"account_kind"`
	Name           string `json:"name"`
	BankName       any    `json:"bank_name"`
	Last4          any    `json:"account_last4"`
	Currency       string `json:"currency"`
	OpeningBalance string `json:"opening_balance"`
	Status         string `json:"status"`
	HasGLAccount   bool   `json:"has_gl_account"`
}

// ListBankAccounts GET /v1/finance/bank-accounts
func (h *ProjectsHandler) ListBankAccounts(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListBankAccounts(ctx, db.ListBankAccountsParams{
		CompanyID: scope.CompanyID, Status: first(r.URL.Query(), "status"),
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	out := make([]bankAccountView, 0, len(rows))
	for _, ba := range rows {
		out = append(out, bankAccountView{
			PublicID: publicID(ba.PublicID), Kind: ba.AccountKind, Name: ba.Name,
			BankName: nullStr(ba.BankName), Last4: nullStr(ba.AccountLast4),
			Currency: ba.Currency, OpeningBalance: ba.OpeningBalance,
			Status: ba.Status, HasGLAccount: ba.GlAccountID.Valid,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"bank_accounts": out})
}

type bankAccountRequest struct {
	Kind           string `json:"account_kind"`
	Name           string `json:"name"`
	BankName       string `json:"bank_name"`
	AccountNumber  string `json:"account_number"`
	Currency       string `json:"currency"`
	GLAccountID    string `json:"gl_account_public_id"`
	OpeningBalance string `json:"opening_balance"`
}

// CreateBankAccount POST /v1/finance/bank-accounts
// The account number is encrypted with the HR field cipher and only the last
// four digits are stored in clear (doc 5.4, same treatment as supplier bank
// details).
func (h *ProjectsHandler) CreateBankAccount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req bankAccountRequest
	if !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		httpx.WriteBadRequest(w, "name is required")
		return
	}
	kind := req.Kind
	if kind == "" {
		kind = "bank"
	}
	switch kind {
	case "bank", "mobile_money", "cash", "petty_cash":
	default:
		httpx.WriteBadRequest(w, "account_kind must be bank, mobile_money, cash or petty_cash")
		return
	}
	currency := req.Currency
	if currency == "" {
		currency = "MWK"
	}
	if len(currency) != 3 {
		httpx.WriteBadRequest(w, "currency must be a three-letter code")
		return
	}
	var glAccountID sql.NullInt64
	if raw := strings.TrimSpace(req.GLAccountID); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "gl_account_public_id is not a public id")
			return
		}
		account, err := h.q.GetAccountByPublicID(ctx, db.GetAccountByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "GL account is not known")
			return
		}
		glAccountID = sql.NullInt64{Int64: int64(account.ID), Valid: true}
	}
	if !glAccountID.Valid {
		// No explicit GL account: link the seeded default for this kind so the
		// account can fund payments and post to the ledger straight away.
		if id, err := defaultGLAccountID(ctx, h.q, scope.CompanyID, bankKindDefaultGLCode[kind]); err != nil {
			slog.ErrorContext(ctx, "bank account: resolve default GL account", "error", err)
			httpx.WriteInternalError(w)
			return
		} else if id != 0 {
			glAccountID = sql.NullInt64{Int64: int64(id), Valid: true}
		}
	}
	opening := decVal(req.OpeningBalance)
	if opening.IsNegative() {
		httpx.WriteBadRequest(w, "opening_balance cannot be negative")
		return
	}
	// Encrypt the account number with the same field cipher supplier bank
	// details use; store last4 in clear for display.
	number := strings.TrimSpace(req.AccountNumber)
	var enc sql.NullString
	var last4 sql.NullString
	if number != "" {
		cipherText, err := h.encryptField(ctx, number)
		if err != nil {
			slog.ErrorContext(ctx, "bank account: encrypt failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		enc = sql.NullString{String: cipherText, Valid: true}
		if len(number) >= 4 {
			last4 = sql.NullString{String: number[len(number)-4:], Valid: true}
		}
	}
	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateBankAccount(ctx, db.CreateBankAccountParams{
		PublicID: buf, CompanyID: scope.CompanyID, AccountKind: kind,
		Name: name, BankName: ns(req.BankName),
		AccountNumberEnc: enc, AccountLast4: last4,
		Currency: strings.ToUpper(currency), GlAccountID: glAccountID,
		OpeningBalance: moneyStr(opening), Status: "active",
	}); err != nil {
		slog.ErrorContext(ctx, "bank account: create failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// --- Payables: payment batches --------------------------------------------------

type payableInvoiceView struct {
	PublicID      string `json:"public_id"`
	InvoiceNumber string `json:"invoice_number"`
	SupplierName  string `json:"supplier_name"`
	InvoiceDate   string `json:"invoice_date"`
	DueDate       any    `json:"due_date"`
	Total         string `json:"total"`
	Outstanding   string `json:"outstanding"`
	Currency      string `json:"currency"`
	Status        string `json:"status"`
}

// ListPayableInvoices GET /v1/finance/payables
func (h *ProjectsHandler) ListPayableInvoices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rows, err := h.q.ListPayableInvoices(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "payables: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]payableInvoiceView, 0, len(rows))
	for _, si := range rows {
		out = append(out, payableInvoiceView{
			PublicID: publicID(si.PublicID), InvoiceNumber: si.InvoiceNumber,
			SupplierName: si.SupplierName,
			InvoiceDate:  si.InvoiceDate.Format("2006-01-02"),
			DueDate:      nullTimeRFC3339Date(si.DueDate),
			Total:        si.Total, Outstanding: si.Outstanding,
			Currency: si.Currency, Status: si.Status,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"invoices": out})
}

func nullTimeRFC3339Date(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.Format("2006-01-02")
}

type paymentBatchView struct {
	PublicID     string `json:"public_id"`
	BatchNumber  string `json:"batch_number"`
	BankAccount  string `json:"bank_account_name"`
	Method       string `json:"method"`
	Currency     string `json:"currency"`
	TotalAmount  string `json:"total_amount"`
	TotalWht     string `json:"total_wht"`
	TotalCharges string `json:"total_charges"`
	Status       string `json:"status"`
	PreparedBy   string `json:"prepared_by_name"`
	ReleasedAt   any    `json:"released_at"`
}

// ListPaymentBatches GET /v1/finance/payment-batches
func (h *ProjectsHandler) ListPaymentBatches(w http.ResponseWriter, r *http.Request) {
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
	rows, err := h.q.ListPaymentBatches(ctx, db.ListPaymentBatchesParams{
		CompanyID: scope.CompanyID, Status: first(r.URL.Query(), "status"),
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "payment batches: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]paymentBatchView, 0, len(rows))
	for _, pb := range rows {
		out = append(out, paymentBatchView{
			PublicID: publicID(pb.PublicID), BatchNumber: pb.BatchNumber,
			BankAccount: pb.BankAccountName, Method: pb.Method,
			Currency: pb.Currency, TotalAmount: pb.TotalAmount,
			TotalWht: pb.TotalWht, TotalCharges: pb.TotalCharges,
			Status: pb.Status, PreparedBy: strings.TrimSpace(pb.PreparedByName),
			ReleasedAt: nullTimeRFC3339(pb.ReleasedAt),
		})
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, int64(len(out))))
}

// GetPaymentBatch GET /v1/finance/payment-batches/{public_id}
func (h *ProjectsHandler) GetPaymentBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	pb, err := h.q.GetPaymentBatchByPublicID(ctx, db.GetPaymentBatchByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "payment batch")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	payments, err := h.q.ListPaymentsInBatch(ctx, db.ListPaymentsInBatchParams{
		CompanyID: scope.CompanyID, BatchID: pb.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type pay struct {
		PublicID     string `json:"public_id"`
		SupplierName string `json:"supplier_name"`
		AmountGross  string `json:"amount_gross"`
		WhtAmount    string `json:"wht_amount"`
		AmountNet    string `json:"amount_net"`
		Reference    any    `json:"reference"`
		Status       string `json:"status"`
	}
	payViews := make([]pay, 0, len(payments))
	for _, p := range payments {
		payViews = append(payViews, pay{
			PublicID: publicID(p.PublicID), SupplierName: p.SupplierName,
			AmountGross: p.AmountGross, WhtAmount: p.WhtAmount,
			AmountNet: p.AmountNet, Reference: nullStr(p.Reference),
			Status: p.Status,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"public_id":    publicID(pb.PublicID),
		"batch_number": pb.BatchNumber,
		"status":       pb.Status,
		"total_amount": pb.TotalAmount,
		"total_wht":    pb.TotalWht,
		"payments":     payViews,
	})
}

// CreatePaymentBatch POST /v1/finance/payment-batches
// Creates a draft payment batch with one or more invoice allocations.
// Each allocation creates a payment entry for its supplier, then a payment_allocation record.
// Totals are summed and written to the batch. No auto-approval or invoice mark-paid here —
// that happens when the batch is released and payments are sent/confirmed.
func (h *ProjectsHandler) CreatePaymentBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	type allocation struct {
		InvoicePublicID string `json:"invoice_public_id"`
		Amount          string `json:"amount"`
		WhtAmount       string `json:"wht_amount"`
	}
	var req struct {
		BankAccountPublicID string       `json:"bank_account_public_id"`
		Method              string       `json:"method"`
		Allocations         []allocation `json:"allocations"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.Allocations) == 0 {
		httpx.WriteBadRequest(w, "at least one allocation is required")
		return
	}
	method := req.Method
	if method == "" {
		method = "bank_transfer"
	}
	// Resolve bank account
	bankIDBytes, ok := parsePublicID(w, req.BankAccountPublicID)
	if !ok {
		return
	}
	bank, err := h.q.GetBankAccountByPublicID(ctx, db.GetBankAccountByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: bankIDBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "bank account")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	var batchPublicID string
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// Next batch number: PAY-YYYYMMDD-NNN
		seq, err := q.NextPaymentBatchSeq(ctx, db.NextPaymentBatchSeqParams{
			CompanyID:   scope.CompanyID,
			BatchNumber: "PAY-" + tenantNow().Format("20060102") + "-",
		})
		if err != nil {
			return err
		}
		batchNum := fmt.Sprintf("PAY-%s-%03d", tenantNow().Format("20060102"), seq)
		buf, _ := db.NewPublicID()
		batchPublicID = publicID(buf)
		batchID, err := q.CreatePaymentBatch(ctx, db.CreatePaymentBatchParams{
			PublicID:          buf,
			CompanyID:         scope.CompanyID,
			BatchNumber:       batchNum,
			BankAccountID:     bank.ID,
			Method:            method,
			Currency:          bank.Currency,
			TotalAmount:       "0.00",
			TotalWht:          "0.00",
			TotalCharges:      "0.00",
			Status:            "draft",
			PreparedByUserID:  scope.UserID,
			ApprovalRequestID: sql.NullInt64{},
		})
		if err != nil {
			return err
		}
		batchIDInt, _ := batchID.LastInsertId()
		// Group allocations by supplier_id
		type payAlloc struct {
			supplierID uint64
			invoiceID  uint64
			amount     decimal.Decimal
			whtAmount  decimal.Decimal
		}
		allocsBySupplier := make(map[uint64][]payAlloc)
		seenInvoices := make(map[uint64]bool)
		totalAmount := decimal.Zero
		totalWht := decimal.Zero
		for _, a := range req.Allocations {
			invIDBytes, ok := parsePublicIDValue(a.InvoicePublicID)
			if !ok {
				return errf("invalid invoice_public_id")
			}
			inv, err := q.GetSupplierInvoiceByPublicID(ctx, db.GetSupplierInvoiceByPublicIDParams{
				CompanyID: scope.CompanyID, PublicID: invIDBytes,
			})
			if err != nil {
				return errf("invoice not found")
			}
			if inv.Status != "approved" {
				return errf("invoice %s is not approved", inv.SupplierInvoiceNumber)
			}
			if seenInvoices[inv.ID] {
				return errf("invoice %s is allocated more than once", inv.SupplierInvoiceNumber)
			}
			seenInvoices[inv.ID] = true
			amt := decVal(a.Amount)
			wht := decVal(a.WhtAmount)
			if !amt.IsPositive() {
				return errf("payment amount for invoice %s must be positive", inv.SupplierInvoiceNumber)
			}
			if wht.IsNegative() || wht.GreaterThan(amt) {
				return errf("wht_amount for invoice %s must be between 0 and the payment amount", inv.SupplierInvoiceNumber)
			}
			outstandingStr, err := q.GetSupplierInvoiceOutstanding(ctx, db.GetSupplierInvoiceOutstandingParams{
				CompanyID: scope.CompanyID, ID: inv.ID,
			})
			if err != nil {
				return err
			}
			if amt.GreaterThan(decVal(outstandingStr)) {
				return errf("payment for invoice %s exceeds its outstanding balance of %s", inv.SupplierInvoiceNumber, outstandingStr)
			}
			allocsBySupplier[inv.SupplierID] = append(allocsBySupplier[inv.SupplierID], payAlloc{
				supplierID: inv.SupplierID, invoiceID: inv.ID, amount: amt, whtAmount: wht,
			})
			totalAmount = totalAmount.Add(amt)
			totalWht = totalWht.Add(wht)
		}
		// Create one payment per supplier with its allocations
		for supplierID, allocs := range allocsBySupplier {
			payBuf, _ := db.NewPublicID()
			payGross := decimal.Zero
			payWht := decimal.Zero
			for _, a := range allocs {
				payGross = payGross.Add(a.amount)
				payWht = payWht.Add(a.whtAmount)
			}
			payNet := payGross.Sub(payWht)
			payID, err := q.CreatePayment(ctx, db.CreatePaymentParams{
				PublicID:       payBuf,
				CompanyID:      scope.CompanyID,
				BatchID:        uint64(batchIDInt),
				SupplierID:     supplierID,
				PayeeAccountID: sql.NullInt64{},
				AmountGross:    moneyStr(payGross),
				WhtAmount:      moneyStr(payWht),
				LevyAmount:     "0.00",
				BankCharges:    "0.00",
				AmountNet:      moneyStr(payNet),
				Reference:      sql.NullString{},
				Status:         "queued",
				IdempotencyKey: sql.NullString{},
			})
			if err != nil {
				return err
			}
			payIDInt, _ := payID.LastInsertId()
			for _, a := range allocs {
				_, err := q.AddPaymentAllocation(ctx, db.AddPaymentAllocationParams{
					CompanyID:            scope.CompanyID,
					PaymentID:            uint64(payIDInt),
					SupplierInvoiceID:    sql.NullInt64{Int64: int64(a.invoiceID), Valid: true},
					SupplierCreditNoteID: sql.NullInt64{},
					Amount:               moneyStr(a.amount),
					WhtAmount:            moneyStr(a.whtAmount),
				})
				if err != nil {
					return err
				}
			}
		}
		// Update batch totals
		if err := q.UpdatePaymentBatchTotals(ctx, db.UpdatePaymentBatchTotalsParams{
			TotalAmount:  moneyStr(totalAmount),
			TotalWht:     moneyStr(totalWht),
			TotalCharges: "0.00",
			Status:       "draft",
			CompanyID:    scope.CompanyID,
			ID:           uint64(batchIDInt),
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteBadRequest(w, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "payment batch: create failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": batchPublicID})
}

func paymentBatchCanBeApproved(batch db.FinancePaymentBatch, userID uint64) bool {
	return batch.Status == "draft" && batch.PreparedByUserID != userID
}

func paymentBatchCanBeReleased(batch db.FinancePaymentBatch) bool {
	return batch.Status == "approved" &&
		batch.ApprovedByUserID.Valid
}

// ApprovePaymentBatch POST /v1/finance/payment-batches/{public_id}/approve
// A payment batch must be approved by someone other than its preparer.
func (h *ProjectsHandler) ApprovePaymentBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	pb, err := h.q.GetPaymentBatchByPublicID(ctx, db.GetPaymentBatchByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "payment batch")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if pb.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only draft batches can be approved")
		return
	}
	if !paymentBatchCanBeApproved(pb, scope.UserID) {
		httpx.WriteForbidden(w, "approving a payment batch you prepared")
		return
	}
	result, err := h.q.ApprovePaymentBatch(ctx, db.ApprovePaymentBatchParams{
		ApprovedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		CompanyID:        scope.CompanyID,
		ID:               pb.ID,
		PreparedByUserID: scope.UserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "payment batch: approval failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		slog.ErrorContext(ctx, "payment batch: approval result failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if affected != 1 {
		httpx.WriteError(w, http.StatusConflict, "payment batch is no longer awaiting approval")
		return
	}
	h.auditOf(r, scope, "finance.payment_batch.approve", "payment_batch", r.PathValue("public_id"), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "approved"})
}

// ReleasePaymentBatch POST /v1/finance/payment-batches/{public_id}/release
// Only an approved batch can be released.
func (h *ProjectsHandler) ReleasePaymentBatch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	pb, err := h.q.GetPaymentBatchByPublicID(ctx, db.GetPaymentBatchByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "payment batch")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if !paymentBatchCanBeReleased(pb) {
		httpx.WriteError(w, http.StatusConflict, "only approved payment batches can be released")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.ReleaseApprovedPaymentBatch(ctx, db.ReleaseApprovedPaymentBatchParams{
			ReleasedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			ReleasedAt:       sql.NullTime{Time: tenantNow(), Valid: true},
			CompanyID:        scope.CompanyID,
			ID:               pb.ID,
		})
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return errf("payment batch is no longer eligible for release")
		}
		payments, err := q.ListPaymentsInBatch(ctx, db.ListPaymentsInBatchParams{
			CompanyID: scope.CompanyID, BatchID: pb.ID,
		})
		if err != nil {
			return err
		}
		bankAccount, err := q.GetBankAccountByID(ctx, db.GetBankAccountByIDParams{
			CompanyID: scope.CompanyID, ID: pb.BankAccountID,
		})
		if err != nil {
			return err
		}
		bankGLAccountID, err := bankAccountGLAccountID(ctx, q, scope.CompanyID, bankAccount)
		if err != nil {
			return err
		}
		postingDate := tenantNow()
		for _, p := range payments {
			if err := q.UpdatePaymentStatus(ctx, db.UpdatePaymentStatusParams{
				Status: "sent", CompanyID: scope.CompanyID, ID: p.ID,
			}); err != nil {
				return err
			}
			allocs, err := q.ListPaymentAllocations(ctx, db.ListPaymentAllocationsParams{
				CompanyID: scope.CompanyID, PaymentID: p.ID,
			})
			if err != nil {
				return err
			}
			for _, a := range allocs {
				if a.SupplierInvoiceID.Valid {
					if err := q.MarkSupplierInvoicePaidIfSettled(ctx, db.MarkSupplierInvoicePaidIfSettledParams{
						CompanyID: scope.CompanyID, ID: uint64(a.SupplierInvoiceID.Int64),
					}); err != nil {
						return err
					}
				}
			}
			description := "Supplier payment " + pb.BatchNumber + " / " + p.SupplierName
			if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "supplier_payment_net",
				"finance_payment", p.ID, decVal(p.AmountNet), postingDate, description,
				scope.UserID, 0, 0, bankGLAccountID); err != nil {
				return err
			}
			if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "supplier_payment_wht",
				"finance_payment", p.ID, decVal(p.WhtAmount), postingDate, description,
				scope.UserID, 0, 0, 0); err != nil {
				return err
			}
			if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "supplier_payment_bank_charge",
				"finance_payment", p.ID, decVal(p.BankCharges), postingDate, description,
				scope.UserID, 0, 0, bankGLAccountID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "payment batch: release failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, "finance.payment_batch.release", "payment_batch", r.PathValue("public_id"), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "released"})
}

// UpdatePaymentReference PATCH /v1/finance/payments/{public_id}/reference
// Updates the reference field on a payment (e.g., bank transaction ID).
func (h *ProjectsHandler) UpdatePaymentReference(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req struct {
		Reference string `json:"reference"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	payment, err := h.q.GetPaymentByPublicID(ctx, db.GetPaymentByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "payment")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	ref := sql.NullString{String: strings.TrimSpace(req.Reference), Valid: req.Reference != ""}
	if err := h.q.UpdatePaymentReference(ctx, db.UpdatePaymentReferenceParams{
		Reference: ref, CompanyID: scope.CompanyID, ID: payment.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "payment: update reference failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"reference": req.Reference})
}

// --- Receivables: valuations and client invoices --------------------------------

type valuationView struct {
	PublicID        string `json:"public_id"`
	ValuationNumber string `json:"valuation_number"`
	ProjectName     string `json:"project_name"`
	PeriodEnd       string `json:"period_end"`
	Status          string `json:"status"`
	NetPayable      string `json:"net_payable"`
}

// ListValuations GET /v1/finance/valuations?project_id=&status=
func (h *ProjectsHandler) ListValuations(w http.ResponseWriter, r *http.Request) {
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
	var projectID uint64
	if raw := strings.TrimSpace(first(r.URL.Query(), "project_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "project_id is not a public id")
			return
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "project is not known")
			return
		}
		projectID = project.ID
	}
	rows, err := h.q.ListValuations(ctx, db.ListValuationsParams{
		CompanyID: scope.CompanyID, ProjectID: projectID,
		Status: first(r.URL.Query(), "status"),
		Limit:  int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "valuations: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]valuationView, 0, len(rows))
	for _, v := range rows {
		out = append(out, valuationView{
			PublicID: publicID(v.PublicID), ValuationNumber: v.ValuationNumber,
			ProjectName: v.ProjectName, PeriodEnd: v.PeriodEnd.Format("2006-01-02"),
			Status: v.Status, NetPayable: v.NetPayable,
		})
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, int64(len(out))))
}

// CreateValuation POST /v1/finance/valuations
// Draft valuations carry the measured amounts; the approval chain (QS verify,
// PM approve, finance approve) moves status forward (doc 5.5).
func (h *ProjectsHandler) CreateValuation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req struct {
		ProjectID          string `json:"project_public_id"`
		ValuationNumber    string `json:"valuation_number"`
		PeriodStart        string `json:"period_start"`
		PeriodEnd          string `json:"period_end"`
		GrossWorkDone      string `json:"gross_work_done"`
		VariationsApproved string `json:"variations_approved"`
		MaterialsOnSite    string `json:"materials_on_site"`
		PreviousCertified  string `json:"previous_certified"`
		ThisPeriodGross    string `json:"this_period_gross"`
		RetentionDeducted  string `json:"retention_deducted"`
		AdvanceRecovered   string `json:"advance_recovered"`
		OtherDeductions    string `json:"other_deductions"`
		VatAmount          string `json:"vat_amount"`
		WhtWithheld        string `json:"wht_withheld_by_client"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	projectBytes, ok := parsePublicIDValue(req.ProjectID)
	if !ok {
		httpx.WriteBadRequest(w, "project_public_id is required")
		return
	}
	project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: projectBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "project is not known")
		return
	}
	periodStart, err := time.Parse("2006-01-02", strings.TrimSpace(req.PeriodStart))
	if err != nil {
		httpx.WriteBadRequest(w, "period_start must be YYYY-MM-DD")
		return
	}
	periodEnd, err := time.Parse("2006-01-02", strings.TrimSpace(req.PeriodEnd))
	if err != nil {
		httpx.WriteBadRequest(w, "period_end must be YYYY-MM-DD")
		return
	}
	number := strings.TrimSpace(req.ValuationNumber)
	if number == "" {
		number, err = h.nextSeriesNumber(ctx, h.q, scope.CompanyID, "VAL", project.ProjectNumber)
		if err != nil {
			slog.ErrorContext(ctx, "valuation: numbering failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}
	thisPeriod := decVal(req.ThisPeriodGross)
	if !thisPeriod.IsPositive() {
		thisPeriod = decVal(req.GrossWorkDone).Add(decVal(req.VariationsApproved)).Add(decVal(req.MaterialsOnSite)).Sub(decVal(req.PreviousCertified))
	}
	retention := decVal(req.RetentionDeducted)
	advance := decVal(req.AdvanceRecovered)
	other := decVal(req.OtherDeductions)
	vat := decVal(req.VatAmount)
	wht := decVal(req.WhtWithheld)
	netBeforeVat := thisPeriod.Sub(retention).Sub(advance).Sub(other)
	netPayable := netBeforeVat.Add(vat).Sub(wht)

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateValuation(ctx, db.CreateValuationParams{
		PublicID: buf, CompanyID: scope.CompanyID, ProjectID: project.ID,
		ValuationNumber: number, PeriodStart: periodStart, PeriodEnd: periodEnd,
		Status:             "draft",
		GrossWorkDone:      moneyStr(decVal(req.GrossWorkDone)),
		VariationsApproved: moneyStr(decVal(req.VariationsApproved)),
		MaterialsOnSite:    moneyStr(decVal(req.MaterialsOnSite)),
		PreviousCertified:  moneyStr(decVal(req.PreviousCertified)),
		ThisPeriodGross:    moneyStr(thisPeriod),
		RetentionDeducted:  moneyStr(retention),
		AdvanceRecovered:   moneyStr(advance),
		OtherDeductions:    moneyStr(other),
		NetBeforeVat:       moneyStr(netBeforeVat), VatAmount: moneyStr(vat),
		WhtWithheldByClient: moneyStr(wht), NetPayable: moneyStr(netPayable),
		CreatedByUserID: scope.UserID,
	}); err != nil {
		slog.ErrorContext(ctx, "valuation: create failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "a valuation with that number already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{
		"public_id": publicID(buf), "valuation_number": number,
	})
}

type clientInvoiceView struct {
	PublicID      string `json:"public_id"`
	InvoiceNumber string `json:"invoice_number"`
	ClientName    string `json:"client_name"`
	ProjectName   string `json:"project_name"`
	InvoiceDate   string `json:"invoice_date"`
	DueDate       any    `json:"due_date"`
	Total         string `json:"total"`
	Currency      string `json:"currency"`
	Status        string `json:"status"`
	EisReference  any    `json:"eis_reference"`
}

// ListClientInvoices GET /v1/finance/client-invoices?project_id=&status=
func (h *ProjectsHandler) ListClientInvoices(w http.ResponseWriter, r *http.Request) {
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
	var projectID uint64
	if raw := strings.TrimSpace(first(r.URL.Query(), "project_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "project_id is not a public id")
			return
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "project is not known")
			return
		}
		projectID = project.ID
	}
	rows, err := h.q.ListClientInvoices(ctx, db.ListClientInvoicesParams{
		CompanyID: scope.CompanyID, ProjectID: projectID,
		Status: first(r.URL.Query(), "status"),
		Limit:  int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "client invoices: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]clientInvoiceView, 0, len(rows))
	for _, ci := range rows {
		out = append(out, clientInvoiceView{
			PublicID: publicID(ci.PublicID), InvoiceNumber: ci.InvoiceNumber,
			ClientName: ci.ClientName, ProjectName: ci.ProjectName,
			InvoiceDate: ci.InvoiceDate.Format("2006-01-02"),
			DueDate:     nullTimeRFC3339Date(ci.DueDate),
			Total:       ci.Total, Currency: ci.Currency, Status: ci.Status,
			EisReference: nullStr(ci.EisReference),
		})
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, int64(len(out))))
}

// CreateClientInvoice POST /v1/finance/client-invoices
// A client invoice is raised against a certified valuation (doc 5.5); the EIS
// reference is recorded when MRA electronic invoicing is used.
func (h *ProjectsHandler) CreateClientInvoice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req struct {
		ProjectID     string `json:"project_public_id"`
		ClientID      string `json:"client_public_id"`
		ValuationID   string `json:"valuation_public_id"`
		InvoiceNumber string `json:"invoice_number"`
		InvoiceDate   string `json:"invoice_date"`
		DueDate       string `json:"due_date"`
		Subtotal      string `json:"subtotal"`
		VatAmount     string `json:"vat_amount"`
		Total         string `json:"total"`
		Currency      string `json:"currency"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	projectBytes, ok := parsePublicIDValue(req.ProjectID)
	if !ok {
		httpx.WriteBadRequest(w, "project_public_id is required")
		return
	}
	project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: projectBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "project is not known")
		return
	}
	clientBytes, ok := parsePublicIDValue(req.ClientID)
	if !ok {
		httpx.WriteBadRequest(w, "client_public_id is required")
		return
	}
	client, err := h.q.GetClientByPublicID(ctx, db.GetClientByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: clientBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "client is not known")
		return
	}
	invoiceDate, err := time.Parse("2006-01-02", strings.TrimSpace(req.InvoiceDate))
	if err != nil {
		httpx.WriteBadRequest(w, "invoice_date must be YYYY-MM-DD")
		return
	}
	var dueDate sql.NullTime
	if raw := strings.TrimSpace(req.DueDate); raw != "" {
		d, err := time.Parse("2006-01-02", raw)
		if err != nil {
			httpx.WriteBadRequest(w, "due_date must be YYYY-MM-DD")
			return
		}
		dueDate = sql.NullTime{Time: d, Valid: true}
	}
	var valuationID sql.NullInt64
	if raw := strings.TrimSpace(req.ValuationID); raw != "" {
		vBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "valuation_public_id is not a public id")
			return
		}
		valuation, err := h.q.GetValuationByPublicID(ctx, db.GetValuationByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: vBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "valuation is not known")
			return
		}
		valuationID = sql.NullInt64{Int64: int64(valuation.ID), Valid: true}
	}
	number := strings.TrimSpace(req.InvoiceNumber)
	if number == "" {
		number, err = h.nextSeriesNumber(ctx, h.q, scope.CompanyID, "CINV", project.ProjectNumber)
		if err != nil {
			slog.ErrorContext(ctx, "client invoice: numbering failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}
	currency := req.Currency
	if currency == "" {
		currency = "MWK"
	}
	subtotal := decVal(req.Subtotal)
	vat := decVal(req.VatAmount)
	total := decVal(req.Total)
	if !total.IsPositive() {
		total = subtotal.Add(vat)
	}
	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateClientInvoice(ctx, db.CreateClientInvoiceParams{
		PublicID: buf, CompanyID: scope.CompanyID, InvoiceNumber: number,
		ProjectID: project.ID, ClientID: client.ID, ValuationID: valuationID,
		InvoiceDate: invoiceDate, DueDate: dueDate,
		Subtotal: moneyStr(subtotal), VatAmount: moneyStr(vat),
		Total: moneyStr(total), Currency: strings.ToUpper(currency),
		Status: "draft", CreatedByUserID: scope.UserID,
	}); err != nil {
		slog.ErrorContext(ctx, "client invoice: create failed", "error", err)
		httpx.WriteError(w, http.StatusConflict, "an invoice with that number already exists")
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{
		"public_id": publicID(buf), "invoice_number": number,
	})
}

// IssueClientInvoice POST /v1/finance/client-invoices/{public_id}/issue
func (h *ProjectsHandler) IssueClientInvoice(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	invoice, err := h.q.GetClientInvoiceByPublicID(ctx, db.GetClientInvoiceByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "client invoice")
			return
		}
		slog.ErrorContext(ctx, "client invoice: load for issue failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.IssueClientInvoice(ctx, db.IssueClientInvoiceParams{
			CompanyID: scope.CompanyID, ID: invoice.ID,
		})
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return errf("only a draft invoice can be issued")
		}
		description := "Client invoice " + invoice.InvoiceNumber
		if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "client_invoice_revenue",
			"client_invoice", invoice.ID, decVal(invoice.Subtotal), invoice.InvoiceDate,
			description, scope.UserID, invoice.ProjectID, 0, 0); err != nil {
			return err
		}
		return enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "client_invoice_output_vat",
			"client_invoice", invoice.ID, decVal(invoice.VatAmount), invoice.InvoiceDate,
			description, scope.UserID, invoice.ProjectID, 0, 0)
	})
	if err != nil {
		var userErr *boqUserError
		if errors.As(err, &userErr) {
			httpx.WriteError(w, http.StatusConflict, userErr.Error())
			return
		}
		slog.ErrorContext(ctx, "client invoice: issue failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "issued"})
}

// --- Client receipts ---------------------------------------------------------------

// ListClientReceipts GET /v1/finance/receipts?client_id=
func (h *ProjectsHandler) ListClientReceipts(w http.ResponseWriter, r *http.Request) {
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
	var clientID uint64
	if raw := strings.TrimSpace(first(r.URL.Query(), "client_id")); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "client_id is not a public id")
			return
		}
		client, err := h.q.GetClientByPublicID(ctx, db.GetClientByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "client is not known")
			return
		}
		clientID = client.ID
	}
	rows, err := h.q.ListClientReceipts(ctx, db.ListClientReceiptsParams{
		CompanyID: scope.CompanyID, ClientID: clientID,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "receipts: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		PublicID      string `json:"public_id"`
		ReceiptNumber string `json:"receipt_number"`
		ClientName    string `json:"client_name"`
		ReceiptDate   string `json:"receipt_date"`
		Method        string `json:"method"`
		Amount        string `json:"amount"`
		WhtWithheld   string `json:"wht_withheld"`
		BankAccount   any    `json:"bank_account_name"`
		Status        string `json:"status"`
		CreatedBy     string `json:"created_by_name"`
	}
	out := make([]row, 0, len(rows))
	for _, cr := range rows {
		out = append(out, row{
			PublicID: publicID(cr.PublicID), ReceiptNumber: cr.ReceiptNumber,
			ClientName: cr.ClientName, ReceiptDate: cr.ReceiptDate.Format("2006-01-02"),
			Method: cr.Method, Amount: cr.Amount, WhtWithheld: cr.WhtWithheld,
			BankAccount: nullStr(cr.BankAccountName), Status: cr.Status,
			CreatedBy: strings.TrimSpace(cr.CreatedByName),
		})
	}
	httpx.WriteList(w, http.StatusOK, out, httpx.NewPagination(page.Limit, page.Offset, int64(len(out))))
}

// CreateClientReceipt POST /v1/finance/receipts
// Records money received from a client; allocations to invoices are a
// follow-up (receipt_allocations) so a receipt can cover several invoices.
func (h *ProjectsHandler) CreateClientReceipt(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req struct {
		ClientID      string `json:"client_public_id"`
		ProjectID     string `json:"project_public_id"`
		ReceiptNumber string `json:"receipt_number"`
		ReceiptDate   string `json:"receipt_date"`
		Method        string `json:"method"`
		Reference     string `json:"reference"`
		Amount        string `json:"amount"`
		WhtWithheld   string `json:"wht_withheld"`
		BankAccountID string `json:"bank_account_public_id"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	clientBytes, ok := parsePublicIDValue(req.ClientID)
	if !ok {
		httpx.WriteBadRequest(w, "client_public_id is required")
		return
	}
	client, err := h.q.GetClientByPublicID(ctx, db.GetClientByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: clientBytes,
	})
	if err != nil {
		httpx.WriteBadRequest(w, "client is not known")
		return
	}
	var projectID sql.NullInt64
	if raw := strings.TrimSpace(req.ProjectID); raw != "" {
		pBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "project_public_id is not a public id")
			return
		}
		project, err := h.q.GetProjectByPublicID(ctx, db.GetProjectByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: pBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "project is not known")
			return
		}
		projectID = sql.NullInt64{Int64: int64(project.ID), Valid: true}
	}
	receiptDate, err := time.Parse("2006-01-02", strings.TrimSpace(req.ReceiptDate))
	if err != nil {
		httpx.WriteBadRequest(w, "receipt_date must be YYYY-MM-DD")
		return
	}
	method := req.Method
	if method == "" {
		method = "bank_transfer"
	}
	switch method {
	case "bank_transfer", "mobile_money", "cheque", "cash":
	default:
		httpx.WriteBadRequest(w, "method must be bank_transfer, mobile_money, cheque or cash")
		return
	}
	amount := decVal(req.Amount)
	if !amount.IsPositive() {
		httpx.WriteBadRequest(w, "amount must be positive")
		return
	}
	wht := decVal(req.WhtWithheld)
	if wht.IsNegative() || wht.GreaterThan(amount) {
		httpx.WriteBadRequest(w, "wht_withheld must be between 0 and the amount")
		return
	}
	var bankAccountID sql.NullInt64
	var bankGLAccountID uint64
	if raw := strings.TrimSpace(req.BankAccountID); raw != "" {
		baBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "bank_account_public_id is not a public id")
			return
		}
		ba, err := h.q.GetBankAccountByPublicID(ctx, db.GetBankAccountByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: baBytes,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "bank account is not known")
			return
		}
		bankAccountID = sql.NullInt64{Int64: int64(ba.ID), Valid: true}
		var gErr error
		bankGLAccountID, gErr = bankAccountGLAccountID(ctx, h.q, scope.CompanyID, ba)
		if gErr != nil {
			slog.ErrorContext(ctx, "receipt: resolve bank ledger account", "error", gErr)
			httpx.WriteInternalError(w)
			return
		}
	}
	if bankGLAccountID == 0 {
		// No bank account named: fall back to the seeded account matching the
		// receipt method so the posting never stalls.
		fallback := "1020"
		if method == "cash" {
			fallback = "1010"
		} else if method == "mobile_money" {
			fallback = "1030"
		}
		bankGLAccountID, err = defaultGLAccountID(ctx, h.q, scope.CompanyID, fallback)
		if err != nil {
			slog.ErrorContext(ctx, "receipt: resolve default ledger account", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}
	number := strings.TrimSpace(req.ReceiptNumber)
	if number == "" {
		number, err = h.nextSeriesNumber(ctx, h.q, scope.CompanyID, "RCPT", "")
		if err != nil {
			slog.ErrorContext(ctx, "receipt: numbering failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}
	buf, _ := db.NewPublicID()
	var receiptID uint64
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateClientReceipt(ctx, db.CreateClientReceiptParams{
			PublicID: buf, CompanyID: scope.CompanyID, ClientID: client.ID,
			ProjectID: projectID, ReceiptNumber: number, ReceiptDate: receiptDate,
			Method: method, Reference: ns(req.Reference),
			Amount: moneyStr(amount), WhtWithheld: moneyStr(wht),
			BankAccountID: bankAccountID, Status: "confirmed",
			CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		receiptID, err = insertID(result)
		if err != nil {
			return err
		}
		projectIDValue := uint64(0)
		if projectID.Valid {
			projectIDValue = uint64(projectID.Int64)
		}
		description := "Client receipt " + number
		if err := enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "client_receipt_apply",
			"client_receipt", receiptID, amount.Sub(wht), receiptDate, description,
			scope.UserID, projectIDValue, bankGLAccountID, 0); err != nil {
			return err
		}
		return enqueueFinancePostingEvent(ctx, q, scope.CompanyID, "client_receipt_wht",
			"client_receipt", receiptID, wht, receiptDate, description,
			scope.UserID, projectIDValue, 0, 0)
	})
	if err != nil {
		slog.ErrorContext(ctx, "receipt: create failed", "error", err)
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a receipt with that number already exists")
		} else {
			httpx.WriteInternalError(w)
		}
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{
		"public_id": publicID(buf), "receipt_number": number,
	})
}

// encryptField encrypts a sensitive field with the HR field cipher. Bank
// account numbers get the same treatment as supplier payment details.
func (h *ProjectsHandler) encryptField(ctx context.Context, plain string) (string, error) {
	return h.hrFields.Seal(plain)
}

// --- Payroll payments ---------------------------------------------------------

// ListFinancePayrollRuns GET /v1/finance/payroll-runs
// The finance-side view of payroll: approved runs awaiting payment confirmation
// plus the paid history. Read access follows the payroll permissions rather
// than finance.view so salary data stays inside the HR payroll domain.
func (h *ProjectsHandler) ListFinancePayrollRuns(w http.ResponseWriter, r *http.Request) {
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
	rows, err := h.q.ListPayrollRuns(ctx, db.ListPayrollRunsParams{
		CompanyID: scope.CompanyID, Column2: "", FINDINSET: "",
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "finance payroll runs: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type runView struct {
		PublicID                string `json:"public_id"`
		RunNumber               string `json:"run_number"`
		PayGroupName            string `json:"pay_group_name"`
		RunType                 string `json:"run_type"`
		PeriodStart             string `json:"period_start"`
		PeriodEnd               string `json:"period_end"`
		PayDate                 string `json:"pay_date"`
		EmployeeCount           uint32 `json:"employee_count"`
		TotalGross              string `json:"total_gross"`
		TotalPaye               string `json:"total_paye"`
		TotalPension            string `json:"total_pension"`
		TotalNet                string `json:"total_net"`
		Status                  string `json:"status"`
		PaymentAwaitingApproval bool   `json:"payment_awaiting_approval"`
		PaymentRequestID        string `json:"payment_request_id,omitempty"`
		ApprovedAt              any    `json:"approved_at"`
		PaidAt                  any    `json:"paid_at"`
	}
	out := make([]runView, 0, len(rows))
	for _, row := range rows {
		if row.Status != "approved" && row.Status != "paid" && row.Status != "closed" {
			continue
		}
		view := runView{
			PublicID: publicID(row.PublicID), RunNumber: row.RunNumber,
			PayGroupName: row.PayGroupName, RunType: row.RunType,
			PeriodStart: row.PeriodStart.Format("2006-01-02"),
			PeriodEnd:   row.PeriodEnd.Format("2006-01-02"),
			PayDate:     row.PayDate.Format("2006-01-02"),
			EmployeeCount: row.EmployeeCount,
			TotalGross:    row.TotalGross,
			TotalPaye:     row.TotalPaye,
			TotalPension:  row.TotalPension,
			TotalNet:      row.TotalNet,
			Status:        row.Status,
			ApprovedAt: nullTimeRFC3339(row.ApprovedAt), PaidAt: nullTimeRFC3339(row.PaidAt),
		}
		if row.Status == "approved" {
			if req, err := h.q.GetLatestApprovalRequestForEntity(ctx, db.GetLatestApprovalRequestForEntityParams{
				CompanyID:  scope.CompanyID,
				EntityType: sql.NullString{String: ApprovalEntityPayrollPayment, Valid: true},
				EntityID:   row.ID,
			}); err == nil && req.Status == "pending" {
				view.PaymentAwaitingApproval = true
				view.PaymentRequestID = publicID(req.PublicID)
			}
		}
		out = append(out, view)
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"payroll_runs": out})
}
