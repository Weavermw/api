package handlers

import (
	"testing"
	"time"

	"github.com/konzani/buildflow/internal/db"
)

func TestPayrollPeriodMonthsUsesOneForFullMonthlyCalendarPeriod(t *testing.T) {
	run := db.GetPayrollRunByPublicIDRow{
		PayGroupFrequency: "monthly",
		PeriodStart:       time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC),
		PeriodEnd:         time.Date(2026, time.January, 31, 0, 0, 0, 0, time.UTC),
	}

	if got := payrollPeriodMonths(run); got != 1 {
		t.Fatalf("payrollPeriodMonths() = %v, want 1", got)
	}
}

func TestPayrollPeriodMonthsDoesNotForceShortPeriodsToOneMonth(t *testing.T) {
	run := db.GetPayrollRunByPublicIDRow{
		PayGroupFrequency: "weekly",
		PeriodStart:       time.Date(2026, time.January, 5, 0, 0, 0, 0, time.UTC),
		PeriodEnd:         time.Date(2026, time.January, 11, 0, 0, 0, 0, time.UTC),
	}

	if got := payrollPeriodMonths(run); got != 7.0/30 {
		t.Fatalf("payrollPeriodMonths() = %v, want %v", got, 7.0/30)
	}
}
