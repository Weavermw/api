package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/audit"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/mail"
	"github.com/konzani/buildflow/internal/rbac"
)

// UserHandler manages company members. A "user" is the global identity; a
// "member" is that user inside one company with exactly one role (doc 7.1).
type UserHandler struct {
	store
}

// NewUserHandler wires the member handler to its dependencies.
func NewUserHandler(s store) *UserHandler {
	return &UserHandler{store: s}
}

// MemberView is one row of the member list. Internal numeric ids are absent on
// purpose - the API speaks public_id only (doc 5).
type MemberView struct {
	PublicID  string     `json:"public_id"`
	User      MemberUser `json:"user"`
	Role      MemberRole `json:"role"`
	JobTitle  any        `json:"job_title"`
	Status    string     `json:"status"`
	JoinedAt  any        `json:"joined_at"`
	CreatedAt string     `json:"created_at"`
	UpdatedAt string     `json:"updated_at"`
}

// MemberUser is the slice of the global identity a colleague is allowed to see.
type MemberUser struct {
	PublicID  string `json:"public_id"`
	Email     string `json:"email"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	FullName  string `json:"full_name"`
	Status    string `json:"status"`
}

// MemberRole identifies the role a member holds inside this company.
type MemberRole struct {
	PublicID string `json:"public_id"`
	Code     string `json:"code"`
	Name     string `json:"name"`
}

// ListMembers returns one page of the company's members.
// GET /v1/users/members?limit=&offset=&status=&role=&search=
func (h *UserHandler) ListMembers(w http.ResponseWriter, r *http.Request) {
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

	query := r.URL.Query()
	filters := db.ListCompanyMembersParams{
		CompanyID: scope.CompanyID,
		Status:    sql.NullString{String: query.Get("status"), Valid: query.Get("status") != ""},
		RoleCode:  sql.NullString{String: query.Get("role"), Valid: query.Get("role") != ""},
		Search:    nilIfEmpty(strings.ToLower(strings.TrimSpace(query.Get("search")))),
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	}

	rows, err := h.q.ListCompanyMembers(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list members: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountCompanyMembers(ctx, db.CountCompanyMembersParams{
		CompanyID: scope.CompanyID,
		Status:    filters.Status,
		RoleCode:  filters.RoleCode,
		Search:    filters.Search,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list members: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	members := make([]MemberView, 0, len(rows))
	for _, row := range rows {
		members = append(members, MemberView{
			PublicID: publicID(row.PublicID),
			User: MemberUser{
				PublicID:  publicID(row.UserPublicID),
				Email:     row.UserEmail,
				FirstName: row.UserFirstName,
				LastName:  row.UserLastName,
				FullName:  strings.TrimSpace(row.UserFirstName + " " + row.UserLastName),
				Status:    row.UserStatus,
			},
			Role: MemberRole{
				PublicID: publicID(row.RolePublicID),
				Code:     row.RoleCode,
				Name:     row.RoleName,
			},
			JobTitle:  nullStr(row.JobTitle),
			Status:    row.Status,
			JoinedAt:  nullTimeRFC3339(row.JoinedAt),
			CreatedAt: timeRFC3339(row.CreatedAt),
			UpdatedAt: timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"members": members},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// AddMemberRequest invites or attaches an existing account to the company.
type AddMemberRequest struct {
	Email     string `json:"email"`
	RoleID    string `json:"role_id"` // public_id
	JobTitle  string `json:"job_title,omitempty"`
	FirstName string `json:"first_name,omitempty"`
	LastName  string `json:"last_name,omitempty"`
}

// AddMember attaches an existing user, or creates a disabled placeholder that
// the invitation flow completes. POST /v1/users/members
func (h *UserHandler) AddMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req AddMemberRequest
	if !decodeBody(w, r, &req) {
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if !strings.Contains(email, "@") {
		httpx.WriteBadRequest(w, "a valid email is required")
		return
	}

	role, ok := h.resolveAssignableRole(w, r, scope, req.RoleID)
	if !ok {
		return
	}

	existing, err := h.q.GetUserByEmail(ctx, email)
	switch {
	case err == nil:
		// Already known: refuse a duplicate membership.
		member, mErr := h.q.GetCompanyMember(ctx, db.GetCompanyMemberParams{CompanyID: scope.CompanyID, UserID: existing.ID})
		if mErr == nil && member.Status != "removed" {
			httpx.WriteError(w, http.StatusConflict, "that person is already a member of this company")
			return
		}
		if mErr != nil && !errors.Is(mErr, sql.ErrNoRows) {
			httpx.WriteInternalError(w)
			return
		}
	case errors.Is(err, sql.ErrNoRows):
		// New account. It is created disabled until the invitation is accepted,
		// which is when the password is set (doc 8).
		existing, err = h.createInvitedUser(ctx, email, req)
		if err != nil {
			slog.ErrorContext(ctx, "add member: user creation failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	default:
		httpx.WriteInternalError(w)
		return
	}

	memberPublicID, memberIDStr := db.NewPublicID()
	_, err = h.q.CreateCompanyMember(ctx, db.CreateCompanyMemberParams{
		PublicID:  memberPublicID,
		CompanyID: scope.CompanyID,
		UserID:    existing.ID,
		RoleID:    role.ID,
		JobTitle:  sql.NullString{String: req.JobTitle, Valid: req.JobTitle != ""},
		Status:    "invited",
		JoinedAt:  sql.NullTime{},
	})
	if err != nil {
		slog.ErrorContext(ctx, "add member: membership creation failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionUserInvite, "member", memberIDStr, map[string]interface{}{
		"email":     email,
		"role_id":   publicID(role.PublicID),
		"role_code": role.Code,
	})

	httpx.WriteSuccess(w, http.StatusCreated, map[string]interface{}{
		"public_id": memberIDStr,
		"email":     email,
		"role":      MemberRole{PublicID: publicID(role.PublicID), Code: role.Code, Name: role.Name},
		"status":    "invited",
	})
}

// createInvitedUser makes the global user row for someone who has not signed up
// yet. The password hash is deliberately unparseable and the account is
// disabled: the accept-invitation flow is what sets a real password.
func (h *UserHandler) createInvitedUser(ctx context.Context, email string, req AddMemberRequest) (db.User, error) {
	publicIDBytes, _ := db.NewPublicID()

	_, err := h.q.CreateInvitedUser(ctx, db.CreateInvitedUserParams{
		PublicID:     publicIDBytes,
		Email:        email,
		PasswordHash: "!", // no argon2 digest can ever equal this
		FirstName:    nonEmpty(req.FirstName, "Invited"),
		LastName:     nonEmpty(req.LastName, truncate(email, 20)),
	})
	if err != nil {
		return db.User{}, err
	}

	return h.q.GetUserByEmail(ctx, email)
}

func truncate(value string, max int) string {
	if len(value) <= max {
		return value
	}
	return value[:max]
}

// UpdateMemberRequest changes a member's role, job title or status.
type UpdateMemberRequest struct {
	RoleID   string `json:"role_id,omitempty"`
	JobTitle string `json:"job_title,omitempty"`
	Status   string `json:"status,omitempty"`
}

// UpdateMember patches one member. PATCH /v1/users/members/{public_id}
func (h *UserHandler) UpdateMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	targetPublicID, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}

	var req UpdateMemberRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.RoleID == "" && req.JobTitle == "" && req.Status == "" {
		httpx.WriteBadRequest(w, "nothing to update")
		return
	}

	target, err := h.q.GetCompanyMemberByPublicID(ctx, db.GetCompanyMemberByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  targetPublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "member")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	if req.Status != "" && !validMemberStatus(req.Status) {
		httpx.WriteBadRequest(w, "status must be invited, active or suspended")
		return
	}

	// Rule 5 (doc 7.6): nobody can change their own role.
	if req.RoleID != "" && target.UserID == scope.UserID {
		httpx.WriteError(w, http.StatusForbidden, "you cannot change your own role")
		return
	}

	if req.RoleID != "" {
		role, ok := h.resolveAssignableRole(w, r, scope, req.RoleID)
		if !ok {
			return
		}

		if role.Code == "owner" || target.RoleCode == "owner" {
			// Rule 1: only an owner may hand out or take away the owner role.
			if scope.RoleCode != "owner" {
				httpx.WriteForbidden(w, rbac.UsersUpdate)
				return
			}
		}

		// Rule 2: never demote the last active owner.
		if target.RoleCode == "owner" && role.Code != "owner" {
			owners, err := h.q.CountActiveOwners(ctx, scope.CompanyID)
			if err != nil {
				httpx.WriteInternalError(w)
				return
			}
			if owners <= 1 {
				httpx.WriteError(w, http.StatusConflict, "this is the last active owner; promote someone else first")
				return
			}
		}

		if err := h.q.UpdateCompanyMemberRole(ctx, db.UpdateCompanyMemberRoleParams{
			RoleID:    role.ID,
			CompanyID: scope.CompanyID,
			ID:        target.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "update member: role change failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}

		h.invalidateMember(target.UserPublicID)
		h.auditOf(r, scope, "member.role_changed", "member", publicID(target.PublicID), map[string]interface{}{
			"from": target.RoleCode,
			"to":   role.Code,
		})
	}

	if req.Status != "" {
		if target.RoleCode == "owner" && req.Status != "active" {
			owners, err := h.q.CountActiveOwners(ctx, scope.CompanyID)
			if err != nil {
				httpx.WriteInternalError(w)
				return
			}
			if owners <= 1 {
				httpx.WriteError(w, http.StatusConflict, "this is the last active owner; promote someone else first")
				return
			}
		}

		if err := h.q.UpdateCompanyMemberStatus(ctx, db.UpdateCompanyMemberStatusParams{
			Status:    req.Status,
			CompanyID: scope.CompanyID,
			ID:        target.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "update member: status change failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}

		h.invalidateMember(target.UserPublicID)
		h.auditOf(r, scope, "member.status_changed", "member", publicID(target.PublicID), map[string]interface{}{
			"from": target.Status,
			"to":   req.Status,
		})
	}

	if req.JobTitle != "" {
		err := h.q.UpdateCompanyMemberJobTitle(ctx, db.UpdateCompanyMemberJobTitleParams{
			JobTitle:  sql.NullString{String: req.JobTitle, Valid: true},
			CompanyID: scope.CompanyID,
			ID:        target.ID,
		})
		if err != nil {
			slog.ErrorContext(ctx, "update member: job title change failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "member updated"})
}

// RemoveMember drops a person from the company. DELETE /v1/users/members/{public_id}
func (h *UserHandler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	targetPublicID, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}

	target, err := h.q.GetCompanyMemberByPublicID(ctx, db.GetCompanyMemberByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  targetPublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "member")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	if target.UserID == scope.UserID {
		httpx.WriteError(w, http.StatusForbidden, "use company closure to leave the company")
		return
	}

	if target.RoleCode == "owner" {
		owners, err := h.q.CountActiveOwners(ctx, scope.CompanyID)
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}
		if owners <= 1 {
			httpx.WriteError(w, http.StatusConflict, "this is the last active owner; promote someone else first")
			return
		}
	}

	if err := h.q.RemoveCompanyMember(ctx, db.RemoveCompanyMemberParams{
		CompanyID: scope.CompanyID,
		ID:        target.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "remove member: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.invalidateMember(target.UserPublicID)
	h.auditOf(r, scope, audit.ActionUserRemove, "member", publicID(target.PublicID), map[string]interface{}{
		"email": target.UserEmail,
	})

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "member removed"})
}

// resolveAssignableRole turns a role public_id into a role the caller is allowed
// to hand out: it must belong to this company (doc 7.6 rule 6) and its
// permissions must be a subset of the caller's (rule 1).
func (h *UserHandler) resolveAssignableRole(w http.ResponseWriter, r *http.Request, scope Scope, rolePublicID string) (db.Role, bool) {
	if rolePublicID == "" {
		httpx.WriteBadRequest(w, "role_id is required")
		return db.Role{}, false
	}

	raw, ok := parsePublicID(w, rolePublicID)
	if !ok {
		return db.Role{}, false
	}

	role, err := h.q.GetCompanyRole(r.Context(), db.GetCompanyRoleParams{
		CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
		PublicID:  raw,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "role")
		return db.Role{}, false
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return db.Role{}, false
	}

	granted, err := h.rbac.Permissions(r.Context(), scope.UserPublicID, scope.CompanyPublicID)
	if err != nil {
		httpx.WriteInternalError(w)
		return db.Role{}, false
	}

	rolePermissions, err := h.q.ListRolePermissionCodes(r.Context(), role.ID)
	if err != nil {
		httpx.WriteInternalError(w)
		return db.Role{}, false
	}

	for _, code := range rolePermissions {
		if !granted.Has(code) {
			httpx.WriteError(w, http.StatusForbidden, "you cannot assign a role that grants "+code)
			return db.Role{}, false
		}
	}

	return role, true
}

// ResetMemberPassword mails the member a one-click link that opens the
// reset-password screen. The token is a normal reset_password auth token, so it
// works exactly like the self-service forgot-password flow - it just lets an
// administrator trigger it for somebody who cannot get in.
// POST /v1/users/members/{public_id}/reset-password
func (h *UserHandler) ResetMemberPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	targetPublicID, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}

	target, err := h.q.GetCompanyMemberByPublicID(ctx, db.GetCompanyMemberByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  targetPublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "member")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	user, err := h.q.GetUserByID(ctx, target.UserID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if user.Status != "active" || user.DeletedAt.Valid {
		httpx.WriteError(w, http.StatusConflict, "this account is not active")
		return
	}

	raw, err := h.jwt.GenerateRefreshToken()
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if err := h.q.CreateAuthToken(ctx, db.CreateAuthTokenParams{
		UserID:    user.ID,
		Purpose:   "reset_password",
		TokenHash: hashToken(raw),
		ExpiresAt: time.Now().Add(resetTokenTTL),
	}); err != nil {
		slog.ErrorContext(ctx, "member password reset: token insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, "auth.password_reset_requested", "member", publicID(target.PublicID), map[string]interface{}{
		"email": target.UserEmail,
	})

	companyName := ""
	if c, err := h.q.GetCompanyByID(ctx, scope.CompanyID); err == nil {
		companyName = c.Name
	}
	go sendPasswordResetEmail(context.Background(), h.mailer, user.Email, user.FirstName, companyName, raw)

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "reset link sent"})
}

// sendPasswordResetEmail mails the reset link. The link hits the public
// reset-password screen; the API base is only needed by flows that bounce
// through an API GET, which this one does not.
func sendPasswordResetEmail(ctx context.Context, m *mail.Mailer, to, firstName, companyName, token string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	webBase := strings.TrimRight(os.Getenv("PUBLIC_WEB_URL"), "/")
	if webBase == "" {
		webBase = "http://localhost:5173"
	}
	resetURL := webBase + "/reset-password?token=" + token

	subject, textBody, htmlBody := mail.ResetPasswordEmail(firstName, companyName, resetURL)
	if err := m.SendHTML(to, subject, textBody, htmlBody); err != nil {
		slog.ErrorContext(ctx, "password reset email failed", "error", err, "to", to)
		return
	}
	slog.InfoContext(ctx, "password reset email sent", "to", to)
}

func validMemberStatus(status string) bool {
	switch status {
	case "invited", "active", "suspended":
		return true
	}
	return false
}

func nonEmpty(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

func nilIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
