package invoice

import (
	"bytes"
	"testing"
	"time"
)

func TestRenderCreatesPDF(t *testing.T) {
	output, err := Render(Data{
		InvoiceNumber: "INV-2026-001",
		IssuedAt:      time.Date(2026, time.December, 4, 0, 0, 0, 0, time.UTC),
		CompanyName:   "Example Construction",
		CompanyEmail:  "accounts@example.com",
		PlanName:      "Professional",
		TermMonths:    6,
		GrossMwk:      "150000.00",
		DiscountMwk:   "7500.00",
		CreditMwk:     "0.00",
		AmountMwk:     "142500.00",
		Currency:      "MWK",
		Method:        "bank_deposit",
		Reference:     "DEP-123",
		PeriodStart:   "04 Dec 2026",
		PeriodEnd:     "03 Jun 2027",
	})
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	if !bytes.HasPrefix(output, []byte("%PDF-")) {
		t.Fatalf("Render() output does not start with a PDF header: %q", output[:min(len(output), 8)])
	}
	if !bytes.Contains(output, []byte("/Subtype /Image")) {
		t.Fatal("Render() output does not contain the embedded brand logo")
	}
}
