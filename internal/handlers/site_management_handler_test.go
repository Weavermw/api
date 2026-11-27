package handlers

import (
	"strings"
	"testing"
)

func TestValidateReportPeriod(t *testing.T) {
	tests := []struct {
		name       string
		periodType string
		start      string
		end        string
		wantError  string
	}{
		{name: "weekly Monday through Sunday", periodType: "weekly", start: "2026-06-08", end: "2026-06-14"},
		{name: "monthly leap February", periodType: "monthly", start: "2024-02-01", end: "2024-02-29"},
		{name: "weekly does not start Monday", periodType: "weekly", start: "2026-06-09", end: "2026-06-15", wantError: "Monday through Sunday"},
		{name: "weekly must span seven days", periodType: "weekly", start: "2026-06-08", end: "2026-06-13", wantError: "Monday through Sunday"},
		{name: "monthly must start on first", periodType: "monthly", start: "2024-02-02", end: "2024-02-29", wantError: "full calendar month"},
		{name: "monthly must end on last day", periodType: "monthly", start: "2024-02-01", end: "2024-02-28", wantError: "full calendar month"},
		{name: "unknown period type", periodType: "quarterly", start: "2026-04-01", end: "2026-06-30", wantError: "weekly or monthly"},
		{name: "invalid date", periodType: "weekly", start: "2026-02-30", end: "2026-03-08", wantError: "period_start"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, problem := validateReportPeriod(tt.periodType, tt.start, tt.end)
			if tt.wantError == "" {
				if problem != "" {
					t.Fatalf("validateReportPeriod() error = %q, want none", problem)
				}
				return
			}
			if !strings.Contains(problem, tt.wantError) {
				t.Fatalf("validateReportPeriod() error = %q, want it to contain %q", problem, tt.wantError)
			}
		})
	}
}
