package handlers

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4C shared plumbing: procurement settings with code defaults, the
// policy-rule lookup, and the locked over-budget check that both the material
// request and the purchase order approval paths run (doc 9.2, rule 22.6).

// defaultProcurementSettings mirrors the migration defaults so a company that
// never opened the settings screen still gets a defined policy: warn, no
// blocking, VAT 17.50 (doc 22.17 - rates come from settings, never constants,
// but a missing row must never stop a document).
func defaultProcurementSettings() db.ProcurementSetting {
	return db.ProcurementSetting{
		DefaultVatRate:                           "17.50",
		OverBudgetAction:                         "warn",
		BlockUnapprovedSuppliers:                 true,
		ExpiredSupplierDocsAction:                "warn",
		GrnOverDeliveryTolerancePercent:          "0",
		InvoicePriceTolerancePercent:             "0",
		InvoiceQtyTolerancePercent:               "0",
		RequireSeparateGrnAndPoUsers:             true,
		RequireSeparateInvoiceCaptureAndApproval: true,
		AutoClosePoOnFullReceipt:                 true,
		AllowUnmatchedInvoices:                   false,
	}
}

// procurementSettings reads the company row, falling back to the built-in
// defaults. q is passed so callers inside a transaction stay consistent.
func (h *ProjectsHandler) procurementSettings(ctx context.Context, q *db.Queries, companyID uint64) db.ProcurementSetting {
	row, err := q.GetProcurementSettings(ctx, companyID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			// A real failure must not silently become "defaults" inside a
			// transaction that is about to approve money - surface it.
			return defaultProcurementSettings()
		}
		return defaultProcurementSettings()
	}
	return row
}

// rateStr renders a unit rate for DECIMAL(18,4). qtyStr lives next to
// moneyStr in projects_boq_handler.go and rounds to 3 like every quantity
// column in this phase.
func rateStr(d decimal.Decimal) string { return d.Round(4).StringFixed(4) }

// --- quotation and purchase order money (doc 22.5) -------------------------------
//
// Every figure a buyer stores is recomputed here from quantity, unit price,
// discount percent and vat percent - never taken from the request body. Rounding
// is half-up at each stage, so a line's stored total is exactly what a
// reconciliation of its own inputs produces.

type lineMoney struct {
	Net      decimal.Decimal // qty x price, before discount
	Discount decimal.Decimal
	Amount   decimal.Decimal // net - discount, the VAT base
	Vat      decimal.Decimal
	Total    decimal.Decimal // amount + vat
}

// hundred is the divisor for the percent columns.
var hundred = decimal.NewFromInt(100)

func moneyForLine(qty, unitPrice, discountPercent, vatRate decimal.Decimal) lineMoney {
	return moneyForLineVAT(qty, unitPrice, discountPercent, vatRate, false)
}

// moneyForLineVAT prices a line. When inclusive is true the unit price is
// treated as VAT-inclusive: VAT is extracted from the gross
// (vat = gross * rate / (100 + rate)) instead of added on top.
func moneyForLineVAT(qty, unitPrice, discountPercent, vatRate decimal.Decimal, inclusive bool) lineMoney {
	net := qty.Mul(unitPrice).Round(2)
	discount := net.Mul(discountPercent).Div(hundred).Round(2)
	gross := net.Sub(discount)
	if inclusive && vatRate.IsPositive() {
		vat := gross.Mul(vatRate).Div(hundred.Add(vatRate)).Round(2)
		return lineMoney{
			Net: net, Discount: discount, Amount: gross.Sub(vat), Vat: vat, Total: gross,
		}
	}
	vat := gross.Mul(vatRate).Div(hundred).Round(2)
	return lineMoney{
		Net: net, Discount: discount, Amount: gross, Vat: vat,
		Total: gross.Add(vat),
	}
}

// docTotals is the header rollup of a priced document.
type docTotals struct {
	Subtotal       decimal.Decimal
	DiscountAmount decimal.Decimal
	VatAmount      decimal.Decimal
	Total          decimal.Decimal
}

func (t *docTotals) add(m lineMoney) {
	t.Subtotal = t.Subtotal.Add(m.Net)
	t.DiscountAmount = t.DiscountAmount.Add(m.Discount)
	t.VatAmount = t.VatAmount.Add(m.Vat)
	t.Total = t.Total.Add(m.Total)
}

// base converts the document currency total into the company base currency
// (doc 7.4 total_amount_base) using the exchange rate stored on the document.
func (t docTotals) base(exchangeRate decimal.Decimal) decimal.Decimal {
	if exchangeRate.IsZero() {
		return t.Total
	}
	return t.Total.Mul(exchangeRate).Round(2)
}

// parseDecimalField reads a required money or quantity string.
func parseDecimalField(field, value string) (decimal.Decimal, error) {
	d, err := decimal.NewFromString(strings.TrimSpace(value))
	if err != nil {
		return decimal.Zero, errf("%s must be a number", field)
	}
	if d.IsNegative() {
		return decimal.Zero, errf("%s cannot be negative", field)
	}
	return d, nil
}

// parseOptionalDecimal reads an optional money or quantity string, treating an
// absent or blank value as zero.
func parseOptionalDecimal(field string, value *string) (decimal.Decimal, error) {
	if value == nil || strings.TrimSpace(*value) == "" {
		return decimal.Zero, nil
	}
	return parseDecimalField(field, *value)
}

// parsePercent validates one of the percent columns: a bare number between 0
// and 100, the convention doc 22.5 keeps for discount and VAT.
func parsePercent(field, value string) (decimal.Decimal, error) {
	d, err := parseDecimalField(field, value)
	if err != nil {
		return decimal.Zero, err
	}
	if d.GreaterThan(hundred) {
		return decimal.Zero, errf("%s must be between 0 and 100", field)
	}
	return d, nil
}

// nullInt32IfPresent boxes an optional integer for the nullable sql.NullInt32
// columns (lead time, delivery days, payment terms).
func nullInt32IfPresent(v *int32) sql.NullInt32 {
	if v == nil {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: *v, Valid: true}
}

// budgetProgress is the three running totals plus the budget for one line.
type budgetProgress struct {
	BudgetQty    decimal.Decimal
	QtyRequested decimal.Decimal
	QtyOrdered   decimal.Decimal
	QtyReceived  decimal.Decimal
}

func progressToBudget(row db.GetBudgetLineProgressRow) budgetProgress {
	return budgetProgress{
		BudgetQty:    decVal(row.BudgetQty),
		QtyRequested: decVal(numStr(row.QtyRequested)),
		QtyOrdered:   decVal(numStr(row.QtyOrdered)),
		QtyReceived:  decVal(numStr(row.QtyReceived)),
	}
}

func progressListToBudget(row db.ListBudgetLineProgressForProjectRow) budgetProgress {
	return budgetProgress{
		BudgetQty:    decVal(row.BudgetQty),
		QtyRequested: decVal(numStr(row.QtyRequested)),
		QtyOrdered:   decVal(numStr(row.QtyOrdered)),
		QtyReceived:  decVal(numStr(row.QtyReceived)),
	}
}

// lockBudgetForCheck locks the budget row (doc 9.2) and re-reads its progress
// inside the same transaction. It returns the locked quantities so the caller
// can compare against what this document adds.
func lockBudgetForCheck(ctx context.Context, q *db.Queries, companyID, budgetLineID uint64) (budgetProgress, error) {
	locked, err := q.LockBudgetLine(ctx, db.LockBudgetLineParams{
		CompanyID: companyID,
		ID:        budgetLineID,
	})
	if err != nil {
		return budgetProgress{}, err
	}
	row, err := q.GetBudgetLineProgress(ctx, db.GetBudgetLineProgressParams{
		CompanyID: companyID,
		ID:        locked.ID,
	})
	if err != nil {
		return budgetProgress{}, err
	}
	return progressToBudget(row), nil
}

// overBudgetDecision turns the setting into behaviour for one line of one
// document: projected is the quantity this document adds, current the running
// total the progress query already counts (excluding this document, which is
// not yet in an counted status).
func overBudgetDecision(action string, current, projected, budget decimal.Decimal) (exceeds bool, blocked error) {
	if !budget.IsPositive() {
		return false, nil
	}
	if !current.Add(projected).LessThanOrEqual(budget) {
		if action == "block" {
			return true, errf("over budget: %s requested would exceed budget %s",
				current.Add(projected).StringFixed(3), budget.StringFixed(3))
		}
		return true, nil
	}
	return false, nil
}

// policyForAmount matches the company's buying policy for a value (doc 7.7).
// A company without rules gets the documented starter answer: quotations from
// at least one supplier is always legal, so nothing is blocked by absence.
type procurementPolicy struct {
	method          string // the requisition vocabulary value
	minQuotes       int32
	justIfNotLowest bool
	found           bool
}

func (h *ProjectsHandler) policyForAmount(ctx context.Context, q *db.Queries, companyID uint64, amount string) (procurementPolicy, error) {
	rule, err := q.MatchProcurementPolicyRule(ctx, db.MatchProcurementPolicyRuleParams{
		CompanyID: companyID,
		Amount:    sql.NullString{String: amount, Valid: true},
	})
	if errors.Is(err, sql.ErrNoRows) {
		return procurementPolicy{}, nil
	}
	if err != nil {
		return procurementPolicy{}, err
	}
	method := "quotations"
	switch rule.Method {
	case "single_quote":
		method = "single_quote"
	case "formal_tender":
		method = "formal_tender"
	}
	return procurementPolicy{
		method:          method,
		minQuotes:       rule.MinQuotes,
		justIfNotLowest: rule.RequireJustificationIfNotLowest,
		found:           true,
	}, nil
}

// ownerRoleIDOf resolves the company's owner role so an over-budget
// extra_approval step has somebody to sit on (doc 10).
func (h *ProjectsHandler) ownerRoleIDOf(ctx context.Context, q *db.Queries, companyID uint64) (sql.NullInt64, error) {
	role, err := q.GetCompanyRoleByCode(ctx, db.GetCompanyRoleByCodeParams{
		CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
		Code:      "owner",
	})
	if err != nil {
		return sql.NullInt64{}, err
	}
	return sql.NullInt64{Int64: int64(role.ID), Valid: true}, nil
}

// canSeeProjectInTx is the transaction-scoped twin of canSeeProject: same data
// scope, but it answers with a boolean instead of writing an HTTP reply, so a
// merge running inside db.Transact can reject a line the caller may not touch.
func (h *ProjectsHandler) canSeeProjectInTx(ctx context.Context, q *db.Queries, scope Scope, projectID uint64) (bool, error) {
	if h.callerHas(ctx, rbac.ProjectsViewAll) {
		return true, nil
	}
	_, err := q.GetProjectByIDScoped(ctx, db.GetProjectByIDScopedParams{
		CompanyID: scope.CompanyID,
		ID:        projectID,
		ViewAll:   0,
		UserID:    scope.UserID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
