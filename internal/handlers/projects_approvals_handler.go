package handlers

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
	"github.com/shopspring/decimal"
)

// Phase 4A: the shared approval engine (doc 4.3).
//
// One engine, many entities. A submitter (supplier registration today, MR/PO/
// invoice in later increments) matches its amount against the company's rules
// and freezes the result into steps; deciding moves one step at a time, and the
// effect on the business row is applied here, inside the same transaction, so
// no caller can leave a request approved while the row it approves stays
// pending.

var errNoApprovalRule = errors.New("no approval rule covers this entity and amount")

func writeApprovalRuleError(w http.ResponseWriter, err error) bool {
	if !errors.Is(err, errNoApprovalRule) {
		return false
	}
	httpx.WriteError(w, http.StatusConflict,
		"no approval rule is configured for this document type and amount; configure an approval rule before submitting")
	return true
}

// approvalAmountPattern accepts a plain decimal with at most two fraction
// digits - the shape of every amount column the engine bands on.
var approvalAmountPattern = regexp.MustCompile(`^\d{1,14}(\.\d{1,2})?$`)

// knownApprovalEntities are the entity types a rule may be written for. The
// engine can only be configured for flows that exist; a typo in a rule must
// fail loudly rather than silently never match.
var knownApprovalEntities = map[string]bool{
	ApprovalEntitySupplier:            true,
	ApprovalEntityBOQRevision:         true,
	ApprovalEntityMaterialRequest:     true,
	ApprovalEntityPurchaseRequisition: true,
	ApprovalEntityPurchaseOrder:       true,
	ApprovalEntitySupplierInvoice:     true,
	ApprovalEntitySiteRequest:         true,
	ApprovalEntitySiteReport:          true,
	ApprovalEntityTender:              true,
	ApprovalEntityPayrollRun:          true,
	ApprovalEntityPayrollPayment:      true,
	ApprovalEntityFleetFuelLog:        true,
	ApprovalEntityFleetMaintenanceLog: true,
}

var projectRoles = map[string]bool{
	"project_manager": true, "site_engineer": true, "site_supervisor": true,
	"quantity_surveyor": true, "storekeeper": true, "procurement": true,
	"finance": true, "administration": true, "viewer": true,
}

// --- Engine core (called inside the submitter's transaction) -----------------

// approvalSettingsOf reads the company's engine settings, falling back to the
// column defaults when no row exists yet (a company registered before v2, or a
// settings row deleted by hand). The zero row means "block missing rules",
// which is the behaviour every company had before v2.
func (h *ProjectsHandler) approvalSettingsOf(ctx context.Context, q *db.Queries, companyID uint64) db.ApprovalSetting {
	settings, err := q.GetApprovalSettings(ctx, companyID)
	if err != nil {
		return db.ApprovalSetting{
			CompanyID: companyID, NoRuleBehaviour: "block",
			AutoSatisfyDuplicateApprover: true, DefaultChainMode: "cumulative",
		}
	}
	return settings
}

// submitApproval freezes the matching rules into steps and opens the request.
// q is the caller's transaction: the request, its steps and the first business
// write must commit together or not at all.
//
// A submission without a matching rule follows the company's no_rule_behaviour
// (doc 3.4): block (the default), route to the fallback approver, or
// auto-approve with a warning event for low-risk document types.
func (h *ProjectsHandler) submitApproval(ctx context.Context, q *db.Queries, companyID, requesterUserID uint64,
	entityType string, entityID uint64, projectID sql.NullInt64, amount string) (db.ApprovalRequest, error) {

	settings := h.approvalSettingsOf(ctx, q, companyID)

	rules, err := q.ListApprovalRulesForAmount(ctx, db.ListApprovalRulesForAmountParams{
		CompanyID:  companyID,
		EntityType: sql.NullString{String: entityType, Valid: true},
		Amount:     sql.NullString{String: amount, Valid: true},
	})
	if err != nil {
		return db.ApprovalRequest{}, err
	}

	if len(rules) == 0 {
		switch settings.NoRuleBehaviour {
		case "auto_approve_with_warning":
			return h.submitAutoApproved(ctx, q, companyID, requesterUserID, entityType, entityID, projectID, amount)
		case "fallback_approver":
			fallback, ok := fallbackApprovalStep(settings)
			if !ok {
				return db.ApprovalRequest{}, errNoApprovalRule
			}
			rules = []db.ApprovalRule{{
				StepOrder:      1,
				ApproverKind:   fallback.kind,
				ApproverRoleID: fallback.roleID,
				ApproverUserID: fallback.userID,
				StepKind:       "single",
				MinApprovals:   1,
				ChainMode:      settings.DefaultChainMode,
			}}
		default:
			return db.ApprovalRequest{}, errNoApprovalRule
		}
	}

	reqPublicID, _ := db.NewPublicID()
	result, err := q.CreateApprovalRequest(ctx, db.CreateApprovalRequestParams{
		PublicID:          reqPublicID,
		CompanyID:         companyID,
		EntityType:        entityType,
		EntityID:          entityID,
		ProjectID:         projectID,
		Amount:            amount,
		RequestedByUserID: requesterUserID,
	})
	if err != nil {
		return db.ApprovalRequest{}, err
	}
	reqID, err := result.LastInsertId()
	if err != nil {
		return db.ApprovalRequest{}, err
	}

	request := db.ApprovalRequest{
		ID: uint64(reqID), PublicID: reqPublicID, CompanyID: companyID,
		EntityType: entityType, EntityID: entityID, ProjectID: projectID,
		Amount: amount, Status: "pending", CurrentStep: 1, RequestedByUserID: requesterUserID,
	}

	for _, rule := range rules {
		stepKind := rule.StepKind
		if stepKind == "" {
			stepKind = "single"
		}
		minApprovals := rule.MinApprovals
		if minApprovals < 1 {
			minApprovals = 1
		}
		var slaDueAt sql.NullTime
		if rule.SlaHours.Valid && rule.SlaHours.Int32 > 0 {
			slaDueAt = sql.NullTime{Time: tenantNow().Add(time.Duration(rule.SlaHours.Int32) * time.Hour), Valid: true}
		}
		if _, err := q.InsertApprovalStep(ctx, db.InsertApprovalStepParams{
			CompanyID:           companyID,
			RequestID:           request.ID,
			StepOrder:           rule.StepOrder,
			ApproverKind:        rule.ApproverKind,
			ApproverRoleID:      rule.ApproverRoleID,
			ApproverUserID:      rule.ApproverUserID,
			ApproverProjectRole: rule.ApproverProjectRole,
			StepKind:            stepKind,
			MinApprovals:        minApprovals,
			SlaDueAt:            slaDueAt,
		}); err != nil {
			return db.ApprovalRequest{}, err
		}
	}

	if err := h.recordApprovalPacket(ctx, q, request, requesterUserID); err != nil {
		return db.ApprovalRequest{}, err
	}
	if err := q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
		CompanyID: companyID, RequestID: request.ID,
		EventType: "submitted", ActorUserID: sql.NullInt64{Int64: int64(requesterUserID), Valid: true},
	}); err != nil {
		return db.ApprovalRequest{}, err
	}
	return request, nil
}

// fallbackStep is the resolved no-rule fallback approver.
type fallbackStep struct {
	kind   string
	roleID sql.NullInt64
	userID sql.NullInt64
}

// fallbackApprovalStep turns the settings row into one synthetic step. A
// fallback needs a role or a user; with neither configured the safe answer is
// still "block", because guessing an approver is worse than stopping.
func fallbackApprovalStep(settings db.ApprovalSetting) (fallbackStep, bool) {
	switch {
	case settings.FallbackRoleID.Valid:
		return fallbackStep{kind: "role", roleID: settings.FallbackRoleID}, true
	case settings.FallbackUserID.Valid:
		return fallbackStep{kind: "user", userID: settings.FallbackUserID}, true
	default:
		return fallbackStep{}, false
	}
}

// submitAutoApproved opens an already-approved request for a document type the
// company chose to auto-approve, applies the business outcome inside the same
// transaction and logs the warning event. Callers that already handle an
// "approved" request (the invoice flow does) stay correct because the outcome
// callbacks are idempotent writes of the same values.
func (h *ProjectsHandler) submitAutoApproved(ctx context.Context, q *db.Queries, companyID, requesterUserID uint64,
	entityType string, entityID uint64, projectID sql.NullInt64, amount string) (db.ApprovalRequest, error) {

	reqPublicID, _ := db.NewPublicID()
	result, err := q.CreateApprovalRequest(ctx, db.CreateApprovalRequestParams{
		PublicID:          reqPublicID,
		CompanyID:         companyID,
		EntityType:        entityType,
		EntityID:          entityID,
		ProjectID:         projectID,
		Amount:            amount,
		RequestedByUserID: requesterUserID,
	})
	if err != nil {
		return db.ApprovalRequest{}, err
	}
	reqID, err := result.LastInsertId()
	if err != nil {
		return db.ApprovalRequest{}, err
	}

	request := db.ApprovalRequest{
		ID: uint64(reqID), PublicID: reqPublicID, CompanyID: companyID,
		EntityType: entityType, EntityID: entityID, ProjectID: projectID,
		Amount: amount, Status: "approved", CurrentStep: 1, RequestedByUserID: requesterUserID,
	}
	if err := q.UpdateApprovalRequestStep(ctx, db.UpdateApprovalRequestStepParams{
		CurrentStep: 1, Status: "approved",
		CompletedAt: sql.NullTime{Time: tenantNow(), Valid: true},
		CompanyID:   companyID, ID: request.ID,
	}); err != nil {
		return db.ApprovalRequest{}, err
	}
	request.CompletedAt = sql.NullTime{Time: tenantNow(), Valid: true}

	if err := h.recordApprovalPacket(ctx, q, request, requesterUserID); err != nil {
		return db.ApprovalRequest{}, err
	}
	if err := q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
		CompanyID: companyID, RequestID: request.ID,
		EventType: "auto_approved", ActorUserID: sql.NullInt64{Int64: int64(requesterUserID), Valid: true},
	}); err != nil {
		return db.ApprovalRequest{}, err
	}
	// The business row moves in the same transaction, exactly as if the last
	// step had just been approved.
	return request, h.applyApprovalOutcome(ctx, q, request, "approved", sql.NullInt64{}, "")
}

// recordApprovalPacket freezes the decision context into approval_snapshots
// (doc 3.4): what was submitted, for how much, by whom. The sha256 lets a
// later audit prove the packet was not rewritten after the fact.
func (h *ProjectsHandler) recordApprovalPacket(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, requesterUserID uint64) error {

	packet := map[string]interface{}{
		"entity_type":  request.EntityType,
		"entity_id":    request.EntityID,
		"project_id":   nullInt(request.ProjectID),
		"amount":       request.Amount,
		"requested_by": requesterUserID,
		"requested_at": timeRFC3339(tenantNow()),
	}
	if request.EntityType == ApprovalEntityBOQRevision {
		revision, err := q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
		if err != nil {
			return err
		}
		var costImpact any
		if revision.CostImpact.Valid {
			costImpact = revision.CostImpact.String
		}
		changeOrderPacket := map[string]interface{}{
			"revision_number":         revision.RevisionNumber,
			"reason":                  nullStr(revision.Reason),
			"variation_reference":     nullStr(revision.VariationReference),
			"effective_date":          nullDate(revision.EffectiveDate),
			"cost_impact":             costImpact,
			"schedule_impact_days":    revision.ScheduleImpactDays,
			"proposed_total_excl_vat": revision.TotalExclVat,
		}
		boq, err := q.GetBoq(ctx, db.GetBoqParams{
			CompanyID: request.CompanyID, ID: revision.BoqID,
		})
		if err != nil {
			return err
		}
		if boq.CurrentRevisionID.Valid {
			if current, err := q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
				CompanyID: request.CompanyID, ID: uint64(boq.CurrentRevisionID.Int64),
			}); err == nil {
				changeOrderPacket["previous_total_excl_vat"] = current.TotalExclVat
			} else {
				return err
			}
		}
		packet["change_order"] = changeOrderPacket
	}
	if request.EntityType == ApprovalEntityPayrollRun || request.EntityType == ApprovalEntityPayrollPayment {
		if run, err := q.GetPayrollRun(ctx, db.GetPayrollRunParams{
			CompanyID: request.CompanyID, ID: request.EntityID,
		}); err == nil {
			packet["run_number"] = run.RunNumber
			packet["pay_group"] = run.PayGroupName
			packet["period_start"] = run.PeriodStart.Format("2006-01-02")
			packet["period_end"] = run.PeriodEnd.Format("2006-01-02")
			packet["employee_count"] = run.EmployeeCount
			packet["total_net"] = run.TotalNet
		}
	}
	payload, err := json.Marshal(packet)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(payload)
	return q.InsertApprovalSnapshot(ctx, db.InsertApprovalSnapshotParams{
		CompanyID:  request.CompanyID,
		RequestID:  request.ID,
		EntityType: request.EntityType,
		EntityID:   request.EntityID,
		Snapshot:   payload,
		Sha256:     hex.EncodeToString(sum[:]),
	})
}

// applyApprovalOutcome writes the engine's verdict back onto the business row.
// It is deliberately a switch over entity types rather than a callback
// interface: the compiler sees every new flow, and an unknown type cannot be
// silently un-applied.
func (h *ProjectsHandler) applyApprovalOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string, actedByUserID sql.NullInt64, comment string) error {

	// Site requests and reports keep a real 'returned' status so the requester
	// sees the record was sent back; the approver's comment lands in
	// resolution. Every other entity treats a return like a cancellation -
	// the row goes back to its editable state and resubmission opens a new
	// request.
	if status == "returned" &&
		(request.EntityType == ApprovalEntitySiteRequest || request.EntityType == ApprovalEntitySiteReport) {
		if request.EntityType == ApprovalEntitySiteRequest {
			return q.ReturnSiteRequestForChanges(ctx, db.ReturnSiteRequestForChangesParams{
				Resolution:        sql.NullString{String: comment, Valid: comment != ""},
				ResolvedByUserID:  actedByUserID,
				CompanyID:         request.CompanyID,
				ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
			})
		}
		return q.ReturnSiteReportForChanges(ctx, db.ReturnSiteReportForChangesParams{
			Resolution:        sql.NullString{String: comment, Valid: comment != ""},
			CompanyID:         request.CompanyID,
			ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
		})
	}

	// "returned" sends the document back to the requester (doc 3.4); for the
	// business row that is the same reset a cancellation performs - the row
	// returns to its editable state and a resubmission opens a new request.
	// Site records and purchase requisitions are exempt: they keep a real
	// 'returned' status so the requester sees the record was sent back.
	if status == "returned" &&
		request.EntityType != ApprovalEntitySiteRequest &&
		request.EntityType != ApprovalEntitySiteReport &&
		request.EntityType != ApprovalEntityPurchaseRequisition &&
		request.EntityType != ApprovalEntityPurchaseOrder {
		status = "cancelled"
		request.Status = "pending"
	}

	switch request.EntityType {
	case ApprovalEntitySupplier:
		if status == "approved" {
			return q.UpdateSupplierStatus(ctx, db.UpdateSupplierStatusParams{
				Status:           "approved",
				StatusReason:     sql.NullString{},
				ApprovedByUserID: actedByUserID,
				ApprovedAt:       sql.NullTime{Time: tenantNow(), Valid: true},
				CompanyID:        request.CompanyID,
				ID:               request.EntityID,
			})
		}
		// A rejection leaves the supplier pending - the reason is the point of
		// the comment, and the register is re-submitted by editing the row.
		return q.UpdateSupplierStatus(ctx, db.UpdateSupplierStatusParams{
			Status:           request.Status,
			ApprovedByUserID: sql.NullInt64{},
			CompanyID:        request.CompanyID,
			ID:               request.EntityID,
		})
	case ApprovalEntityBOQRevision:
		return h.applyBoqRevisionOutcome(ctx, q, request, status, actedByUserID)
	case ApprovalEntityMaterialRequest:
		return h.applyMaterialRequestOutcome(ctx, q, request, status)
	case ApprovalEntityPurchaseRequisition:
		return h.applyPurchaseRequisitionOutcome(ctx, q, request, status, comment)
	case ApprovalEntityPurchaseOrder:
		return h.applyPurchaseOrderOutcome(ctx, q, request, status, actedByUserID, comment)
	case ApprovalEntitySupplierInvoice:
		return h.applySupplierInvoiceOutcome(ctx, q, request, status, actedByUserID)
	case ApprovalEntitySiteRequest:
		if status == "cancelled" {
			return q.ResetSiteRequestAfterApprovalCancel(ctx, db.ResetSiteRequestAfterApprovalCancelParams{
				CompanyID: request.CompanyID, ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
			})
		}
		if err := q.UpdateSiteRequestApprovalOutcome(ctx, db.UpdateSiteRequestApprovalOutcomeParams{
			Status: status, ResolvedByUserID: actedByUserID,
			CompanyID: request.CompanyID, ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
		}); err != nil {
			return err
		}
		// An approved site request becomes a draft purchase requisition so it
		// lands in Procurement. Same transaction: approval and PR commit or
		// roll back together.
		if status == "approved" {
			sr, err := q.GetSiteRequestByID(ctx, db.GetSiteRequestByIDParams{
				CompanyID: request.CompanyID, ID: request.EntityID,
			})
			if err != nil {
				return err
			}
			// Only purchasable requests become requisitions. Labour, information,
			// inspection, access, variation and other requests stay 'approved' on
			// the site record for the responsible role to action - they are not
			// things procurement buys from a supplier.
			if sr.RequestType == "material" || sr.RequestType == "plant" {
				return h.createRequisitionForSiteRequestRow(ctx, q, request.CompanyID, sr)
			}
		}
		return nil
	case ApprovalEntityTender:
		if status == "approved" {
			return q.MarkTenderUnderReview(ctx, db.MarkTenderUnderReviewParams{
				ApprovedByUserID: actedByUserID,
				CompanyID:        request.CompanyID,
				ID:               request.EntityID,
			})
		}
		// rejected/cancelled/returned: the tender goes back to draft and a
		// resubmission opens a fresh request.
		return q.ResetTenderToDraft(ctx, db.ResetTenderToDraftParams{
			CompanyID: request.CompanyID,
			ID:        request.EntityID,
		})
	case ApprovalEntitySiteReport:
		if status == "cancelled" {
			return q.ResetSiteReportAfterApprovalCancel(ctx, db.ResetSiteReportAfterApprovalCancelParams{
				CompanyID: request.CompanyID, ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
			})
		}
		return q.UpdateSiteReportApprovalOutcome(ctx, db.UpdateSiteReportApprovalOutcomeParams{
			Status: status, CompanyID: request.CompanyID,
			ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
		})
	case ApprovalEntityPayrollRun:
		return h.applyPayrollRunOutcome(ctx, q, request, status, actedByUserID)
	case ApprovalEntityPayrollPayment:
		return h.applyPayrollPaymentOutcome(ctx, q, request, status, actedByUserID)
	case ApprovalEntityFleetFuelLog, ApprovalEntityFleetMaintenanceLog:
		return h.applyFleetLogOutcome(ctx, q, request, status, actedByUserID, comment)
	default:
		return nil
	}
}

// applyPayrollRunOutcome moves the payroll run with the engine's verdict.
// Approval flips calculated -> approved and enqueues the same finance
// postings the HR approve endpoint does; rejection, return and cancellation
// all cancel the run, because a calculated run has no editable state - a
// corrected run is a new run.
func (h *ProjectsHandler) applyPayrollRunOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string, actedByUserID sql.NullInt64) error {

	if status == "approved" {
		run, err := q.GetPayrollRun(ctx, db.GetPayrollRunParams{
			CompanyID: request.CompanyID, ID: request.EntityID,
		})
		if err != nil {
			return err
		}
		// Doc 16 rule 4 is stricter here than anywhere else in the engine:
		// chk_pr_not_self_approved plus chk_pr_lifecycle leave no valid value
		// for a self-approval, so the calculator can never approve - not even
		// the owner. decideApproval blocks this earlier; the check stays as a
		// defensive backstop inside the same transaction.
		if !actedByUserID.Valid {
			return errf("payroll runs require a named approver and cannot be auto-approved")
		}
		if run.CalculatedByUserID.Valid &&
			uint64(run.CalculatedByUserID.Int64) == uint64(actedByUserID.Int64) {
			return errApprovalSelfDecide
		}
		res, err := q.ApprovePayrollRun(ctx, db.ApprovePayrollRunParams{
			ApprovedByUserID: actedByUserID,
			CompanyID:        request.CompanyID,
			ID:               request.EntityID,
		})
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return errf("payroll run can no longer be approved")
		}
		full, err := q.GetPayrollRunByPublicID(ctx, db.GetPayrollRunByPublicIDParams{
			CompanyID: request.CompanyID, PublicID: run.PublicID,
		})
		if err != nil {
			return err
		}
		actor := uint64(0)
		if actedByUserID.Valid {
			actor = uint64(actedByUserID.Int64)
		}
		if err := enqueuePayrollPostingEvents(ctx, q, full, actor, false); err != nil {
			return err
		}
		// An approved final settlement ends the employment it pays out.
		if full.RunType == "final_settlement" {
			if err := settleFinalRunContracts(ctx, q, request.CompanyID, request.EntityID, full.PeriodEnd); err != nil {
				return err
			}
		}
		// Escalate to finance: an approved run opens a payroll_payment
		// request so the accountant confirms the actual payment in the same
		// inbox. Companies without a payroll_payment rule keep the legacy
		// direct "Mark paid" path.
		if run.CalculatedByUserID.Valid {
			if _, err := h.submitApproval(ctx, q, request.CompanyID,
				uint64(run.CalculatedByUserID.Int64), ApprovalEntityPayrollPayment,
				request.EntityID, sql.NullInt64{}, full.TotalNet); err != nil {
				if !errors.Is(err, errNoApprovalRule) {
					return err
				}
			}
		}
		return nil
	}
	if _, err := q.CancelPayrollRun(ctx, db.CancelPayrollRunParams{
		CompanyID: request.CompanyID, ID: request.EntityID,
	}); err != nil {
		return err
	}
	return nil
}

// applyPayrollPaymentOutcome is the finance end of the payroll chain. An
// approval marks the run paid and posts the payroll_payment ledger event -
// the same writes the HR "Mark paid" endpoint performs. A rejection leaves
// the run 'approved': the payroll itself was already approved, only the
// payment was refused, so finance can settle it directly or raise the
// request again.
func (h *ProjectsHandler) applyPayrollPaymentOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string, actedByUserID sql.NullInt64) error {

	if status != "approved" {
		return nil
	}
	run, err := q.GetPayrollRun(ctx, db.GetPayrollRunParams{
		CompanyID: request.CompanyID, ID: request.EntityID,
	})
	if err != nil {
		return err
	}
	if !actedByUserID.Valid {
		return errf("payroll payments require a named approver and cannot be auto-approved")
	}
	// Same segregation as the HR pay endpoint: whoever calculated the run
	// cannot be the one who pays it - unless they hold the owner role, which
	// doc 16 treats as an informed exception across the whole payroll chain.
	if run.CalculatedByUserID.Valid &&
		uint64(run.CalculatedByUserID.Int64) == uint64(actedByUserID.Int64) {
		member, merr := q.GetCompanyMember(ctx, db.GetCompanyMemberParams{
			CompanyID: request.CompanyID, UserID: uint64(actedByUserID.Int64),
		})
		if merr != nil || member.RoleCode != "owner" {
			return errApprovalSelfDecide
		}
	}
	// Finance must name the account funding the payment before the request is
	// approved; the payroll_payment posting credits that account's ledger
	// account, which is what reduces its balance.
	payBank, err := payrollPaymentBankAccount(ctx, q, request.CompanyID, run.PaymentBankAccountID)
	if err != nil {
		return err
	}
	res, err := q.MarkPayrollRunPaid(ctx, db.MarkPayrollRunPaidParams{
		CompanyID: request.CompanyID, ID: request.EntityID,
	})
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return errf("only an approved payroll run can be marked paid")
	}
	if err := q.MarkPayrollItemsPaid(ctx, db.MarkPayrollItemsPaidParams{
		PaymentReference: sql.NullString{},
		CompanyID:        request.CompanyID, RunID: request.EntityID,
	}); err != nil {
		return err
	}
	full, err := q.GetPayrollRunByPublicID(ctx, db.GetPayrollRunByPublicIDParams{
		CompanyID: request.CompanyID, PublicID: run.PublicID,
	})
	if err != nil {
		return err
	}
	if err := finalizePayrollRunSources(ctx, q, request.CompanyID, request.EntityID,
		full.PayDate, full.TaxMonth, uint64(actedByUserID.Int64)); err != nil {
		return err
	}
	return enqueueFinancePostingEvent(ctx, q, request.CompanyID, "payroll_payment",
		"payroll_run", request.EntityID, decVal(full.TotalNet), full.PayDate,
		"Payroll run "+full.RunNumber+" via "+payBank.Name, uint64(actedByUserID.Int64),
		0, 0, uint64(payBank.GlAccountID.Int64))
}

// --- Decide endpoints ---------------------------------------------------------

type approvalStepView struct {
	StepOrder           int32  `json:"step_order"`
	ApproverKind        string `json:"approver_kind"`
	ApproverRoleID      any    `json:"approver_role_id"`
	ApproverUserID      any    `json:"approver_user_id"`
	ApproverProjectRole any    `json:"approver_project_role"`
	Status              string `json:"status"`
	ActedByUserID       any    `json:"acted_by_user_id"`
	ActedAt             any    `json:"acted_at"`
	Comment             any    `json:"comment"`
}

func approvalStepToView(s db.ApprovalRequestStep) approvalStepView {
	return approvalStepView{
		StepOrder:           s.StepOrder,
		ApproverKind:        s.ApproverKind,
		ApproverRoleID:      nullInt(s.ApproverRoleID),
		ApproverUserID:      nullInt(s.ApproverUserID),
		ApproverProjectRole: nullStr(s.ApproverProjectRole),
		Status:              s.Status,
		ActedByUserID:       nullInt(s.ActedByUserID),
		ActedAt:             nullTimeRFC3339(s.ActedAt),
		Comment:             nullStr(s.Comment),
	}
}

type approvalRequestView struct {
	PublicID          string             `json:"public_id"`
	EntityType        string             `json:"entity_type"`
	EntityID          uint64             `json:"entity_id"`
	ProjectID         any                `json:"project_id"`
	Amount            string             `json:"amount"`
	Status            string             `json:"status"`
	CurrentStep       int32              `json:"current_step"`
	RequestedByUserID uint64             `json:"requested_by_user_id"`
	CreatedAt         string             `json:"created_at"`
	CompletedAt       any                `json:"completed_at"`
	Steps             []approvalStepView `json:"steps"`
}

// canDecideStep answers the engine's one identity question: is this caller one
// of the people this step was frozen for - directly, or through an active
// delegation? Project-role matching re-reads active project membership and the
// project's assigned manager. The returned user id is the delegator the caller
// acts on behalf of, recorded on the step so the audit trail shows both names.
func (h *ProjectsHandler) canDecideStep(ctx context.Context, q *db.Queries, scope Scope,
	request db.ApprovalRequest, step db.ApprovalRequestStep) (bool, sql.NullInt64, error) {

	switch step.ApproverKind {
	case "user":
		if step.ApproverUserID.Valid && uint64(step.ApproverUserID.Int64) == scope.UserID {
			return true, sql.NullInt64{}, nil
		}
	case "role":
		if step.ApproverRoleID.Valid && uint64(step.ApproverRoleID.Int64) == scope.RoleID {
			return true, sql.NullInt64{}, nil
		}
	case "project_role":
		if request.ProjectID.Valid && step.ApproverProjectRole.Valid {
			known, err := q.HasActiveProjectRole(ctx, db.HasActiveProjectRoleParams{
				CompanyID:   scope.CompanyID,
				ProjectID:   uint64(request.ProjectID.Int64),
				UserID:      sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
				ProjectRole: step.ApproverProjectRole.String,
			})
			if err != nil {
				return false, sql.NullInt64{}, err
			}
			if known > 0 {
				return true, sql.NullInt64{}, nil
			}
		}
	}

	// Delegation (doc 3.4): the caller may hold an active delegation from
	// somebody who covers this step. Each candidate delegator is re-checked
	// against the step's approver exactly the way a direct decision is, so a
	// delegation can never widen who a step was frozen for.
	delegators, err := q.ListActiveDelegationsForDelegate(ctx, db.ListActiveDelegationsForDelegateParams{
		CompanyID:      scope.CompanyID,
		DelegateUserID: scope.UserID,
		EntityType:     request.EntityType,
		Amount:         request.Amount,
	})
	if err != nil {
		return false, sql.NullInt64{}, err
	}
	for _, delegatorID := range delegators {
		covered, err := h.delegatorCoversStep(ctx, q, scope, request, step, int64(delegatorID))
		if err != nil {
			return false, sql.NullInt64{}, err
		}
		if covered {
			return true, sql.NullInt64{Int64: int64(delegatorID), Valid: true}, nil
		}
	}
	return false, sql.NullInt64{}, nil
}

// delegatorCoversStep re-runs the direct-approver test with the delegator's
// identity in place of the caller's.
func (h *ProjectsHandler) delegatorCoversStep(ctx context.Context, q *db.Queries, scope Scope,
	request db.ApprovalRequest, step db.ApprovalRequestStep, delegatorUserID int64) (bool, error) {

	switch step.ApproverKind {
	case "user":
		return step.ApproverUserID.Valid && step.ApproverUserID.Int64 == delegatorUserID, nil
	case "role":
		if !step.ApproverRoleID.Valid {
			return false, nil
		}
		matched, err := q.HasCompanyRoleMembership(ctx, db.HasCompanyRoleMembershipParams{
			CompanyID: scope.CompanyID,
			UserID:    uint64(delegatorUserID),
			RoleID:    uint64(step.ApproverRoleID.Int64),
		})
		return err == nil && matched > 0, err
	case "project_role":
		if !request.ProjectID.Valid || !step.ApproverProjectRole.Valid {
			return false, nil
		}
		known, err := q.HasActiveProjectRole(ctx, db.HasActiveProjectRoleParams{
			CompanyID:   scope.CompanyID,
			ProjectID:   uint64(request.ProjectID.Int64),
			UserID:      sql.NullInt64{Int64: delegatorUserID, Valid: true},
			ProjectRole: step.ApproverProjectRole.String,
		})
		return err == nil && known > 0, err
	default:
		return false, nil
	}
}

// decideApproval is the one body shared by /approve and /reject: the verb
// differs, everything else (locking, eligibility, step maths) does not.
func (h *ProjectsHandler) decideApproval(w http.ResponseWriter, r *http.Request, decision string) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}

	var req struct {
		Comment                 string `json:"comment"`
		SwitchQuotationPublicID string `json:"switch_quotation_public_id"`
	}
	// The comment is required to reject and optional to approve, so an absent
	// body is legal here and only decoded when the caller sent one.
	if r.ContentLength > 0 && !decodeBody(w, r, &req) {
		return
	}

	var acted db.ApprovalRequest
	var finalStatus string
	permissionDeniedFor := rbac.BOQApprove
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		stored, err := q.GetApprovalRequestByPublicID(ctx, db.GetApprovalRequestByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  idBytes,
		})
		if err != nil {
			return err
		}
		// FOR UPDATE: two approvers on the same step opening the screen at the
		// same minute must not both advance it.
		request, err := q.GetApprovalRequestForUpdate(ctx, db.GetApprovalRequestForUpdateParams{
			CompanyID: scope.CompanyID,
			ID:        stored.ID,
		})
		if err != nil {
			return err
		}
		if request.Status != "pending" {
			return errApprovalNotPending
		}
		if request.EntityType == ApprovalEntityBOQRevision && !h.callerHas(ctx, rbac.BOQApprove) {
			return errApprovalPermissionDenied
		}
		if request.EntityType == ApprovalEntityTender {
			if !h.callerHas(ctx, rbac.TendersApprove) {
				permissionDeniedFor = rbac.TendersApprove
				return errApprovalPermissionDenied
			}
			if request.ProjectID.Valid {
				viewAll := int64(0)
				if h.callerHas(ctx, rbac.ProjectsViewAll) {
					viewAll = 1
				}
				if _, err := q.GetProjectByIDScoped(ctx, db.GetProjectByIDScopedParams{
					CompanyID: scope.CompanyID, ID: uint64(request.ProjectID.Int64),
					ViewAll: viewAll, UserID: scope.UserID,
				}); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						return errApprovalProjectScope
					}
					return err
				}
			}
		} else if request.EntityType == ApprovalEntitySiteRequest || request.EntityType == ApprovalEntitySiteReport {
			if !h.callerHas(ctx, rbac.SitesView) {
				permissionDeniedFor = rbac.SitesView
				return errApprovalPermissionDenied
			}
			if !h.callerHas(ctx, rbac.SiteRequestsApprove) {
				permissionDeniedFor = rbac.SiteRequestsApprove
				return errApprovalPermissionDenied
			}
			if !request.ProjectID.Valid {
				return errApprovalProjectScope
			}
			if request.ProjectID.Valid {
				viewAll := int64(0)
				if h.callerHas(ctx, rbac.ProjectsViewAll) {
					viewAll = 1
				}
				if _, err := q.GetProjectByIDScoped(ctx, db.GetProjectByIDScopedParams{
					CompanyID: scope.CompanyID, ID: uint64(request.ProjectID.Int64),
					ViewAll: viewAll, UserID: scope.UserID,
				}); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						return errApprovalProjectScope
					}
					return err
				}
			}
		} else if request.EntityType == ApprovalEntityPayrollRun {
			if !h.callerHas(ctx, rbac.HRPayrollApprove) {
				permissionDeniedFor = rbac.HRPayrollApprove
				return errApprovalPermissionDenied
			}
		} else if request.EntityType == ApprovalEntityPayrollPayment {
			if !h.callerHas(ctx, rbac.HRPayrollPay) {
				permissionDeniedFor = rbac.HRPayrollPay
				return errApprovalPermissionDenied
			}
		} else if request.EntityType == ApprovalEntityFleetFuelLog || request.EntityType == ApprovalEntityFleetMaintenanceLog {
			if !h.callerHas(ctx, rbac.FleetView) {
				permissionDeniedFor = rbac.FleetView
				return errApprovalPermissionDenied
			}
		} else if !h.callerHas(ctx, rbac.ProcurementView) {
			permissionDeniedFor = rbac.ProcurementView
			return errApprovalPermissionDenied
		}

		// Separation of duties (doc 16): the person who raised it cannot be the
		// person who says yes - unless they hold the company's owner role, which
		// the specification treats as an informed exception, not an oversight.
		// Payroll runs used to be the exception to the exception because a CHECK
		// constraint made calculator self-approval impossible even for the owner;
		// that constraint is gone now and the owner exception applies uniformly.
		ownerMaySelfDecide := scope.RoleCode == "owner"
		if request.RequestedByUserID == scope.UserID && !ownerMaySelfDecide {
			return errApprovalSelfDecide
		}

		step, err := q.GetApprovalStep(ctx, db.GetApprovalStepParams{
			CompanyID: scope.CompanyID,
			RequestID: request.ID,
			StepOrder: request.CurrentStep,
		})
		if err != nil {
			return err
		}
		if step.Status != "pending" {
			return errApprovalNotPending
		}

		can, onBehalfOf, err := h.canDecideStep(ctx, q, scope, request, step)
		if err != nil {
			return err
		}
		if !can {
			return errApprovalNotYourStep
		}

		comment := sql.NullString{}
		if trimmed := strings.TrimSpace(req.Comment); trimmed != "" {
			comment = sql.NullString{String: trimmed, Valid: true}
		}
		if (decision == "rejected" || decision == "returned") && !comment.Valid {
			return errApprovalCommentRequired
		}

		if err := q.DecideApprovalStep(ctx, db.DecideApprovalStepParams{
			Status:                decision,
			ActedByUserID:         sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			Comment:               comment,
			ActedOnBehalfOfUserID: onBehalfOf,
			CompanyID:             scope.CompanyID,
			ID:                    step.ID,
		}); err != nil {
			return err
		}
		if comment.Valid {
			if err := q.InsertApprovalComment(ctx, db.InsertApprovalCommentParams{
				CompanyID: scope.CompanyID, RequestID: request.ID, StepID: sql.NullInt64{Int64: int64(step.ID), Valid: true},
				UserID: scope.UserID, Body: comment.String,
			}); err != nil {
				return err
			}
		}
		if err := q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
			CompanyID: scope.CompanyID, RequestID: request.ID,
			EventType:   "step_" + decision,
			ActorUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			Payload:     approvalEventPayload(onBehalfOf),
		}); err != nil {
			return err
		}

		steps, err := q.ListApprovalSteps(ctx, db.ListApprovalStepsParams{
			CompanyID: scope.CompanyID,
			RequestID: request.ID,
		})
		if err != nil {
			return err
		}

		if decision == "rejected" {
			finalStatus = "rejected"
			if err := q.UpdateApprovalRequestStep(ctx, db.UpdateApprovalRequestStepParams{
				CurrentStep: request.CurrentStep,
				Status:      "rejected",
				CompletedAt: sql.NullTime{Time: tenantNow(), Valid: true},
				CompanyID:   scope.CompanyID,
				ID:          request.ID,
			}); err != nil {
				return err
			}
			acted = request
			acted.Status = "rejected"
			if err := q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
				CompanyID: scope.CompanyID, RequestID: request.ID,
				EventType:   "rejected",
				ActorUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			}); err != nil {
				return err
			}
			return h.applyApprovalOutcome(ctx, q, acted, "rejected",
				sql.NullInt64{Int64: int64(scope.UserID), Valid: true}, "")
		}

		// Return for changes (doc 3.4): the third decision. The request ends
		// 'returned', the business row goes back to its editable state through
		// the same reset a cancellation performs, and a resubmission opens a
		// fresh chain.
		if decision == "returned" {
			finalStatus = "returned"
			if err := q.UpdateApprovalRequestStep(ctx, db.UpdateApprovalRequestStepParams{
				CurrentStep: request.CurrentStep,
				Status:      "returned",
				CompletedAt: sql.NullTime{Time: tenantNow(), Valid: true},
				CompanyID:   scope.CompanyID,
				ID:          request.ID,
			}); err != nil {
				return err
			}
			acted = request
			acted.Status = "returned"
			if err := q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
				CompanyID: scope.CompanyID, RequestID: request.ID,
				EventType:   "returned",
				ActorUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			}); err != nil {
				return err
			}
			if err := h.applyApprovalOutcome(ctx, q, acted, "returned",
				sql.NullInt64{Int64: int64(scope.UserID), Valid: true}, comment.String); err != nil {
				return err
			}
			if request.EntityType == ApprovalEntityPurchaseOrder && strings.TrimSpace(req.SwitchQuotationPublicID) != "" {
				return h.resourcingPurchaseOrderForApproval(ctx, q, scope.CompanyID,
					request.ID, request.EntityID, strings.TrimSpace(req.SwitchQuotationPublicID), scope.UserID)
			}
			return nil
		}

		isLast := request.CurrentStep >= int32(len(steps))
		if isLast {
			finalStatus = "approved"
			if err := q.UpdateApprovalRequestStep(ctx, db.UpdateApprovalRequestStepParams{
				CurrentStep: request.CurrentStep,
				Status:      "approved",
				CompletedAt: sql.NullTime{Time: tenantNow(), Valid: true},
				CompanyID:   scope.CompanyID,
				ID:          request.ID,
			}); err != nil {
				return err
			}
			acted = request
			acted.Status = "approved"
			if err := q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
				CompanyID: scope.CompanyID, RequestID: request.ID,
				EventType:   "approved",
				ActorUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			}); err != nil {
				return err
			}
			if request.EntityType == ApprovalEntityPurchaseOrder && strings.TrimSpace(req.SwitchQuotationPublicID) != "" {
				if err := h.resourcingPurchaseOrderForApproval(ctx, q, scope.CompanyID,
					request.ID, request.EntityID, strings.TrimSpace(req.SwitchQuotationPublicID), scope.UserID); err != nil {
					return err
				}
			}
			return h.applyApprovalOutcome(ctx, q, acted, "approved",
				sql.NullInt64{Int64: int64(scope.UserID), Valid: true}, "")
		}

		finalStatus = "pending"
		if err := q.UpdateApprovalRequestStep(ctx, db.UpdateApprovalRequestStepParams{
			CurrentStep: request.CurrentStep + 1,
			Status:      "pending",
			CompanyID:   scope.CompanyID,
			ID:          request.ID,
		}); err != nil {
			return err
		}
		acted = request
		return nil
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.Error())
			return
		}
		switch {
		case errors.Is(err, sql.ErrNoRows):
			httpx.WriteNotFound(w, "approval request")
		case errors.Is(err, errApprovalNotPending):
			httpx.WriteError(w, http.StatusConflict, "this approval has already been decided")
		case errors.Is(err, errApprovalNotYourStep):
			httpx.WriteForbidden(w, "this approval step")
		case errors.Is(err, errApprovalSelfDecide):
			httpx.WriteForbidden(w, "approving your own submission")
		case errors.Is(err, errApprovalCommentRequired):
			httpx.WriteBadRequest(w, "a rejection or return needs a comment")
		case errors.Is(err, errApprovalPermissionDenied):
			httpx.WriteForbidden(w, permissionDeniedFor)
		case errors.Is(err, errApprovalProjectScope):
			httpx.WriteForbidden(w, "membership in this project")
		case errors.Is(err, errBoqScheduleImpactInvalid):
			httpx.WriteError(w, http.StatusConflict, "the project completion date changed; review the schedule impact before approving this change order")
		default:
			slog.ErrorContext(ctx, "decide approval: transaction failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}

	h.auditOf(r, scope, ActionApprovalDecide, EntityApprovalReq, publicID(acted.PublicID),
		map[string]interface{}{"decision": decision, "entity_type": acted.EntityType})
	if finalStatus != "pending" && finalStatus != "" &&
		(acted.EntityType == ApprovalEntityPurchaseRequisition ||
			acted.EntityType == ApprovalEntityPayrollRun ||
			acted.EntityType == ApprovalEntityPayrollPayment) {
		h.notifyApprovalOutcome(ctx, scope, acted, finalStatus, req.Comment)
	}
	// A just-approved payroll run escalates to finance as a payroll_payment
	// request inside the same transaction; now that it has committed, email
	// the payment approvers frozen on its first step.
	if acted.EntityType == ApprovalEntityPayrollRun && finalStatus == "approved" {
		if latest, lerr := h.q.GetLatestApprovalRequestForEntity(ctx, db.GetLatestApprovalRequestForEntityParams{
			CompanyID:  scope.CompanyID,
			EntityType: sql.NullString{String: ApprovalEntityPayrollPayment, Valid: true},
			EntityID:   acted.EntityID,
		}); lerr == nil && latest.Status == "pending" {
			h.notifyApprovalRequested(ctx, scope, latest)
		}
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": finalStatus})
}

var (
	errApprovalNotPending       = errors.New("approval not pending")
	errApprovalNotYourStep      = errors.New("approval step belongs to another approver")
	errApprovalSelfDecide       = errors.New("cannot decide your own submission")
	errApprovalCommentRequired  = errors.New("rejection comment required")
	errApprovalPermissionDenied = errors.New("missing entity approval permission")
	errApprovalProjectScope     = errors.New("approval belongs to a project outside the caller's scope")
)

// ApproveDecision POST /v1/approvals/{public_id}/approve
func (h *ProjectsHandler) ApproveDecision(w http.ResponseWriter, r *http.Request) {
	h.decideApproval(w, r, "approved")
}

// RejectDecision POST /v1/approvals/{public_id}/reject
func (h *ProjectsHandler) RejectDecision(w http.ResponseWriter, r *http.Request) {
	h.decideApproval(w, r, "rejected")
}

// ReturnApprovalDecision POST /v1/approvals/{public_id}/return
// Sends the document back to the requester with a mandatory comment; the
// business row returns to its editable state and resubmission starts a new
// chain (doc 3.4 "return for changes").
func (h *ProjectsHandler) ReturnApprovalDecision(w http.ResponseWriter, r *http.Request) {
	h.decideApproval(w, r, "returned")
}

// approvalEventPayload records the delegation link on step events so the
// override and bottleneck reports can tell a delegated decision from a direct
// one. NULL payload when the approver acted for themselves.
func approvalEventPayload(onBehalfOf sql.NullInt64) json.RawMessage {
	if !onBehalfOf.Valid {
		return nil
	}
	payload, err := json.Marshal(map[string]interface{}{"on_behalf_of_user_id": onBehalfOf.Int64})
	if err != nil {
		return nil
	}
	return payload
}

// CancelApproval POST /v1/approvals/{public_id}/cancel
// Only the submitter may withdraw, and only while the request is pending: an
// approver who has already said yes has a decision to stand behind.
func (h *ProjectsHandler) CancelApproval(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}

	var canceled db.ApprovalRequest
	permissionDeniedFor := rbac.SiteRequestsCreate
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		stored, err := q.GetApprovalRequestByPublicID(ctx, db.GetApprovalRequestByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  idBytes,
		})
		if err != nil {
			return err
		}
		request, err := q.GetApprovalRequestForUpdate(ctx, db.GetApprovalRequestForUpdateParams{
			CompanyID: scope.CompanyID,
			ID:        stored.ID,
		})
		if err != nil {
			return err
		}
		if request.EntityType == ApprovalEntityTender {
			if !h.callerHas(ctx, rbac.TendersManage) && !h.callerHas(ctx, rbac.TendersApprove) {
				permissionDeniedFor = rbac.TendersManage
				return errApprovalPermissionDenied
			}
			if request.ProjectID.Valid {
				viewAll := int64(0)
				if h.callerHas(ctx, rbac.ProjectsViewAll) {
					viewAll = 1
				}
				if _, err := q.GetProjectByIDScoped(ctx, db.GetProjectByIDScopedParams{
					CompanyID: scope.CompanyID, ID: uint64(request.ProjectID.Int64),
					ViewAll: viewAll, UserID: scope.UserID,
				}); err != nil {
					if errors.Is(err, sql.ErrNoRows) {
						return errApprovalProjectScope
					}
					return err
				}
			}
		} else if request.EntityType == ApprovalEntitySiteRequest || request.EntityType == ApprovalEntitySiteReport {
			createPermission := rbac.SiteRequestsCreate
			if request.EntityType == ApprovalEntitySiteReport {
				createPermission = rbac.SiteReportsCreate
			}
			if !h.callerHas(ctx, rbac.SitesView) {
				permissionDeniedFor = rbac.SitesView
				return errApprovalPermissionDenied
			}
			if !h.callerHas(ctx, createPermission) && !h.callerHas(ctx, rbac.SiteRequestsApprove) {
				permissionDeniedFor = createPermission
				return errApprovalPermissionDenied
			}
			if !request.ProjectID.Valid {
				return errApprovalProjectScope
			}
			viewAll := int64(0)
			if h.callerHas(ctx, rbac.ProjectsViewAll) {
				viewAll = 1
			}
			if _, err := q.GetProjectByIDScoped(ctx, db.GetProjectByIDScopedParams{
				CompanyID: scope.CompanyID, ID: uint64(request.ProjectID.Int64),
				ViewAll: viewAll, UserID: scope.UserID,
			}); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return errApprovalProjectScope
				}
				return err
			}
		} else if request.EntityType == ApprovalEntityFleetFuelLog || request.EntityType == ApprovalEntityFleetMaintenanceLog {
			if !h.callerHas(ctx, rbac.FleetManage) {
				permissionDeniedFor = rbac.FleetManage
				return errApprovalPermissionDenied
			}
		} else if !h.callerHas(ctx, rbac.ProcurementView) {
			permissionDeniedFor = rbac.ProcurementView
			return errApprovalPermissionDenied
		}
		if request.RequestedByUserID != scope.UserID {
			return errApprovalNotYourStep
		}
		if request.Status != "pending" {
			return errApprovalNotPending
		}
		if err := q.CancelApprovalRequest(ctx, db.CancelApprovalRequestParams{
			CompanyID: scope.CompanyID,
			ID:        request.ID,
		}); err != nil {
			return err
		}
		canceled = request
		// The business row must leave its submitted state too - the outcome
		// callback puts it back to draft so the submitter can re-edit.
		return h.applyApprovalOutcome(ctx, q, canceled, "cancelled", sql.NullInt64{}, "")
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			httpx.WriteNotFound(w, "approval request")
		case errors.Is(err, errApprovalNotPending):
			httpx.WriteError(w, http.StatusConflict, "only a pending approval can be cancelled")
		case errors.Is(err, errApprovalNotYourStep):
			httpx.WriteForbidden(w, "cancelling this approval")
		case errors.Is(err, errApprovalPermissionDenied):
			httpx.WriteForbidden(w, permissionDeniedFor)
		case errors.Is(err, errApprovalProjectScope):
			httpx.WriteForbidden(w, "membership in this project")
		default:
			slog.ErrorContext(ctx, "cancel approval: transaction failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}

	h.auditOf(r, scope, ActionApprovalDecide, EntityApprovalReq, publicID(canceled.PublicID),
		map[string]interface{}{"decision": "cancelled"})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

// --- Inbox and detail ---------------------------------------------------------

// ListApprovalInbox GET /v1/approvals/inbox
func (h *ProjectsHandler) ListApprovalInbox(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	// Callers without procurement.view only see the entity families their own
	// permissions cover: site approvers get the site flows, tender approvers
	// get tenders, payroll approvers get payroll runs, and somebody holding
	// several gets all of them. The step match in the query is still what
	// decides whether an item is actionable.
	var allowed []string
	if h.callerHas(ctx, rbac.TendersView) || h.callerHas(ctx, rbac.TendersManage) || h.callerHas(ctx, rbac.TendersApprove) {
		allowed = append(allowed, ApprovalEntityTender)
		if h.callerHas(ctx, rbac.SitesView) {
			allowed = append(allowed, ApprovalEntitySiteRequest, ApprovalEntitySiteReport)
		}
	} else if h.callerHas(ctx, rbac.SitesView) {
		allowed = append(allowed, ApprovalEntitySiteRequest, ApprovalEntitySiteReport)
	}
	if h.callerHas(ctx, rbac.HRPayrollApprove) {
		allowed = append(allowed, ApprovalEntityPayrollRun)
	}
	if h.callerHas(ctx, rbac.HRPayrollPay) {
		allowed = append(allowed, ApprovalEntityPayrollPayment)
	}
	if h.callerHas(ctx, rbac.BOQApprove) {
		allowed = append(allowed, ApprovalEntityBOQRevision)
	}
	if h.callerHas(ctx, rbac.FleetView) {
		allowed = append(allowed, ApprovalEntityFleetFuelLog, ApprovalEntityFleetMaintenanceLog)
	}
	var entityTypes sql.NullString
	switch {
	case h.callerHas(ctx, rbac.ProcurementView):
		// nil: every entity type
	case len(allowed) > 0:
		entityTypes = sql.NullString{String: strings.Join(allowed, ","), Valid: true}
	default:
		httpx.WriteForbidden(w, rbac.SitesView)
		return
	}
	viewAllProjects := int64(0)
	if h.callerHas(ctx, rbac.ProjectsViewAll) {
		viewAllProjects = 1
	}
	rows, err := h.q.ListApprovalInbox(ctx, db.ListApprovalInboxParams{
		CompanyID:   scope.CompanyID,
		EntityTypes: entityTypes,
		UserID:      sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		RoleID:      sql.NullInt64{Int64: int64(scope.RoleID), Valid: true},
		Limit:       int32(page.Limit), Offset: int32(page.Offset),
		ViewAllProjects: viewAllProjects,
	})
	if err != nil {
		slog.ErrorContext(ctx, "approval inbox: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	type inboxView struct {
		PublicID    string `json:"public_id"`
		EntityType  string `json:"entity_type"`
		ProjectID   any    `json:"project_id"`
		Amount      string `json:"amount"`
		CurrentStep int32  `json:"current_step"`
		StepOrder   int32  `json:"step_order"`
		Requester   string `json:"requester_name"`
		CreatedAt   string `json:"created_at"`
	}
	out := make([]inboxView, 0, len(rows))
	for _, row := range rows {
		out = append(out, inboxView{
			PublicID:    publicID(row.RequestPublicID),
			EntityType:  row.EntityType,
			ProjectID:   nullInt(row.ProjectID),
			Amount:      row.Amount,
			CurrentStep: row.CurrentStep,
			StepOrder:   row.StepOrder,
			Requester:   row.RequesterName,
			CreatedAt:   timeRFC3339(row.CreatedAt),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"approvals": out})
}

// GetApprovalRequest GET /v1/approvals/{public_id}
// resolveApprovalEntity returns the public id and a human description of the
// record an approval request is about, so the inbox preview can show what is
// actually being approved.
func (h *ProjectsHandler) resolveApprovalEntity(ctx context.Context, companyID uint64, entityType string, entityID uint64) (string, string) {
	switch entityType {
	case ApprovalEntityBOQRevision:
		if revision, err := h.q.GetBoqRevision(ctx, db.GetBoqRevisionParams{CompanyID: companyID, ID: entityID}); err == nil {
			if boq, err := h.q.GetBoq(ctx, db.GetBoqParams{CompanyID: companyID, ID: revision.BoqID}); err == nil {
				return publicID(revision.PublicID), fmt.Sprintf("%s — change order revision %d", boq.Name, revision.RevisionNumber)
			}
		}
	case ApprovalEntityPurchaseRequisition:
		if row, err := h.q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{CompanyID: companyID, ID: entityID}); err == nil {
			return publicID(row.PublicID), fmt.Sprintf("%s — %s", row.RequisitionNumber, row.Purpose)
		}
	case ApprovalEntitySiteRequest:
		if row, err := h.q.GetSiteRequestByID(ctx, db.GetSiteRequestByIDParams{CompanyID: companyID, ID: entityID}); err == nil {
			return publicID(row.PublicID), fmt.Sprintf("%s — %s", row.RequestNumber, row.Title)
		}
	case ApprovalEntityMaterialRequest:
		if row, err := h.q.GetMaterialRequest(ctx, db.GetMaterialRequestParams{CompanyID: companyID, ID: entityID}); err == nil {
			return publicID(row.PublicID), fmt.Sprintf("%s — %s", row.RequestNumber, nullStrStr(row.Reason))
		}
	case ApprovalEntityPurchaseOrder:
		if row, err := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{CompanyID: companyID, ID: entityID}); err == nil {
			return publicID(row.PublicID), fmt.Sprintf("%s — %s order", row.PoNumber, row.OrderType)
		}
	case ApprovalEntityTender:
		if row, err := h.q.GetTenderByID(ctx, db.GetTenderByIDParams{CompanyID: companyID, ID: entityID}); err == nil {
			return publicID(row.PublicID), fmt.Sprintf("%s — %s", row.TenderNumber, row.Title)
		}
	case ApprovalEntityPayrollRun, ApprovalEntityPayrollPayment:
		if run, err := h.q.GetPayrollRun(ctx, db.GetPayrollRunParams{CompanyID: companyID, ID: entityID}); err == nil {
			suffix := ""
			if entityType == ApprovalEntityPayrollPayment {
				suffix = " · payment"
			}
			return publicID(run.PublicID), fmt.Sprintf("%s — %s · %s to %s%s",
				run.RunNumber, run.PayGroupName,
				run.PeriodStart.Format("2006-01-02"), run.PeriodEnd.Format("2006-01-02"), suffix)
		}
	case ApprovalEntityFleetFuelLog:
		if row, err := h.q.GetFuelLogByID(ctx, db.GetFuelLogByIDParams{CompanyID: companyID, ID: entityID}); err == nil {
			reg := ""
			if vehicle, verr := h.q.GetVehicleByID(ctx, db.GetVehicleByIDParams{CompanyID: companyID, ID: row.VehicleID}); verr == nil {
				reg = vehicle.RegistrationNumber
			}
			return publicID(row.PublicID), fmt.Sprintf("%s — fuel · %s · MWK %s", row.LogNumber, reg, row.TotalCost)
		}
	case ApprovalEntityFleetMaintenanceLog:
		if row, err := h.q.GetMaintenanceLogByID(ctx, db.GetMaintenanceLogByIDParams{CompanyID: companyID, ID: entityID}); err == nil {
			reg := ""
			if vehicle, verr := h.q.GetVehicleByID(ctx, db.GetVehicleByIDParams{CompanyID: companyID, ID: row.VehicleID}); verr == nil {
				reg = vehicle.RegistrationNumber
			}
			return publicID(row.PublicID), fmt.Sprintf("%s — %s · %s · MWK %s", row.LogNumber, row.MaintenanceType, reg, row.Cost)
		}
	}
	return "", entityType
}

type approvalEntityLine struct {
	Description   string  `json:"description"`
	Quantity      string  `json:"quantity"`
	UnitCode      string  `json:"unit_code"`
	EstimatedRate *string `json:"estimated_rate"`
	LineTotal     string  `json:"line_total"`
}

// approvalEntityLines returns the itemised content of the record under
// approval so the preview shows what is actually being approved.
func (h *ProjectsHandler) approvalEntityLines(ctx context.Context, companyID uint64, entityType string, entityID uint64) []approvalEntityLine {
	out := []approvalEntityLine{}
	switch entityType {
	case ApprovalEntityPurchaseRequisition:
		lines, err := h.q.ListPurchaseRequisitionLines(ctx, db.ListPurchaseRequisitionLinesParams{
			CompanyID: companyID, RequisitionID: entityID,
		})
		if err != nil {
			return out
		}
		for _, l := range lines {
			var rate *string
			var total string
			if l.EstimatedRate.Valid {
				rate = &l.EstimatedRate.String
				qty, qerr := decimal.NewFromString(l.Quantity)
				r, rerr := decimal.NewFromString(l.EstimatedRate.String)
				if qerr == nil && rerr == nil {
					total = qty.Mul(r).StringFixed(2)
				}
			}
			unitCode := ""
			if l.UnitCode.Valid {
				unitCode = l.UnitCode.String
			}
			out = append(out, approvalEntityLine{
				Description: l.Description, Quantity: l.Quantity,
				UnitCode: unitCode, EstimatedRate: rate, LineTotal: total,
			})
		}
	case ApprovalEntitySiteRequest:
		items, err := h.q.ListSiteRequestItems(ctx, db.ListSiteRequestItemsParams{
			CompanyID: companyID, RequestID: entityID,
		})
		if err != nil {
			return out
		}
		for _, it := range items {
			out = append(out, approvalEntityLine{
				Description: it.Description, Quantity: it.Quantity, UnitCode: it.UnitCode,
			})
		}
	case ApprovalEntityPurchaseOrder:
		lines, err := h.q.ListPurchaseOrderLines(ctx, db.ListPurchaseOrderLinesParams{
			CompanyID: companyID, PoID: entityID,
		})
		if err != nil {
			return out
		}
		for _, l := range lines {
			unitCode := ""
			if l.UnitCode.Valid {
				unitCode = l.UnitCode.String
			}
			out = append(out, approvalEntityLine{
				Description: l.Description, Quantity: l.Quantity,
				UnitCode: unitCode, EstimatedRate: &l.UnitPrice, LineTotal: l.LineTotal,
			})
		}
	case ApprovalEntityPayrollRun, ApprovalEntityPayrollPayment:
		items, err := h.q.ListPayrollRunItems(ctx, db.ListPayrollRunItemsParams{
			CompanyID: companyID, RunID: entityID,
		})
		if err != nil {
			return out
		}
		for _, it := range items {
			gross := it.GrossPay
			out = append(out, approvalEntityLine{
				Description:   it.EmployeeName,
				Quantity:      "1",
				UnitCode:      "employee",
				EstimatedRate: &gross,
				LineTotal:     it.NetPay,
			})
		}
	}
	return out
}

// approvalSourcingContext assembles the procurement story behind a purchase
// order approval: which RFQ it came from, which quotation won, who else bid,
// whether the winner was the lowest price, and the quotation documents filed.
func (h *ProjectsHandler) approvalSourcingContext(ctx context.Context, companyID uint64, po db.PurchaseOrder) *sourcingContextView {
	if !po.RfqID.Valid {
		return nil
	}
	rfqID := uint64(po.RfqID.Int64)
	rfq, err := h.q.GetRfq(ctx, db.GetRfqParams{CompanyID: companyID, ID: rfqID})
	if err != nil {
		return nil
	}
	view := &sourcingContextView{
		RfqNumber:   rfq.RfqNumber,
		RfqPublicID: publicID(rfq.PublicID),
		Documents:   []sourcingDocView{},
		Lines:       []sourcingLineView{},
		Quotations:  []sourcingQuoteView{},
	}
	view.Workflow.PoNumber = po.PoNumber
	view.Workflow.PoPublicID = publicID(po.PublicID)
	if po.RequisitionID.Valid {
		req, err := h.q.GetPurchaseRequisition(ctx, db.GetPurchaseRequisitionParams{
			CompanyID: companyID, ID: uint64(po.RequisitionID.Int64),
		})
		if err == nil {
			view.Workflow.RequisitionNumber = req.RequisitionNumber
			view.Workflow.RequisitionPublicID = publicID(req.PublicID)
			if req.SiteRequestID.Valid {
				sr, sErr := h.q.GetSiteRequestByID(ctx, db.GetSiteRequestByIDParams{
					CompanyID: companyID, ID: uint64(req.SiteRequestID.Int64),
				})
				if sErr == nil {
					view.Workflow.SiteRequestNumber = sr.RequestNumber
					view.Workflow.SiteRequestPublicID = publicID(sr.PublicID)
					// Look up the site name from project_sites via the site_id on the request
					if site, siteErr := h.q.GetProjectSite(ctx, db.GetProjectSiteParams{
						CompanyID: companyID, ID: sr.SiteID,
					}); siteErr == nil {
						view.Workflow.SiteName = site.Name
					}
				}
			}
		}
	}
	if rfq.AwardNote.Valid {
		view.AwardNote = rfq.AwardNote.String
	}

	quotations, err := h.q.ListQuotationsForRfq(ctx, db.ListQuotationsForRfqParams{
		CompanyID: companyID, RfqID: rfqID,
	})
	if err != nil {
		return view
	}
	supplierByQuote := make(map[uint64]string, len(quotations))
	var winner *db.ListQuotationsForRfqRow
	for i := range quotations {
		qt := &quotations[i]
		supplierByQuote[qt.ID] = qt.SupplierName
		if po.QuotationID.Valid && qt.ID == uint64(po.QuotationID.Int64) {
			winner = qt
		}
		if qt.DocumentID.Valid {
			if doc, derr := h.q.GetDocumentByID(ctx, db.GetDocumentByIDParams{
				CompanyID: companyID, ID: uint64(qt.DocumentID.Int64),
			}); derr == nil {
				view.Documents = append(view.Documents, sourcingDocView{
					PublicID: publicID(doc.PublicID), Title: doc.Title,
					SupplierName: qt.SupplierName, QuotationNumber: qt.QuotationNumber,
					Awarded: po.QuotationID.Valid && qt.ID == uint64(po.QuotationID.Int64),
				})
			}
		}
		view.Quotations = append(view.Quotations, sourcingQuoteView{
			PublicID: publicID(qt.PublicID), QuotationNumber: qt.QuotationNumber,
			SupplierName: qt.SupplierName, Total: qt.Total, Currency: qt.Currency,
			Awarded: po.QuotationID.Valid && qt.ID == uint64(po.QuotationID.Int64),
		})
	}
	if winner != nil {
		view.SupplierName = winner.SupplierName
		view.QuotationNumber = winner.QuotationNumber
		view.QuotationPublicID = publicID(winner.PublicID)
		view.QuotationTotal = winner.Total
		view.Currency = winner.Currency
	}

	rfqLines, err := h.q.ListRfqLines(ctx, db.ListRfqLinesParams{CompanyID: companyID, RfqID: rfqID})
	if err != nil {
		return view
	}
	quoteLines, err := h.q.ListQuotationLinesForRfq(ctx, db.ListQuotationLinesForRfqParams{
		CompanyID: companyID, RfqID: rfqID,
	})
	if err != nil {
		return view
	}
	byRfqLine := make(map[uint64][]db.QuotationLine, len(rfqLines))
	for _, ql := range quoteLines {
		byRfqLine[ql.RfqLineID] = append(byRfqLine[ql.RfqLineID], ql)
	}
	for _, l := range rfqLines {
		cells := byRfqLine[l.ID]
		if len(cells) == 0 {
			continue
		}
		lowest := cells[0]
		var selected *db.QuotationLine
		bidders := make([]sourcingBidView, 0, len(cells))
		for i := range cells {
			if decVal(cells[i].UnitPrice).LessThan(decVal(lowest.UnitPrice)) {
				lowest = cells[i]
			}
			if cells[i].IsSelected {
				selected = &cells[i]
			}
		}
		for i := range cells {
			bidders = append(bidders, sourcingBidView{
				SupplierName: supplierByQuote[cells[i].QuotationID],
				Price:        cells[i].UnitPrice,
				Awarded:      cells[i].IsSelected,
			})
		}
		if selected == nil {
			selected = &lowest
		}
		unitCode := ""
		if l.UnitCode.Valid {
			unitCode = l.UnitCode.String
		}
		view.Lines = append(view.Lines, sourcingLineView{
			Description: l.Description, Quantity: l.Quantity, UnitCode: unitCode,
			WinnerName:  supplierByQuote[selected.QuotationID],
			WinnerPrice: selected.UnitPrice,
			LowestName:  supplierByQuote[lowest.QuotationID],
			LowestPrice: lowest.UnitPrice,
			IsLowestWon: decVal(selected.UnitPrice).Equal(decVal(lowest.UnitPrice)),
			Bidders:     bidders,
		})
	}
	return view
}

type sourcingDocView struct {
	PublicID        string `json:"public_id"`
	Title           string `json:"title"`
	SupplierName    string `json:"supplier_name"`
	QuotationNumber string `json:"quotation_number"`
	Awarded         bool   `json:"awarded"`
}

type sourcingBidView struct {
	SupplierName string `json:"supplier_name"`
	Price        string `json:"price"`
	Awarded      bool   `json:"awarded"`
}

type sourcingQuoteView struct {
	PublicID        string `json:"public_id"`
	QuotationNumber string `json:"quotation_number"`
	SupplierName    string `json:"supplier_name"`
	Total           string `json:"total"`
	Currency        string `json:"currency"`
	Awarded         bool   `json:"awarded"`
}

type sourcingLineView struct {
	Description string            `json:"description"`
	Quantity    string            `json:"quantity"`
	UnitCode    string            `json:"unit_code"`
	WinnerName  string            `json:"winner_name"`
	WinnerPrice string            `json:"winner_price"`
	LowestName  string            `json:"lowest_name"`
	LowestPrice string            `json:"lowest_price"`
	IsLowestWon bool              `json:"is_lowest_won"`
	Bidders     []sourcingBidView `json:"bidders"`
}

type sourcingContextView struct {
	RfqNumber         string              `json:"rfq_number"`
	RfqPublicID       string              `json:"rfq_public_id"`
	AwardNote         string              `json:"award_note"`
	SupplierName      string              `json:"supplier_name"`
	QuotationNumber   string              `json:"quotation_number"`
	QuotationPublicID string              `json:"quotation_public_id"`
	QuotationTotal    string              `json:"quotation_total"`
	Currency          string              `json:"currency"`
	Documents         []sourcingDocView   `json:"documents"`
	Lines             []sourcingLineView  `json:"lines"`
	Quotations        []sourcingQuoteView `json:"quotations"`
	Workflow          struct {
		SiteRequestNumber   string `json:"site_request_number,omitempty"`
		SiteRequestPublicID string `json:"site_request_public_id,omitempty"`
		SiteName            string `json:"site_name,omitempty"`
		RequisitionNumber   string `json:"requisition_number,omitempty"`
		RequisitionPublicID string `json:"requisition_public_id,omitempty"`
		PoNumber            string `json:"po_number,omitempty"`
		PoPublicID          string `json:"po_public_id,omitempty"`
	} `json:"workflow"`
}

// resourcingPurchaseOrderForApproval re-points a purchase order at a different
// quotation the approver picked. The order's lines are rebuilt from that
// quotation, totals recomputed, and the switch is written to the approval
// trail so the change of supplier is never silent. This can be called during
// approval (switch before issue) or return (switch for resubmission).
func (h *ProjectsHandler) resourcingPurchaseOrderForApproval(ctx context.Context, q *db.Queries,
	companyID, requestID, poID uint64, quotationPublicID string, userID uint64) error {
	po, err := q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{CompanyID: companyID, ID: poID})
	if err != nil {
		return err
	}
	if po.Status != "returned" && po.Status != "draft" && po.Status != "pending_approval" {
		return fmt.Errorf("purchase order is %s; only a returned, draft, or pending_approval order can be re-sourced", po.Status)
	}
	quoteID, ok := parsePublicIDBytes(quotationPublicID)
	if !ok {
		return fmt.Errorf("invalid quotation public_id")
	}
	newQuote, err := q.GetQuotationByPublicID(ctx, db.GetQuotationByPublicIDParams{
		CompanyID: companyID, PublicID: quoteID,
	})
	if err != nil {
		return fmt.Errorf("quotation not found")
	}
	if po.RfqID.Valid && newQuote.RfqID != uint64(po.RfqID.Int64) {
		return fmt.Errorf("that quotation belongs to a different enquiry")
	}
	if po.QuotationID.Valid && newQuote.ID == uint64(po.QuotationID.Int64) {
		return fmt.Errorf("that quotation is already the selected supplier")
	}

	// Supplier names for the audit trail.
	names := map[uint64]string{}
	if po.RfqID.Valid {
		if quotations, qerr := q.ListQuotationsForRfq(ctx, db.ListQuotationsForRfqParams{
			CompanyID: companyID, RfqID: uint64(po.RfqID.Int64),
		}); qerr == nil {
			for _, qt := range quotations {
				names[qt.ID] = qt.SupplierName
			}
		}
	}
	oldName := "previous supplier"
	if po.QuotationID.Valid {
		if n, seen := names[uint64(po.QuotationID.Int64)]; seen {
			oldName = n
		}
	}
	newName := names[newQuote.ID]
	if newName == "" {
		newName = "selected supplier"
	}

	quoteLines, err := q.ListQuotationLines(ctx, db.ListQuotationLinesParams{
		CompanyID: companyID, QuotationID: newQuote.ID,
	})
	if err != nil {
		return err
	}
	if len(quoteLines) == 0 {
		return fmt.Errorf("the selected quotation has no priced lines")
	}
	rfqLineByID := map[uint64]db.ListRfqLinesRow{}
	if po.RfqID.Valid {
		if rfqLines, rerr := q.ListRfqLines(ctx, db.ListRfqLinesParams{
			CompanyID: companyID, RfqID: uint64(po.RfqID.Int64),
		}); rerr == nil {
			for _, l := range rfqLines {
				rfqLineByID[l.ID] = l
			}
		}
	}

	if err := q.DeletePurchaseOrderLines(ctx, db.DeletePurchaseOrderLinesParams{
		CompanyID: companyID, PoID: poID,
	}); err != nil {
		return err
	}

	subtotal := decimal.Zero
	vatTotal := decimal.Zero
	grandTotal := decimal.Zero
	for i, ql := range quoteLines {
		rfqLine, hasRfq := rfqLineByID[ql.RfqLineID]
		description := ql.RfqLineDescription
		unitID := uint64(0)
		if hasRfq {
			description = rfqLine.Description
			unitID = rfqLine.UnitID
		}
		if unitID == 0 {
			return fmt.Errorf("line %d has no unit of measure", i+1)
		}
		lineTotal := decVal(ql.LineTotal)
		vatRate := decVal(ql.VatRate)
		net := lineTotal
		if vatRate.IsPositive() {
			net = lineTotal.Div(decimal.NewFromInt(1).Add(vatRate.Div(decimal.NewFromInt(100))))
		}
		subtotal = subtotal.Add(net)
		vatTotal = vatTotal.Add(lineTotal.Sub(net))
		grandTotal = grandTotal.Add(lineTotal)
		var reqLine, catalogItem sql.NullInt64
		if hasRfq {
			reqLine = rfqLine.RequisitionLineID
			catalogItem = rfqLine.CatalogItemID
		}
		if _, err := q.InsertPurchaseOrderLine(ctx, db.InsertPurchaseOrderLineParams{
			CompanyID: companyID, PoID: poID, LineNo: int32(i + 1),
			BudgetLineID:      sql.NullInt64{},
			RequisitionLineID: reqLine,
			QuotationLineID:   sql.NullInt64{Int64: int64(ql.ID), Valid: true},
			CatalogItemID:     catalogItem,
			Description:       description,
			UnitID:            unitID,
			Quantity:          ql.Quantity,
			UnitPrice:         ql.UnitPrice,
			DiscountPercent:   "0",
			VatRate:           ql.VatRate,
			LineTotal:         ql.LineTotal,
			RequiredDate:      sql.NullTime{Time: po.RequiredDate.Time, Valid: po.RequiredDate.Valid},
		}); err != nil {
			return err
		}
	}

	newSupplierID := newQuote.SupplierID
	if err := q.ResourcingPurchaseOrder(ctx, db.ResourcingPurchaseOrderParams{
		SupplierID:       newSupplierID,
		QuotationID:      sql.NullInt64{Int64: int64(newQuote.ID), Valid: true},
		Currency:         newQuote.Currency,
		ExchangeRate:     newQuote.ExchangeRate,
		PaymentTermsDays: newQuote.PaymentTermsDays,
		CompanyID:        companyID,
		ID:               poID,
	}); err != nil {
		return err
	}
	if err := q.SetPurchaseOrderTotals(ctx, db.SetPurchaseOrderTotalsParams{
		Subtotal:        subtotal.StringFixed(2),
		DiscountAmount:  "0",
		VatAmount:       vatTotal.StringFixed(2),
		TotalAmount:     grandTotal.StringFixed(2),
		TotalAmountBase: grandTotal.StringFixed(2),
		CompanyID:       companyID,
		ID:              poID,
	}); err != nil {
		return err
	}

	// Tracking: comment + event on the approval request.
	body := fmt.Sprintf("Supplier switched from %s to %s by the approver.", oldName, newName)
	if err := q.InsertApprovalComment(ctx, db.InsertApprovalCommentParams{
		CompanyID: companyID, RequestID: requestID,
		StepID: sql.NullInt64{}, UserID: userID, Body: body,
	}); err != nil {
		return err
	}
	return q.InsertApprovalEvent(ctx, db.InsertApprovalEventParams{
		CompanyID: companyID, RequestID: requestID,
		EventType:   "supplier_switched",
		ActorUserID: sql.NullInt64{Int64: int64(userID), Valid: true},
		Payload:     json.RawMessage(fmt.Sprintf(`{"from_supplier":%q,"to_supplier":%q,"quotation_public_id":%q}`, oldName, newName, quotationPublicID)),
	})
}

func parsePublicIDBytes(raw string) ([]byte, bool) {
	id, err := db.UUIDBytes(strings.TrimSpace(raw))
	if err != nil {
		return nil, false
	}
	return id, true
}

func (h *ProjectsHandler) GetApprovalRequest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	request, err := h.q.GetApprovalRequestByPublicID(ctx, db.GetApprovalRequestByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "approval request")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if request.EntityType == ApprovalEntitySiteRequest || request.EntityType == ApprovalEntitySiteReport {
		if !h.callerHas(ctx, rbac.SitesView) {
			httpx.WriteForbidden(w, rbac.SitesView)
			return
		}
		if request.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(request.ProjectID.Int64)) {
			return
		}
	} else if request.EntityType == ApprovalEntityTender {
		if !h.callerHas(ctx, rbac.TendersView) && !h.callerHas(ctx, rbac.TendersManage) && !h.callerHas(ctx, rbac.TendersApprove) {
			httpx.WriteForbidden(w, rbac.TendersView)
			return
		}
		if request.ProjectID.Valid && !h.callerHas(ctx, rbac.ProjectsViewAll) && !h.canSeeProject(ctx, w, scope, uint64(request.ProjectID.Int64)) {
			return
		}
	} else if request.EntityType == ApprovalEntityPayrollRun {
		if !h.callerHas(ctx, rbac.HRPayrollView) && !h.callerHas(ctx, rbac.HRPayrollApprove) {
			httpx.WriteForbidden(w, rbac.HRPayrollView)
			return
		}
	} else if request.EntityType == ApprovalEntityPayrollPayment {
		if !h.callerHas(ctx, rbac.HRPayrollView) && !h.callerHas(ctx, rbac.HRPayrollPay) {
			httpx.WriteForbidden(w, rbac.HRPayrollView)
			return
		}
	} else if !h.callerHas(ctx, rbac.ProcurementView) {
		httpx.WriteForbidden(w, rbac.ProcurementView)
		return
	}
	steps, err := h.q.ListApprovalSteps(ctx, db.ListApprovalStepsParams{
		CompanyID: scope.CompanyID,
		RequestID: request.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	stepViews := make([]approvalStepView, 0, len(steps))
	for _, s := range steps {
		stepViews = append(stepViews, approvalStepToView(s))
	}

	comments, err := h.q.ListApprovalComments(ctx, db.ListApprovalCommentsParams{
		CompanyID: scope.CompanyID, RequestID: request.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type commentView struct {
		ID         uint64 `json:"id"`
		StepID     any    `json:"step_id"`
		AuthorName string `json:"author_name"`
		Body       string `json:"body"`
		CreatedAt  string `json:"created_at"`
	}
	commentViews := make([]commentView, 0, len(comments))
	for _, c := range comments {
		commentViews = append(commentViews, commentView{
			ID: c.ID, StepID: nullInt(c.StepID), AuthorName: c.AuthorName,
			Body: c.Body, CreatedAt: timeRFC3339(c.CreatedAt),
		})
	}

	events, err := h.q.ListApprovalEvents(ctx, db.ListApprovalEventsParams{
		CompanyID: scope.CompanyID, RequestID: request.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	type eventView struct {
		EventType string `json:"event_type"`
		ActorName string `json:"actor_name,omitempty"`
		CreatedAt string `json:"created_at"`
	}
	eventViews := make([]eventView, 0, len(events))
	for _, e := range events {
		actorName := ""
		if e.ActorUserID.Valid {
			if u, uerr := h.q.GetUserByID(ctx, uint64(e.ActorUserID.Int64)); uerr == nil {
				actorName = strings.TrimSpace(u.FirstName + " " + u.LastName)
			}
		}
		eventViews = append(eventViews, eventView{
			EventType: e.EventType, ActorName: actorName, CreatedAt: timeRFC3339(e.CreatedAt),
		})
	}

	snapshotHash := ""
	if snap, serr := h.q.GetApprovalSnapshotByRequest(ctx, db.GetApprovalSnapshotByRequestParams{
		CompanyID: scope.CompanyID, RequestID: request.ID,
	}); serr == nil {
		snapshotHash = snap.Sha256
	}

	requesterName := ""
	if u, uerr := h.q.GetUserByID(ctx, request.RequestedByUserID); uerr == nil {
		requesterName = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	entityPublicID, entityDesc := h.resolveApprovalEntity(ctx, scope.CompanyID, request.EntityType, request.EntityID)
	entityLines := h.approvalEntityLines(ctx, scope.CompanyID, request.EntityType, request.EntityID)
	var entityContext interface{}
	var changeOrderContext interface{}
	if request.EntityType == ApprovalEntityBOQRevision {
		if revision, err := h.q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
			CompanyID: scope.CompanyID, ID: request.EntityID,
		}); err != nil {
			slog.ErrorContext(ctx, "approval detail: change order revision lookup failed", "request_id", request.ID, "error", err)
			httpx.WriteInternalError(w)
			return
		} else {
			details := map[string]interface{}{
				"revision_number":      revision.RevisionNumber,
				"reason":               nullStr(revision.Reason),
				"variation_reference":  nullStr(revision.VariationReference),
				"effective_date":       nullDate(revision.EffectiveDate),
				"schedule_impact_days": revision.ScheduleImpactDays,
			}
			if h.showBoqRates(ctx) && revision.CostImpact.Valid {
				details["cost_impact"] = revision.CostImpact.String
				details["proposed_total_excl_vat"] = revision.TotalExclVat
			}
			boq, err := h.q.GetBoq(ctx, db.GetBoqParams{
				CompanyID: scope.CompanyID, ID: revision.BoqID,
			})
			if err != nil {
				slog.ErrorContext(ctx, "approval detail: change order BOQ lookup failed", "request_id", request.ID, "error", err)
				httpx.WriteInternalError(w)
				return
			}
			details["currency"] = boq.Currency
			changeOrderContext = details
		}
	}
	if request.EntityType == ApprovalEntityPurchaseOrder {
		if po, perr := h.q.GetPurchaseOrder(ctx, db.GetPurchaseOrderParams{
			CompanyID: scope.CompanyID, ID: request.EntityID,
		}); perr == nil {
			entityContext = h.approvalSourcingContext(ctx, scope.CompanyID, po)
		}
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"public_id":            publicID(request.PublicID),
		"entity_type":          request.EntityType,
		"entity_id":            request.EntityID,
		"entity_public_id":     entityPublicID,
		"entity_description":   entityDesc,
		"entity_lines":         entityLines,
		"entity_context":       entityContext,
		"change_order_context": changeOrderContext,
		"requested_by_name":    requesterName,
		"project_id":           nullInt(request.ProjectID),
		"amount":               request.Amount,
		"status":               request.Status,
		"current_step":         request.CurrentStep,
		"requested_by_user_id": request.RequestedByUserID,
		"created_at":           timeRFC3339(request.CreatedAt),
		"completed_at":         nullTimeRFC3339(request.CompletedAt),
		"steps":                stepViews,
		"comments":             commentViews,
		"events":               eventViews,
		"snapshot_sha256":      snapshotHash,
	})
}

// --- Approval rules (procurement settings) ------------------------------------

type approvalRuleView struct {
	PublicID            string `json:"public_id"`
	EntityType          string `json:"entity_type"`
	AmountFrom          string `json:"amount_from"`
	AmountTo            any    `json:"amount_to"`
	StepOrder           int32  `json:"step_order"`
	ApproverKind        string `json:"approver_kind"`
	ApproverRoleID      any    `json:"approver_role_id"`
	ApproverRoleName    any    `json:"approver_role_name"`
	ApproverUserID      any    `json:"approver_user_id"`
	ApproverProjectRole any    `json:"approver_project_role"`
	IsActive            bool   `json:"is_active"`
}

// ListApprovalRules GET /v1/approval-rules?entity_type=
func (h *ProjectsHandler) ListApprovalRules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var entityType sql.NullString
	if raw := strings.TrimSpace(first(r.URL.Query(), "entity_type")); raw != "" {
		if !knownApprovalEntities[raw] {
			httpx.WriteBadRequest(w, "unknown entity_type")
			return
		}
		entityType = sql.NullString{String: raw, Valid: true}
	}

	rows, err := h.q.ListApprovalRules(ctx, db.ListApprovalRulesParams{
		CompanyID:  scope.CompanyID,
		EntityType: entityType,
	})
	if err != nil {
		slog.ErrorContext(ctx, "approval rules: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	out := make([]approvalRuleView, 0, len(rows))
	for _, rule := range rows {
		out = append(out, approvalRuleView{
			PublicID:            publicID(rule.PublicID),
			EntityType:          rule.EntityType,
			AmountFrom:          rule.AmountFrom,
			AmountTo:            nullStr(rule.AmountTo),
			StepOrder:           rule.StepOrder,
			ApproverKind:        rule.ApproverKind,
			ApproverRoleID:      nullInt(rule.ApproverRoleID),
			ApproverRoleName:    strings.TrimSpace(rule.ApproverRoleName),
			ApproverUserID:      nullInt(rule.ApproverUserID),
			ApproverProjectRole: nullStr(rule.ApproverProjectRole),
			IsActive:            rule.IsActive,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"rules": out})
}

type approvalRuleRequest struct {
	EntityType      string `json:"entity_type"`
	AmountFrom      string `json:"amount_from"`
	AmountTo        string `json:"amount_to"`
	StepOrder       int32  `json:"step_order"`
	ApproverKind    string `json:"approver_kind"`
	ApproverRoleID  string `json:"approver_role_public_id"`
	ApproverUserID  string `json:"approver_user_public_id"`
	ApproverProject string `json:"approver_project_role"`
	ConditionJSON   string `json:"condition_json"`
	StepKind        string `json:"step_kind"`
	MinApprovals    *int32 `json:"min_approvals"`
	SlaHours        *int32 `json:"sla_hours"`
	EscalateAfter   *int32 `json:"escalate_after_hours"`
	EscalateToRole  string `json:"escalate_to_role_public_id"`
	ChainMode       string `json:"chain_mode"`
	IsActive        *bool  `json:"is_active"`
}

// resolve turns the wire form into rule columns and reports the first problem.
// Approver references arrive as public IDs and are checked to belong to this
// company before a rule stores their numeric id - a rule pointing at another
// tenant's role would freeze a step nobody here could ever approve.
func (req *approvalRuleRequest) resolve(ctx context.Context, q *db.Queries, companyID uint64) (
	amountFrom string, amountTo sql.NullString, approverRole, approverUser sql.NullInt64,
	projectRole sql.NullString, problem string) {

	if !knownApprovalEntities[req.EntityType] {
		return "", amountTo, approverRole, approverUser, projectRole, "entity_type is not an approval flow"
	}
	if !approvalAmountPattern.MatchString(strings.TrimSpace(req.AmountFrom)) {
		return "", amountTo, approverRole, approverUser, projectRole, "amount_from must be a positive number"
	}
	amountFrom = strings.TrimSpace(req.AmountFrom)
	if raw := strings.TrimSpace(req.AmountTo); raw != "" {
		if !approvalAmountPattern.MatchString(raw) {
			return "", amountTo, approverRole, approverUser, projectRole, "amount_to must be a number"
		}
		amountTo = sql.NullString{String: raw, Valid: true}
	}
	if amountTo.Valid && compareApprovalAmounts(amountTo.String, amountFrom) <= 0 {
		return "", amountTo, approverRole, approverUser, projectRole, "amount_to must be greater than amount_from"
	}
	if req.StepOrder < 1 || req.StepOrder > 10 {
		return "", amountTo, approverRole, approverUser, projectRole, "step_order must be between 1 and 10"
	}

	switch req.ApproverKind {
	case "role":
		idBytes, ok := parsePublicIDValue(req.ApproverRoleID)
		if !ok {
			return "", amountTo, approverRole, approverUser, projectRole, "approver_role_public_id is not a public id"
		}
		role, err := q.GetCompanyRoleByPublicID(ctx, db.GetCompanyRoleByPublicIDParams{
			CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
			PublicID:  idBytes,
		})
		if err != nil {
			return "", amountTo, approverRole, approverUser, projectRole, "approver role is not a role of this company"
		}
		approverRole = sql.NullInt64{Int64: int64(role.ID), Valid: true}
	case "user":
		idBytes, ok := parsePublicIDValue(req.ApproverUserID)
		if !ok {
			return "", amountTo, approverRole, approverUser, projectRole, "approver_user_public_id is not a public id"
		}
		member, err := q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
			CompanyID:    companyID,
			UserPublicID: idBytes,
		})
		if err != nil {
			return "", amountTo, approverRole, approverUser, projectRole, "approver is not a member of this company"
		}
		approverUser = sql.NullInt64{Int64: int64(member.UserID), Valid: true}
	case "project_role":
		if !projectRoles[req.ApproverProject] {
			return "", amountTo, approverRole, approverUser, projectRole,
				"approver_project_role must be project_manager, site_engineer, site_supervisor, quantity_surveyor, storekeeper, procurement or viewer"
		}
		projectRole = sql.NullString{String: req.ApproverProject, Valid: true}
	default:
		return "", amountTo, approverRole, approverUser, projectRole, "approver_kind must be role, user or project_role"
	}
	return amountFrom, amountTo, approverRole, approverUser, projectRole, ""
}

// compareApprovalAmounts orders two stored decimal strings without a float
// conversion - these are kwacha thresholds and a rounding drift would move a
// purchase into the wrong band.
func compareApprovalAmounts(a, b string) int {
	pad := func(s string, leftLen, rightLen int) string {
		intPart, frac := s, ""
		if dot := strings.IndexByte(s, '.'); dot >= 0 {
			intPart, frac = s[:dot], s[dot+1:]
		}
		for len(intPart) < leftLen {
			intPart = "0" + intPart
		}
		for len(frac) < rightLen {
			frac += "0"
		}
		return intPart + frac
	}
	x, y := pad(a, 14, 2), pad(b, 14, 2)
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	default:
		return 0
	}
}

// parsePublicIDValue is parsePublicID without a ResponseWriter: validators
// need the same check before anything has been written.
func parsePublicIDValue(raw string) ([]byte, bool) {
	id, err := db.UUIDBytes(strings.TrimSpace(raw))
	return id, err == nil
}

// approvalRulesAreOwnerOnly reports whether the caller may change approval
// rules at all. Doc 3.3 lists changes to approval rules and authority limits
// as reserved matters: only the Owner may make them, whatever permissions the
// role matrix grants.
func approvalRulesAreOwnerOnly(scope Scope) bool {
	return scope.RoleCode != "owner"
}

// CreateApprovalRule POST /v1/approval-rules
func (h *ProjectsHandler) CreateApprovalRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}

	var req approvalRuleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	req.IsActive = nil

	amountFrom, amountTo, approverRole, approverUser, projectRole, problem :=
		req.resolve(ctx, h.q, scope.CompanyID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	buf, _ := db.NewPublicID()
	if _, err := h.q.CreateApprovalRule(ctx, db.CreateApprovalRuleParams{
		PublicID:            buf,
		CompanyID:           scope.CompanyID,
		EntityType:          req.EntityType,
		AmountFrom:          amountFrom,
		AmountTo:            amountTo,
		StepOrder:           req.StepOrder,
		ApproverKind:        req.ApproverKind,
		ApproverRoleID:      approverRole,
		ApproverUserID:      approverUser,
		ApproverProjectRole: projectRole,
		ConditionJson:       approvalConditionJSON(req.ConditionJSON),
		StepKind:            approvalStepKind(req.StepKind),
		MinApprovals:        approvalMinApprovals(req.MinApprovals),
		SlaHours:            approvalNullableHours(req.SlaHours),
		EscalateAfterHours:  approvalNullableHours(req.EscalateAfter),
		EscalateToRoleID:    approvalEscalateRole(ctx, h.q, scope.CompanyID, req.EscalateToRole),
		ChainMode:           approvalChainMode(req.ChainMode),
		IsGenerated:         false,
		IsActive:            true,
	}); err != nil {
		slog.ErrorContext(ctx, "approval rule: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(buf),
		map[string]interface{}{"entity_type": req.EntityType, "created": true})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateApprovalRule PATCH /v1/approval-rules/{public_id}
func (h *ProjectsHandler) UpdateApprovalRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	rule, err := h.q.GetApprovalRuleByPublicID(ctx, db.GetApprovalRuleByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "approval rule")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	var req approvalRuleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.EntityType == "" {
		req.EntityType = rule.EntityType
	}
	if req.AmountFrom == "" {
		req.AmountFrom = rule.AmountFrom
	}
	if req.AmountTo == "" && rule.AmountTo.Valid {
		req.AmountTo = rule.AmountTo.String
	}
	if req.StepOrder == 0 {
		req.StepOrder = rule.StepOrder
	}
	if req.ApproverKind == "" {
		req.ApproverKind = rule.ApproverKind
	}
	// Absent approver references carry the stored ones forward only when the
	// kind is unchanged; switching kinds without naming a new approver is the
	// ambiguous case and is rejected by resolve().
	switch req.ApproverKind {
	case "role":
		if req.ApproverRoleID == "" && rule.ApproverKind == "role" && rule.ApproverRoleID.Valid {
			req.ApproverKind = "keep_role"
		}
	case "user":
		if req.ApproverUserID == "" && rule.ApproverKind == "user" && rule.ApproverUserID.Valid {
			req.ApproverKind = "keep_user"
		}
	case "project_role":
		if req.ApproverProject == "" && rule.ApproverKind == "project_role" && rule.ApproverProjectRole.Valid {
			req.ApproverKind = "keep_project_role"
		}
	}

	var amountFrom string
	var amountTo sql.NullString
	var approverRole, approverUser sql.NullInt64
	var projectRole sql.NullString
	var problem string
	switch req.ApproverKind {
	case "keep_role":
		amountFrom, amountTo, approverRole, approverUser, projectRole, problem = keepExistingRule(rule, req.AmountFrom, req.AmountTo, req.StepOrder)
		approverRole = rule.ApproverRoleID
	case "keep_user":
		amountFrom, amountTo, approverRole, approverUser, projectRole, problem = keepExistingRule(rule, req.AmountFrom, req.AmountTo, req.StepOrder)
		approverUser = rule.ApproverUserID
	case "keep_project_role":
		amountFrom, amountTo, approverRole, approverUser, projectRole, problem = keepExistingRule(rule, req.AmountFrom, req.AmountTo, req.StepOrder)
		projectRole = rule.ApproverProjectRole
	default:
		amountFrom, amountTo, approverRole, approverUser, projectRole, problem =
			req.resolve(ctx, h.q, scope.CompanyID)
	}
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	kind := req.ApproverKind
	if strings.HasPrefix(kind, "keep_") {
		kind = strings.TrimPrefix(req.ApproverKind, "keep_")
		if kind == "project_role" {
			kind = "project_role"
		}
	}

	active := rule.IsActive
	if req.IsActive != nil {
		active = *req.IsActive
	}

	// The v2 columns carry forward unless the caller sent a new value, so a
	// PATCH that only touches the approver never wipes SLA or conditions.
	conditionJSON := rule.ConditionJson
	if req.ConditionJSON != "" {
		conditionJSON = approvalConditionJSON(req.ConditionJSON)
	}
	stepKind := sql.NullString{String: rule.StepKind, Valid: true}
	if req.StepKind != "" {
		stepKind = sql.NullString{String: approvalStepKind(req.StepKind), Valid: true}
	}
	minApprovals := sql.NullInt32{Int32: rule.MinApprovals, Valid: true}
	if req.MinApprovals != nil {
		minApprovals = sql.NullInt32{Int32: approvalMinApprovals(req.MinApprovals), Valid: true}
	}
	slaHours := rule.SlaHours
	if req.SlaHours != nil {
		slaHours = approvalNullableHours(req.SlaHours)
	}
	escalateAfter := rule.EscalateAfterHours
	if req.EscalateAfter != nil {
		escalateAfter = approvalNullableHours(req.EscalateAfter)
	}
	escalateTo := rule.EscalateToRoleID
	if req.EscalateToRole != "" {
		escalateTo = approvalEscalateRole(ctx, h.q, scope.CompanyID, req.EscalateToRole)
	}
	chainMode := sql.NullString{String: rule.ChainMode, Valid: true}
	if req.ChainMode != "" {
		chainMode = sql.NullString{String: approvalChainMode(req.ChainMode), Valid: true}
	}

	if err := h.q.UpdateApprovalRule(ctx, db.UpdateApprovalRuleParams{
		EntityType:          sql.NullString{String: req.EntityType, Valid: true},
		AmountFrom:          amountFrom,
		AmountTo:            amountTo,
		StepOrder:           req.StepOrder,
		ApproverKind:        kind,
		ApproverRoleID:      approverRole,
		ApproverUserID:      approverUser,
		ApproverProjectRole: projectRole,
		ConditionJson:       conditionJSON,
		StepKind:            stepKind,
		MinApprovals:        minApprovals,
		SlaHours:            slaHours,
		EscalateAfterHours:  escalateAfter,
		EscalateToRoleID:    escalateTo,
		ChainMode:           chainMode,
		IsGenerated:         rule.IsGenerated,
		IsActive:            active,
		CompanyID:           scope.CompanyID,
		ID:                  rule.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "approval rule: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(rule.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// approvalStepKind validates the optional step_kind field; absent means the
// single-approver step every rule had before v2.
func approvalStepKind(raw string) string {
	switch strings.TrimSpace(raw) {
	case "any_of", "all_of", "n_of":
		return strings.TrimSpace(raw)
	default:
		return "single"
	}
}

func approvalMinApprovals(raw *int32) int32 {
	if raw == nil || *raw < 1 {
		return 1
	}
	return *raw
}

func approvalNullableHours(raw *int32) sql.NullInt32 {
	if raw == nil || *raw < 0 {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: *raw, Valid: true}
}

func approvalChainMode(raw string) string {
	if strings.TrimSpace(raw) == "single_level" {
		return "single_level"
	}
	return "cumulative"
}

// approvalConditionJSON accepts a JSON object as rule conditions (doc 3.4).
// The engine stores it verbatim; evaluation arrives with the conditions
// increment, and invalid JSON is rejected here rather than at match time.
func approvalConditionJSON(raw string) json.RawMessage {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	var probe map[string]interface{}
	if err := json.Unmarshal([]byte(trimmed), &probe); err != nil {
		return json.RawMessage("null")
	}
	return json.RawMessage(trimmed)
}

// approvalEscalateRole resolves the optional escalation target role. An
// unresolvable reference stores NULL rather than failing the rule: escalation
// is advisory, and a bad role id must not block the approval flow itself.
func approvalEscalateRole(ctx context.Context, q *db.Queries, companyID uint64, raw string) sql.NullInt64 {
	idBytes, ok := parsePublicIDValue(raw)
	if !ok {
		return sql.NullInt64{}
	}
	role, err := q.GetCompanyRoleByPublicID(ctx, db.GetCompanyRoleByPublicIDParams{
		CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
		PublicID:  idBytes,
	})
	if err != nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: int64(role.ID), Valid: true}
}

// keepExistingRule re-runs the amount and step validation while the approver
// reference stays exactly as stored.
func keepExistingRule(rule db.ApprovalRule, rawFrom, rawTo string, stepOrder int32) (string, sql.NullString, sql.NullInt64, sql.NullInt64, sql.NullString, string) {
	amountFrom := rawFrom
	if amountFrom == "" {
		amountFrom = rule.AmountFrom
	}
	if !approvalAmountPattern.MatchString(amountFrom) {
		return "", sql.NullString{}, sql.NullInt64{}, sql.NullInt64{}, sql.NullString{}, "amount_from must be a positive number"
	}
	var amountTo sql.NullString
	if raw := strings.TrimSpace(rawTo); raw != "" {
		if !approvalAmountPattern.MatchString(raw) {
			return "", sql.NullString{}, sql.NullInt64{}, sql.NullInt64{}, sql.NullString{}, "amount_to must be a number"
		}
		amountTo = sql.NullString{String: raw, Valid: true}
	} else {
		amountTo = rule.AmountTo
	}
	if amountTo.Valid && compareApprovalAmounts(amountTo.String, amountFrom) <= 0 {
		return "", sql.NullString{}, sql.NullInt64{}, sql.NullInt64{}, sql.NullString{}, "amount_to must be greater than amount_from"
	}
	if stepOrder < 1 {
		stepOrder = rule.StepOrder
	}
	if stepOrder < 1 || stepOrder > 10 {
		return "", sql.NullString{}, sql.NullInt64{}, sql.NullInt64{}, sql.NullString{}, "step_order must be between 1 and 10"
	}
	return amountFrom, amountTo, sql.NullInt64{}, sql.NullInt64{}, sql.NullString{}, ""
}

// DeleteApprovalRule DELETE /v1/approval-rules/{public_id}
func (h *ProjectsHandler) DeleteApprovalRule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if approvalRulesAreOwnerOnly(scope) {
		httpx.WriteForbidden(w, "the owner role")
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	rule, err := h.q.GetApprovalRuleByPublicID(ctx, db.GetApprovalRuleByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "approval rule")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	if err := h.q.DeleteApprovalRule(ctx, db.DeleteApprovalRuleParams{
		CompanyID: scope.CompanyID,
		ID:        rule.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "approval rule: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionApprovalRuleUpdate, EntityApprovalRule, publicID(rule.PublicID),
		map[string]interface{}{"deleted": true})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// createRequisitionForSiteRequest raises a draft purchase requisition for an
// approved site request. Header-only by design: the site request's items are
// free-text lines, so procurement adds catalog lines when converting. The
// site_request_id link makes it idempotent - a second approval outcome for
// the same request cannot raise a duplicate.
func (h *ProjectsHandler) createRequisitionForSiteRequestRow(ctx context.Context, q *db.Queries, companyID uint64, sr db.SiteRequest) error {
	_, err := q.GetPurchaseRequisitionBySiteRequest(ctx, db.GetPurchaseRequisitionBySiteRequestParams{
		CompanyID:     companyID,
		SiteRequestID: sql.NullInt64{Int64: int64(sr.ID), Valid: true},
	})
	if err == nil {
		return nil // already raised
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	number, err := h.nextSeriesNumber(ctx, q, companyID, SeriesPR, "")
	if err != nil {
		return err
	}
	purpose := fmt.Sprintf("Site request %s - %s", sr.RequestNumber, sr.Title)
	if d := strings.TrimSpace(sr.Description); d != "" {
		purpose += " | " + d
	}
	pub, _ := db.NewPublicID()
	res, err := q.CreateSiteRequestRequisition(ctx, db.CreateSiteRequestRequisitionParams{
		PublicID: pub, CompanyID: companyID, RequisitionNumber: number,
		ProjectID:         sql.NullInt64{Int64: int64(sr.ProjectID), Valid: true},
		SiteID:            sql.NullInt64{Int64: int64(sr.SiteID), Valid: sr.SiteID != 0},
		RequestedByUserID: sr.RequestedByUserID,
		RequestDate:       tenantNow(),
		RequiredDate:      sr.RequiredBy,
		Purpose:           purpose,
		EstimatedTotal:    sr.EstimatedCost,
		SiteRequestID:     sql.NullInt64{Int64: int64(sr.ID), Valid: true},
	})
	if err != nil {
		return err
	}
	// Carry the request's itemized lines onto the PR so procurement sees what
	// to buy. Units resolve by code; items with an unknown unit are skipped -
	// the header still carries the full description.
	prID, err := res.LastInsertId()
	if err != nil {
		return err
	}
	items, err := q.ListSiteRequestItems(ctx, db.ListSiteRequestItemsParams{
		CompanyID: companyID, RequestID: sr.ID,
	})
	if err != nil {
		return err
	}
	for i, item := range items {
		unit, uerr := q.GetUnitByCode(ctx, db.GetUnitByCodeParams{
			Code: item.UnitCode, CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
		})
		if uerr != nil {
			continue
		}
		if _, err := q.InsertPurchaseRequisitionLine(ctx, db.InsertPurchaseRequisitionLineParams{
			CompanyID: companyID, RequisitionID: uint64(prID), LineNo: int32(i + 1),
			Description: item.Description, UnitID: unit.ID, Quantity: item.Quantity,
		}); err != nil {
			return err
		}
	}
	return nil
}
