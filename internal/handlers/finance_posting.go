package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/shopspring/decimal"
)

type financePostingEventSpec struct {
	EventType     string `json:"event_type"`
	Label         string `json:"label"`
	DynamicDebit  bool   `json:"dynamic_debit"`
	DynamicCredit bool   `json:"dynamic_credit"`
}

var financePostingEventSpecs = []financePostingEventSpec{
	{EventType: "supplier_invoice_subtotal", Label: "Supplier invoice subtotal (PO/GRN matched)"},
	{EventType: "supplier_invoice_service_subtotal", Label: "Supplier invoice service cost"},
	{EventType: "supplier_invoice_vat_claimable", Label: "Supplier invoice claimable VAT"},
	{EventType: "supplier_invoice_vat_expense", Label: "Supplier invoice non-claimable VAT"},
	{EventType: "supplier_invoice_wht", Label: "Supplier invoice withholding"},
	{EventType: "supplier_payment_net", Label: "Supplier payment to bank", DynamicCredit: true},
	{EventType: "supplier_payment_wht", Label: "Supplier payment withholding"},
	{EventType: "supplier_payment_bank_charge", Label: "Supplier payment bank charge", DynamicCredit: true},
	{EventType: "client_invoice_revenue", Label: "Client invoice revenue"},
	{EventType: "client_invoice_output_vat", Label: "Client invoice output VAT"},
	{EventType: "client_receipt_apply", Label: "Client receipt to bank", DynamicDebit: true},
	{EventType: "client_receipt_wht", Label: "Client receipt withholding"},
	{EventType: "inventory_receipt", Label: "Inventory receipt"},
	{EventType: "inventory_issue", Label: "Inventory issue"},
	{EventType: "inventory_return", Label: "Inventory return"},
	{EventType: "payroll_earnings", Label: "Payroll earnings"},
	{EventType: "payroll_paye", Label: "Payroll PAYE"},
	{EventType: "payroll_employee_pension", Label: "Payroll employee pension"},
	{EventType: "payroll_other_deductions", Label: "Payroll other deductions"},
	{EventType: "payroll_employer_cost", Label: "Payroll employer cost"},
	{EventType: "payroll_payment", Label: "Payroll payment", DynamicCredit: true},
	{EventType: "fleet_fuel_expense", Label: "Fleet fuel expense"},
	{EventType: "fleet_maintenance_expense", Label: "Fleet maintenance expense"},
}

type financePostingPayload struct {
	Amount          string `json:"amount"`
	EntryDate       string `json:"entry_date"`
	Description     string `json:"description"`
	CreatedByUserID uint64 `json:"created_by_user_id"`
	DebitAccountID  uint64 `json:"debit_account_id"`
	CreditAccountID uint64 `json:"credit_account_id"`
	ProjectID       uint64 `json:"project_id"`
}

func enqueueFinancePostingEvent(ctx context.Context, q *db.Queries, companyID uint64,
	eventType, sourceType string, sourceID uint64, amount decimal.Decimal, entryDate time.Time,
	description string, actorID uint64, projectID, debitAccountID, creditAccountID uint64) error {
	if !amount.IsPositive() {
		return nil
	}
	payload, err := json.Marshal(financePostingPayload{
		Amount: moneyStr(amount), EntryDate: entryDate.Format("2006-01-02"),
		Description: description, CreatedByUserID: actorID, ProjectID: projectID,
		DebitAccountID: debitAccountID, CreditAccountID: creditAccountID,
	})
	if err != nil {
		return err
	}
	_, err = q.InsertPostingEvent(ctx, db.InsertPostingEventParams{
		CompanyID: companyID, EventType: eventType, SourceType: sourceType,
		SourceID: sourceID, Payload: payload,
	})
	return err
}

// bankKindDefaultGLCode maps a bank_accounts.account_kind to the seeded chart
// account used when the account has no explicit GL link.
var bankKindDefaultGLCode = map[string]string{
	"bank":         "1020",
	"mobile_money": "1030",
	"cash":         "1010",
	"petty_cash":   "1040",
}

func defaultGLAccountID(ctx context.Context, q *db.Queries, companyID uint64, code string) (uint64, error) {
	if code == "" {
		return 0, nil
	}
	account, err := q.GetAccountByCode(ctx, db.GetAccountByCodeParams{CompanyID: companyID, Code: code})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return account.ID, nil
}

// bankAccountGLAccountID resolves the ledger account a bank/mobile-money/cash
// account posts through: its linked GL account, else the seeded default for
// its kind so documents never stall for want of a link.
func bankAccountGLAccountID(ctx context.Context, q *db.Queries, companyID uint64, bank db.BankAccount) (uint64, error) {
	if bank.GlAccountID.Valid {
		return uint64(bank.GlAccountID.Int64), nil
	}
	return defaultGLAccountID(ctx, q, companyID, bankKindDefaultGLCode[bank.AccountKind])
}

func stockLedgerSourceValue(ctx context.Context, q *db.Queries, companyID uint64, sourceType string, sourceID uint64) (decimal.Decimal, error) {
	costs, err := q.ListStockLedgerCostsBySource(ctx, db.ListStockLedgerCostsBySourceParams{
		CompanyID: companyID, SourceType: sourceType, SourceID: sourceID,
	})
	if err != nil {
		return decimal.Zero, err
	}
	total := decimal.Zero
	for _, cost := range costs {
		total = total.Add(decVal(cost))
	}
	return total, nil
}

func enqueueSupplierInvoicePostingEvents(ctx context.Context, q *db.Queries, invoice db.SupplierInvoice, actorID uint64) error {
	projectID := uint64(0)
	if invoice.ProjectID.Valid {
		projectID = uint64(invoice.ProjectID.Int64)
	}
	description := "Supplier invoice " + invoice.SupplierInvoiceNumber
	rate := decVal(invoice.ExchangeRate)
	if !rate.IsPositive() {
		return errors.New("supplier invoice exchange rate must be positive")
	}
	// A PO-linked invoice settles the GRNI the goods receipt accrued; an
	// invoice with no PO is a service/expense purchase and debits cost
	// directly (doc 6.1). The posting rules decide the exact accounts.
	subtotalEvent := "supplier_invoice_subtotal"
	if !invoice.PoID.Valid {
		subtotalEvent = "supplier_invoice_service_subtotal"
	}
	if err := enqueueFinancePostingEvent(ctx, q, invoice.CompanyID, subtotalEvent,
		"supplier_invoice", invoice.ID, decVal(invoice.Subtotal).Mul(rate), invoice.InvoiceDate,
		description, actorID, projectID, 0, 0); err != nil {
		return err
	}
	vatEvent := "supplier_invoice_vat_expense"
	if invoice.InputVatClaimable {
		vatEvent = "supplier_invoice_vat_claimable"
	}
	if err := enqueueFinancePostingEvent(ctx, q, invoice.CompanyID, vatEvent, "supplier_invoice",
		invoice.ID, decVal(invoice.VatAmount).Mul(rate), invoice.InvoiceDate, description, actorID, projectID, 0, 0); err != nil {
		return err
	}
	return enqueueFinancePostingEvent(ctx, q, invoice.CompanyID, "supplier_invoice_wht", "supplier_invoice",
		invoice.ID, decVal(invoice.WhtAmount).Mul(rate), invoice.InvoiceDate, description, actorID, projectID, 0, 0)
}

func enqueuePayrollPostingEvents(ctx context.Context, q *db.Queries, run db.GetPayrollRunByPublicIDRow, actorID uint64, includePayment bool) error {
	otherDeductions, err := payrollOtherDeductions(run)
	if err != nil {
		return err
	}
	gross := decVal(run.TotalGross)
	net := decVal(run.TotalNet)
	paye := decVal(run.TotalPaye)
	pension := decVal(run.TotalPension)
	employerCost, err := payrollEmployerCost(run)
	if err != nil {
		return err
	}
	description := "Payroll run " + run.RunNumber
	postings := []struct {
		eventType string
		amount    decimal.Decimal
	}{
		{eventType: "payroll_earnings", amount: gross},
		{eventType: "payroll_paye", amount: paye},
		{eventType: "payroll_employee_pension", amount: pension},
		{eventType: "payroll_other_deductions", amount: otherDeductions},
		{eventType: "payroll_employer_cost", amount: employerCost},
	}
	if includePayment {
		postings = append(postings, struct {
			eventType string
			amount    decimal.Decimal
		}{eventType: "payroll_payment", amount: net})
	}
	for _, posting := range postings {
		if err := enqueueFinancePostingEvent(ctx, q, run.CompanyID, posting.eventType,
			"payroll_run", run.ID, posting.amount, run.PayDate, description, actorID, 0, 0, 0); err != nil {
			return err
		}
	}
	return nil
}

func payrollEmployerCost(run db.GetPayrollRunByPublicIDRow) (decimal.Decimal, error) {
	employerCost := decVal(run.TotalEmployerCost).Sub(decVal(run.TotalGross))
	if employerCost.IsNegative() {
		return decimal.Zero, errors.New("payroll employer cost is below gross pay")
	}
	return employerCost, nil
}

func payrollOtherDeductions(run db.GetPayrollRunByPublicIDRow) (decimal.Decimal, error) {
	gross := decVal(run.TotalGross)
	net := decVal(run.TotalNet)
	deductions := decVal(run.TotalDeductions)
	paye := decVal(run.TotalPaye)
	pension := decVal(run.TotalPension)
	other := deductions.Sub(paye).Sub(pension)
	if other.IsNegative() || !net.Add(deductions).Equal(gross) {
		return decimal.Zero, errors.New("payroll totals do not reconcile for ledger posting")
	}
	return other, nil
}

type financePostingRuleRequest struct {
	DebitAccountPublicID  string `json:"debit_account_public_id"`
	CreditAccountPublicID string `json:"credit_account_public_id"`
}

type financePostingRuleView struct {
	EventType             string `json:"event_type"`
	DebitAccountPublicID  string `json:"debit_account_public_id"`
	CreditAccountPublicID string `json:"credit_account_public_id"`
}

func (h *ProjectsHandler) ListFinancePostingRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	rules, err := h.q.ListPostingRules(ctx, db.ListPostingRulesParams{
		CompanyID: scope.CompanyID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "finance posting rules: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	ruleViews := make([]financePostingRuleView, 0, len(rules))
	for _, rule := range rules {
		view := financePostingRuleView{EventType: rule.EventType}
		if rule.DebitAccountID.Valid {
			account, err := h.q.GetAccountByID(ctx, db.GetAccountByIDParams{
				CompanyID: scope.CompanyID, ID: uint64(rule.DebitAccountID.Int64),
			})
			if err != nil {
				slog.ErrorContext(ctx, "finance posting rules: debit account lookup failed", "event_type", rule.EventType, "error", err)
				httpx.WriteInternalError(w)
				return
			}
			view.DebitAccountPublicID = publicID(account.PublicID)
		}
		if rule.CreditAccountID.Valid {
			account, err := h.q.GetAccountByID(ctx, db.GetAccountByIDParams{
				CompanyID: scope.CompanyID, ID: uint64(rule.CreditAccountID.Int64),
			})
			if err != nil {
				slog.ErrorContext(ctx, "finance posting rules: credit account lookup failed", "event_type", rule.EventType, "error", err)
				httpx.WriteInternalError(w)
				return
			}
			view.CreditAccountPublicID = publicID(account.PublicID)
		}
		ruleViews = append(ruleViews, view)
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"events": financePostingEventSpecs,
		"rules":  ruleViews,
	})
}

func (h *ProjectsHandler) UpsertFinancePostingRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	eventType := strings.TrimSpace(r.PathValue("event_type"))
	spec, ok := financePostingEventSpecFor(eventType)
	if !ok {
		httpx.WriteBadRequest(w, "unsupported posting event type")
		return
	}
	var req financePostingRuleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	debitID, problem, err := h.resolvePostingAccount(ctx, scope.CompanyID, req.DebitAccountPublicID, spec.DynamicDebit)
	if err != nil {
		slog.ErrorContext(ctx, "finance posting rule: debit account lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if problem != "" {
		httpx.WriteBadRequest(w, "debit account: "+problem)
		return
	}
	creditID, problem, err := h.resolvePostingAccount(ctx, scope.CompanyID, req.CreditAccountPublicID, spec.DynamicCredit)
	if err != nil {
		slog.ErrorContext(ctx, "finance posting rule: credit account lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if problem != "" {
		httpx.WriteBadRequest(w, "credit account: "+problem)
		return
	}
	if debitID.Valid && creditID.Valid && debitID.Int64 == creditID.Int64 {
		httpx.WriteBadRequest(w, "debit and credit accounts must differ")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpsertPostingRule(ctx, db.UpsertPostingRuleParams{
			CompanyID: scope.CompanyID, EventType: eventType,
			DebitAccountID: debitID, CreditAccountID: creditID,
			AmountSource: "amount", IsActive: true,
		}); err != nil {
			return err
		}
		return q.RetryFailedPostingEventsForRule(ctx, db.RetryFailedPostingEventsForRuleParams{
			CompanyID: scope.CompanyID, EventType: eventType,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "finance posting rule: save failed", "event_type", eventType, "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, "finance.posting_rule.update", "posting_rule", eventType, map[string]any{
		"debit_account_public_id":  req.DebitAccountPublicID,
		"credit_account_public_id": req.CreditAccountPublicID,
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"event_type": eventType, "status": "active"})
}

// ListPostingEvents GET /v1/finance/posting-events?status=&limit=&offset=
// The posting-health view (doc 6.2): every outbox event with its status, so a
// failed or stuck posting is visible instead of silently missing from the
// ledger.
func (h *ProjectsHandler) ListPostingEvents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	status := strings.TrimSpace(first(r.URL.Query(), "status"))
	switch status {
	case "", "pending", "journal_created", "posted", "failed", "skipped":
	default:
		httpx.WriteBadRequest(w, "status must be pending, journal_created, posted, failed or skipped")
		return
	}
	limit := int32(50)
	if raw := strings.TrimSpace(first(r.URL.Query(), "limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = int32(min(n, 200))
		}
	}
	offset := int32(0)
	if raw := strings.TrimSpace(first(r.URL.Query(), "offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = int32(n)
		}
	}
	rows, err := h.q.ListPostingEvents(ctx, db.ListPostingEventsParams{
		CompanyID: scope.CompanyID, Status: status, Limit: limit, Offset: offset,
	})
	if err != nil {
		slog.ErrorContext(ctx, "posting events: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountPostingEvents(ctx, db.CountPostingEventsParams{
		CompanyID: scope.CompanyID, Status: status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "posting events: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type view struct {
		ID                 uint64 `json:"id"`
		EventType          string `json:"event_type"`
		EventLabel         string `json:"event_label"`
		SourceType         string `json:"source_type"`
		SourceID           uint64 `json:"source_id"`
		Status             string `json:"status"`
		Error              any    `json:"error"`
		Attempts           int32  `json:"attempts"`
		CreatedAt          string `json:"created_at"`
		JournalPublicID    any    `json:"journal_public_id"`
		JournalEntryNumber any    `json:"journal_entry_number"`
	}
	out := make([]view, 0, len(rows))
	for _, e := range rows {
		v := view{
			ID: e.ID, EventType: e.EventType, SourceType: e.SourceType, SourceID: e.SourceID,
			Status: e.Status, Attempts: e.Attempts,
			CreatedAt: e.CreatedAt.Format(time.RFC3339),
			Error:     nullStr(e.Error),
		}
		if spec, ok := financePostingEventSpecFor(e.EventType); ok {
			v.EventLabel = spec.Label
		} else {
			v.EventLabel = e.EventType
		}
		if e.JournalEntryNumber.Valid {
			v.JournalEntryNumber = e.JournalEntryNumber.String
		}
		if e.JournalPublicID.Valid {
			v.JournalPublicID = publicID([]byte(e.JournalPublicID.String))
		}
		out = append(out, v)
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"events": out,
		"pagination": map[string]any{
			"limit": limit, "offset": offset, "total": total,
		},
	})
}

func (h *ProjectsHandler) resolvePostingAccount(ctx context.Context, companyID uint64, publicID string, dynamic bool) (sql.NullInt64, string, error) {
	publicID = strings.TrimSpace(publicID)
	if publicID == "" {
		if dynamic {
			return sql.NullInt64{}, "", nil
		}
		return sql.NullInt64{}, "is required", nil
	}
	id, ok := parsePublicIDBytes(publicID)
	if !ok {
		return sql.NullInt64{}, "is invalid", nil
	}
	account, err := h.q.GetAccountByPublicID(ctx, db.GetAccountByPublicIDParams{
		CompanyID: companyID, PublicID: id,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sql.NullInt64{}, "does not exist", nil
		}
		return sql.NullInt64{}, "", err
	}
	if !account.IsActive {
		return sql.NullInt64{}, "must be active", nil
	}
	return sql.NullInt64{Int64: int64(account.ID), Valid: true}, "", nil
}

func financePostingEventSpecFor(eventType string) (financePostingEventSpec, bool) {
	for _, spec := range financePostingEventSpecs {
		if spec.EventType == eventType {
			return spec, true
		}
	}
	return financePostingEventSpec{}, false
}

func (h *ProjectsHandler) RunFinancePostingWorker(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		for i := 0; i < 50; i++ {
			processed, err := h.processFinancePostingEvent(ctx)
			if err != nil {
				slog.ErrorContext(ctx, "finance posting worker: event processing failed", "error", err)
				break
			}
			if !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *ProjectsHandler) processFinancePostingEvent(ctx context.Context) (bool, error) {
	processed := false
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		events, err := q.ListRunnablePostingEvents(ctx, 1)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			return nil
		}
		event := events[0]
		processed = true
		rules, err := q.ListPostingRules(ctx, db.ListPostingRulesParams{
			CompanyID: event.CompanyID, EventType: event.EventType,
		})
		if err != nil {
			return err
		}
		if len(rules) == 0 {
			return nil
		}
		spec, ok := financePostingEventSpecFor(event.EventType)
		if !ok {
			return h.failPostingEvent(ctx, q, event, errors.New("unsupported posting event type"))
		}
		rule := rules[0]
		if rule.AmountSource != "amount" {
			return h.failPostingEvent(ctx, q, event, errors.New("posting rule amount source is unsupported"))
		}
		var payload financePostingPayload
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			return h.failPostingEvent(ctx, q, event, fmt.Errorf("invalid posting payload: %w", err))
		}
		amount, err := decimal.NewFromString(strings.TrimSpace(payload.Amount))
		if err != nil || !amount.IsPositive() {
			return h.failPostingEvent(ctx, q, event, errors.New("posting amount must be positive"))
		}
		entryDate, err := time.Parse("2006-01-02", payload.EntryDate)
		if err != nil {
			return h.failPostingEvent(ctx, q, event, errors.New("posting entry date must be YYYY-MM-DD"))
		}
		if payload.CreatedByUserID == 0 {
			return h.failPostingEvent(ctx, q, event, errors.New("posting creator is required"))
		}
		debitID, creditID := rule.DebitAccountID, rule.CreditAccountID
		if spec.DynamicDebit && payload.DebitAccountID != 0 {
			debitID = sql.NullInt64{Int64: int64(payload.DebitAccountID), Valid: true}
		}
		if spec.DynamicCredit && payload.CreditAccountID != 0 {
			creditID = sql.NullInt64{Int64: int64(payload.CreditAccountID), Valid: true}
		}
		if !debitID.Valid || !creditID.Valid || debitID.Int64 == creditID.Int64 {
			return h.failPostingEvent(ctx, q, event, errors.New("posting rule does not resolve to two different accounts"))
		}
		for _, accountID := range []uint64{uint64(debitID.Int64), uint64(creditID.Int64)} {
			account, err := q.GetAccountByID(ctx, db.GetAccountByIDParams{
				CompanyID: event.CompanyID, ID: accountID,
			})
			if errors.Is(err, sql.ErrNoRows) || err == nil && !account.IsActive {
				return h.failPostingEvent(ctx, q, event, errors.New("posting rule references an unavailable account"))
			}
			if err != nil {
				return err
			}
			if account.RequiresProject && payload.ProjectID == 0 {
				return h.failPostingEvent(ctx, q, event, errors.New("posting account requires a project"))
			}
		}
		period, err := q.GetPeriodForDate(ctx, db.GetPeriodForDateParams{
			CompanyID: event.CompanyID, EntryDate: entryDate,
		})
		if errors.Is(err, sql.ErrNoRows) || err == nil && period.Status == "closed" {
			return h.failPostingEvent(ctx, q, event, errors.New("no open accounting period covers the posting date"))
		}
		if err != nil {
			return err
		}
		amountText := moneyStr(amount)
		entryNumber, err := h.nextSeriesNumber(ctx, q, event.CompanyID, "JE", "")
		if err != nil {
			return err
		}
		publicID, _ := db.NewPublicID()
		description := strings.TrimSpace(payload.Description)
		if description == "" {
			description = "Automatic posting: " + event.EventType
		}
		result, err := q.CreateJournalEntry(ctx, db.CreateJournalEntryParams{
			PublicID: publicID, CompanyID: event.CompanyID, JournalType: "general",
			EntryNumber: entryNumber, EntryDate: entryDate, PeriodID: period.ID,
			Description: description, SourceType: sql.NullString{String: "posting_event", Valid: true},
			SourceID: sql.NullInt64{Int64: int64(event.ID), Valid: true},
			Currency: "MWK", ExchangeRate: "1", Status: "draft",
			TotalDebit: amountText, TotalCredit: amountText,
			CreatedByUserID: payload.CreatedByUserID,
		})
		if err != nil {
			return err
		}
		entryID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		projectID := sql.NullInt64{}
		if payload.ProjectID != 0 {
			projectID = sql.NullInt64{Int64: int64(payload.ProjectID), Valid: true}
		}
		debitLine := db.AddJournalLineParams{
			CompanyID: event.CompanyID, EntryID: uint64(entryID), LineNo: 1,
			AccountID: uint64(debitID.Int64), Debit: amountText, Credit: "0",
			ProjectID: projectID, Description: sql.NullString{String: description, Valid: true},
		}
		creditLine := db.AddJournalLineParams{
			CompanyID: event.CompanyID, EntryID: uint64(entryID), LineNo: 2,
			AccountID: uint64(creditID.Int64), Debit: "0", Credit: amountText,
			ProjectID: projectID, Description: sql.NullString{String: description, Valid: true},
		}
		if _, err := q.AddJournalLine(ctx, debitLine); err != nil {
			return err
		}
		if _, err := q.AddJournalLine(ctx, creditLine); err != nil {
			return err
		}
		return q.SetPostingEventStatus(ctx, db.SetPostingEventStatusParams{
			Status: "journal_created", JournalEntryID: sql.NullInt64{Int64: entryID, Valid: true},
			Error: sql.NullString{}, Column4: "journal_created", ID: event.ID,
		})
	})
	return processed, err
}

func (h *ProjectsHandler) failPostingEvent(ctx context.Context, q *db.Queries, event db.PostingEvent, cause error) error {
	slog.ErrorContext(ctx, "finance posting worker: event rejected",
		"event_id", event.ID, "event_type", event.EventType, "error", cause)
	return q.SetPostingEventStatus(ctx, db.SetPostingEventStatusParams{
		Status: "failed", JournalEntryID: sql.NullInt64{}, Error: sql.NullString{String: cause.Error(), Valid: true},
		Column4: "failed", ID: event.ID,
	})
}
