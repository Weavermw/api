package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/konzani/buildflow/internal/audit"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/mail"
	"github.com/konzani/buildflow/internal/rbac"
)

// InvitationHandler covers inviting people by email and letting them accept
// without an account existing beforehand (doc 8, endpoint list).
type InvitationHandler struct {
	store
}

// NewInvitationHandler wires the invitation handler to its dependencies.
func NewInvitationHandler(s store) *InvitationHandler {
	return &InvitationHandler{store: s}
}

// invitationTTL is how long a token stays usable. Nothing can be sent by mail
// yet, so this is deliberately generous for a desktop-first product.
const invitationTTL = 7 * 24 * time.Hour

// placeholderPassword is stored for invited people who have not set a password
// yet. No argon2 digest can ever equal it, and the account is disabled.
const placeholderPassword = "!"

// InvitationView is one row of the invitation list.
type InvitationView struct {
	PublicID   string     `json:"public_id"`
	Email      string     `json:"email"`
	Role       MemberRole `json:"role"`
	Status     string     `json:"status"`
	InvitedBy  MemberUser `json:"invited_by"`
	ExpiresAt  string     `json:"expires_at"`
	AcceptedAt any        `json:"accepted_at"`
	RevokedAt  any        `json:"revoked_at"`
	CreatedAt  string     `json:"created_at"`
}

// InviteRequest asks the company to admit one more person.
type InviteRequest struct {
	Email     string `json:"email"`
	RoleID    string `json:"role_id"` // public_id
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	JobTitle  string `json:"job_title,omitempty"`
}

// InviteUser creates the invitation. POST /v1/users/invite
func (h *InvitationHandler) InviteUser(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req InviteRequest
	if !decodeBody(w, r, &req) {
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !strings.Contains(email, "@") {
		httpx.WriteBadRequest(w, "a valid email is required")
		return
	}

	rolePublicID, ok := parsePublicID(w, req.RoleID)
	if !ok {
		return
	}
	role, err := h.q.GetCompanyRole(ctx, db.GetCompanyRoleParams{
		CompanyID: nullCompanyID(scope.CompanyID),
		PublicID:  rolePublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "role")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	// Rule 1 (doc 7.6): the invite cannot grant more than the inviter holds.
	roleCodes, err := h.q.ListRolePermissionCodes(ctx, role.ID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	granted, err := h.rbac.Permissions(ctx, scope.UserPublicID, scope.CompanyPublicID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	for _, code := range roleCodes {
		if !granted.Has(code) {
			httpx.WriteError(w, http.StatusForbidden, "you cannot invite someone as "+role.Name+" because it grants "+code)
			return
		}
	}
	// Rule 1 also means only an owner may bring in another owner.
	if role.Code == "owner" && scope.RoleCode != "owner" && !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, rbac.UsersInvite)
		return
	}

	token, err := h.jwt.GenerateRefreshToken()
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	invitationPublicID, invitationIDStr := db.NewPublicID()
	memberPublicID, _ := db.NewPublicID()
	expiresAt := time.Now().UTC().Add(invitationTTL)

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// Every path below adds exactly one non-removed membership, so the seat
		// check runs once up front. An invited member already occupies a seat.
		if err := checkPlanSeatLimit(ctx, q, scope.CompanyID); err != nil {
			return err
		}

		// The global account may already exist. If it does not, create the
		// disabled placeholder the accept flow completes.
		user, err := q.GetUserByEmail(ctx, email)
		if errors.Is(err, sql.ErrNoRows) {
			userPublicID, _ := db.NewPublicID()
			if _, err := q.CreateInvitedUser(ctx, db.CreateInvitedUserParams{
				PublicID:     userPublicID,
				Email:        email,
				PasswordHash: placeholderPassword,
				FirstName:    nonEmpty(strings.TrimSpace(req.FirstName), "Invited"),
				LastName:     nonEmpty(strings.TrimSpace(req.LastName), truncate(email, 20)),
			}); err != nil {
				return err
			}
			if user, err = q.GetUserByEmail(ctx, email); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}

		member, err := q.GetCompanyMember(ctx, db.GetCompanyMemberParams{
			CompanyID: scope.CompanyID,
			UserID:    user.ID,
		})
		switch {
		case err == nil && member.Status != "removed":
			return errAlreadyMember
		case err == nil:
			// They left and are being invited back.
			if err := q.UpdateCompanyMemberRole(ctx, db.UpdateCompanyMemberRoleParams{
				RoleID: role.ID, CompanyID: scope.CompanyID, ID: member.ID,
			}); err != nil {
				return err
			}
			return q.UpdateCompanyMemberStatus(ctx, db.UpdateCompanyMemberStatusParams{
				Status: "invited", CompanyID: scope.CompanyID, ID: member.ID,
			})
		case errors.Is(err, sql.ErrNoRows):
			_, err = q.CreateCompanyMember(ctx, db.CreateCompanyMemberParams{
				PublicID:  memberPublicID,
				CompanyID: scope.CompanyID,
				UserID:    user.ID,
				RoleID:    role.ID,
				JobTitle:  nullIfBlank(strings.TrimSpace(req.JobTitle)),
				Status:    "invited",
				JoinedAt:  sql.NullTime{},
			})
			return err
		default:
			return err
		}
	})
	switch {
	case errors.Is(err, errAlreadyMember):
		httpx.WriteError(w, http.StatusConflict, "that person is already a member of this company")
		return
	case errors.Is(err, errPlanSeatLimit):
		httpx.WriteError(w, http.StatusConflict, "this plan's user limit is reached; remove a member or upgrade the plan")
		return
	case err != nil:
		slog.ErrorContext(ctx, "invite: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	if _, err := h.q.CreateInvitation(ctx, db.CreateInvitationParams{
		PublicID:        invitationPublicID,
		CompanyID:       scope.CompanyID,
		Email:           email,
		RoleID:          role.ID,
		TokenHash:       hashToken(token),
		InvitedByUserID: scope.UserID,
		ExpiresAt:       expiresAt,
	}); err != nil {
		slog.ErrorContext(ctx, "invite: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionUserInvite, "invitation", invitationIDStr, map[string]interface{}{
		"email":     email,
		"role_code": role.Code,
	})

	// Mail the acceptance link. The invitee joins the inviter's company with
	// the role the inviter selected (never more than the inviter holds).
	companyName, inviterName := "", ""
	if c, err := h.q.GetCompanyByID(ctx, scope.CompanyID); err == nil {
		companyName = c.Name
	}
	if u, err := h.q.GetUserByID(ctx, scope.UserID); err == nil {
		inviterName = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	acceptBase := strings.TrimRight(os.Getenv("PUBLIC_WEB_URL"), "/")
	if acceptBase == "" {
		acceptBase = "http://localhost:5173"
	}
	// Hash route: works on refresh regardless of the host's SPA fallback.
	acceptURL := acceptBase + "/#invite?token=" + token
	go sendInvitationEmail(context.Background(), h.mailer, email, strings.TrimSpace(req.FirstName), companyName, inviterName, role.Name, acceptURL, int(invitationTTL.Hours()/24))

	body := map[string]interface{}{
		"public_id":  invitationIDStr,
		"email":      email,
		"role":       MemberRole{PublicID: publicID(role.PublicID), Code: role.Code, Name: role.Name},
		"status":     "pending",
		"expires_at": expiresAt.Format(time.RFC3339),
		// Invitation tokens are returned once to the authenticated user who
		// created the invite, so they can share the acceptance link manually.
		"invite_token": token,
	}
	httpx.WriteSuccess(w, http.StatusCreated, body)
}

var errAlreadyMember = errors.New("already a member")

// ListInvitations GET /v1/invitations?status=pending&limit=&offset=
func (h *InvitationHandler) ListInvitations(w http.ResponseWriter, r *http.Request) {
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

	status := nilIfEmpty(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("status"))))
	if s, is := status.(string); is && !validInvitationStatus(s) {
		httpx.WriteBadRequest(w, "status must be pending, accepted, revoked or expired")
		return
	}

	rows, err := h.q.ListCompanyInvitations(ctx, db.ListCompanyInvitationsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list invitations: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountCompanyInvitations(ctx, db.CountCompanyInvitationsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list invitations: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	invitations := make([]InvitationView, 0, len(rows))
	for _, row := range rows {
		invitations = append(invitations, InvitationView{
			PublicID: publicID(row.PublicID),
			Email:    row.Email,
			Role: MemberRole{
				PublicID: publicID(row.RolePublicID),
				Code:     row.RoleCode,
				Name:     row.RoleName,
			},
			Status: invitationStatus(row.AcceptedAt, row.RevokedAt, row.ExpiresAt),
			InvitedBy: MemberUser{
				PublicID: publicID(row.InvitedByPublicID),
				FullName: strings.TrimSpace(row.InvitedByName),
			},
			ExpiresAt:  timeRFC3339(row.ExpiresAt),
			AcceptedAt: nullTimeRFC3339(row.AcceptedAt),
			RevokedAt:  nullTimeRFC3339(row.RevokedAt),
			CreatedAt:  timeRFC3339(row.CreatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"invitations": invitations},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// AcceptInvitationRequest is the token from the invite plus the new password.
type AcceptInvitationRequest struct {
	Token     string `json:"token"`
	Password  string `json:"password,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
	Phone     string `json:"phone,omitempty"`
}

// AcceptInvitation completes an invitation and signs the person in.
// POST /v1/invitations/accept - this endpoint is public by design: the token is
// the credential.
func (h *InvitationHandler) AcceptInvitation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req AcceptInvitationRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Token == "" {
		httpx.WriteBadRequest(w, "token is required")
		return
	}

	invitation, err := h.q.GetInvitationByTokenHash(ctx, hashToken(req.Token))
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid invitation token")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "accept invitation: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	switch invitationStatus(invitation.AcceptedAt, invitation.RevokedAt, invitation.ExpiresAt) {
	case "accepted":
		httpx.WriteError(w, http.StatusConflict, "this invitation has already been used")
		return
	case "revoked":
		httpx.WriteError(w, http.StatusGone, "this invitation was revoked")
		return
	case "expired":
		httpx.WriteError(w, http.StatusGone, "this invitation has expired")
		return
	}

	// An existing account only gains a membership; a disabled placeholder (or no
	// account at all) picks a real password here. Either way the token binds the
	// person to one specific email address.
	existing, err := h.q.GetUserByEmail(ctx, invitation.Email)
	switch {
	case err == nil:
	case errors.Is(err, sql.ErrNoRows):
		existing = db.User{}
	default:
		slog.ErrorContext(ctx, "accept invitation: user lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	needsPassword := existing.ID == 0 || existing.Status == "disabled"
	if needsPassword && len(req.Password) < minPasswordLen {
		httpx.WriteBadRequest(w, "choose a password of at least 10 characters to finish joining")
		return
	}

	var hashed string
	if needsPassword {
		hashed, err = h.hasher.HashPassword(req.Password)
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}
	}

	phone := existing.Phone
	if normalized, valid := normalizeMWPhone(req.Phone); valid {
		phone = sql.NullString{String: normalized, Valid: true}
	}
	firstName := nonEmpty(strings.TrimSpace(req.FirstName), existing.FirstName)
	lastName := nonEmpty(strings.TrimSpace(req.LastName), existing.LastName)

	var acceptedUser db.User
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		user := existing
		if needsPassword {
			if existing.ID == 0 {
				newPublicID, _ := db.NewPublicID()
				if _, err := q.CreateUser(ctx, db.CreateUserParams{
					PublicID:     newPublicID,
					Email:        invitation.Email,
					Phone:        phone,
					PasswordHash: hashed,
					FirstName:    nonEmpty(firstName, "New"),
					LastName:     nonEmpty(lastName, truncate(invitation.Email, 20)),
				}); err != nil {
					return err
				}
			} else {
				if err := q.UpdateUserPassword(ctx, db.UpdateUserPasswordParams{
					PasswordHash: hashed, ID: existing.ID,
				}); err != nil {
					return err
				}
				if err := q.ActivateUser(ctx, existing.ID); err != nil {
					return err
				}
				if err := q.UpdateUser(ctx, db.UpdateUserParams{
					Email:     invitation.Email,
					Phone:     phone,
					FirstName: nonEmpty(firstName, "New"),
					LastName:  nonEmpty(lastName, truncate(invitation.Email, 20)),
					AvatarUrl: existing.AvatarUrl,
					ID:        existing.ID,
				}); err != nil {
					return err
				}
			}

			// MySQL has no RETURNING, so the finished row is read back inside the
			// same transaction.
			created, readErr := q.GetUserByEmail(ctx, invitation.Email)
			if readErr != nil {
				return readErr
			}
			user = created
		}
		acceptedUser = user

		member, err := q.GetCompanyMember(ctx, db.GetCompanyMemberParams{
			CompanyID: invitation.CompanyID,
			UserID:    user.ID,
		})
		if errors.Is(err, sql.ErrNoRows) {
			// No membership row yet: accepting creates one, so a seat is new.
			if err := checkPlanSeatLimit(ctx, q, invitation.CompanyID); err != nil {
				return err
			}
			memberPublicID, _ := db.NewPublicID()
			if _, err := q.CreateCompanyMember(ctx, db.CreateCompanyMemberParams{
				PublicID:  memberPublicID,
				CompanyID: invitation.CompanyID,
				UserID:    user.ID,
				RoleID:    invitation.RoleID,
				Status:    "active",
				JoinedAt:  sql.NullTime{Time: time.Now(), Valid: true},
			}); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else {
			// An invited or suspended member already holds a seat; only a
			// removed membership being reactivated consumes a new one.
			if member.Status == "removed" {
				if err := checkPlanSeatLimit(ctx, q, invitation.CompanyID); err != nil {
					return err
				}
			}
			if err := q.UpdateCompanyMemberRole(ctx, db.UpdateCompanyMemberRoleParams{
				RoleID: invitation.RoleID, CompanyID: invitation.CompanyID, ID: member.ID,
			}); err != nil {
				return err
			}
			if err := q.UpdateCompanyMemberStatus(ctx, db.UpdateCompanyMemberStatusParams{
				Status: "active", CompanyID: invitation.CompanyID, ID: member.ID,
			}); err != nil {
				return err
			}
		}

		if err := q.AcceptInvitation(ctx, db.AcceptInvitationParams{
			CompanyID: invitation.CompanyID, ID: invitation.ID,
		}); err != nil {
			return err
		}

		metadata, err := json.Marshal(map[string]interface{}{
			"email":     invitation.Email,
			"role_code": invitation.RoleCode,
			"company":   db.UUIDString(invitation.CompanyPublicID),
		})
		if err != nil {
			return err
		}
		auditPublicID, _ := db.NewPublicID()
		return q.CreateAuditLog(ctx, db.CreateAuditLogParams{
			PublicID:       auditPublicID,
			CompanyID:      sql.NullInt64{Int64: int64(invitation.CompanyID), Valid: true},
			UserID:         sql.NullInt64{Int64: int64(user.ID), Valid: true},
			Action:         "invitation.accepted",
			EntityType:     "invitation",
			EntityPublicID: sql.NullString{String: publicID(invitation.PublicID), Valid: true},
			Metadata:       metadata,
		})
	})
	if errors.Is(err, errPlanSeatLimit) {
		httpx.WriteError(w, http.StatusConflict, "this plan's user limit is reached; ask an administrator to free a seat or upgrade the plan")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "accept invitation: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	company, err := h.q.GetCompanyByID(ctx, invitation.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.rbac.InvalidateUser(uuid.Must(uuid.FromBytes(acceptedUser.PublicID)))

	tokens, err := h.newSession(ctx, r, acceptedUser, company.ID, company.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "accept invitation: session creation failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	permissions, err := h.q.ListMemberPermissionCodes(ctx, db.ListMemberPermissionCodesParams{
		UserID:    acceptedUser.ID,
		CompanyID: company.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	companies, err := h.q.ListUserCompanies(ctx, acceptedUser.ID)
	if err != nil {
		slog.ErrorContext(ctx, "accept invitation: company list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	setBrowserRefreshCookie(w, r, &tokens)
	httpx.WriteSuccess(w, http.StatusOK, LoginResponse{
		SessionTokens: tokens,
		User:          userView(acceptedUser),
		Company:       companyViewFrom(company, invitation.RoleCode, invitation.RoleName),
		Role: LoginRoleView{
			Code:        invitation.RoleCode,
			Name:        invitation.RoleName,
			Permissions: permissions,
		},
		Companies: companyViews(companies),
	})
}

// RevokeInvitation POST /v1/invitations/{public_id}/revoke
func (h *InvitationHandler) RevokeInvitation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	publicIDBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}

	invitation, err := h.q.GetInvitationByPublicID(ctx, db.GetInvitationByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  publicIDBytes,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "invitation")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if invitation.AcceptedAt.Valid {
		httpx.WriteError(w, http.StatusConflict, "the invitation was already accepted; remove the member instead")
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.RevokeInvitation(ctx, db.RevokeInvitationParams{
			CompanyID: scope.CompanyID,
			PublicID:  publicIDBytes,
		}); err != nil {
			return err
		}

		// A revoked invite must not leave an "invited" member behind who can
		// never accept anything.
		if user, err := q.GetUserByEmail(ctx, invitation.Email); err == nil {
			if member, err := q.GetCompanyMember(ctx, db.GetCompanyMemberParams{
				CompanyID: scope.CompanyID, UserID: user.ID,
			}); err == nil && member.Status == "invited" {
				if err := q.RemoveCompanyMember(ctx, db.RemoveCompanyMemberParams{
					CompanyID: scope.CompanyID, ID: member.ID,
				}); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "revoke invitation: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, "invitation.revoked", "invitation", publicID(invitation.PublicID), map[string]interface{}{
		"email": invitation.Email,
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "invitation revoked"})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// invitationStatus turns three nullable columns into the one label the UI uses.
func invitationStatus(acceptedAt, revokedAt sql.NullTime, expiresAt time.Time) string {
	switch {
	case acceptedAt.Valid:
		return "accepted"
	case revokedAt.Valid:
		return "revoked"
	case time.Now().After(expiresAt):
		return "expired"
	default:
		return "pending"
	}
}

func validInvitationStatus(status string) bool {
	switch status {
	case "pending", "accepted", "revoked", "expired":
		return true
	}
	return false
}

// sendInvitationEmail mails the acceptance link. It runs in its own
// goroutine; failures are logged but never block the invite.
func sendInvitationEmail(ctx context.Context, m *mail.Mailer, to, firstName, companyName, inviterName, roleName, acceptURL string, expiresDays int) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	subject, textBody, htmlBody := mail.InviteEmail(firstName, companyName, inviterName, roleName, acceptURL, expiresDays)
	if err := m.SendHTML(to, subject, textBody, htmlBody); err != nil {
		slog.ErrorContext(ctx, "invitation email failed", "error", err, "to", to)
		return
	}
	slog.InfoContext(ctx, "invitation email sent", "to", to, "company", companyName)
}
