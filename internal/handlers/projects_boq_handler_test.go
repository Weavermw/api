package handlers

import "testing"

func TestCanonicalBoqKey(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{
			name: "compact uuid",
			raw:  "546de0af6c7ee8a49f5c361df29a3081",
			want: "546de0af-6c7e-e8a4-9f5c-361df29a3081",
			ok:   true,
		},
		{
			name: "canonical uuid",
			raw:  "546de0af-6c7e-e8a4-9f5c-361df29a3081",
			want: "546de0af-6c7e-e8a4-9f5c-361df29a3081",
			ok:   true,
		},
		{
			name: "invalid key",
			raw:  "not-a-uuid",
			ok:   false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := canonicalBoqKey(test.raw)
			if ok != test.ok {
				t.Fatalf("canonicalBoqKey(%q) ok = %t, want %t", test.raw, ok, test.ok)
			}
			if got != test.want {
				t.Errorf("canonicalBoqKey(%q) = %q, want %q", test.raw, got, test.want)
			}
		})
	}
}

func TestBoqRevisionCostImpact(t *testing.T) {
	tests := []struct {
		name         string
		revised      string
		approved     string
		wantImpact   string
		wantApproval string
	}{
		{name: "increase", revised: "1250.00", approved: "1000.00", wantImpact: "250.00", wantApproval: "250.00"},
		{name: "reduction", revised: "800.00", approved: "1000.00", wantImpact: "-200.00", wantApproval: "200.00"},
		{name: "unchanged", revised: "1000.00", approved: "1000.00", wantImpact: "0.00", wantApproval: "0.00"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			impact := boqRevisionCostImpact(test.revised, test.approved)
			if got := impact.StringFixed(2); got != test.wantImpact {
				t.Fatalf("cost impact = %s, want %s", got, test.wantImpact)
			}
			if got := impact.Abs().StringFixed(2); got != test.wantApproval {
				t.Errorf("approval amount = %s, want %s", got, test.wantApproval)
			}
		})
	}
}
