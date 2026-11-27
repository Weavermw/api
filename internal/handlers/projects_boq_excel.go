package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jung-kurt/gofpdf"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Phase 4B: BOQ Excel import and export (doc 14).
//
// Surveyors live in spreadsheets, so the importer is deliberately strict:
// amounts in the file are never trusted, unknown units fail the commit rather
// than silently minting new vocabulary, and every problem is reported with its
// row number. The preview pass and the commit pass run the same parser, so
// what the user confirmed is exactly what gets written.

const boqImportMaxBytes = 20 << 20

// unitAliases bridges the way people type units into the seeded codes.
var unitAliases = map[string]string{
	"SQM": "M2", "SQ M": "M2", "M2": "M2", "MTR2": "M2", "SQUARE METER": "M2",
	"CUM": "M3", "CU M": "M3", "M3": "M3", "MTR3": "M3",
	"MTS": "M", "MTR": "M", "METER": "M", "METRE": "M",
	"TONNE": "TON", "TONNES": "TON", "MT": "TON",
	"LTR": "LT", "LITRE": "LT", "LITER": "LT",
	"NOS": "EACH", "PCS": "EACH", "EA": "EACH", "UNIT": "EACH",
	"NR": "EACH",
}

func normalizeUnitToken(s string) string {
	t := strings.ToUpper(strings.TrimSpace(s))
	t = strings.NewReplacer(".", "", "-", " ", "  ", " ").Replace(t)
	return strings.TrimSpace(t)
}

// unitIndex serves both files with the same code/name/alias resolution.
type unitIndex struct {
	byCode map[string]uint64
	byName map[string]uint64
}

func buildUnitIndex(ctx context.Context, q *db.Queries, companyID uint64) (*unitIndex, error) {
	rows, err := q.ListUnits(ctx, db.ListUnitsParams{
		CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true}, ActiveOnly: 1,
	})
	if err != nil {
		return nil, err
	}
	ui := &unitIndex{byCode: make(map[string]uint64), byName: make(map[string]uint64)}
	for _, u := range rows {
		ui.byCode[normalizeUnitToken(u.Code)] = u.ID
		ui.byName[normalizeUnitToken(u.Name)] = u.ID
	}
	return ui, nil
}

func (ui *unitIndex) resolve(raw string) (uint64, bool) {
	t := normalizeUnitToken(raw)
	if t == "" {
		return 0, false
	}
	if alias, ok := unitAliases[t]; ok {
		if id, ok := ui.byCode[alias]; ok {
			return id, true
		}
	}
	if id, ok := ui.byCode[t]; ok {
		return id, true
	}
	if id, ok := ui.byName[t]; ok {
		return id, true
	}
	return 0, false
}

// --- export ---------------------------------------------------------------------

// ExportBoqRevision GET /v1/boq-revisions/{public_id}/export.xlsx
func (h *ProjectsHandler) ExportBoqRevision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, rev, ok := h.resolveBoqRevision(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	showRates := h.showBoqRates(ctx)

	sections, err := h.q.ListBoqSections(ctx, db.ListBoqSectionsParams{
		CompanyID: scope.CompanyID, RevisionID: rev.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	items, err := h.q.ListBoqItems(ctx, db.ListBoqItemsParams{
		CompanyID: scope.CompanyID, RevisionID: rev.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	sectionByID := make(map[uint64]db.BoqSection, len(sections))
	sectionTitle := make(map[uint64]string, len(sections))
	for _, s := range sections {
		sectionByID[s.ID] = s
		sectionTitle[s.ID] = s.Title
	}
	itemsBySection := make(map[uint64][]db.ListBoqItemsRow)
	var unsectioned []db.ListBoqItemsRow
	for _, it := range items {
		if it.SectionID.Valid {
			sid := uint64(it.SectionID.Int64)
			itemsBySection[sid] = append(itemsBySection[sid], it)
		} else {
			unsectioned = append(unsectioned, it)
		}
	}

	f := excelize.NewFile()
	sheet := "BOQ"
	f.SetSheetName("Sheet1", sheet)

	styleHeader, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	styleSection, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})

	headers := []string{"Item No", "Description", "Unit", "Quantity"}
	if showRates {
		headers = append(headers, "Rate", "Amount", "Cost Rate", "Remarks")
	} else {
		headers = append(headers, "Remarks")
	}

	setStr := func(row int, col int, v string) {
		_ = f.SetCellValue(sheet, cellName(col, row), v)
	}
	setNum := func(row int, col int, d decimal.Decimal, places int) {
		_ = f.SetCellFloat(sheet, cellName(col, row), d.InexactFloat64(), places, 64)
	}

	// Title block.
	setStr(1, 1, boq.Name)
	setStr(2, 1, fmt.Sprintf("Revision %d - %s", rev.RevisionNumber, rev.Status))
	if rev.Reason.Valid {
		setStr(2, 4, rev.Reason.String)
	}

	headerRow := 4
	for c, hd := range headers {
		_ = f.SetCellStyle(sheet, cellName(1, headerRow), cellName(len(headers), headerRow), styleHeader)
		setStr(headerRow, c+1, hd)
	}

	row := headerRow + 1
	writeItem := func(it db.ListBoqItemsRow) {
		setStr(row, 1, it.ItemNumber)
		setStr(row, 2, it.Description)
		setStr(row, 3, nullStrText(it.UnitCode))
		if it.Quantity.Valid {
			setNum(row, 4, decNullVal(it.Quantity), 3)
		}
		col := 5
		if showRates {
			if it.Rate.Valid {
				setNum(row, col, decNullVal(it.Rate), 4)
			}
			col++
			setNum(row, col, decVal(it.Amount), 2)
			col++
			if it.CostRate.Valid {
				setNum(row, col, decNullVal(it.CostRate), 4)
			}
			col++
			setStr(row, col, nullStrText(it.Remarks))
		} else {
			setStr(row, 5, nullStrText(it.Remarks))
		}
		row++
	}

	for _, s := range sections {
		title := s.Title
		if s.Code.Valid {
			title = s.Code.String + " - " + s.Title
		}
		setStr(row, 1, title)
		_ = f.SetCellStyle(sheet, cellName(1, row), cellName(len(headers), row), styleSection)
		row++
		for _, it := range itemsBySection[s.ID] {
			writeItem(it)
		}
	}
	for _, it := range unsectioned {
		writeItem(it)
	}

	if showRates {
		row++
		totalLines := []struct {
			label string
			value string
		}{
			{"Subtotal", rev.Subtotal},
			{fmt.Sprintf("Overheads & profit (%s%%)", decVal(rev.MarkupPercent).String()), rev.MarkupAmount},
			{fmt.Sprintf("Contingency (%s%%)", decVal(rev.ContingencyPercent).String()), rev.ContingencyAmount},
			{"Total excl. VAT", rev.TotalExclVat},
			{fmt.Sprintf("VAT (%s%%)", decVal(rev.VatPercent).String()), rev.VatAmount},
			{"Total incl. VAT", rev.TotalInclVat},
		}
		for _, line := range totalLines {
			setStr(row, 2, line.label)
			setNum(row, 6, decVal(line.value), 2)
			row++
		}
	} else {
		row++
		setStr(row, 2, "Rates withheld: this caller does not hold boq.view_rates")
	}

	// An export that reveals money is auditable (doc 17).
	h.auditOf(r, scope, ActionBoqExport, EntityBoqRevision, publicID(rev.PublicID), map[string]interface{}{
		"boq": publicID(boq.PublicID), "rates_included": showRates,
	})

	filename := fmt.Sprintf("boq-rev-%d.xlsx", rev.RevisionNumber)
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)
	if err := f.Write(w); err != nil {
		slog.ErrorContext(ctx, "export boq: write failed", "error", err)
	}
}

// ExportBoqRevisionPDF GET /v1/boq-revisions/{public_id}/export.pdf
//
// The printable form of a revision: section headings, one row per item and the
// revision totals beneath. Rate visibility is the same gate the workbook uses
// (boq.view_rates), so a caller who may not see money gets a document that has
// no money in it - the columns and the totals simply are not there.
func (h *ProjectsHandler) ExportBoqRevisionPDF(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, rev, ok := h.resolveBoqRevision(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	showRates := h.showBoqRates(ctx)

	sections, err := h.q.ListBoqSections(ctx, db.ListBoqSectionsParams{
		CompanyID: scope.CompanyID, RevisionID: rev.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "export boq pdf: sections failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	items, err := h.q.ListBoqItems(ctx, db.ListBoqItemsParams{
		CompanyID: scope.CompanyID, RevisionID: rev.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "export boq pdf: items failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	company, err := h.q.GetCompanyByID(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "export boq pdf: company failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	buf, err := renderBoqRevisionPDF(company, boq, rev, sections, items, showRates)
	if err != nil {
		slog.ErrorContext(ctx, "export boq pdf: render failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	// An export that reveals money is auditable (doc 17), exactly as the
	// workbook export records it.
	h.auditOf(r, scope, ActionBoqExportPdf, EntityBoqRevision, publicID(rev.PublicID), map[string]interface{}{
		"boq": publicID(boq.PublicID), "rates_included": showRates,
	})

	filename := fmt.Sprintf("boq-rev-%d.pdf", rev.RevisionNumber)
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	if _, err := w.Write(buf.Bytes()); err != nil {
		slog.ErrorContext(ctx, "export boq pdf: write failed", "error", err)
	}
}

func renderBoqRevisionPDF(company db.Company, boq db.Boq, rev db.BoqRevision,
	sections []db.BoqSection, items []db.ListBoqItemsRow, showRates bool) (*bytes.Buffer, error) {

	pdf := gofpdf.New("P", "mm", "A4", "")
	pdf.SetMargins(15, poPageTop, 15)
	pdf.SetAutoPageBreak(true, 18)
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	pdf.SetDrawColor(poRule[0], poRule[1], poRule[2])
	pdf.SetLineWidth(0.2)
	pdf.AliasNbPages("{pages}")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-14)
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		pdf.CellFormat(0, 5, company.Name, "", 0, "L", false, 0, "")
		pdf.CellFormat(0, 5, fmt.Sprintf("Page %d of {pages}", pdf.PageNo()), "", 1, "R", false, 0, "")
	})
	pdf.AddPage()

	// Letterhead: the company on the left, the document identity on the right.
	pdf.SetFont("Helvetica", "B", 15)
	pdf.SetXY(15, poPageTop)
	pdf.CellFormat(110, 7, company.Name, "", 0, "L", false, 0, "")
	pdf.SetFont("Helvetica", "B", 13)
	pdf.SetXY(125, poPageTop)
	pdf.SetTextColor(poAccent[0], poAccent[1], poAccent[2])
	pdf.CellFormat(70, 7, "BILL OF QUANTITIES", "", 1, "R", false, 0, "")
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetXY(15, poPageTop+8)
	pdf.CellFormat(110, 4.5, poIdentityLine(company), "", 1, "L", false, 0, "")
	pdf.SetXY(125, poPageTop+8)
	pdf.CellFormat(70, 4.5, fmt.Sprintf("Rev %d  ·  %s", rev.RevisionNumber, strings.ToUpper(rev.Status)),
		"", 1, "R", false, 0, "")

	pdf.SetY(poPageTop + 17)
	pdf.Line(15, pdf.GetY(), 195, pdf.GetY())

	// Two panels: which document this is, and the revision of it.
	panelY := pdf.GetY() + 6
	pdf.SetFillColor(poBand[0], poBand[1], poBand[2])
	pdf.Rect(15, panelY, 85, 34, "F")
	pdf.Rect(110, panelY, 85, 34, "F")

	pdf.SetXY(19, panelY+3)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.CellFormat(77, 4, "DOCUMENT", "", 1, "L", false, 0, "")
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	pdf.SetXY(19, panelY+8)
	pdf.SetFont("Helvetica", "B", 11)
	pdf.MultiCell(77, 5, clip(boq.Name, 70), "", "L", false)
	pdf.SetXY(19, panelY+22)
	pdf.SetFont("Helvetica", "", 8.5)
	pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
	pdf.CellFormat(77, 4, "Type "+strings.ToUpper(boq.BoqType), "", 1, "L", false, 0, "")
	pdf.SetXY(19, panelY+27)
	pdf.CellFormat(77, 4, "Currency "+boq.Currency, "", 1, "L", false, 0, "")

	pdf.SetXY(114, panelY+3)
	pdf.SetFont("Helvetica", "B", 8)
	pdf.CellFormat(77, 4, "REVISION", "", 1, "L", false, 0, "")
	facts := [][2]string{
		{"Revision", fmt.Sprintf("R%d", rev.RevisionNumber)},
		{"Status", strings.ToUpper(rev.Status)},
	}
	if rev.EffectiveDate.Valid {
		facts = append(facts, [2]string{"Effective", rev.EffectiveDate.Time.Format("02 Jan 2006")})
	}
	if rev.Reason.Valid {
		facts = append(facts, [2]string{"Reason", clip(rev.Reason.String, 40)})
	}
	pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
	for i, fact := range facts {
		y := panelY + 8 + float64(i)*4.6
		pdf.SetXY(114, y)
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		pdf.CellFormat(26, 4.2, fact[0], "", 0, "L", false, 0, "")
		pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.CellFormat(51, 4.2, fact[1], "", 1, "R", false, 0, "")
	}

	// Line table. Widths sum to the 180mm printable strip of A4 at 15mm margins.
	// The rate and amount columns only exist when the caller may see money.
	columns := []struct {
		label string
		width float64
		align string
	}{
		{"#", 18, "L"}, {"Description", 112, "L"}, {"Unit", 20, "L"}, {"Qty", 30, "R"},
	}
	if showRates {
		columns = []struct {
			label string
			width float64
			align string
		}{
			{"#", 14, "L"}, {"Description", 96, "L"}, {"Unit", 16, "L"},
			{"Qty", 20, "R"}, {"Rate", 17, "R"}, {"Amount", 17, "R"},
		}
	}
	tableY := panelY + 42
	drawPoHeader(pdf, columns, tableY)

	itemsBySection := make(map[uint64][]db.ListBoqItemsRow)
	var unsectioned []db.ListBoqItemsRow
	for _, it := range items {
		if it.SectionID.Valid {
			sid := uint64(it.SectionID.Int64)
			itemsBySection[sid] = append(itemsBySection[sid], it)
		} else {
			unsectioned = append(unsectioned, it)
		}
	}

	rowY := tableY + 7
	pageBreak := func() {
		if rowY > poPageStop {
			pdf.AddPage()
			rowY = poPageTop
			drawPoHeader(pdf, columns, rowY)
			rowY += 7
		}
	}
	writeSection := func(title string) {
		pageBreak()
		pdf.SetFillColor(poBand[0], poBand[1], poBand[2])
		pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
		pdf.SetFont("Helvetica", "B", 8.5)
		pdf.SetXY(15, rowY)
		pdf.CellFormat(180, 6, clip(title, 100), "", 1, "L", true, 0, "")
		rowY += 6
	}
	writeItem := func(it db.ListBoqItemsRow) {
		pageBreak()
		pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetXY(15, rowY)
		pdf.CellFormat(columns[0].width, 6, it.ItemNumber, "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[1].width, 6, clip(it.Description, 58), "B", 0, "L", false, 0, "")
		pdf.CellFormat(columns[2].width, 6, nullStrText(it.UnitCode), "B", 0, "L", false, 0, "")
		qty := ""
		if it.Quantity.Valid {
			qty = thousands(decNullVal(it.Quantity).StringFixed(3))
		}
		if !showRates {
			pdf.CellFormat(columns[3].width, 6, qty, "B", 1, "R", false, 0, "")
		} else {
			pdf.CellFormat(columns[3].width, 6, qty, "B", 0, "R", false, 0, "")
			rate := ""
			if it.Rate.Valid {
				rate = poMoney(it.Rate.String)
			}
			pdf.CellFormat(columns[4].width, 6, rate, "B", 0, "R", false, 0, "")
			pdf.CellFormat(columns[5].width, 6, poMoney(it.Amount), "B", 1, "R", false, 0, "")
		}
		rowY += 6
	}

	for _, s := range sections {
		title := s.Title
		if s.Code.Valid {
			title = s.Code.String + " - " + s.Title
		}
		writeSection(title)
		for _, it := range itemsBySection[s.ID] {
			writeItem(it)
		}
	}
	for _, it := range unsectioned {
		writeItem(it)
	}

	// Revision totals. They are money, so they travel with the rate gate.
	if !showRates {
		pdf.SetXY(15, rowY+6)
		pdf.SetFont("Helvetica", "", 8.5)
		pdf.SetTextColor(poMuted[0], poMuted[1], poMuted[2])
		pdf.CellFormat(180, 5, "Rates withheld: this caller does not hold boq.view_rates", "", 1, "L", false, 0, "")
	} else {
		if rowY > poPageStop-45 {
			pdf.AddPage()
			rowY = poPageTop
		}
		pdf.SetY(rowY + 6)
		totalLines := []struct {
			label, value string
			bold         bool
		}{
			{"Subtotal", poMoney(rev.Subtotal), false},
			{fmt.Sprintf("Overheads & profit (%s%%)", trimRate(rev.MarkupPercent)), poMoney(rev.MarkupAmount), false},
			{fmt.Sprintf("Contingency (%s%%)", trimRate(rev.ContingencyPercent)), poMoney(rev.ContingencyAmount), false},
			{"Total excl. VAT", poMoney(rev.TotalExclVat), true},
			{fmt.Sprintf("VAT (%s%%)", trimRate(rev.VatPercent)), poMoney(rev.VatAmount), false},
			{"Total incl. VAT", poMoney(rev.TotalInclVat), true},
		}
		for _, t := range totalLines {
			pdf.SetX(111)
			if t.bold {
				pdf.SetFont("Helvetica", "B", 10)
				pdf.SetFillColor(poBand[0], poBand[1], poBand[2])
			} else {
				pdf.SetFont("Helvetica", "", 9)
			}
			pdf.SetTextColor(poInk[0], poInk[1], poInk[2])
			pdf.CellFormat(40, 6, t.label, "", 0, "L", t.bold, 0, "")
			pdf.CellFormat(44, 6, t.value, "", 1, "R", t.bold, 0, "")
		}
	}

	if rev.Status == "draft" || rev.Status == "rejected" {
		poWatermark(pdf, strings.ToUpper(rev.Status))
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return &buf, nil
}

func cellName(col, row int) string {
	name, err := excelize.JoinCellName(colLetter(col), row)
	if err != nil {
		return "A1"
	}
	return name
}

func colLetter(col int) string {
	if col < 1 {
		col = 1
	}
	name, err := excelize.ColumnNumberToName(col)
	if err != nil {
		return "A"
	}
	return name
}

func nullStrText(s sql.NullString) string {
	if !s.Valid {
		return ""
	}
	return s.String
}

// --- import ------------------------------------------------------------------------

type boqImportProblem struct {
	Row     int    `json:"row"`
	Message string `json:"message"`
}

type boqImportPlan struct {
	Sheet    string                `json:"sheet"`
	Sections []boqTreeSectionInput `json:"-"`
	Items    []boqTreeItemInput    `json:"-"`
	Errors   []boqImportProblem    `json:"errors"`
	Warnings []boqImportProblem    `json:"warnings"`
	Preview  []map[string]any      `json:"preview,omitempty"`
}

// parseBoqWorkbook turns the uploaded sheet into tree inputs plus problems.
func (h *ProjectsHandler) parseBoqWorkbook(f *excelize.File, plan *boqImportPlan,
	sheet string, ui *unitIndex, cols map[string]int) {

	rows, err := f.GetRows(sheet)
	if err != nil {
		plan.Errors = append(plan.Errors, boqImportProblem{Message: "sheet could not be read: " + err.Error()})
		return
	}
	cell := func(row []string, idx int) string {
		if idx >= 0 && idx < len(row) {
			return strings.TrimSpace(row[idx])
		}
		return ""
	}
	parseDec := func(raw string) (decimal.Decimal, bool, bool) { // value, present, ok
		if raw == "" {
			return decimal.Zero, false, true
		}
		cleaned := strings.NewReplacer(",", "", " ", "", "\u00a0", "").Replace(raw)
		d, err := decimal.NewFromString(cleaned)
		if err != nil {
			return decimal.Zero, true, false
		}
		return d, true, true
	}

	seenSection := make(map[string]int)
	seenItemNumbers := make(map[string]bool)

	currentSection := -1
	for rowIdx, row := range rows {
		lineNo := rowIdx + 1
		itemNo := cell(row, cols["item"])
		desc := cell(row, cols["desc"])
		unitRaw := cell(row, cols["unit"])
		qtyRaw := cell(row, cols["qty"])
		rateRaw := cell(row, cols["rate"])
		sectionRaw := ""
		if cols["section"] >= 0 {
			sectionRaw = cell(row, cols["section"])
		}

		if itemNo == "" && desc == "" && qtyRaw == "" && rateRaw == "" {
			continue // blank
		}
		// A first row of column captions is skipped, not sectioned.
		if lineNo == 1 {
			low := strings.ToLower(desc + " " + itemNo)
			if strings.Contains(low, "descrip") || strings.Contains(low, "item") {
				continue
			}
		}

		qty, qtyPresent, qtyOK := parseDec(qtyRaw)
		rate, ratePresent, rateOK := parseDec(rateRaw)
		if qtyRaw != "" && !qtyOK {
			plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo, Message: "quantity is not a number: " + qtyRaw})
			continue
		}
		if rateRaw != "" && !rateOK {
			plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo, Message: "rate is not a number: " + rateRaw})
			continue
		}
		if qtyPresent && qty.IsNegative() {
			plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo, Message: "quantity cannot be negative"})
			continue
		}
		if ratePresent && rate.IsNegative() {
			plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo, Message: "rate cannot be negative"})
			continue
		}

		if !qtyPresent && !ratePresent {
			// Heading row: opens a section (doc 14 parsing rules).
			title := desc
			if sectionRaw != "" {
				title = sectionRaw
			}
			if title == "" {
				title = itemNo
			}
			if title == "" {
				continue
			}
			if _, dup := seenSection[strings.ToLower(title)]; dup {
				continue
			}
			key := keyHex(newKeyBytes())
			seenSection[strings.ToLower(title)] = len(plan.Sections)
			plan.Sections = append(plan.Sections, boqTreeSectionInput{Key: &key, Title: title})
			currentSection = len(plan.Sections) - 1
			continue
		}

		if desc == "" {
			plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo, Message: "item row has no description"})
			continue
		}
		if itemNo == "" {
			itemNo = fmt.Sprintf("R%d", lineNo)
		}
		if seenItemNumbers[itemNo] {
			plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo, Message: "duplicate item number " + itemNo})
			continue
		}
		seenItemNumbers[itemNo] = true

		var unitCode *string
		if unitRaw != "" {
			if _, ok := ui.resolve(unitRaw); !ok {
				plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo,
					Message: "unknown unit '" + unitRaw + "' - map it to an existing unit or add it first"})
				continue
			}
			norm := unitRaw
			unitCode = &norm
		} else if qtyPresent || ratePresent {
			plan.Errors = append(plan.Errors, boqImportProblem{Row: lineNo, Message: "item row has no unit"})
			continue
		}

		item := boqTreeItemInput{
			ItemNumber:  itemNo,
			Description: desc,
			ItemKind:    "measured",
			UnitCode:    unitCode,
		}
		if currentSection >= 0 {
			sk := *plan.Sections[currentSection].Key
			item.SectionKey = &sk
		}
		if qtyPresent {
			q := qty
			item.Quantity = &q
		}
		if ratePresent {
			rr := rate
			item.Rate = &rr
		}
		if cols["amount"] >= 0 {
			if amtRaw := cell(row, cols["amount"]); amtRaw != "" {
				amt, _, okAmt := parseDec(amtRaw)
				if okAmt && item.Quantity != nil && item.Rate != nil {
					computed := item.Quantity.Mul(*item.Rate)
					if !amt.Equal(computed) && amt.Sub(computed).Abs().GreaterThan(decimal.NewFromInt(1)) {
						plan.Warnings = append(plan.Warnings, boqImportProblem{Row: lineNo,
							Message: fmt.Sprintf("sheet amount %s differs from quantity x rate %s - the server value wins",
								amt.StringFixed(2), moneyStr(computed))})
					}
				}
			}
		}
		plan.Items = append(plan.Items, item)
	}

	if len(plan.Items) == 0 && len(plan.Errors) == 0 {
		plan.Errors = append(plan.Errors, boqImportProblem{Message: "no item rows found - check the sheet and column mapping"})
	}
	if len(plan.Preview) == 0 {
		limit := 50
		for idx, it := range plan.Items {
			if idx >= limit {
				break
			}
			entry := map[string]any{"row_number": idx + 1, "item_number": it.ItemNumber,
				"description": it.Description, "quantity": nil, "rate": nil}
			if it.Quantity != nil {
				entry["quantity"] = it.Quantity.String()
			}
			if it.Rate != nil {
				entry["rate"] = it.Rate.String()
			}
			plan.Preview = append(plan.Preview, entry)
		}
	}
}

// ImportBoqRevision POST /v1/boq-revisions/{public_id}/import (multipart)
//
// With commit=0 the workbook is parsed and previewed only; with commit=1 the
// same parse replaces the draft's tree in one transaction. Any row error blocks
// the commit.
func (h *ProjectsHandler) ImportBoqRevision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, rev, ok := h.resolveBoqRevision(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if !revisionIsEditable(rev) {
		httpx.WriteError(w, http.StatusConflict, "an approved or pending revision is immutable; open a new revision first")
		return
	}

	if err := r.ParseMultipartForm(boqImportMaxBytes); err != nil {
		httpx.WriteBadRequest(w, "multipart upload could not be read: "+err.Error())
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()

	file, header, err := r.FormFile(uploadFormFile)
	if err != nil {
		httpx.WriteBadRequest(w, "a .xlsx file is required in the form field 'file'")
		return
	}
	defer file.Close()
	ext := strings.ToLower(header.Filename)
	if !strings.HasSuffix(ext, ".xlsx") && !strings.HasSuffix(ext, ".xlsm") {
		httpx.WriteBadRequest(w, "only .xlsx workbooks are supported")
		return
	}
	buf := &bytes.Buffer{}
	n, err := io.Copy(buf, io.LimitReader(file, boqImportMaxBytes+1))
	if err != nil || n > boqImportMaxBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the workbook is larger than 20 MB")
		return
	}
	f, err := excelize.OpenReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		httpx.WriteBadRequest(w, "the workbook could not be opened: "+err.Error())
		return
	}
	defer f.Close()

	sheet := strings.TrimSpace(r.FormValue("sheet"))
	if sheet == "" {
		sheets := f.GetSheetList()
		if len(sheets) == 0 {
			httpx.WriteBadRequest(w, "the workbook has no sheets")
			return
		}
		sheet = sheets[0]
	}
	colForm := map[string]struct{ key, def string }{
		"item_col": {"item", "A"}, "desc_col": {"desc", "B"}, "unit_col": {"unit", "C"},
		"qty_col": {"qty", "D"}, "rate_col": {"rate", "E"}, "amount_col": {"amount", ""},
		"section_col": {"section", ""},
	}
	cols := make(map[string]int, len(colForm))
	for field, spec := range colForm {
		raw := strings.TrimSpace(r.FormValue(field))
		if raw == "" {
			raw = spec.def
		}
		if raw == "" {
			cols[spec.key] = -1
			continue
		}
		idx, err := boqColIndex(raw)
		if err != nil {
			httpx.WriteBadRequest(w, field+" must be a spreadsheet column letter like C")
			return
		}
		cols[spec.key] = idx
	}

	ui, err := buildUnitIndex(ctx, h.q, scope.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	plan := &boqImportPlan{Sheet: sheet}
	h.parseBoqWorkbook(f, plan, sheet, ui, cols)

	commit := strings.EqualFold(strings.TrimSpace(r.FormValue("commit")), "1") ||
		strings.EqualFold(strings.TrimSpace(r.FormValue("commit")), "true")
	if !commit {
		httpx.WriteSuccess(w, http.StatusOK, plan)
		return
	}
	if len(plan.Errors) > 0 {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "the workbook has row errors; fix them and commit again")
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.DeleteBoqItemsForRevision(ctx, db.DeleteBoqItemsForRevisionParams{
			CompanyID: scope.CompanyID, RevisionID: rev.ID,
		}); err != nil {
			return err
		}
		if err := q.DeleteBoqSectionsForRevision(ctx, db.DeleteBoqSectionsForRevisionParams{
			CompanyID: scope.CompanyID, RevisionID: rev.ID,
		}); err != nil {
			return err
		}
		sectionByKey, err := insertBoqSections(ctx, q, scope.CompanyID, rev.ID, plan.Sections)
		if err != nil {
			return err
		}
		units, err := q.ListUnits(ctx, db.ListUnitsParams{
			CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true}, ActiveOnly: 1,
		})
		if err != nil {
			return err
		}
		unitByCode := make(map[string]uint64, len(units))
		for _, u := range units {
			unitByCode[strings.ToUpper(strings.TrimSpace(u.Code))] = u.ID
		}
		if err := h.insertBoqItems(ctx, q, scope.CompanyID, rev, plan.Items, sectionByKey, unitByCode); err != nil {
			return err
		}
		return h.finaliseRevisionTotals(ctx, q, scope.CompanyID, rev, &boqTreeRequest{})
	})
	if err != nil {
		var userErr *boqUserError
		if errors.As(err, &userErr) {
			httpx.WriteBadRequest(w, userErr.Error())
			return
		}
		slog.ErrorContext(ctx, "import boq: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionBoqImport, EntityBoqRevision, publicID(rev.PublicID),
		map[string]interface{}{"boq": publicID(boq.PublicID), "rows": len(plan.Items), "sheet": sheet})
	updated, err := h.q.GetBoqRevision(ctx, db.GetBoqRevisionParams{CompanyID: scope.CompanyID, ID: rev.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"revision": boqRevisionToView(updated, h.showBoqRates(ctx)),
		"sections": len(plan.Sections), "items": len(plan.Items),
		"warnings": plan.Warnings,
	})
}

// boqColIndex reads a spreadsheet column letter ("A", "c", "AB") into a
// zero-based index.
func boqColIndex(raw string) (int, error) {
	t := strings.ToUpper(strings.TrimSpace(raw))
	if t == "" {
		return -1, fmt.Errorf("empty column")
	}
	idx := 0
	for _, ch := range t {
		if ch < 'A' || ch > 'Z' {
			return -1, fmt.Errorf("bad column letter")
		}
		idx = idx*26 + int(ch-'A') + 1
	}
	return idx - 1, nil
}
