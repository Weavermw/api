package handlers

import (
	"context"
	"database/sql"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
)

// seedDocumentCatalogue gives a brand new company the 21 document types and the
// starter folder tree from doc 7. It runs inside the register-company
// transaction, so a company is never committed without somewhere to put a file.
//
// Companies that already existed when Phase 2 shipped are backfilled by
// migration 20261101120600_seed_document_types_and_folders.sql instead, because
// that data has to be there before any handler can run.
func seedDocumentCatalogue(ctx context.Context, q *db.Queries, companyID uint64) error {
	for _, seed := range documents.SeedTypes() {
		typePublicID, _ := db.NewPublicID()
		if err := q.InsertSeedDocumentType(ctx, db.InsertSeedDocumentTypeParams{
			PublicID:               typePublicID,
			CompanyID:              companyID,
			Code:                   seed.Code,
			Name:                   seed.Name,
			Category:               seed.Category,
			Prefix:                 seed.Prefix,
			RequiresApproval:       seed.RequiresApproval,
			RequiresExpiry:         seed.RequiresExpiry,
			DefaultConfidentiality: seed.DefaultConfidentiality,
			SortOrder:              seed.SortOrder,
		}); err != nil {
			return err
		}
	}

	// The root is the only folder with a NULL parent. Every other folder in the
	// company hangs below it, which is what keeps "no two folders with the same
	// name in one place" enforceable through a unique index (doc 4.3).
	rootPublicID, _ := db.NewPublicID()
	created, err := q.InsertRootFolder(ctx, db.InsertRootFolderParams{
		PublicID:  rootPublicID,
		CompanyID: companyID,
	})
	if err != nil {
		return err
	}
	rootID, err := created.LastInsertId()
	if err != nil {
		return err
	}

	for _, name := range documents.StarterFolderNames() {
		folderPublicID, _ := db.NewPublicID()
		if err := q.InsertSeedFolder(ctx, db.InsertSeedFolderParams{
			PublicID:  folderPublicID,
			CompanyID: companyID,
			ParentID:  sql.NullInt64{Int64: rootID, Valid: true},
			Name:      name,
		}); err != nil {
			return err
		}
	}

	return nil
}

// companyRootFolder returns the tenant's root folder, creating it if the company
// predates Phase 2 and no backfill reached it. A missing root would otherwise turn
// every upload into a 400 for a reason nobody can see.
func (h *store) companyRootFolder(ctx context.Context, companyID uint64) (db.DocumentFolder, error) {
	root, err := h.q.GetRootFolder(ctx, companyID)
	if err == nil {
		return root, nil
	}
	if err != sql.ErrNoRows {
		return db.DocumentFolder{}, err
	}

	rootPublicID, _ := db.NewPublicID()
	created, err := h.q.InsertRootFolder(ctx, db.InsertRootFolderParams{
		PublicID:  rootPublicID,
		CompanyID: companyID,
	})
	if err != nil {
		return db.DocumentFolder{}, err
	}
	rootID, err := created.LastInsertId()
	if err != nil {
		return db.DocumentFolder{}, err
	}
	return h.q.GetFolderByID(ctx, db.GetFolderByIDParams{CompanyID: companyID, ID: uint64(rootID)})
}
