package numbering

import (
	"errors"
	"testing"
	"time"
)

// blantyre is the timezone every Malawian tenant uses. A document filed late on
// 31 December must be numbered into that December, not into the UTC year that has
// already rolled over (doc 5.3), so the tests below use a time that is 31 December
// in Malawi and 31 December in UTC too, plus the awkward boundary minutes.
func blantyre(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Africa/Blantyre")
	if err != nil {
		t.Fatalf("load Africa/Blantyre: %v", err)
	}
	return loc
}

func TestRenderStandardFormat(t *testing.T) {
	loc := blantyre(t)
	got, err := Render("{PREFIX}-{YYYY}-{SEQ:4}", Vars{
		Prefix: "CON",
		Time:   time.Date(2026, 11, 1, 9, 0, 0, 0, loc),
		Seq:    7,
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if want := "CON-2026-0007"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRenderSlashFormat(t *testing.T) {
	loc := blantyre(t)
	got, err := Render("{CO}/{PREFIX}/{YYYY}/{SEQ:4}", Vars{
		Prefix:      "CON",
		CompanyCode: "abc",
		Time:        time.Date(2026, 1, 5, 0, 0, 0, 0, loc),
		Seq:         1,
	})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if want := "ABC/CON/2026/0001"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// Malawi is UTC+2, so the instant that changes the year is 22:00 UTC on 31
// December, which is already 1 January in Blantyre. Numbering from UTC would file
// that document into the year that has just ended (doc 5.3).
func TestRenderUsesLocalYearNotUTC(t *testing.T) {
	loc := blantyre(t)
	crossover := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)
	local := crossover.In(loc)
	if local.Year() != 2027 || local.Month() != time.January || local.Day() != 1 {
		t.Fatalf("expected 1 January 2027 in Blantyre, got %s", local)
	}

	got, err := Render("{PREFIX}-{YYYY}-{SEQ:4}", Vars{Prefix: "CON", Time: local, Seq: 1})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	if want := "CON-2027-0001"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPeriodKey(t *testing.T) {
	loc := blantyre(t)
	newYearEve := time.Date(2026, 12, 31, 23, 30, 0, 0, loc)

	tests := []struct {
		reset string
		want  string
	}{
		{reset: "never", want: PeriodAll},
		{reset: "yearly", want: "2026"},
		{reset: "monthly", want: "2026-12"},
	}
	for _, tc := range tests {
		got, err := PeriodKey(tc.reset, newYearEve)
		if err != nil {
			t.Fatalf("period key for %q: %v", tc.reset, err)
		}
		if got != tc.want {
			t.Errorf("reset %q: got %q, want %q", tc.reset, got, tc.want)
		}
	}

	if _, err := PeriodKey("weekly", newYearEve); err == nil {
		t.Error("expected an unknown reset to be refused")
	}
}

func TestFiscalYearLabel(t *testing.T) {
	loc := blantyre(t)
	tests := []struct {
		name  string
		at    time.Time
		start int
		want  string
	}{
		{"october inside the year that starts in july", time.Date(2026, 10, 1, 0, 0, 0, 0, loc), 7, "2026/27"},
		{"june before the july start", time.Date(2026, 6, 30, 0, 0, 0, 0, loc), 7, "2025/26"},
		{"the first day of the fiscal year", time.Date(2026, 7, 1, 0, 0, 0, 0, loc), 7, "2026/27"},
		{"january start treats the calendar year", time.Date(2026, 1, 1, 0, 0, 0, 0, loc), 1, "2026/27"},
		{"an out of range month falls back to january", time.Date(2026, 5, 5, 0, 0, 0, 0, loc), 0, "2026/27"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FiscalYearLabel(tc.at, tc.start); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderSequenceWidthAndOverflow(t *testing.T) {
	loc := blantyre(t)
	tests := []struct {
		format string
		seq    uint64
		want   string
	}{
		{"{PREFIX}-{SEQ:2}", 5, "TAX-05"},
		{"{PREFIX}-{SEQ:4}", 9999, "TAX-9999"},
		// Past 9999 the number grows instead of truncating, because a truncated
		// number would collide with an earlier document.
		{"{PREFIX}-{SEQ:4}", 10000, "TAX-10000"},
		{"{SEQ:1}-{PREFIX}", 1, "1-TAX"},
	}
	for _, tc := range tests {
		got, err := Render(tc.format, Vars{Prefix: "TAX", Time: time.Date(2026, 11, 1, 0, 0, 0, 0, loc), Seq: tc.seq})
		if err != nil {
			t.Fatalf("render %q: %v", tc.format, err)
		}
		if got != tc.want {
			t.Errorf("%q seq %d: got %q, want %q", tc.format, tc.seq, got, tc.want)
		}
	}
}

func TestValidateFormat(t *testing.T) {
	tests := []struct {
		name    string
		format  string
		reset   string
		wantErr error
	}{
		{"the seeded default", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly", nil},
		{"monthly needs month and year", "{PREFIX}-{YYYY}-{MM}-{SEQ:4}", "monthly", nil},
		{"monthly without a month", "{PREFIX}-{YYYY}-{SEQ:4}", "monthly", ErrMonthlyIncomplete},
		{"monthly with fiscal year counts as a year", "{CO}/{PREFIX}/{FY}-{MM}-{SEQ:3}", "monthly", nil},
		{"yearly without any year", "{PREFIX}-{SEQ:4}", "yearly", ErrYearMissing},
		{"yearly with a short year", "{PREFIX}-{YY}-{SEQ:4}", "yearly", nil},
		{"yearly with a fiscal year", "{PREFIX}-{FY}-{SEQ:4}", "yearly", nil},
		{"never resets need nothing", "{PREFIX}-{SEQ:5}", "never", nil},
		{"no sequence at all", "{PREFIX}-{YYYY}", "yearly", ErrNoSequence},
		{"sequence without width", "{PREFIX}-{SEQ}-{YYYY}", "yearly", ErrNoSequence},
		{"unknown token", "{PREFIX}-{LOT}-{YYYY}-{SEQ:4}", "yearly", ErrUnknownToken},
		{"lowercase token", "{prefix}-{YYYY}-{SEQ:4}", "yearly", ErrLowercaseToken},
		{"project token is refused for now", "{PROJ}-{YYYY}-{SEQ:4}", "yearly", ErrProjectUnavailable},
		{"empty format", "  ", "yearly", ErrFormatEmpty},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateFormat(tc.format, tc.reset)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got %v, want %v", err, tc.wantErr)
			}
		})
	}

	// A reset value that is not one of the three the column allows has no defined
	// period, so saving a format against it must fail rather than pick silently.
	if err := ValidateFormat("{SEQ:4}", "daily"); err == nil {
		t.Error("expected an unknown reset to be refused")
	}
}

// A format that saves but cannot render is the failure mode worth guarding: the
// person who typed it only finds out when a colleague tries to file a document.
func TestValidateAndRenderAgree(t *testing.T) {
	loc := blantyre(t)
	for _, format := range []string{
		"{PREFIX}-{YYYY}-{SEQ:4}",
		"{CO}/{PREFIX}/{YYYY}/{SEQ:4}",
		"{PREFIX}-{YY}-{MM}-{SEQ:4}",
		"{PREFIX}-{FY}-{SEQ:3}",
		"{SEQ:6}-{PREFIX}",
	} {
		if err := ValidateFormat(format, "never"); err != nil {
			t.Fatalf("%q should validate: %v", format, err)
		}
		if _, err := Render(format, Vars{
			Prefix: "CON", CompanyCode: "ABC", Seq: 12,
			Time: time.Date(2026, 11, 1, 12, 0, 0, 0, loc), FiscalYearStartMonth: 7,
		}); err != nil {
			t.Fatalf("%q should render: %v", format, err)
		}
	}
}

func TestRenderRefusesMissingCompanyCodeAndProject(t *testing.T) {
	loc := blantyre(t)
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)

	if _, err := Render("{CO}-{PREFIX}-{YYYY}-{SEQ:4}", Vars{Prefix: "CON", Time: at, Seq: 1}); !errors.Is(err, ErrNoCompanyCode) {
		t.Errorf("expected ErrNoCompanyCode, got %v", err)
	}
	// {PROJ} is validated away before it can be saved, but rendering guards it too.
	if _, err := Render("{PROJ}-{SEQ:4}", Vars{Prefix: "CON", Time: at, Seq: 1}); !errors.Is(err, ErrProjectUnavailable) {
		t.Errorf("expected ErrProjectUnavailable, got %v", err)
	}
}

func TestPrefixAndCompanyCodeRules(t *testing.T) {
	valid := []string{"CON", "QUO", "HSE", "IPC", "PO2", "AB"}
	for _, p := range valid {
		if err := ValidatePrefix(p); err != nil {
			t.Errorf("%q should be a valid prefix: %v", p, err)
		}
	}
	invalid := []string{"", "C", "ABCDEFG", "1", "CON-", "CON ", "con"}
	for _, p := range invalid {
		if err := ValidatePrefix(p); err == nil {
			t.Errorf("%q should not be a valid prefix", p)
		}
	}

	if got := NormalisePrefix("  con  "); got != "CON" {
		t.Errorf("normalise prefix: got %q", got)
	}
	if err := ValidateCompanyCode("ABC"); err != nil {
		t.Errorf("company code ABC: %v", err)
	}
	if err := ValidateCompanyCode("TOO LONG A CODE"); err == nil {
		t.Error("a company code longer than the column should be refused")
	}
	if err := ValidateCompanyCode(""); err != nil {
		t.Errorf("an unset company code is allowed: %v", err)
	}
}
