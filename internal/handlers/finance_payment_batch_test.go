package handlers

import (
	"database/sql"
	"testing"

	"github.com/konzani/buildflow/internal/db"
)

func TestPaymentBatchCanBeApproved(t *testing.T) {
	tests := []struct {
		name    string
		batch   db.FinancePaymentBatch
		userID  uint64
		allowed bool
	}{
		{
			name: "different user approves draft",
			batch: db.FinancePaymentBatch{
				Status: "draft", PreparedByUserID: 10,
			},
			userID: 11, allowed: true,
		},
		{
			name: "preparer cannot approve own draft",
			batch: db.FinancePaymentBatch{
				Status: "draft", PreparedByUserID: 10,
			},
			userID: 10, allowed: false,
		},
		{
			name: "released batch cannot be approved again",
			batch: db.FinancePaymentBatch{
				Status: "released", PreparedByUserID: 10,
			},
			userID: 11, allowed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := paymentBatchCanBeApproved(tt.batch, tt.userID); got != tt.allowed {
				t.Fatalf("paymentBatchCanBeApproved() = %t, want %t", got, tt.allowed)
			}
		})
	}
}

func TestPaymentBatchCanBeReleased(t *testing.T) {
	tests := []struct {
		name    string
		batch   db.FinancePaymentBatch
		allowed bool
	}{
		{
			name: "approved batch can be released",
			batch: db.FinancePaymentBatch{
				Status: "approved", PreparedByUserID: 10,
				ApprovedByUserID: sql.NullInt64{Int64: 11, Valid: true},
			},
			allowed: true,
		},
		{
			name: "batch without approver cannot release",
			batch: db.FinancePaymentBatch{
				Status: "approved", PreparedByUserID: 10,
			},
			allowed: false,
		},
		{
			name: "draft batch cannot release",
			batch: db.FinancePaymentBatch{
				Status: "draft", PreparedByUserID: 10,
				ApprovedByUserID: sql.NullInt64{Int64: 11, Valid: true},
			},
			allowed: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := paymentBatchCanBeReleased(tt.batch); got != tt.allowed {
				t.Fatalf("paymentBatchCanBeReleased() = %t, want %t", got, tt.allowed)
			}
		})
	}
}
