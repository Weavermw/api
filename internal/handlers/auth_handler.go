package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/konzani/buildflow/internal/audit"
	"github.com/konzani/buildflow/internal/auth"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// AuthHandler covers login, sessions, token rotation and recovery.
type AuthHandler struct {
	store
}

// NewAuthHandler wires the auth handler to its dependencies.
func NewAuthHandler(s store) *AuthHandler {
	return &AuthHandler{store: s}
}

// Brute-force limits (doc 9). Five bad passwords lock the account for 15 minutes.
const (
	maxFailedLogins = 5
	lockoutDuration = 15 * time.Minute
	refreshValidFor = 30 * 24 * time.Hour
	resetTokenTTL   = 24 * time.Hour
	verifyTokenTTL  = 7 * 24 * time.Hour
	minPasswordLen  = 10
)

// ---------------------------------------------------------------------------
// Response shapes
// ---------------------------------------------------------------------------

// UserView is the user as the API exposes it. The internal BIGINT id never
// leaves the process.
type UserView struct {
	PublicID        string `json:"public_id"`
	Email           string `json:"email"`
	FirstName       string `json:"first_name"`
	LastName        string `json:"last_name"`
	Phone           any    `json:"phone"`
	AvatarURL       any    `json:"avatar_url"`
	Status          string `json:"status"`
	EmailVerifiedAt any    `json:"email_verified_at"`
	IsPlatformAdmin bool   `json:"is_platform_admin"`
	LastLoginAt     any    `json:"last_login_at"`
}

// CompanyView is the tenant identity used by the desktop app.
type CompanyView struct {
	PublicID string `json:"public_id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	Status   string `json:"status"`
	RoleCode string `json:"role_code,omitempty"`
	RoleName string `json:"role_name,omitempty"`
}

// LoginRoleView describes the caller's role inside the active company. The full
// role view used by /v1/roles lives in role_handler.go.
type LoginRoleView struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

// SessionTokens is the credential pair returned to the desktop app.
type SessionTokens struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token,omitempty"`
	ExpiresIn    int64  `json:"expires_in"`
	SessionID    string `json:"session_id"`
}

const refreshCookieName = "w360_refresh_token"

func setBrowserRefreshCookie(w http.ResponseWriter, r *http.Request, tokens *SessionTokens) {
	if !browserRefreshCookieRequest(r) {
		return
	}
	setRefreshCookie(w, r, tokens.RefreshToken)
	tokens.RefreshToken = ""
}

func browserRefreshCookieRequest(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	parsed, err := url.Parse(origin)
	return err != nil || !strings.EqualFold(parsed.Hostname(), "wails.localhost")
}

func setRefreshCookie(w http.ResponseWriter, r *http.Request, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    token,
		Path:     "/v1/auth",
		HttpOnly: true,
		Secure:   secureCookieRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(refreshValidFor.Seconds()),
	})
}

func clearRefreshCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     refreshCookieName,
		Value:    "",
		Path:     "/v1/auth",
		HttpOnly: true,
		Secure:   secureCookieRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

func secureCookieRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host := r.Host
	if parsedHost, _, err := net.SplitHostPort(host); err == nil {
		host = parsedHost
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil && ip.IsLoopback() {
		return false
	}
	return true
}

// LoginResponse also carries the companies the user can switch between.
type LoginResponse struct {
	SessionTokens
	User      UserView      `json:"user"`
	Company   CompanyView   `json:"company"`
	Role      LoginRoleView `json:"role"`
	Companies []CompanyView `json:"companies"`
}

// ---------------------------------------------------------------------------
// Login
// ---------------------------------------------------------------------------

// LoginRequest accepts an optional company public_id so a user who belongs to
// several firms can pick one at sign-in.
type LoginRequest struct {
	Email     string `json:"email"`
	Password  string `json:"password"`
	CompanyID string `json:"company_id,omitempty"`
}

// Login exchanges email + password for an access/refresh pair.
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req LoginRequest
	if !decodeBody(w, r, &req) {
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" {
		httpx.WriteBadRequest(w, "email and password are required")
		return
	}

	user, err := h.q.GetUserByEmail(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		slog.InfoContext(ctx, "login failed", "email", email, "reason", "unknown_user", "ip", clientIP(r))
		httpx.WriteError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "login: user lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// A locked account is refused before the password is checked, so the lock
	// actually costs the attacker something.
	if user.LockedUntil.Valid && time.Now().Before(user.LockedUntil.Time) {
		remaining := time.Until(user.LockedUntil.Time).Round(time.Second)
		slog.WarnContext(ctx, "login failed", "email", email, "reason", "account_locked", "ip", clientIP(r))
		httpx.WriteError(w, http.StatusLocked, "account locked, retry in "+remaining.String())
		return
	}

	if ok, err := h.hasher.VerifyPassword(req.Password, user.PasswordHash); err != nil || !ok {
		h.recordFailedLogin(ctx, user)
		slog.WarnContext(ctx, "login failed", "email", email, "reason", "bad_password", "ip", clientIP(r))
		httpx.WriteError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	if user.Status != "active" {
		slog.WarnContext(ctx, "login failed", "email", email, "reason", "account_disabled", "ip", clientIP(r))
		httpx.WriteError(w, http.StatusForbidden, "account is disabled")
		return
	}

	companies, err := h.q.ListUserCompanies(ctx, user.ID)
	if err != nil {
		slog.ErrorContext(ctx, "login: company lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if len(companies) == 0 {
		httpx.WriteError(w, http.StatusForbidden, "you are not a member of any active company")
		return
	}

	index, err := pickCompany(companies, req.CompanyID)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	company := companies[index]

	permissions, err := h.q.ListMemberPermissionCodes(ctx, db.ListMemberPermissionCodesParams{
		UserID:    user.ID,
		CompanyID: company.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "login: permission lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	tokens, err := h.newSession(ctx, r, user, company.ID, company.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "login: session creation failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	if err := h.q.UpdateUserLastLogin(ctx, user.ID); err != nil {
		slog.WarnContext(ctx, "login: could not update last_login_at", "error", err)
	}

	userPublicID := publicID(user.PublicID)
	slog.InfoContext(ctx, "login success", "email", email, "user_id", user.ID, "company", company.Name, "ip", clientIP(r))
	_ = h.auditor.LogFromRequest(ctx, audit.ActionUserLogin, "user", userPublicID, audit.RequestContext{
		CompanyID: company.ID,
		UserID:    user.ID,
		IPAddress: clientIP(r),
		UserAgent: r.UserAgent(),
	}, map[string]interface{}{"session_id": tokens.SessionID})

	setBrowserRefreshCookie(w, r, &tokens)
	httpx.WriteSuccess(w, http.StatusOK, LoginResponse{
		SessionTokens: tokens,
		User:          userView(user),
		Company:       companyView(company),
		Role: LoginRoleView{
			Code:        company.RoleCode,
			Name:        company.RoleName,
			Permissions: permissions,
		},
		Companies: companyViews(companies),
	})
}

// recordFailedLogin bumps the counter and locks the account once the limit is
// reached (doc 9: failed_login_count + locked_until).
func (h *AuthHandler) recordFailedLogin(ctx context.Context, user db.User) {
	if user.FailedLoginCount+1 >= maxFailedLogins {
		_ = h.q.LockUserUntil(ctx, db.LockUserUntilParams{
			LockedUntil: sql.NullTime{Time: time.Now().Add(lockoutDuration), Valid: true},
			ID:          user.ID,
		})
		return
	}
	_ = h.q.IncrementFailedLogin(ctx, user.ID)
}

// pickCompany returns the index of the requested company, defaulting to the
// first one so single-company users never have to choose.
func pickCompany(companies []db.ListUserCompaniesRow, wanted string) (int, error) {
	if wanted == "" {
		return 0, nil
	}

	want, err := db.UUIDBytes(wanted)
	if err != nil {
		return 0, errors.New("invalid company_id")
	}
	for i, c := range companies {
		if string(c.PublicID) == string(want) {
			return i, nil
		}
	}
	return 0, errors.New("you are not a member of that company")
}

// ---------------------------------------------------------------------------
// Sessions
// ---------------------------------------------------------------------------

// newSession inserts a sessions row and returns the token pair for it. The
// refresh token itself is never stored - only its SHA-256 hash.
func (h *store) newSession(ctx context.Context, r *http.Request, user db.User, companyID uint64, companyPublicID []byte) (SessionTokens, error) {
	sessionID, sessionIDStr := db.NewPublicID()
	familyID := uuid.Must(uuid.NewV7())

	refreshToken, err := h.jwt.GenerateRefreshToken()
	if err != nil {
		return SessionTokens{}, err
	}

	_, err = h.q.CreateSession(ctx, db.CreateSessionParams{
		PublicID:         sessionID,
		UserID:           user.ID,
		CompanyID:        companyID,
		FamilyID:         familyID[:],
		RefreshTokenHash: hashToken(refreshToken),
		UserAgent:        sql.NullString{String: r.UserAgent(), Valid: r.UserAgent() != ""},
		IpAddress:        sql.NullString{String: clientIP(r), Valid: true},
		DeviceName:       sql.NullString{String: deviceName(r.UserAgent()), Valid: true},
		ExpiresAt:        time.Now().Add(refreshValidFor),
	})
	if err != nil {
		return SessionTokens{}, err
	}

	accessToken, err := h.jwt.GenerateAccessToken(uuid.Must(uuid.FromBytes(user.PublicID)), uuid.Must(uuid.FromBytes(companyPublicID)), sessionIDToUUID(sessionID))
	if err != nil {
		return SessionTokens{}, err
	}

	return SessionTokens{
		AccessToken:  accessToken,
		RefreshToken: refreshToken,
		ExpiresIn:    int64(h.accessTTL().Seconds()),
		SessionID:    sessionIDStr,
	}, nil
}

func sessionIDToUUID(b []byte) uuid.UUID {
	return uuid.Must(uuid.FromBytes(b))
}

// Refresh rotates the refresh token and returns a fresh access token. A
// refresh token that was already revoked is treated as theft: the whole
// session family is revoked (doc 6, sessions.family_id).
func (h *AuthHandler) Refresh(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req struct {
		RefreshToken string `json:"refresh_token"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	refreshCookieUsed := false
	if req.RefreshToken == "" {
		if cookie, err := r.Cookie(refreshCookieName); err == nil {
			req.RefreshToken = cookie.Value
			refreshCookieUsed = true
		}
	}
	if req.RefreshToken == "" {
		httpx.WriteBadRequest(w, "refresh_token is required")
		return
	}

	session, err := h.q.GetAnySessionByRefreshTokenHash(ctx, hashToken(req.RefreshToken))
	if errors.Is(err, sql.ErrNoRows) {
		clearRefreshCookie(w, r)
		httpx.WriteError(w, http.StatusUnauthorized, "invalid refresh token")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "refresh: session lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	if session.RevokedAt.Valid {
		clearRefreshCookie(w, r)
		_ = h.q.RevokeSessionFamily(ctx, session.FamilyID)
		slog.WarnContext(ctx, "refresh: reused a revoked token, family revoked", "family", db.UUIDString(session.FamilyID))
		httpx.WriteError(w, http.StatusUnauthorized, "invalid refresh token")
		return
	}

	if time.Now().After(session.ExpiresAt) {
		clearRefreshCookie(w, r)
		httpx.WriteError(w, http.StatusUnauthorized, "refresh token expired")
		return
	}

	user, err := h.q.GetUserByID(ctx, session.UserID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if user.Status != "active" || user.DeletedAt.Valid {
		httpx.WriteError(w, http.StatusForbidden, "account is disabled")
		return
	}

	company, err := h.q.GetCompanyByID(ctx, session.CompanyID)
	if err != nil || company.DeletedAt.Valid {
		httpx.WriteError(w, http.StatusForbidden, "company is unavailable")
		return
	}

	newRefreshToken, err := h.jwt.GenerateRefreshToken()
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	sessionPublicID, err := uuid.FromBytes(session.PublicID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	if err := h.q.RotateSessionRefreshToken(ctx, db.RotateSessionRefreshTokenParams{
		RefreshTokenHash: hashToken(newRefreshToken),
		PublicID:         session.PublicID,
	}); err != nil {
		slog.ErrorContext(ctx, "refresh: rotation failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	accessToken, err := h.jwt.GenerateAccessToken(uuid.Must(uuid.FromBytes(user.PublicID)), uuid.Must(uuid.FromBytes(company.PublicID)), sessionPublicID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	response := map[string]interface{}{
		"access_token": accessToken,
		"expires_in":   int64(h.accessTTL().Seconds()),
		"session_id":   sessionPublicID.String(),
		"company":      companyView(db.ListUserCompaniesRow{ID: company.ID, PublicID: company.PublicID, Name: company.Name, Slug: company.Slug, Status: company.Status}),
	}
	if refreshCookieUsed || browserRefreshCookieRequest(r) {
		setRefreshCookie(w, r, newRefreshToken)
	} else {
		response["refresh_token"] = newRefreshToken
	}
	httpx.WriteSuccess(w, http.StatusOK, response)
}

// Logout revokes the session the access token belongs to.
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	clearRefreshCookie(w, r)

	sessionID, ok := auth.GetSessionID(ctx)
	if !ok {
		httpx.WriteUnauthorized(w)
		return
	}

	if err := h.q.RevokeSession(ctx, sessionID[:]); err != nil {
		slog.ErrorContext(ctx, "logout: revoke failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// Best effort: attach the audit row to the caller's scope when the
	// membership still resolves. A removed member is already signed out below.
	if scope, ok := h.resolveScopeQuiet(ctx); ok {
		h.auditOf(r, scope, audit.ActionUserLogout, "session", sessionID.String(), nil)
		h.rbac.InvalidateUser(scope.UserPublicID)
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "logged out"})
}

// LogoutAll revokes every session for the current user (Windows app: "sign out
// of all devices").
func (h *AuthHandler) LogoutAll(w http.ResponseWriter, r *http.Request) {
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	if err := h.q.RevokeAllUserSessions(r.Context(), scope.UserID); err != nil {
		slog.ErrorContext(r.Context(), "logout-all: revoke failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionUserLogout, "user", scope.UserPublicID.String(), nil)
	h.rbac.InvalidateUser(scope.UserPublicID)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "signed out of all devices"})
}

// SwitchCompany re-issues tokens bound to another company the user belongs to.
// The old session is revoked so the active-company claim cannot be reused.
func (h *AuthHandler) SwitchCompany(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req struct {
		CompanyID string `json:"company_id"`
	}
	if !decodeBody(w, r, &req) {
		return
	}

	userPublicID, ok := auth.GetUserID(ctx)
	if !ok {
		httpx.WriteUnauthorized(w)
		return
	}

	targetPublicID, ok := parsePublicID(w, req.CompanyID)
	if !ok {
		return
	}

	member, err := h.q.GetMemberScope(ctx, db.GetMemberScopeParams{
		CompanyPublicID: targetPublicID,
		UserPublicID:    userPublicID[:],
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteForbidden(w, "membership in this company")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if member.MemberStatus != "active" {
		httpx.WriteError(w, http.StatusForbidden, "membership is "+member.MemberStatus)
		return
	}

	user, err := h.q.GetUserByID(ctx, member.UserID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	if sessionID, ok := auth.GetSessionID(ctx); ok {
		if err := h.q.RevokeSession(ctx, sessionID[:]); err != nil {
			slog.ErrorContext(ctx, "switch-company: revoke failed", "error", err)
		}
	}

	company, err := h.q.GetCompanyByID(ctx, member.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	tokens, err := h.newSession(ctx, r, user, company.ID, company.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "switch-company: session creation failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	permissions, err := h.q.ListMemberPermissionCodes(ctx, db.ListMemberPermissionCodesParams{
		UserID:    user.ID,
		CompanyID: company.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.rbac.InvalidateUser(userPublicID)
	h.auditOf(r, Scope{CompanyID: company.ID, UserID: user.ID}, "company.switched", "company", db.UUIDString(company.PublicID), nil)

	setBrowserRefreshCookie(w, r, &tokens)
	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"session": tokens,
		"company": companyView(db.ListUserCompaniesRow{
			ID:       company.ID,
			PublicID: company.PublicID,
			Name:     company.Name,
			Slug:     company.Slug,
			Status:   company.Status,
			RoleCode: member.RoleCode,
			RoleName: member.RoleName,
		}),
		"role":        map[string]string{"code": member.RoleCode, "name": member.RoleName},
		"permissions": permissions,
	})
}

// ---------------------------------------------------------------------------
// Me
// ---------------------------------------------------------------------------

// Me returns the caller, the active company, the role, the permission codes and
// every company the user can switch to (doc 7.7).
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	user, err := h.q.GetUserByID(ctx, scope.UserID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	permissions, ok := rbac.PermissionsFrom(ctx)
	if !ok {
		permissions, err = h.rbac.Permissions(ctx, scope.UserPublicID, scope.CompanyPublicID)
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}
	}

	companies, err := h.q.ListUserCompanies(ctx, scope.UserID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	company, err := h.q.GetCompanyByID(ctx, scope.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	permissionCodes := permissions.Codes()
	sort.Strings(permissionCodes)

	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{
		"user":        userView(user),
		"member":      memberView(scope),
		"company":     companyViewFrom(company, scope.RoleCode, scope.RoleName),
		"role":        map[string]string{"code": scope.RoleCode, "name": scope.RoleName},
		"permissions": permissionCodes,
		"companies":   companyViews(companies),
	})
}

// ---------------------------------------------------------------------------
// Recovery
// ---------------------------------------------------------------------------

// ForgotPassword always answers the same way, whether or not the address
// exists, so the endpoint cannot be used to enumerate accounts.
func (h *AuthHandler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req struct {
		Email string `json:"email"`
	}
	if !decodeBody(w, r, &req) {
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	generic := map[string]string{"message": "if that address exists, a reset link has been sent"}

	user, err := h.q.GetUserByEmail(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteSuccess(w, http.StatusAccepted, generic)
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if user.Status != "active" || user.DeletedAt.Valid {
		httpx.WriteSuccess(w, http.StatusAccepted, generic)
		return
	}

	raw, err := h.jwt.GenerateRefreshToken()
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	err = h.q.CreateAuthToken(ctx, db.CreateAuthTokenParams{
		UserID:    user.ID,
		Purpose:   "reset_password",
		TokenHash: hashToken(raw),
		ExpiresAt: time.Now().Add(resetTokenTTL),
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, Scope{UserID: user.ID}, "auth.password_reset_requested", "user", publicID(user.PublicID), nil)

	// Mail the reset link. Password reset is global (not company-scoped), so no
	// company name is attached to the email.
	go sendPasswordResetEmail(context.Background(), h.mailer, user.Email, user.FirstName, "", raw)

	httpx.WriteSuccess(w, http.StatusAccepted, map[string]interface{}{"message": "if that address exists, a reset link has been sent"})
}

// ResetPassword consumes a reset token, sets the new password and signs the
// user out everywhere.
func (h *AuthHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeBody(w, r, &req) {
		return
	}

	if len(req.Password) < minPasswordLen {
		httpx.WriteBadRequest(w, "password must be at least 10 characters")
		return
	}
	if req.Token == "" {
		httpx.WriteBadRequest(w, "token is required")
		return
	}

	token, err := h.q.GetAuthTokenByHash(ctx, db.GetAuthTokenByHashParams{
		TokenHash: hashToken(req.Token),
		Purpose:   "reset_password",
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid or expired reset token")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	hash, err := h.hasher.HashPassword(req.Password)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	if err := h.q.UpdateUserPassword(ctx, db.UpdateUserPasswordParams{PasswordHash: hash, ID: token.UserID}); err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if err := h.q.MarkAuthTokenUsed(ctx, token.ID); err != nil {
		httpx.WriteInternalError(w)
		return
	}

	// A password reset must invalidate every existing session.
	if user, err := h.q.GetUserByID(ctx, token.UserID); err == nil {
		_ = h.q.RevokeAllUserSessions(ctx, user.ID)
		h.rbac.InvalidateUser(uuid.Must(uuid.FromBytes(user.PublicID)))
	}

	h.auditOf(r, Scope{}, "auth.password_reset", "user", "", nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "password updated"})
}

// VerifyEmail consumes an email-verification token.
func (h *AuthHandler) VerifyEmail(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req struct {
		Token string `json:"token"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Token == "" {
		httpx.WriteBadRequest(w, "token is required")
		return
	}

	token, err := h.q.GetAuthTokenByHash(ctx, db.GetAuthTokenByHashParams{
		TokenHash: hashToken(req.Token),
		Purpose:   "verify_email",
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteError(w, http.StatusUnauthorized, "invalid or expired token")
		return
	}
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	if err := h.q.MarkEmailVerified(ctx, token.UserID); err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if err := h.q.MarkAuthTokenUsed(ctx, token.ID); err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, Scope{UserID: token.UserID}, "auth.email_verified", "user", "", nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "email verified"})
}

// VerifyEmailLink handles the one-click activation link mailed to new users:
// GET /v1/auth/verify-email?token=... It consumes the same token as the POST
// endpoint, then redirects the browser back to the public website.
func (h *AuthHandler) VerifyEmailLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	tokenStr := strings.TrimSpace(r.URL.Query().Get("token"))

	redirect := func(status string) {
		base := strings.TrimRight(os.Getenv("PUBLIC_WEB_URL"), "/")
		if base == "" {
			base = "http://localhost:5174"
		}
		http.Redirect(w, r, base+"/#email-"+status, http.StatusFound)
	}

	if tokenStr == "" {
		redirect("failed")
		return
	}
	token, err := h.q.GetAuthTokenByHash(ctx, db.GetAuthTokenByHashParams{
		TokenHash: hashToken(tokenStr),
		Purpose:   "verify_email",
	})
	if errors.Is(err, sql.ErrNoRows) {
		redirect("failed")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "verify-email link: lookup failed", "error", err)
		redirect("failed")
		return
	}
	if err := h.q.MarkEmailVerified(ctx, token.UserID); err != nil {
		slog.ErrorContext(ctx, "verify-email link: mark failed", "error", err)
		redirect("failed")
		return
	}
	if err := h.q.MarkAuthTokenUsed(ctx, token.ID); err != nil {
		slog.ErrorContext(ctx, "verify-email link: consume failed", "error", err)
		redirect("failed")
		return
	}
	h.auditOf(r, Scope{UserID: token.UserID}, "auth.email_verified", "user", "", nil)
	slog.InfoContext(ctx, "email verified via link", "user_id", token.UserID, "ip", clientIP(r))
	redirect("verified")
}

// ResendVerification emails a fresh activation link to the signed-in user.
// POST /v1/auth/resend-verification — requires a session, no permission.
func (h *AuthHandler) ResendVerification(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	user, err := h.q.GetUserByID(ctx, scope.UserID)
	if err != nil {
		slog.ErrorContext(ctx, "resend-verification: user lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if user.EmailVerifiedAt.Valid {
		httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "email already verified"})
		return
	}

	raw, err := h.jwt.GenerateRefreshToken()
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if err := h.q.CreateAuthToken(ctx, db.CreateAuthTokenParams{
		UserID:    user.ID,
		Purpose:   "verify_email",
		TokenHash: hashToken(raw),
		ExpiresAt: time.Now().Add(verifyTokenTTL),
	}); err != nil {
		slog.ErrorContext(ctx, "resend-verification: token create failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	companyName := ""
	if company, err := h.q.GetCompanyByID(ctx, scope.CompanyID); err == nil {
		companyName = company.Name
	}
	go sendVerificationEmail(context.Background(), h.mailer, user.Email, user.FirstName, companyName, raw)
	slog.InfoContext(ctx, "verification email resend requested", "email", user.Email, "ip", clientIP(r))

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "verification email sent"})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// accessTTL mirrors the JWT config so expires_in can never drift from the
// token's real lifetime.
func (h *store) accessTTL() time.Duration {
	return h.jwt.AccessTTL()
}

func userView(u db.User) UserView {
	return UserView{
		PublicID:        publicID(u.PublicID),
		Email:           u.Email,
		FirstName:       u.FirstName,
		LastName:        u.LastName,
		Phone:           nullStr(u.Phone),
		AvatarURL:       nullStr(u.AvatarUrl),
		Status:          u.Status,
		EmailVerifiedAt: nullTimeRFC3339(u.EmailVerifiedAt),
		IsPlatformAdmin: u.IsPlatformAdmin,
		LastLoginAt:     nullTimeRFC3339(u.LastLoginAt),
	}
}

func companyView(c db.ListUserCompaniesRow) CompanyView {
	return CompanyView{
		PublicID: publicID(c.PublicID),
		Name:     c.Name,
		Slug:     c.Slug,
		Status:   c.Status,
		RoleCode: c.RoleCode,
		RoleName: c.RoleName,
	}
}

func companyViewFrom(c db.Company, roleCode, roleName string) CompanyView {
	return CompanyView{
		PublicID: publicID(c.PublicID),
		Name:     c.Name,
		Slug:     c.Slug,
		Status:   c.Status,
		RoleCode: roleCode,
		RoleName: roleName,
	}
}

func companyViews(companies []db.ListUserCompaniesRow) []CompanyView {
	views := make([]CompanyView, 0, len(companies))
	for _, c := range companies {
		views = append(views, companyView(c))
	}
	return views
}

func memberView(s Scope) map[string]interface{} {
	return map[string]interface{}{
		"public_id": s.MemberPublicID.String(),
		"job_title": s.JobTitle,
		"status":    s.MemberState,
		"joined_at": nullTimeRFC3339(s.JoinedAt),
	}
}
