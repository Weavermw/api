package handlers

import (
	"testing"

	"github.com/konzani/buildflow/internal/db"
	"github.com/shopspring/decimal"
)

func TestPayrollOtherDeductionsReconcilesRunTotals(t *testing.T) {
	run := db.GetPayrollRunByPublicIDRow{
		TotalGross: "1000.00", TotalNet: "800.00", TotalDeductions: "200.00",
		TotalPaye: "100.00", TotalPension: "50.00",
	}

	got, err := payrollOtherDeductions(run)
	if err != nil {
		t.Fatalf("payrollOtherDeductions() error = %v", err)
	}
	if !got.Equal(decimal.NewFromInt(50)) {
		t.Fatalf("payrollOtherDeductions() = %s, want 50.00", got)
	}
}

func TestPayrollOtherDeductionsRejectsUnbalancedRun(t *testing.T) {
	run := db.GetPayrollRunByPublicIDRow{
		TotalGross: "1000.00", TotalNet: "801.00", TotalDeductions: "200.00",
		TotalPaye: "100.00", TotalPension: "50.00",
	}

	if _, err := payrollOtherDeductions(run); err == nil {
		t.Fatal("payrollOtherDeductions() accepted totals that do not balance")
	}
}

func TestPayrollOtherDeductionsRejectsNegativeRemainder(t *testing.T) {
	run := db.GetPayrollRunByPublicIDRow{
		TotalGross: "1000.00", TotalNet: "800.00", TotalDeductions: "200.00",
		TotalPaye: "150.00", TotalPension: "60.00",
	}

	if _, err := payrollOtherDeductions(run); err == nil {
		t.Fatal("payrollOtherDeductions() accepted a negative residual deduction")
	}
}

func TestPayrollEmployerCostExcludesGrossPay(t *testing.T) {
	run := db.GetPayrollRunByPublicIDRow{
		TotalGross: "1000.00", TotalEmployerCost: "1080.00",
	}

	got, err := payrollEmployerCost(run)
	if err != nil {
		t.Fatalf("payrollEmployerCost() error = %v", err)
	}
	if !got.Equal(decimal.NewFromInt(80)) {
		t.Fatalf("payrollEmployerCost() = %s, want 80.00", got)
	}
}

func TestPayrollEmployerCostRejectsTotalBelowGross(t *testing.T) {
	run := db.GetPayrollRunByPublicIDRow{
		TotalGross: "1000.00", TotalEmployerCost: "80.00",
	}

	if _, err := payrollEmployerCost(run); err == nil {
		t.Fatal("payrollEmployerCost() accepted a total below gross pay")
	}
}
