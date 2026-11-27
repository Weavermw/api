package rbac

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/konzani/buildflow/internal/auth"
	"github.com/konzani/buildflow/internal/httpx"
)

// PermissionSet is the set of permission codes granted to one member inside
// one company. Deny by default: a code that is not present is refused.
type PermissionSet map[string]struct{}

type contextKey string

// permissionsKey carries the PermissionSet that Require loaded, so a handler
// (for example GET /v1/me) does not query the grants a second time.
const permissionsKey contextKey = "permissions"

// PermissionsFrom reads the permission set stored by Require.
func PermissionsFrom(ctx context.Context) (PermissionSet, bool) {
	permissions, ok := ctx.Value(permissionsKey).(PermissionSet)
	return permissions, ok
}

// Has reports whether the set contains the permission code.
func (p PermissionSet) Has(code string) bool {
	_, ok := p[code]
	return ok
}

// Codes returns the permission list in unspecified order, for responses.
func (p PermissionSet) Codes() []string {
	codes := make([]string, 0, len(p))
	for code := range p {
		codes = append(codes, code)
	}
	return codes
}

// Loader reads the granted permission codes for a member. Implemented by the
// handlers package so rbac does not have to know about sqlc.
type Loader interface {
	LoadPermissions(ctx context.Context, userID, companyID uuid.UUID) (PermissionSet, error)
}

// cacheKey scopes permissions per company: the same person has a different
// role, and therefore different permissions, in each company they belong to.
type cacheKey struct {
	userID    uuid.UUID
	companyID uuid.UUID
}

type cacheEntry struct {
	permissions PermissionSet
	expiresAt   time.Time
}

// Service answers permission checks and enforces them on handlers.
type Service struct {
	loader Loader
	ttl    time.Duration

	mu    sync.RWMutex
	cache map[cacheKey]cacheEntry
}

// NewService creates a permission service. Cached grants expire after ttl so a
// role change takes effect quickly without restarting the API (doc 7.7).
func NewService(loader Loader, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	return &Service{loader: loader, ttl: ttl, cache: make(map[cacheKey]cacheEntry)}
}

// Permissions returns the granted codes for the member identified by the two
// public IDs carried in the JWT, loading them on cache miss.
func (s *Service) Permissions(ctx context.Context, userID, companyID uuid.UUID) (PermissionSet, error) {
	key := cacheKey{userID, companyID}

	s.mu.RLock()
	entry, ok := s.cache[key]
	s.mu.RUnlock()

	if ok && entry.expiresAt.After(time.Now()) {
		return entry.permissions, nil
	}

	permissions, err := s.loader.LoadPermissions(ctx, userID, companyID)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	s.cache[key] = cacheEntry{permissions: permissions, expiresAt: time.Now().Add(s.ttl)}
	s.mu.Unlock()

	return permissions, nil
}

// InvalidateUser drops cached grants for one user across every company. Call
// it after changing a member's role or status.
func (s *Service) InvalidateUser(userID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for key := range s.cache {
		if key.userID == userID {
			delete(s.cache, key)
		}
	}
}

// InvalidateCompany drops every cached grant inside one company. Call it after
// changing the permissions of a role that company's members hold.
func (s *Service) InvalidateCompany(companyID uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for key := range s.cache {
		if key.companyID == companyID {
			delete(s.cache, key)
		}
	}
}

// Clear empties the whole cache. Used by tests and after editing the system
// role catalog.
func (s *Service) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.cache = make(map[cacheKey]cacheEntry)
}

// Require refuses the request unless the caller holds the permission code.
// 401 when nobody is logged in, 403 when the permission is missing (doc 7.7).
// Wrap it inside auth.Required so the claims are already in the context:
//
//	mux.Handle("GET /v1/users/members", auth.Required(rbac.Require("users.view")(h)))
func (s *Service) Require(code string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		userID, ok := auth.GetUserID(ctx)
		if !ok {
			httpx.WriteUnauthorized(w)
			return
		}

		companyID, ok := auth.GetCompanyID(ctx)
		if !ok {
			httpx.WriteUnauthorized(w)
			return
		}

		permissions, err := s.Permissions(ctx, userID, companyID)
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}

		if !permissions.Has(code) {
			httpx.WriteForbidden(w, code)
			return
		}

		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), permissionsKey, permissions)))
	})
}

// RequireAny refuses the request unless the caller holds at least one of the
// permission codes. The loaded grants are placed in the context just like
// Require so handlers can still apply entity-specific authorization.
func (s *Service) RequireAny(codes []string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		userID, ok := auth.GetUserID(ctx)
		if !ok {
			httpx.WriteUnauthorized(w)
			return
		}

		companyID, ok := auth.GetCompanyID(ctx)
		if !ok {
			httpx.WriteUnauthorized(w)
			return
		}

		permissions, err := s.Permissions(ctx, userID, companyID)
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}

		for _, code := range codes {
			if permissions.Has(code) {
				next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, permissionsKey, permissions)))
				return
			}
		}

		httpx.WriteForbidden(w, strings.Join(codes, " or "))
	})
}
