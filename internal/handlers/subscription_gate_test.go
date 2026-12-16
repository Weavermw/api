package handlers

import (
	"net/http"
	"testing"
)

func TestSubscriptionGateExempt(t *testing.T) {
	tests := []struct {
		name   string
		method string
		path   string
		want   bool
	}{
		{name: "billing plan change", method: http.MethodPost, path: "/v1/subscription/change-plan", want: true},
		{name: "payment initiation", method: http.MethodPost, path: "/v1/subscription/payments/payment-id/pay", want: true},
		{name: "platform payment confirmation", method: http.MethodPost, path: "/v1/admin/payments/payment-id/confirm", want: true},
		{name: "authentication", method: http.MethodPost, path: "/v1/auth/logout", want: true},
		{name: "company profile for checkout", method: http.MethodPatch, path: "/v1/company", want: true},
		{name: "reads remain available", method: http.MethodGet, path: "/v1/projects", want: true},
		{name: "project writes remain blocked", method: http.MethodPost, path: "/v1/projects", want: false},
		{name: "other company writes remain blocked", method: http.MethodPatch, path: "/v1/company/settings", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := subscriptionGateExempt(tt.method, tt.path); got != tt.want {
				t.Fatalf("subscriptionGateExempt(%q, %q) = %t, want %t", tt.method, tt.path, got, tt.want)
			}
		})
	}
}
