package handlers

import (
	"testing"
	"time"
)

func TestPayrollPeriodMonthsUsesOneForFullMonthlyCalendarPeriod(t *testing.T) {
	got := payrollPeriodMonths("monthly",
		time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2026, time.January, 31, 0, 0, 0, 0, time.UTC))
	if got != 1 {
		t.Fatalf("payrollPeriodMonths() = %v, want 1", got)
	}
}

func TestPayrollPeriodMonthsDoesNotForceShortPeriodsToOneMonth(t *testing.T) {
	got := payrollPeriodMonths("weekly",
		time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC),
		time.Date(2026, time.January, 11, 0, 0, 0, 0, time.UTC))
	if got != 7.0/30 {
		t.Fatalf("payrollPeriodMonths() = %v, want %v", got, 7.0/30)
	}
}

func TestPayrollLeaveYearRollsBackBeforeTheLeaveYearStart(t *testing.T) {
	// A January settlement still belongs to the leave year that started the
	// previous April when the company configured April as the start month.
	jan := time.Date(2027, time.January, 15, 0, 0, 0, 0, time.UTC)
	if got := payrollLeaveYear(jan, 4); got != 2026 {
		t.Fatalf("payrollLeaveYear() = %v, want 2026", got)
	}
	if got := payrollLeaveYear(jan, 1); got != 2027 {
		t.Fatalf("payrollLeaveYear() = %v, want 2027", got)
	}
}
