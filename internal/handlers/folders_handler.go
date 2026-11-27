package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// FoldersHandler serves the tree a company files into (doc 4.3, 11).
type FoldersHandler struct {
	store
}

// NewFoldersHandler wires the folder handler to its dependencies.
func NewFoldersHandler(s store) *FoldersHandler {
	return &FoldersHandler{store: s}
}

// maxFolderNameLen matches document_folders.name.
const maxFolderNameLen = 120

// maxFolderDepth bounds the ancestor walk a move does. A tree that needs more than
// this is a tree nobody can navigate in a sidebar either.
const maxFolderDepth = 50

// FolderView is one folder. ParentPublicID is null for the root, and the desktop
// app assembles the hierarchy from parent references rather than the server
// building a nested object, because a flat list paginates and a tree does not.
type FolderView struct {
	PublicID      string `json:"public_id"`
	Name          string `json:"name"`
	ParentID      any    `json:"parent_id"`
	ParentName    any    `json:"parent_name"`
	IsSystem      bool   `json:"is_system"`
	DocumentCount int64  `json:"document_count"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// ListFolders GET /v1/folders?parent_id=&limit=&offset=
//
// With no parent the whole tree comes back, because the folder count on every row
// is what makes the sidebar useful, and a company has dozens of folders at most.
// Naming a parent narrows it to that one level.
func (h *FoldersHandler) ListFolders(w http.ResponseWriter, r *http.Request) {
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

	params := db.ListFoldersParams{
		CompanyID: scope.CompanyID,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	}
	if raw := first(r.URL.Query(), "parent_id"); raw != "" {
		id, err := db.UUIDBytes(raw)
		if err != nil {
			httpx.WriteBadRequest(w, "parent_id is not a valid public id")
			return
		}
		parent, err := h.q.GetFolderByPublicID(ctx, db.GetFolderByPublicIDParams{CompanyID: scope.CompanyID, PublicID: id})
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteBadRequest(w, "that folder does not exist in this company")
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "list folders: parent lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		params.ParentID = sql.NullInt64{Int64: int64(parent.ID), Valid: true}
	}

	rows, err := h.q.ListFolders(ctx, params)
	if err != nil {
		slog.ErrorContext(ctx, "list folders: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountFolders(ctx, db.CountFoldersParams{
		CompanyID: scope.CompanyID,
		ParentID:  params.ParentID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list folders: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]FolderView, 0, len(rows))
	for _, row := range rows {
		views = append(views, FolderView{
			PublicID:      publicID(row.PublicID),
			Name:          row.Name,
			ParentID:      nullPublicID(row.ParentPublicID),
			ParentName:    nullStr(row.ParentName),
			IsSystem:      row.IsSystem,
			DocumentCount: row.DocumentCount,
			CreatedAt:     timeRFC3339(row.CreatedAt),
			UpdatedAt:     timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"folders": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreateFolderRequest is a new folder under an existing one.
type CreateFolderRequest struct {
	Name           string `json:"name"`
	ParentPublicID string `json:"parent_public_id,omitempty"`
}

// CreateFolder POST /v1/folders
//
// A folder with no named parent lands under the company root, which is why the
// tree always has exactly one top: a NULL parent in a unique key would let two
// top-level folders share a name (doc 4.3).
func (h *FoldersHandler) CreateFolder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreateFolderRequest
	if !decodeBody(w, r, &req) {
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > maxFolderNameLen {
		httpx.WriteBadRequest(w, "a folder name is required and must be 120 characters or fewer")
		return
	}

	parent, bad := h.resolveFolderForCompany(ctx, w, scope.CompanyID, req.ParentPublicID)
	if bad {
		return
	}

	taken, err := h.q.CountFoldersNamed(ctx, db.CountFoldersNamedParams{
		CompanyID: scope.CompanyID,
		ParentID:  sql.NullInt64{Int64: int64(parent.ID), Valid: true},
		Name:      name,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create folder: name check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict,
			"there is already a folder called "+name+" inside "+parent.Name)
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	result, err := h.q.CreateFolder(ctx, db.CreateFolderParams{
		PublicID:        publicIDBytes,
		CompanyID:       scope.CompanyID,
		ParentID:        sql.NullInt64{Int64: int64(parent.ID), Valid: true},
		Name:            name,
		CreatedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "create folder: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	id, err := result.LastInsertId()
	if err != nil {
		slog.ErrorContext(ctx, "create folder: id unreadable", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionFolderCreate, EntityFolder, publicID(publicIDBytes), map[string]interface{}{
		"name":        name,
		"parent_id":   publicID(parent.PublicID),
		"parent_name": parent.Name,
	})

	view, err := h.folderView(ctx, scope.CompanyID, uint64(id))
	if err != nil {
		slog.ErrorContext(ctx, "create folder: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// UpdateFolderRequest renames and/or moves a folder. An omitted field is left alone.
type UpdateFolderRequest struct {
	Name           *string `json:"name,omitempty"`
	ParentPublicID *string `json:"parent_public_id,omitempty"`
}

// UpdateFolder PATCH /v1/folders/{public_id}
func (h *FoldersHandler) UpdateFolder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	folderPublicID, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}

	folder, err := h.q.GetFolderByPublicID(ctx, db.GetFolderByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  folderPublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "folder")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "update folder: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	var req UpdateFolderRequest
	if !decodeBody(w, r, &req) {
		return
	}

	newName := folder.Name
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len(name) > maxFolderNameLen {
			httpx.WriteBadRequest(w, "a folder name is required and must be 120 characters or fewer")
			return
		}
		newName = name
	}

	// The parent only changes when the caller names a different one; the root
	// itself is never moved, because every folder resolution starts from it.
	newParentID := folder.ParentID
	moved := false
	if req.ParentPublicID != nil {
		raw := strings.TrimSpace(*req.ParentPublicID)
		if raw == "" {
			httpx.WriteBadRequest(w, "a folder must have a parent; the root cannot be replaced")
			return
		}
		if !folder.ParentID.Valid {
			httpx.WriteError(w, http.StatusConflict, "the top of the tree cannot be moved")
			return
		}
		parentPublicID, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		target, err := h.q.GetFolderByPublicID(ctx, db.GetFolderByPublicIDParams{
			CompanyID: scope.CompanyID,
			PublicID:  parentPublicID,
		})
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteBadRequest(w, "that folder does not exist in this company")
			return
		}
		if err != nil {
			slog.ErrorContext(ctx, "update folder: new parent lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if target.ID == folder.ID {
			httpx.WriteError(w, http.StatusConflict, "a folder cannot be moved inside itself")
			return
		}
		// The new parent must not be below the folder being moved, or the whole
		// branch would point at itself and everything under it would disappear from
		// the tree. The walk is in Go because the tree is small and one place to
		// explain the refusal beats a recursive CTE nobody can read.
		if descendant, err := h.isInsideSubtree(ctx, scope.CompanyID, target, folder.ID); err != nil {
			slog.ErrorContext(ctx, "update folder: subtree check failed", "error", err)
			httpx.WriteInternalError(w)
			return
		} else if descendant {
			httpx.WriteError(w, http.StatusConflict,
				target.Name+" is inside "+folder.Name+", so a move there would close the loop")
			return
		}
		if int64(target.ID) != folder.ParentID.Int64 {
			newParentID = sql.NullInt64{Int64: int64(target.ID), Valid: true}
			moved = true
		}
	}

	// The name has to be free under the parent the folder will end up sitting in,
	// which is the new one on a move and its current one otherwise.
	if newName != folder.Name || moved {
		clashParent := newParentID
		if !moved {
			clashParent = folder.ParentID
		}
		taken, err := h.q.CountFoldersNamed(ctx, db.CountFoldersNamedParams{
			CompanyID: scope.CompanyID,
			ParentID:  clashParent,
			Name:      newName,
		})
		if err != nil {
			slog.ErrorContext(ctx, "update folder: name check failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if taken > 0 {
			httpx.WriteError(w, http.StatusConflict, "there is already a folder called "+newName+" there")
			return
		}
	}

	if newName != folder.Name {
		if err := h.q.RenameFolder(ctx, db.RenameFolderParams{
			Name:      newName,
			CompanyID: scope.CompanyID,
			ID:        folder.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "update folder: rename failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}
	if moved {
		if err := h.q.MoveFolder(ctx, db.MoveFolderParams{
			ParentID:  newParentID,
			CompanyID: scope.CompanyID,
			ID:        folder.ID,
		}); err != nil {
			slog.ErrorContext(ctx, "update folder: move failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
	}

	h.auditOf(r, scope, ActionFolderUpdate, EntityFolder, publicID(folder.PublicID), map[string]interface{}{
		"from_name": folder.Name,
		"name":      newName,
		"moved":     moved,
	})

	view, err := h.folderView(ctx, scope.CompanyID, folder.ID)
	if err != nil {
		slog.ErrorContext(ctx, "update folder: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// DeleteFolder soft-deletes an empty folder. DELETE /v1/folders/{public_id}
//
// A folder that still holds something is refused rather than cascaded: silently
// removing the place a document is filed would make the document hard to find, and
// moving it somewhere else is a decision a person should make on purpose.
func (h *FoldersHandler) DeleteFolder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	folderPublicID, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}

	folder, err := h.q.GetFolderByPublicID(ctx, db.GetFolderByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  folderPublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "folder")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "delete folder: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if !folder.ParentID.Valid {
		httpx.WriteError(w, http.StatusConflict,
			"the top of the tree cannot be deleted; every company needs one")
		return
	}

	children, err := h.q.CountChildFolders(ctx, db.CountChildFoldersParams{
		CompanyID: scope.CompanyID,
		ParentID:  sql.NullInt64{Int64: int64(folder.ID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete folder: child count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	inside, err := h.q.CountDocumentsInFolder(ctx, db.CountDocumentsInFolderParams{
		CompanyID: scope.CompanyID,
		FolderID:  folder.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete folder: document count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if children > 0 || inside > 0 {
		httpx.WriteError(w, http.StatusConflict, folderDeletionMessage(folder.Name, children, inside))
		return
	}

	if err := h.q.SoftDeleteFolder(ctx, db.SoftDeleteFolderParams{
		CompanyID: scope.CompanyID,
		ID:        folder.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "delete folder: soft delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionFolderDelete, EntityFolder, publicID(folder.PublicID), map[string]interface{}{
		"name": folder.Name,
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"deleted": true})
}

// isInsideSubtree walks a candidate parent up to the root and reports whether it
// passes through the folder being moved. The depth guard is not paranoia: a tree
// whose data was edited by hand can already contain a loop, and walking it is the
// difference between refusing a move and hanging a request.
func (h *FoldersHandler) isInsideSubtree(ctx context.Context, companyID uint64, start db.DocumentFolder, folderID uint64) (bool, error) {
	current := start
	for depth := 0; depth < maxFolderDepth; depth++ {
		if current.ID == folderID {
			return true, nil
		}
		if !current.ParentID.Valid {
			return false, nil
		}
		parent, err := h.q.GetFolderByID(ctx, db.GetFolderByIDParams{
			CompanyID: companyID,
			ID:        uint64(current.ParentID.Int64),
		})
		if errors.Is(err, sql.ErrNoRows) {
			// A parent that is not there cannot be inside anything, and the row the
			// caller named is still a legal destination as far as this check goes.
			return false, nil
		}
		if err != nil {
			return false, err
		}
		current = parent
	}
	return false, errors.New("the folder tree is deeper than " + strconv.Itoa(maxFolderDepth) + " levels")
}

// folderDeletionMessage says which half of "it is not empty" applies, because the
// person deleting a folder has to go and move something and needs to know what.
func folderDeletionMessage(name string, children, documents int64) string {
	var bits []string
	switch {
	case children > 0 && documents > 0:
		bits = append(bits, "a folder inside it")
		bits = append(bits, "a document in it")
	case children > 0:
		bits = append(bits, "a folder inside it")
	default:
		bits = append(bits, "a document in it")
	}
	return name + " still holds " + strings.Join(bits, " and ") + "; move them out first"
}

// folderView reads a folder back with its parent's identity resolved, so the
// response always matches what is stored.
func (h *FoldersHandler) folderView(ctx context.Context, companyID, folderID uint64) (FolderView, error) {
	folder, err := h.q.GetFolderByID(ctx, db.GetFolderByIDParams{CompanyID: companyID, ID: folderID})
	if err != nil {
		return FolderView{}, err
	}

	view := FolderView{
		PublicID:  publicID(folder.PublicID),
		Name:      folder.Name,
		IsSystem:  folder.IsSystem,
		CreatedAt: timeRFC3339(folder.CreatedAt),
		UpdatedAt: timeRFC3339(folder.UpdatedAt),
	}
	if folder.ParentID.Valid {
		parent, err := h.q.GetFolderByID(ctx, db.GetFolderByIDParams{
			CompanyID: companyID,
			ID:        uint64(folder.ParentID.Int64),
		})
		if err != nil {
			return FolderView{}, err
		}
		view.ParentID = publicID(parent.PublicID)
		view.ParentName = parent.Name
	}

	count, err := h.q.CountDocumentsInFolder(ctx, db.CountDocumentsInFolderParams{
		CompanyID: companyID,
		FolderID:  folderID,
	})
	if err != nil {
		return FolderView{}, err
	}
	view.DocumentCount = count
	return view, nil
}
