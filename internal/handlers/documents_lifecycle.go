package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
)

// maxShareEntries bounds one PUT of the share list. A restricted document that
// needs more than this many named people is an organisational problem, and a
// role is the answer to it.
const maxShareEntries = 50

// SubmitDocument sends a document for approval.
// POST /v1/documents/{public_id}/submit
//
// A type that does not require approval still accepts this call and goes straight
// to approved (doc 6.2): the person filing it has said "this is finished", and the
// workflow should not invent a reviewer for something nobody has to sign off.
func (h *DocumentsHandler) SubmitDocument(w http.ResponseWriter, r *http.Request) {
	h.transitionDocument(w, r, documents.ActionSubmit, ActionDocumentSubmit)
}

// ArchiveDocument closes a document. POST /v1/documents/{public_id}/archive
//
// Archived is the one state that freezes even the filing decisions, so it is the
// step a company will want to be sure of before taking.
func (h *DocumentsHandler) ArchiveDocument(w http.ResponseWriter, r *http.Request) {
	h.transitionDocument(w, r, documents.ActionArchive, ActionDocumentArchive)
}

// transitionDocument runs the two lifecycle steps that need no decision of their
// own: submit and archive. The rules live in documents.Transition, so the whole
// machine is in one place and testable without a database.
func (h *DocumentsHandler) transitionDocument(w http.ResponseWriter, r *http.Request, action documents.Action, auditAction string) {
	ctx := r.Context()

	scope, access, row, ok := h.loadOr404(w, r)
	if !ok {
		return
	}

	newStatus, err := documents.Transition(row.Status, action, row.TypeRequiresApproval)
	if err != nil {
		writeDocumentError(w, err, "")
		return
	}

	// A document with nothing attached cannot be approved or filed away: there is
	// no artifact for the reviewer to look at or the record to close.
	if action == documents.ActionSubmit && !row.CurrentVersionID.Valid {
		httpx.WriteError(w, http.StatusConflict,
			"there is no file attached to this document yet, so there is nothing to send for approval")
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if action == documents.ActionSubmit && newStatus == documents.StatusInReview {
			// A resubmission after a rejection replaces the old request rather than
			// stacking two open ones on the same document.
			if err := q.CancelPendingApprovals(ctx, db.CancelPendingApprovalsParams{
				CompanyID:  scope.CompanyID,
				DocumentID: row.ID,
			}); err != nil {
				return err
			}
			approvalPublicID, _ := db.NewPublicID()
			if _, err := q.CreateDocumentApproval(ctx, db.CreateDocumentApprovalParams{
				PublicID:          approvalPublicID,
				CompanyID:         scope.CompanyID,
				DocumentID:        row.ID,
				VersionID:         row.CurrentVersionID,
				RequestedByUserID: scope.UserID,
			}); err != nil {
				return err
			}
		}
		if action == documents.ActionArchive {
			// An archived document is not on anybody's to-do list.
			if err := q.CancelPendingApprovals(ctx, db.CancelPendingApprovalsParams{
				CompanyID:  scope.CompanyID,
				DocumentID: row.ID,
			}); err != nil {
				return err
			}
		}
		return q.SetDocumentStatus(ctx, db.SetDocumentStatusParams{
			Status:    newStatus,
			CompanyID: scope.CompanyID,
			ID:        row.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "document transition failed", "error", err,
			"action", string(action), "document", row.DocumentNumber)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, auditAction, EntityDocument, publicID(row.PublicID), map[string]interface{}{
		"document_number": row.DocumentNumber,
		"from_status":     row.Status,
		"to_status":       newStatus,
	})

	detail, err := h.buildDetail(ctx, scope, access, row.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "document transition: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, detail)
}

// DecisionRequest is the body of an approve or reject call.
type DecisionRequest struct {
	Comment string `json:"comment,omitempty"`
}

// ApproveDocument decides an open approval request.
// POST /v1/documents/{public_id}/approve
func (h *DocumentsHandler) ApproveDocument(w http.ResponseWriter, r *http.Request) {
	h.decideDocument(w, r, documents.ActionApprove, ActionDocumentApprove, false)
}

// RejectDocument decides an open approval request against the document.
// POST /v1/documents/{public_id}/reject
//
// A rejection has to carry a reason. "Rejected" with nothing to read is the kind
// of answer that makes people upload the same file again and ask in person, and
// the asking is what the comment field is for.
func (h *DocumentsHandler) RejectDocument(w http.ResponseWriter, r *http.Request) {
	h.decideDocument(w, r, documents.ActionReject, ActionDocumentReject, true)
}

// decideDocument is the shared half of the two decisions. Everything that makes
// this step safe - that the document is actually awaiting a decision, and that the
// caller is not the person who asked - is answered before a row is touched.
func (h *DocumentsHandler) decideDocument(w http.ResponseWriter, r *http.Request, action documents.Action, auditAction string, commentRequired bool) {
	ctx := r.Context()

	scope, access, row, ok := h.loadOr404(w, r)
	if !ok {
		return
	}

	var req DecisionRequest
	if !decodeBody(w, r, &req) {
		return
	}
	comment := strings.TrimSpace(req.Comment)
	if commentRequired && comment == "" {
		httpx.WriteBadRequest(w, "a rejection needs a comment saying why")
		return
	}
	if len(comment) > 1000 {
		httpx.WriteBadRequest(w, "comment must be 1000 characters or fewer")
		return
	}

	pending, err := h.q.GetPendingApproval(ctx, db.GetPendingApprovalParams{
		CompanyID:  scope.CompanyID,
		DocumentID: row.ID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteError(w, http.StatusConflict, "this document is not waiting for a decision")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "decision: pending approval lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	if err := documents.CanApprove(row.Status, pending.RequestedByUserID, scope.UserID, scope.isOwnerRole()); err != nil {
		if errors.Is(err, documents.ErrInvalidFlow) {
			httpx.WriteError(w, http.StatusConflict, err.Error())
			return
		}
		// Answering 403 rather than 404 here is deliberate: the caller already has
		// documents.approve and can see the document, so hiding it would be confusing
		// rather than protective (doc 9).
		httpx.WriteError(w, http.StatusForbidden, err.Error())
		return
	}

	newStatus, err := documents.Transition(row.Status, action, row.TypeRequiresApproval)
	if err != nil {
		writeDocumentError(w, err, "")
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.DecideApproval(ctx, db.DecideApprovalParams{
			Status:         newStatus,
			ApproverUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			Comment:        toNullString(comment),
			CompanyID:      scope.CompanyID,
			ID:             pending.ID,
		}); err != nil {
			return err
		}
		return q.SetDocumentStatus(ctx, db.SetDocumentStatusParams{
			Status:    newStatus,
			CompanyID: scope.CompanyID,
			ID:        row.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "decision: transaction failed", "error", err,
			"action", string(action), "document", row.DocumentNumber)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, auditAction, EntityDocument, publicID(row.PublicID), map[string]interface{}{
		"document_number": row.DocumentNumber,
		"from_status":     row.Status,
		"to_status":       newStatus,
		"comment":         comment,
	})

	detail, err := h.buildDetail(ctx, scope, access, row.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "decision: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, detail)
}

// ShareRequest is one entry of the share list: a person or a role, never both.
type ShareRequest struct {
	UserPublicID string `json:"user_public_id,omitempty"`
	RolePublicID string `json:"role_public_id,omitempty"`
	Access       string `json:"access,omitempty"`
}

// SetSharesRequest replaces the whole share list.
type SetSharesRequest struct {
	Shares []ShareRequest `json:"shares"`
}

// SetShares replaces who may see a restricted document.
// PUT /v1/documents/{public_id}/shares
//
// It is a PUT rather than a PATCH because the body is the complete list: leaving
// somebody off it is how the share is revoked, and that is exactly what the person
// editing the list can see on screen. Resolving every name before a row is written
// means a typo cannot quietly drop a colleague off the document.
func (h *DocumentsHandler) SetShares(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, access, row, ok := h.loadOr404(w, r)
	if !ok {
		return
	}
	if !documents.CanFile(row.Status) {
		httpx.WriteError(w, http.StatusConflict, "an archived document is a closed record and cannot be re-shared")
		return
	}

	var req SetSharesRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if len(req.Shares) > maxShareEntries {
		httpx.WriteBadRequest(w, "a document can be shared with at most 50 people or roles")
		return
	}

	entries, bad := h.resolveShares(ctx, scope.CompanyID, req.Shares)
	if bad != "" {
		httpx.WriteBadRequest(w, bad)
		return
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.DeleteDocumentShares(ctx, db.DeleteDocumentSharesParams{
			CompanyID:  scope.CompanyID,
			DocumentID: row.ID,
		}); err != nil {
			return err
		}
		for _, entry := range entries {
			publicIDBytes, _ := db.NewPublicID()
			share := entry
			share.PublicID = publicIDBytes
			share.CompanyID = scope.CompanyID
			share.DocumentID = row.ID
			share.GrantedByUserID = scope.UserID
			if err := q.CreateDocumentShare(ctx, share); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "set shares: transaction failed", "error", err,
			"document", row.DocumentNumber)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDocumentShare, EntityDocument, publicID(row.PublicID), map[string]interface{}{
		"document_number": row.DocumentNumber,
		"confidentiality": row.Confidentiality,
		"share_count":     len(entries),
	})

	detail, err := h.buildDetail(ctx, scope, access, row.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "set shares: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, detail)
}

// resolveShares turns the requested list into insert parameters, checking every
// entry before any of them is written. A share naming somebody who is not in this
// company is refused outright: the composite key in document_shares would refuse it
// too, but only after the old list had already been deleted (doc 13 rule 1).
func (h *DocumentsHandler) resolveShares(ctx context.Context, companyID uint64, shares []ShareRequest) ([]db.CreateDocumentShareParams, string) {
	entries := make([]db.CreateDocumentShareParams, 0, len(shares))
	seenUsers := make(map[string]struct{}, len(shares))
	seenRoles := make(map[string]struct{}, len(shares))

	for _, share := range shares {
		userRaw := strings.TrimSpace(share.UserPublicID)
		roleRaw := strings.TrimSpace(share.RolePublicID)
		if (userRaw == "") == (roleRaw == "") {
			return nil, "a share names either a person or a role, not both and not neither"
		}

		access := strings.TrimSpace(share.Access)
		if access == "" {
			access = "view"
		}
		if access != "view" && access != "edit" {
			return nil, "share access must be view or edit"
		}

		entry := db.CreateDocumentShareParams{Access: access}

		if userRaw != "" {
			if _, done := seenUsers[userRaw]; done {
				return nil, "the same person is listed twice"
			}
			seenUsers[userRaw] = struct{}{}

			id, err := db.UUIDBytes(userRaw)
			if err != nil {
				return nil, "user_public_id is not a valid public id"
			}
			member, found := h.resolveMemberInCompany(ctx, companyID, id)
			if !found {
				return nil, "that person is not a member of this company"
			}
			entry.UserID = sql.NullInt64{Int64: int64(member.UserID), Valid: true}
			entries = append(entries, entry)
			continue
		}

		if _, done := seenRoles[roleRaw]; done {
			return nil, "the same role is listed twice"
		}
		seenRoles[roleRaw] = struct{}{}

		id, err := db.UUIDBytes(roleRaw)
		if err != nil {
			return nil, "role_public_id is not a valid public id"
		}
		role, err := h.q.GetCompanyRoleByPublicID(ctx, db.GetCompanyRoleByPublicIDParams{
			CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
			PublicID:  id,
		})
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "that role does not exist in this company"
		}
		if err != nil {
			slog.ErrorContext(ctx, "set shares: role lookup failed", "error", err)
			return nil, "that role does not exist in this company"
		}
		entry.RoleID = sql.NullInt64{Int64: int64(role.ID), Valid: true}
		entries = append(entries, entry)
	}

	return entries, ""
}
