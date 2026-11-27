package handlers

import (
	"context"

	"github.com/google/uuid"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/rbac"
)

// PermissionLoader implements rbac.Loader on top of the generated queries, so
// rbac never has to import sqlc.
type PermissionLoader struct {
	q *db.Queries
}

// NewPermissionLoader builds the loader used by the permission cache.
func NewPermissionLoader(q *db.Queries) *PermissionLoader {
	return &PermissionLoader{q: q}
}

// LoadPermissions reads the granted codes for one member of one company. The
// JWT only carries public IDs, and those are the only values used here.
func (l *PermissionLoader) LoadPermissions(ctx context.Context, userID, companyID uuid.UUID) (rbac.PermissionSet, error) {
	codes, err := l.q.ListPermissionCodesByPublicID(ctx, db.ListPermissionCodesByPublicIDParams{
		UserPublicID:    userID[:],
		CompanyPublicID: companyID[:],
	})
	if err != nil {
		return nil, err
	}

	permissions := make(rbac.PermissionSet, len(codes))
	for _, code := range codes {
		permissions[code] = struct{}{}
	}
	return permissions, nil
}
