package handlers

// Finance catalogue seed (doc phase-6-7 section 5/6). A brand-new company gets
// the standard construction chart of accounts, the default posting rules that
// map every posting event to those accounts, and the fiscal year covering
// today with its monthly periods - without all three, the first approved
// supplier invoice, payroll run or stock receipt would land in the posting
// outbox with nowhere to go.
//
// The same defaults are backfilled for existing companies by migration
// 20261219120000_finance_seed_defaults - keep the account codes and rule
// mappings in step with that file.

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/konzani/buildflow/internal/db"
)

type seedFinanceAccount struct {
	code           string
	name           string
	accountType    string
	subtype        string
	parent         string // parent account code; "" for top-level
	normalBalance  string
	reportGroup    string
	controlType    string // "" = not a control account
}

// Ordered parents-first so a child's parent_id resolves in the same pass.
var seedFinanceAccounts = []seedFinanceAccount{
	// --- Assets -------------------------------------------------------------
	{code: "1000", name: "Current assets", accountType: "asset", normalBalance: "debit", reportGroup: "current_assets"},
	{code: "1010", name: "Cash on hand", accountType: "asset", subtype: "cash", parent: "1000", normalBalance: "debit", reportGroup: "cash"},
	{code: "1020", name: "Bank - operating account", accountType: "asset", subtype: "bank", parent: "1000", normalBalance: "debit", reportGroup: "cash"},
	{code: "1030", name: "Mobile money float", accountType: "asset", subtype: "mobile_money", parent: "1000", normalBalance: "debit", reportGroup: "cash"},
	{code: "1040", name: "Petty cash", accountType: "asset", subtype: "petty_cash", parent: "1000", normalBalance: "debit", reportGroup: "cash"},
	{code: "1100", name: "Accounts receivable", accountType: "asset", subtype: "receivable", parent: "1000", normalBalance: "debit", reportGroup: "receivables", controlType: "receivable"},
	{code: "1110", name: "Retention receivable", accountType: "asset", subtype: "receivable", parent: "1000", normalBalance: "debit", reportGroup: "receivables"},
	{code: "1200", name: "Inventory - stores", accountType: "asset", subtype: "inventory", parent: "1000", normalBalance: "debit", reportGroup: "inventory", controlType: "inventory"},
	{code: "1300", name: "Input VAT", accountType: "asset", subtype: "tax", parent: "1000", normalBalance: "debit", reportGroup: "tax"},
	{code: "1310", name: "Prepayments and deposits", accountType: "asset", parent: "1000", normalBalance: "debit", reportGroup: "current_assets"},
	{code: "1320", name: "WHT receivable", accountType: "asset", subtype: "tax", parent: "1000", normalBalance: "debit", reportGroup: "tax"},
	{code: "1400", name: "Non-current assets", accountType: "asset", normalBalance: "debit", reportGroup: "non_current_assets"},
	{code: "1410", name: "Motor vehicles", accountType: "asset", subtype: "fixed_asset", parent: "1400", normalBalance: "debit", reportGroup: "non_current_assets"},
	{code: "1420", name: "Plant and machinery", accountType: "asset", subtype: "fixed_asset", parent: "1400", normalBalance: "debit", reportGroup: "non_current_assets"},
	{code: "1430", name: "Office equipment", accountType: "asset", subtype: "fixed_asset", parent: "1400", normalBalance: "debit", reportGroup: "non_current_assets"},
	{code: "1500", name: "Accumulated depreciation", accountType: "asset", subtype: "fixed_asset", parent: "1400", normalBalance: "credit", reportGroup: "non_current_assets"},
	// --- Liabilities ----------------------------------------------------------
	{code: "2000", name: "Liabilities", accountType: "liability", normalBalance: "credit", reportGroup: "liabilities"},
	{code: "2100", name: "Current liabilities", accountType: "liability", parent: "2000", normalBalance: "credit", reportGroup: "current_liabilities"},
	{code: "2110", name: "Accounts payable", accountType: "liability", subtype: "payable", parent: "2100", normalBalance: "credit", reportGroup: "payables", controlType: "payable"},
	{code: "2120", name: "Accrued expenses", accountType: "liability", parent: "2100", normalBalance: "credit", reportGroup: "current_liabilities"},
	{code: "2130", name: "Output VAT", accountType: "liability", subtype: "tax", parent: "2100", normalBalance: "credit", reportGroup: "tax"},
	{code: "2140", name: "PAYE payable", accountType: "liability", subtype: "tax", parent: "2100", normalBalance: "credit", reportGroup: "tax"},
	{code: "2150", name: "Pension contributions payable", accountType: "liability", subtype: "tax", parent: "2100", normalBalance: "credit", reportGroup: "tax"},
	{code: "2160", name: "Withholding tax payable", accountType: "liability", subtype: "tax", parent: "2100", normalBalance: "credit", reportGroup: "tax"},
	{code: "2170", name: "Other payroll deductions payable", accountType: "liability", parent: "2100", normalBalance: "credit", reportGroup: "current_liabilities"},
	{code: "2180", name: "Employer payroll liabilities", accountType: "liability", parent: "2100", normalBalance: "credit", reportGroup: "current_liabilities"},
	{code: "2190", name: "Goods received not invoiced", accountType: "liability", parent: "2100", normalBalance: "credit", reportGroup: "current_liabilities"},
	{code: "2200", name: "Loans payable", accountType: "liability", parent: "2100", normalBalance: "credit", reportGroup: "current_liabilities"},
	{code: "2210", name: "Retention payable", accountType: "liability", parent: "2100", normalBalance: "credit", reportGroup: "current_liabilities"},
	{code: "2220", name: "Accrued payroll", accountType: "liability", parent: "2100", normalBalance: "credit", reportGroup: "current_liabilities"},
	// --- Equity ----------------------------------------------------------------
	{code: "3000", name: "Equity", accountType: "equity", normalBalance: "credit", reportGroup: "equity"},
	{code: "3100", name: "Share capital", accountType: "equity", parent: "3000", normalBalance: "credit", reportGroup: "equity"},
	{code: "3200", name: "Retained earnings", accountType: "equity", parent: "3000", normalBalance: "credit", reportGroup: "equity"},
	// --- Revenue ----------------------------------------------------------------
	{code: "4000", name: "Revenue", accountType: "income", normalBalance: "credit", reportGroup: "revenue"},
	{code: "4100", name: "Contract revenue", accountType: "income", subtype: "contract", parent: "4000", normalBalance: "credit", reportGroup: "revenue"},
	{code: "4200", name: "Other income", accountType: "income", parent: "4000", normalBalance: "credit", reportGroup: "revenue"},
	// --- Cost of sales -----------------------------------------------------------
	{code: "5000", name: "Cost of sales", accountType: "cost_of_sales", normalBalance: "debit", reportGroup: "cost_of_sales"},
	{code: "5100", name: "Cost of materials used", accountType: "cost_of_sales", parent: "5000", normalBalance: "debit", reportGroup: "cost_of_sales"},
	{code: "5110", name: "Cost of purchases and services", accountType: "cost_of_sales", parent: "5000", normalBalance: "debit", reportGroup: "cost_of_sales"},
	{code: "5120", name: "Subcontract costs", accountType: "cost_of_sales", parent: "5000", normalBalance: "debit", reportGroup: "cost_of_sales"},
	{code: "5130", name: "Direct labour", accountType: "cost_of_sales", parent: "5000", normalBalance: "debit", reportGroup: "cost_of_sales"},
	{code: "5140", name: "Plant and equipment costs", accountType: "cost_of_sales", parent: "5000", normalBalance: "debit", reportGroup: "cost_of_sales"},
	// --- Operating expenses -------------------------------------------------------
	{code: "6000", name: "Operating expenses", accountType: "expense", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6100", name: "Staff costs", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6110", name: "Employer payroll costs", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6200", name: "Fuel and vehicle expenses", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6300", name: "Repairs and maintenance", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6400", name: "Office and administration", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6500", name: "Bank charges", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6600", name: "Professional fees", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6700", name: "Insurance", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6800", name: "Depreciation", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
	{code: "6900", name: "Losses and write-offs", accountType: "expense", parent: "6000", normalBalance: "debit", reportGroup: "operating_expenses"},
}

type seedPostingRule struct {
	eventType   string
	debitCode   string // "" = resolved from the posting payload (dynamic)
	creditCode  string // "" = resolved from the posting payload (dynamic)
}

// The defaults follow the event-to-journal map in the phase-6-7 doc. Dynamic
// sides (the bank/mobile-money GL account) come from the business document -
// a bank account must be mapped to a GL account in Finance -> Bank Accounts.
var seedPostingRules = []seedPostingRule{
	// Procurement and payables
	{eventType: "supplier_invoice_subtotal", debitCode: "2190", creditCode: "2110"},          // PO/GRN-matched: GRNI -> payables
	{eventType: "supplier_invoice_service_subtotal", debitCode: "5110", creditCode: "2110"}, // service invoice: cost -> payables
	{eventType: "supplier_invoice_vat_claimable", debitCode: "1300", creditCode: "2110"},
	{eventType: "supplier_invoice_vat_expense", debitCode: "5110", creditCode: "2110"},
	{eventType: "supplier_invoice_wht", debitCode: "2110", creditCode: "2160"},
	{eventType: "supplier_payment_net", debitCode: "2110", creditCode: ""},       // credit: paying account GL
	{eventType: "supplier_payment_wht", debitCode: "2110", creditCode: "2160"},
	{eventType: "supplier_payment_bank_charge", debitCode: "6500", creditCode: ""}, // credit: paying account GL
	// Inventory
	{eventType: "inventory_receipt", debitCode: "1200", creditCode: "2190"},
	{eventType: "inventory_issue", debitCode: "5100", creditCode: "1200"},
	{eventType: "inventory_return", debitCode: "1200", creditCode: "5100"},
	// Receivables
	{eventType: "client_invoice_revenue", debitCode: "1100", creditCode: "4100"},
	{eventType: "client_invoice_output_vat", debitCode: "1100", creditCode: "2130"},
	{eventType: "client_receipt_apply", debitCode: "", creditCode: "1100"}, // debit: receiving account GL
	{eventType: "client_receipt_wht", debitCode: "1320", creditCode: "1100"},
	// Payroll
	{eventType: "payroll_earnings", debitCode: "6100", creditCode: "2220"},
	{eventType: "payroll_paye", debitCode: "2220", creditCode: "2140"},
	{eventType: "payroll_employee_pension", debitCode: "2220", creditCode: "2150"},
	{eventType: "payroll_other_deductions", debitCode: "2220", creditCode: "2170"},
	{eventType: "payroll_employer_cost", debitCode: "6110", creditCode: "2180"},
	{eventType: "payroll_payment", debitCode: "2220", creditCode: ""}, // credit: paying account GL
	// Fleet - the expense is recognised on approval; settlement is a manual
	// journal or a later payables flow, so the credit parks in accrued expenses.
	{eventType: "fleet_fuel_expense", debitCode: "6200", creditCode: "2120"},
	{eventType: "fleet_maintenance_expense", debitCode: "6300", creditCode: "2120"},
}

// fiscalYearBounds returns the [start, end) of the fiscal year containing
// today, given the company's fiscal-year start month (Malawi defaults to July).
func fiscalYearBounds(startMonth int8, today time.Time) (time.Time, time.Time) {
	month := int(startMonth)
	if month < 1 || month > 12 {
		month = 7
	}
	year := today.Year()
	if int(today.Month()) < month {
		year--
	}
	start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(1, 0, 0)
}

// seedFinanceCatalogue writes the chart of accounts, default posting rules and
// the current fiscal year (with monthly periods) for a new company. It runs
// inside the registration transaction so a committed company is never missing
// the ledger it needs on day one.
func seedFinanceCatalogue(ctx context.Context, q *db.Queries, companyID uint64) error {
	accountIDs := make(map[string]uint64, len(seedFinanceAccounts))
	for _, a := range seedFinanceAccounts {
		publicID, _ := db.NewPublicID()
		var parentID sql.NullInt64
		if a.parent != "" {
			pid, ok := accountIDs[a.parent]
			if !ok {
				return errors.New("finance seed: parent account " + a.parent + " missing for " + a.code)
			}
			parentID = sql.NullInt64{Int64: int64(pid), Valid: true}
		}
		result, err := q.CreateAccount(ctx, db.CreateAccountParams{
			PublicID: publicID, CompanyID: companyID, Code: a.code, Name: a.name,
			AccountType: a.accountType, AccountSubtype: ns(a.subtype), ParentID: parentID,
			NormalBalance: a.normalBalance, ReportGroup: ns(a.reportGroup),
			IsControlAccount: a.controlType != "", ControlType: ns(a.controlType),
			AllowManualPosting: a.parent != "" && a.controlType == "", RequiresProject: false,
			IsActive: true, Currency: sql.NullString{String: "MWK", Valid: true},
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		accountIDs[a.code] = uint64(id)
	}

	for _, rule := range seedPostingRules {
		var debitID, creditID sql.NullInt64
		if rule.debitCode != "" {
			id, ok := accountIDs[rule.debitCode]
			if !ok {
				return errors.New("finance seed: debit account " + rule.debitCode + " missing for " + rule.eventType)
			}
			debitID = sql.NullInt64{Int64: int64(id), Valid: true}
		}
		if rule.creditCode != "" {
			id, ok := accountIDs[rule.creditCode]
			if !ok {
				return errors.New("finance seed: credit account " + rule.creditCode + " missing for " + rule.eventType)
			}
			creditID = sql.NullInt64{Int64: int64(id), Valid: true}
		}
		if err := q.UpsertPostingRule(ctx, db.UpsertPostingRuleParams{
			CompanyID: companyID, EventType: rule.eventType,
			DebitAccountID: debitID, CreditAccountID: creditID,
			AmountSource: "amount", IsActive: true,
		}); err != nil {
			return err
		}
	}

	// The fiscal year covering today, with monthly periods - the posting
	// worker refuses events whose date lands outside an open period.
	startMonth := int8(7)
	if settings, err := q.GetCompanySetting(ctx, companyID); err == nil {
		startMonth = settings.FiscalYearStartMonth
	}
	start, end := fiscalYearBounds(startMonth, time.Now().UTC())
	fyName := "FY " + start.Format("2006") + "/" + end.AddDate(0, 0, -1).Format("06")
	fyResult, err := q.CreateFiscalYear(ctx, db.CreateFiscalYearParams{
		CompanyID: companyID, Name: fyName,
		StartDate: start, EndDate: end.AddDate(0, 0, -1), Status: "open",
	})
	if err != nil {
		return err
	}
	fyID, err := fyResult.LastInsertId()
	if err != nil {
		return err
	}
	for periodStart, periodNo := start, int32(1); periodStart.Before(end); periodNo++ {
		periodEnd := time.Date(periodStart.Year(), periodStart.Month()+1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
		if periodEnd.After(end.AddDate(0, 0, -1)) {
			periodEnd = end.AddDate(0, 0, -1)
		}
		if _, err := q.CreateAccountingPeriod(ctx, db.CreateAccountingPeriodParams{
			CompanyID: companyID, FiscalYearID: uint64(fyID), PeriodNo: periodNo,
			StartDate: periodStart, EndDate: periodEnd, Status: "open",
		}); err != nil {
			return err
		}
		periodStart = periodEnd.AddDate(0, 0, 1)
	}
	return nil
}
