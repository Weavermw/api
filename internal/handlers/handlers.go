package handlers

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/konzani/buildflow/internal/audit"
	"github.com/konzani/buildflow/internal/auth"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/hrsec"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/mail"
	"github.com/konzani/buildflow/internal/rbac"
	"github.com/konzani/buildflow/internal/storage"
)

// store bundles everything a handler needs. Handlers embed it so each domain
// package stays small and dependencies are wired in exactly one place.
type store struct {
	q       *db.Queries
	sqlDB   *sql.DB
	hasher  *auth.PasswordHasher
	jwt     *auth.JWTManager
	auditor *audit.Auditor
	rbac    *rbac.Service
	// objects is where Phase 2 puts file bytes. It is an interface, so the API
	// behaves identically on a local folder and on a bucket (doc 2).
	objects storage.Store
	uploads UploadSettings
	// hrFields opens the encrypted employee identity and account fields. It is a
	// dependency rather than a package function because the key belongs to the
	// deployment, and Phase 3 section 12 says a national ID may only be read back by
	// somebody who also holds hr.employees.view_sensitive - the cipher being present
	// is what makes reading it possible at all.
	hrFields *hrsec.FieldCipher
	// mailer sends transactional email (verification, receipts). It is nil-safe:
	// Enabled() is false until SMTP_* env vars are set.
	mailer *mail.Mailer
}

// UploadSettings carries the ceilings that are the server's own, not the tenant's.
// The per-plan limits come from the subscription; these are the outer bounds that
// a plan row can never exceed.
type UploadSettings struct {
	// MaxFileBytes is the hard ceiling for one upload (doc 10).
	MaxFileBytes int64
	// DefaultMaxStorageMB applies when a company has no subscription row at all,
	// which happens in development and for a tenant that has not been billed yet.
	DefaultMaxStorageMB int64
	// PresignTTL is how long a temporary download URL stays valid. The local driver
	// cannot honour it and says so.
	PresignTTL time.Duration
	// UnattachedRetention is how long a file may sit without being attached to a
	// document before the cleanup job removes it (doc 6.1 step 3).
	UnattachedRetention time.Duration
}

// NewStore bundles the dependencies every handler shares. The returned type is
// unexported on purpose: handlers embed it, and main builds it once.
func NewStore(q *db.Queries, sqlDB *sql.DB, hasher *auth.PasswordHasher, jwt *auth.JWTManager, auditor *audit.Auditor, permissions *rbac.Service, objects storage.Store, uploads UploadSettings, hrFields *hrsec.FieldCipher) store {
	return store{q: q, sqlDB: sqlDB, hasher: hasher, jwt: jwt, auditor: auditor, rbac: permissions,
		objects: objects, uploads: uploads, hrFields: hrFields, mailer: mail.New()}
}

// Scope is the verified "who are you in which company" answer for a request.
// The numeric IDs are internal only - they never appear in a response, and the
// company ID always comes from the signed token, never from the request (doc 9).
type Scope struct {
	CompanyID   uint64
	UserID      uint64
	MemberID    uint64
	RoleID      uint64
	RoleCode    string
	RoleName    string
	MemberState string
	Email       string
	JobTitle    string
	JoinedAt    sql.NullTime

	CompanyPublicID uuid.UUID
	UserPublicID    uuid.UUID
	MemberPublicID  uuid.UUID

	IsPlatformAdmin bool
}

// ErrNotMember means the token is valid but the user is not (or is no longer)
// an active member of the company in the token.
var ErrNotMember = errors.New("not a member of this company")

// resolveScope turns the two public IDs in the JWT into the numeric IDs the
// tenant queries need, and refuses the request when the membership is missing.
func (h *store) resolveScope(w http.ResponseWriter, r *http.Request) (Scope, bool) {
	ctx := r.Context()

	userPublicID, ok := auth.GetUserID(ctx)
	if !ok {
		httpx.WriteUnauthorized(w)
		return Scope{}, false
	}

	companyPublicID, ok := auth.GetCompanyID(ctx)
	if !ok {
		httpx.WriteUnauthorized(w)
		return Scope{}, false
	}

	scope, err := h.scopeFor(ctx, userPublicID, companyPublicID)
	switch {
	case errors.Is(err, ErrNotMember):
		httpx.WriteForbidden(w, "membership in this company")
		return Scope{}, false
	case err != nil:
		httpx.WriteInternalError(w)
		return Scope{}, false
	}

	// Reads, billing/auth/admin paths, and company-profile updates needed during
	// checkout remain available after expiry. Other writes require an active
	// subscription.
	if !subscriptionGateExempt(r.Method, r.URL.Path) {
		if sub, err := h.q.GetSubscriptionByCompany(ctx, scope.CompanyID); err == nil {
			if !subscriptionWriteAllowed(sub, time.Now().UTC()) {
				httpx.WriteError(w, http.StatusPaymentRequired, "subscription_inactive")
				return Scope{}, false
			}
		}
	}

	return scope, true
}

func subscriptionGateExempt(method, path string) bool {
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return true
	}
	if strings.HasPrefix(path, "/v1/subscription") ||
		strings.HasPrefix(path, "/v1/auth") ||
		strings.HasPrefix(path, "/v1/admin/") {
		return true
	}
	return method == http.MethodPatch && path == "/v1/company"
}

// scopeFor is resolveScope without the HTTP side effects, for callers that must
// not fail the request when the membership is gone (logout).
func (h *store) scopeFor(ctx context.Context, userPublicID, companyPublicID uuid.UUID) (Scope, error) {
	row, err := h.q.GetMemberScope(ctx, db.GetMemberScopeParams{
		CompanyPublicID: companyPublicID[:],
		UserPublicID:    userPublicID[:],
	})
	if errors.Is(err, sql.ErrNoRows) {
		return Scope{}, ErrNotMember
	}
	if err != nil {
		return Scope{}, err
	}

	memberPublicID, err := uuid.FromBytes(row.MemberPublicID)
	if err != nil {
		return Scope{}, err
	}

	return Scope{
		CompanyID:       row.CompanyID,
		UserID:          row.UserID,
		MemberID:        row.MemberID,
		RoleID:          row.RoleID,
		RoleCode:        row.RoleCode,
		RoleName:        row.RoleName,
		MemberState:     row.MemberStatus,
		Email:           row.UserEmail,
		JobTitle:        row.JobTitle.String,
		JoinedAt:        row.JoinedAt,
		CompanyPublicID: companyPublicID,
		UserPublicID:    userPublicID,
		MemberPublicID:  memberPublicID,
		IsPlatformAdmin: row.IsPlatformAdmin,
	}, nil
}

// resolveScopeQuiet resolves the caller's scope without writing anything. It is
// used where the operation has already succeeded (logout auditing).
func (h *store) resolveScopeQuiet(ctx context.Context) (Scope, bool) {
	userPublicID, ok := auth.GetUserID(ctx)
	if !ok {
		return Scope{}, false
	}

	companyPublicID, ok := auth.GetCompanyID(ctx)
	if !ok {
		return Scope{}, false
	}

	scope, err := h.scopeFor(ctx, userPublicID, companyPublicID)
	if err != nil {
		return Scope{}, false
	}
	return scope, true
}

// auditOf writes an audit row for the current request and the resolved scope.
// Audit failures never fail the request itself.
func (h *store) auditOf(r *http.Request, scope Scope, action, entityType, entityPublicID string, metadata map[string]interface{}) {
	_ = h.auditor.LogFromRequest(r.Context(), action, entityType, entityPublicID, audit.RequestContext{
		CompanyID: scope.CompanyID,
		UserID:    scope.UserID,
		IPAddress: clientIP(r),
		UserAgent: r.UserAgent(),
	}, metadata)
}

// callerHas reports whether the request carries a permission the route guard
// already loaded. It is not a substitute for guarding a route - protect() does
// that - it is for the one permission that changes what a permitted response
// contains, like hr.employees.view_sensitive, where the caller is allowed the
// record and the question is which fields of it they are allowed to see.
func (h *store) callerHas(ctx context.Context, code string) bool {
	permissions, ok := rbac.PermissionsFrom(ctx)
	if !ok {
		return false
	}
	return permissions.Has(code)
}

// invalidateMember drops the cached permissions of a member addressed by the
// stored BINARY(16) value. Every role or membership change must call this, or
// the old grants stay visible until the cache entry expires (doc 7.7).
func (h *store) invalidateMember(memberUserPublicID []byte) {
	id, err := uuid.FromBytes(memberUserPublicID)
	if err != nil {
		return
	}
	h.rbac.InvalidateUser(id)
}

// errPlanSeatLimit is returned inside a transaction when adding one more
// company member would exceed the subscription plan's user cap.
var errPlanSeatLimit = errors.New("plan user limit reached")

// effectivePlanCap resolves the cap that applies to one company: a per-company
// override set from the console wins over the plan's own limit. 0 means
// unlimited at both levels.
func effectivePlanCap(plan uint32, override sql.NullInt32) uint32 {
	if override.Valid {
		return uint32(override.Int32)
	}
	return plan
}

// checkPlanSeatLimit enforces plans.max_users for a company about to gain one
// member seat. Seats are counted exactly like the members list and the seat
// meter: every membership that is not 'removed' occupies one, so an invited or
// suspended member already holds their seat. A missing subscription row leaves
// the limit unenforced, matching the project cap in createProject. A cap of 0
// means unlimited.
func checkPlanSeatLimit(ctx context.Context, q *db.Queries, companyID uint64) error {
	subscription, err := q.GetSubscriptionByCompany(ctx, companyID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	maxUsers := effectivePlanCap(subscription.PlanMaxUsers, subscription.CompanyMaxUsersOverride)
	if maxUsers == 0 {
		return nil
	}
	used, err := q.CountCompanyMembers(ctx, db.CountCompanyMembersParams{CompanyID: companyID})
	if err != nil {
		return err
	}
	if used >= int64(maxUsers) {
		return errPlanSeatLimit
	}
	return nil
}

// decodeBody reads a JSON request body, rejecting unknown fields so a client
// typo cannot be silently ignored.
func decodeBody(w http.ResponseWriter, r *http.Request, dst interface{}) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		httpx.WriteBadRequest(w, "invalid request body: "+err.Error())
		return false
	}
	return true
}

// parsePublicID turns a path segment or body field into BINARY(16).
func parsePublicID(w http.ResponseWriter, raw string) ([]byte, bool) {
	id, err := db.UUIDBytes(raw)
	if err != nil {
		httpx.WriteBadRequest(w, "invalid public_id")
		return nil, false
	}
	return id, true
}

// hashToken stores only the SHA-256 of a refresh or invitation token.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// clientIP prefers the proxy hop, which is the only address that is meaningful
// behind a load balancer.
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx > 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return strings.TrimSpace(xff)
	}
	if real := r.Header.Get("X-Real-IP"); real != "" {
		return strings.TrimSpace(real)
	}

	// RemoteAddr is "host:port", or "[v6]:port" for IPv6.
	addr := r.RemoteAddr
	if strings.HasPrefix(addr, "[") {
		if end := strings.IndexByte(addr, ']'); end > 0 {
			return addr[1:end]
		}
		return addr
	}
	if host, _, found := strings.Cut(addr, ":"); found {
		return host
	}
	return addr
}

// deviceName is a short label for the session list.
func deviceName(userAgent string) string {
	if len(userAgent) > 100 {
		return userAgent[:100]
	}
	return userAgent
}

// timeRFC3339 formats a timestamp for the desktop app. Everything is stored in
// UTC and converted to Africa/Blantyre in the UI (doc 5).
func timeRFC3339(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

func nullTimeRFC3339(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format(time.RFC3339)
}

func nullStr(s sql.NullString) any {
	if !s.Valid {
		return nil
	}
	return s.String
}

func nullStrStr(s sql.NullString) string {
	if !s.Valid {
		return ""
	}
	return s.String
}

// textAny unwraps the interface{} values sqlc hands back for COALESCE'd
// expressions, which MySQL drivers may deliver as []byte rather than string.
func textAny(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return fmt.Sprint(t)
	}
}

// toNullString turns an empty query-string filter into SQL NULL, which is what
// the "(narg IS NULL OR ...)" pattern in every list query expects.
func toNullString(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}

func nullInt(i sql.NullInt64) any {
	if !i.Valid {
		return nil
	}
	return i.Int64
}

// publicID renders a stored BINARY(16) as a UUID string.
func publicID(b []byte) string {
	return db.UUIDString(b)
}
