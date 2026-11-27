package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"database/sql"

	"github.com/konzani/buildflow/internal/auth"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// SessionHandler lists and revokes the caller's signed-in devices. The desktop
// app needs this to honour "sign out everywhere" (doc 9).
type SessionHandler struct {
	store
}

// NewSessionHandler wires the session handler to its dependencies.
func NewSessionHandler(s store) *SessionHandler {
	return &SessionHandler{store: s}
}

// SessionView is one active session.
type SessionView struct {
	PublicID   string `json:"public_id"`
	Company    string `json:"company"`
	DeviceName any    `json:"device_name"`
	IPAddress  any    `json:"ip_address"`
	LastUsedAt string `json:"last_used_at"`
	ExpiresAt  string `json:"expires_at"`
	CreatedAt  string `json:"created_at"`
	IsCurrent  bool   `json:"is_current"`
}

// ListSessions GET /v1/sessions?limit=&offset=
func (h *SessionHandler) ListSessions(w http.ResponseWriter, r *http.Request) {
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

	// The token's sid marks which row is "this device", so the UI can grey it out.
	var currentSession []byte
	if sessionID, ok := auth.GetSessionID(ctx); ok {
		currentSession = sessionID[:]
	}

	rows, err := h.q.ListUserSessions(ctx, db.ListUserSessionsParams{
		CurrentSession: currentSession,
		UserID:         scope.UserID,
		Limit:          int32(page.Limit),
		Offset:         int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list sessions: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountUserSessions(ctx, scope.UserID)
	if err != nil {
		slog.ErrorContext(ctx, "list sessions: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	sessions := make([]SessionView, 0, len(rows))
	for _, row := range rows {
		sessions = append(sessions, SessionView{
			PublicID:   publicID(row.PublicID),
			Company:    row.CompanyName,
			DeviceName: nullStr(row.DeviceName),
			IPAddress:  nullStr(row.IpAddress),
			LastUsedAt: timeRFC3339(row.LastUsedAt),
			ExpiresAt:  timeRFC3339(row.ExpiresAt),
			CreatedAt:  timeRFC3339(row.CreatedAt),
			IsCurrent:  row.IsCurrent,
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"sessions": sessions},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// RevokeSession signs one other device out. DELETE /v1/sessions/{public_id}
func (h *SessionHandler) RevokeSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	targetPublicID, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}

	session, err := h.q.GetSessionByPublicID(ctx, targetPublicID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "session")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "revoke session: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// Ownership is checked against the token's user, never against a value from
	// the request.
	if session.UserID != scope.UserID {
		httpx.WriteNotFound(w, "session")
		return
	}

	if err := h.q.RevokeSession(ctx, targetPublicID); err != nil {
		slog.ErrorContext(ctx, "revoke session: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// Signing a device out of every company must not leave its cached
	// permissions behind.
	h.rbac.InvalidateUser(scope.UserPublicID)
	h.auditOf(r, scope, "session.revoked", "session", r.PathValue("public_id"), map[string]interface{}{
		"revoked_at": time.Now().UTC().Format(time.RFC3339),
	})

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "session revoked"})
}
