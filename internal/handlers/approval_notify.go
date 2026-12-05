package handlers

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/mail"
)

// approvalRecipient is one email target resolved from an approval step.
type approvalRecipient struct {
	email     string
	firstName string
	lastName  string
}

func (h *ProjectsHandler) mailerReady() bool {
	return h.mailer != nil && h.mailer.Enabled()
}

// approvalStepRecipients resolves who a pending step notifies: a named user,
// every active member of a role, or active project members holding a project
// role. Emails are deduplicated.
func (h *ProjectsHandler) approvalStepRecipients(ctx context.Context, companyID uint64, projectID sql.NullInt64, step db.ApprovalRequestStep) []approvalRecipient {
	seen := map[string]bool{}
	out := []approvalRecipient{}
	add := func(email, first, last string) {
		email = strings.TrimSpace(email)
		if email == "" || seen[email] {
			return
		}
		seen[email] = true
		out = append(out, approvalRecipient{email: email, firstName: first, lastName: last})
	}

	switch step.ApproverKind {
	case "user":
		if step.ApproverUserID.Valid {
			if u, err := h.q.GetUserByID(ctx, uint64(step.ApproverUserID.Int64)); err == nil {
				add(u.Email, u.FirstName, u.LastName)
			}
		}
	case "role":
		if step.ApproverRoleID.Valid {
			rows, err := h.q.ListActiveMemberEmailsByRoleID(ctx, db.ListActiveMemberEmailsByRoleIDParams{
				CompanyID: companyID, RoleID: uint64(step.ApproverRoleID.Int64),
			})
			if err == nil {
				for _, row := range rows {
					add(row.Email, row.FirstName, row.LastName)
				}
			}
		}
	case "project_role":
		if projectID.Valid && step.ApproverProjectRole.Valid {
			rows, err := h.q.ListProjectMemberEmailsByRole(ctx, db.ListProjectMemberEmailsByRoleParams{
				CompanyID: companyID, ProjectID: uint64(projectID.Int64), ProjectRole: step.ApproverProjectRole.String,
			})
			if err == nil {
				for _, row := range rows {
					add(row.Email, row.FirstName, row.LastName)
				}
			}
		}
	}
	return out
}

func (h *ProjectsHandler) userDisplayName(ctx context.Context, userID uint64) string {
	if u, err := h.q.GetUserByID(ctx, userID); err == nil {
		return strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	return ""
}

func (h *ProjectsHandler) projectNameOf(ctx context.Context, companyID uint64, projectID sql.NullInt64) string {
	if !projectID.Valid {
		return ""
	}
	if p, err := h.q.GetProjectByID(ctx, db.GetProjectByIDParams{
		CompanyID: companyID, ID: uint64(projectID.Int64),
	}); err == nil {
		return p.Name
	}
	return ""
}

// notifyApprovalRequested emails the approvers frozen on the request's
// current step. Called after the submit transaction commits.
func (h *ProjectsHandler) notifyApprovalRequested(ctx context.Context, scope Scope, request db.ApprovalRequest) {
	if !h.mailerReady() {
		return
	}
	steps, err := h.q.ListApprovalSteps(ctx, db.ListApprovalStepsParams{
		CompanyID: scope.CompanyID, RequestID: request.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "approval notify: steps lookup failed", "error", err)
		return
	}
	recipients := []approvalRecipient{}
	for _, step := range steps {
		if step.StepOrder == request.CurrentStep && step.Status == "pending" {
			recipients = append(recipients, h.approvalStepRecipients(ctx, scope.CompanyID, request.ProjectID, step)...)
		}
	}
	if len(recipients) == 0 {
		return
	}
	_, entityLabel := h.resolveApprovalEntity(ctx, scope.CompanyID, request.EntityType, request.EntityID)
	requesterName := h.userDisplayName(ctx, request.RequestedByUserID)
	projectName := h.projectNameOf(ctx, scope.CompanyID, request.ProjectID)
	amount := strings.TrimSpace(request.Amount)

	go func() {
		for _, rec := range recipients {
			subject, text, html := mail.ApprovalRequestedEmail(rec.firstName, entityLabel, amount, requesterName, projectName)
			if err := h.mailer.SendHTML(rec.email, subject, text, html); err != nil {
				slog.ErrorContext(ctx, "approval requested email failed", "error", err, "to", rec.email)
				continue
			}
			slog.InfoContext(ctx, "approval requested email sent", "to", rec.email, "request", entityLabel)
		}
	}()
}

// notifyApprovalOutcome emails the requester the verdict on their submission.
// Called after the decision transaction commits.
func (h *ProjectsHandler) notifyApprovalOutcome(ctx context.Context, scope Scope, request db.ApprovalRequest, outcome, comment string) {
	if !h.mailerReady() {
		return
	}
	requester, err := h.q.GetUserByID(ctx, request.RequestedByUserID)
	if err != nil || strings.TrimSpace(requester.Email) == "" {
		return
	}
	_, entityLabel := h.resolveApprovalEntity(ctx, scope.CompanyID, request.EntityType, request.EntityID)
	deciderName := h.userDisplayName(ctx, scope.UserID)

	go func() {
		subject, text, html := mail.ApprovalOutcomeEmail(requester.FirstName, entityLabel, outcome, comment, deciderName)
		if err := h.mailer.SendHTML(requester.Email, subject, text, html); err != nil {
			slog.ErrorContext(ctx, "approval outcome email failed", "error", err, "to", requester.Email)
			return
		}
		slog.InfoContext(ctx, "approval outcome email sent", "to", requester.Email, "outcome", outcome)
	}()
}
