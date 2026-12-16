package invoice

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/jung-kurt/gofpdf"
	"github.com/konzani/buildflow/internal/brand"
)

type Data struct {
	InvoiceNumber string
	IssuedAt      time.Time
	CompanyName   string
	CompanyEmail  string
	PlanName      string
	TermMonths    int
	GrossMwk      string
	DiscountMwk   string
	CreditMwk     string
	AmountMwk     string
	Currency      string
	Method        string
	Reference     string
	PeriodStart   string
	PeriodEnd     string
}

func Render(data Data) ([]byte, error) {
	pdf := gofpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(18, 18, 18)
	pdf.SetAutoPageBreak(true, 18)
	pdf.AddPage()

	pdf.SetTextColor(30, 41, 59)
	if len(brand.LogoPNG) == 0 {
		return nil, fmt.Errorf("invoice brand logo is empty")
	}
	if pdf.RegisterImageOptionsReader("w360_logo",
		gofpdf.ImageOptions{ImageType: "png"}, bytes.NewReader(brand.LogoPNG)) == nil {
		if err := pdf.Error(); err != nil {
			return nil, fmt.Errorf("register invoice brand logo: %w", err)
		}
		return nil, fmt.Errorf("register invoice brand logo: image could not be decoded")
	}
	pdf.Image("w360_logo", 18, 19, 45, 14.2, false, "", 0, "")
	pdf.SetXY(120, 20)
	pdf.SetFont("Helvetica", "B", 16)
	pdf.CellFormat(72, 12, "INVOICE", "", 1, "R", false, 0, "")

	pdf.SetDrawColor(214, 168, 61)
	pdf.SetLineWidth(1)
	pdf.Line(18, 34, 192, 34)
	pdf.Ln(8)

	pdf.SetFont("Helvetica", "B", 11)
	pdf.CellFormat(100, 7, "BILL TO", "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 10)
	pdf.CellFormat(74, 7, "Invoice number: "+display(data.InvoiceNumber), "", 1, "R", false, 0, "")
	pdf.SetFont("Helvetica", "B", 11)
	pdf.CellFormat(100, 7, data.CompanyName, "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 10)
	pdf.CellFormat(74, 7, "Issued: "+formatDate(data.IssuedAt), "", 1, "R", false, 0, "")
	if data.CompanyEmail != "" {
		pdf.SetFont("Helvetica", "", 9)
		pdf.CellFormat(100, 6, data.CompanyEmail, "", 1, "L", false, 0, "")
	}

	pdf.Ln(10)
	pdf.SetFillColor(243, 244, 246)
	pdf.SetFont("Helvetica", "B", 9)
	pdf.CellFormat(110, 8, "DESCRIPTION", "B", 0, "L", true, 0, "")
	pdf.CellFormat(64, 8, "AMOUNT", "B", 1, "R", true, 0, "")

	pdf.SetFont("Helvetica", "", 10)
	term := "month"
	if data.TermMonths != 1 {
		term = "months"
	}
	pdf.CellFormat(110, 9, fmt.Sprintf("%s subscription - %d %s", data.PlanName, data.TermMonths, term), "B", 0, "L", false, 0, "")
	pdf.CellFormat(64, 9, money(data.Currency, data.GrossMwk), "B", 1, "R", false, 0, "")

	pdf.Ln(6)
	writeRow(pdf, "Subtotal", money(data.Currency, data.GrossMwk))
	if data.DiscountMwk != "" && data.DiscountMwk != "0" && data.DiscountMwk != "0.00" {
		writeRow(pdf, "Discount", "-"+money(data.Currency, data.DiscountMwk))
	}
	if data.CreditMwk != "" && data.CreditMwk != "0" && data.CreditMwk != "0.00" {
		writeRow(pdf, "Account credit", "-"+money(data.Currency, data.CreditMwk))
	}

	pdf.SetDrawColor(30, 41, 59)
	pdf.Line(112, pdf.GetY()+2, 192, pdf.GetY()+2)
	pdf.Ln(5)
	pdf.SetFont("Helvetica", "B", 12)
	pdf.CellFormat(96, 9, "TOTAL PAID", "", 0, "L", false, 0, "")
	pdf.CellFormat(78, 9, money(data.Currency, data.AmountMwk), "", 1, "R", false, 0, "")

	pdf.Ln(10)
	pdf.SetFont("Helvetica", "B", 10)
	pdf.CellFormat(174, 7, "PAYMENT DETAILS", "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9)
	writeRow(pdf, "Payment method", display(data.Method))
	writeRow(pdf, "Reference", display(data.Reference))
	if data.PeriodStart != "" || data.PeriodEnd != "" {
		writeRow(pdf, "Subscription period", strings.TrimSpace(data.PeriodStart+" - "+data.PeriodEnd))
	}

	pdf.Ln(12)
	pdf.SetFont("Helvetica", "I", 8)
	pdf.SetTextColor(107, 114, 128)
	pdf.MultiCell(174, 5, "Thank you for choosing Weaver360. This invoice was generated electronically.", "", "L", false)

	var output bytes.Buffer
	if err := pdf.Output(&output); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func writeRow(pdf *gofpdf.Fpdf, label, value string) {
	pdf.SetFont("Helvetica", "", 9)
	pdf.CellFormat(96, 7, label, "", 0, "L", false, 0, "")
	pdf.CellFormat(78, 7, value, "", 1, "R", false, 0, "")
}

func money(currency, amount string) string {
	if amount == "" {
		return display(currency)
	}
	return strings.TrimSpace(display(currency) + " " + amount)
}

func display(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

func formatDate(value time.Time) string {
	if value.IsZero() {
		return "—"
	}
	return value.Format("02 Jan 2006")
}
