package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/numbering"
)

// DocumentsHandler is the Phase 2 module the users actually see: the list, the
// filing, the lifecycle and the download. It orchestrates; the rules themselves
// live in internal/documents and internal/numbering so they can be tested
// without a database (doc 3).
type DocumentsHandler struct {
	store
}

// NewDocumentsHandler wires the document handler to its dependencies.
func NewDocumentsHandler(s store) *DocumentsHandler {
	return &DocumentsHandler{store: s}
}

// listFilters is the query string of GET /v1/documents, kept in one place so the
// list and its COUNT cannot disagree about what page they are describing.
type listFilters struct {
	FolderID        sql.NullInt64
	TypeID          sql.NullInt64
	Status          sql.NullString
	Confidentiality sql.NullString
	OwnerID         sql.NullInt64
	Search          any
}

// ListDocuments GET /v1/documents?folder_id=&type_id=&status=&confidentiality=&owner_id=&q=
func (h *DocumentsHandler) ListDocuments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	access := accessFor(ctx, scope)

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	query := r.URL.Query()
	filters, badField := h.parseFilters(ctx, scope.CompanyID, query)
	if badField != "" {
		httpx.WriteBadRequest(w, badField)
		return
	}

	listParams := db.ListDocumentsParams{
		CompanyID:         scope.CompanyID,
		FolderID:          filters.FolderID,
		TypeID:            filters.TypeID,
		Status:            filters.Status,
		Confidentiality:   filters.Confidentiality,
		OwnerID:           filters.OwnerID,
		Search:            filters.Search,
		UserID:            access.UserID,
		CanViewRestricted: access.CanViewRestricted,
		ShareUserID:       access.ShareUserID,
		ShareRoleID:       access.ShareRoleID,
		Limit:             int32(page.Limit),
		Offset:            int32(page.Offset),
	}

	rows, err := h.q.ListDocuments(ctx, listParams)
	if err != nil {
		slog.ErrorContext(ctx, "list documents: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountDocuments(ctx, db.CountDocumentsParams{
		CompanyID:         scope.CompanyID,
		FolderID:          filters.FolderID,
		TypeID:            filters.TypeID,
		Status:            filters.Status,
		Confidentiality:   filters.Confidentiality,
		OwnerID:           filters.OwnerID,
		Search:            filters.Search,
		UserID:            access.UserID,
		CanViewRestricted: access.CanViewRestricted,
		ShareUserID:       access.ShareUserID,
		ShareRoleID:       access.ShareRoleID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list documents: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]DocumentSummary, 0, len(rows))
	for _, row := range rows {
		summary := summaryOf(row)
		summary.setCurrentVersion(row)
		views = append(views, summary)
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"documents": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// parseFilters turns the query string into the parameter struct every list query
// wants, resolving the public ids to the numeric ids the columns hold. A filter
// naming a folder or type that is not in this company is a bad request rather
// than an empty page, because an empty page would look like a data problem.
func (h *DocumentsHandler) parseFilters(ctx context.Context, companyID uint64, query map[string][]string) (listFilters, string) {
	var filters listFilters

	if raw := first(query, "folder_id"); raw != "" {
		id, err := db.UUIDBytes(raw)
		if err != nil {
			return filters, "folder_id is not a valid public id"
		}
		folder, err := h.q.GetFolderByPublicID(ctx, db.GetFolderByPublicIDParams{CompanyID: companyID, PublicID: id})
		if errors.Is(err, sql.ErrNoRows) {
			return filters, "that folder does not exist in this company"
		}
		if err != nil {
			slog.ErrorContext(ctx, "list documents: folder filter failed", "error", err)
			return filters, "that folder does not exist in this company"
		}
		filters.FolderID = sql.NullInt64{Int64: int64(folder.ID), Valid: true}
	}

	if raw := first(query, "type_id"); raw != "" {
		id, err := db.UUIDBytes(raw)
		if err != nil {
			return filters, "type_id is not a valid public id"
		}
		kind, err := h.q.GetDocumentTypeByPublicID(ctx, db.GetDocumentTypeByPublicIDParams{CompanyID: companyID, PublicID: id})
		if errors.Is(err, sql.ErrNoRows) {
			return filters, "that document type does not exist in this company"
		}
		if err != nil {
			slog.ErrorContext(ctx, "list documents: type filter failed", "error", err)
			return filters, "that document type does not exist in this company"
		}
		filters.TypeID = sql.NullInt64{Int64: int64(kind.ID), Valid: true}
	}

	if raw := first(query, "status"); raw != "" {
		if !documents.ValidStatus(raw) {
			return filters, "status must be one of draft, in_review, approved, rejected, archived"
		}
		filters.Status = sql.NullString{String: raw, Valid: true}
	}

	if raw := first(query, "confidentiality"); raw != "" {
		if !documents.ValidConfidentiality(raw) {
			return filters, "confidentiality must be internal or restricted"
		}
		filters.Confidentiality = sql.NullString{String: raw, Valid: true}
	}

	if raw := first(query, "owner_id"); raw != "" {
		id, err := db.UUIDBytes(raw)
		if err != nil {
			return filters, "owner_id is not a valid public id"
		}
		member, ok := h.resolveMemberInCompany(ctx, companyID, id)
		if !ok {
			return filters, "that owner is not a member of this company"
		}
		filters.OwnerID = sql.NullInt64{Int64: int64(member.UserID), Valid: true}
	}

	// LIKE is case-insensitive under the schema's collation, but a caller typing
	// "CON-2026" should still match a title stored with a different case, so the
	// search term is lowered the same way every other list in this API does it.
	filters.Search = nilIfEmpty(strings.ToLower(strings.TrimSpace(first(query, "q"))))

	return filters, ""
}

// first reads one query-string value.
func first(query map[string][]string, key string) string {
	if values, ok := query[key]; ok && len(values) > 0 {
		return strings.TrimSpace(values[0])
	}
	return ""
}

// CreateDocumentRequest is step 2 of the upload flow in doc 6.1: the metadata
// plus the public_id of a file that step 1 already stored.
type CreateDocumentRequest struct {
	Title           string   `json:"title"`
	TypeID          string   `json:"document_type_id"`
	FolderID        string   `json:"folder_id,omitempty"`
	FileID          string   `json:"file_public_id,omitempty"`
	Description     string   `json:"description,omitempty"`
	ReferenceNumber string   `json:"reference_number,omitempty"`
	IssuedBy        string   `json:"issued_by,omitempty"`
	Confidentiality string   `json:"confidentiality,omitempty"`
	IssueDate       string   `json:"issue_date,omitempty"`
	EffectiveDate   string   `json:"effective_date,omitempty"`
	ExpiryDate      string   `json:"expiry_date,omitempty"`
	OwnerID         string   `json:"owner_id,omitempty"`
	Tags            []string `json:"tags,omitempty"`
}

// CreateDocument files a document and, when a file came with it, makes that file
// version 1. POST /v1/documents
//
// The number is generated here and only here (doc 13 rule 2), inside the same
// transaction as the row, so a rollback returns the number to the sequence and
// the counter stays gap-free.
func (h *DocumentsHandler) CreateDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreateDocumentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		httpx.WriteBadRequest(w, "title is required")
		return
	}
	if len(title) > 255 {
		httpx.WriteBadRequest(w, "title must be 255 characters or fewer")
		return
	}

	typePublicID, ok := parsePublicID(w, strings.TrimSpace(req.TypeID))
	if !ok {
		return
	}
	if len(typePublicID) == 0 {
		httpx.WriteBadRequest(w, "document_type_id is required")
		return
	}
	kind, err := h.q.GetDocumentTypeByPublicID(ctx, db.GetDocumentTypeByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  typePublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteBadRequest(w, "that document type does not exist in this company")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "create document: type lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if !kind.IsActive {
		httpx.WriteBadRequest(w, kind.Name+" is no longer in use; choose another type")
		return
	}

	folder, bad := h.resolveFolderForCompany(ctx, w, scope.CompanyID, req.FolderID)
	if bad {
		return
	}

	fileID, hasFile, bad := h.resolveUploadFile(ctx, scope.CompanyID, req.FileID)
	if bad {
		httpx.WriteBadRequest(w, "that file does not exist in this company")
		return
	}

	confidentiality := strings.TrimSpace(req.Confidentiality)
	if confidentiality == "" {
		confidentiality = kind.DefaultConfidentiality
	}
	if !documents.ValidConfidentiality(confidentiality) {
		httpx.WriteBadRequest(w, "confidentiality must be internal or restricted")
		return
	}

	issueDate, err := parseDateField("issue_date", req.IssueDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	effectiveDate, err := parseDateField("effective_date", req.EffectiveDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	expiryDate, err := parseDateField("expiry_date", req.ExpiryDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	// The owner defaults to the person filing the document, which is the answer
	// ninety nine times out of a hundred and the reason it is not a required field.
	ownerUserID := scope.UserID
	if raw := strings.TrimSpace(req.OwnerID); raw != "" {
		id, ok := parsePublicID(w, raw)
		if !ok {
			return
		}
		member, found := h.resolveMemberInCompany(ctx, scope.CompanyID, id)
		if !found {
			httpx.WriteBadRequest(w, "that owner is not a member of this company")
			return
		}
		ownerUserID = member.UserID
	}

	tagNames := documents.SplitTagList(strings.Join(req.Tags, ","))
	companyCode, fiscalStart := h.numberingContext(ctx, scope.CompanyID)

	var (
		documentPublicID []byte
		documentID       uint64
		documentNumber   string
		currentVersionID sql.NullInt64
		fileAttached     = hasFile
	)

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		documentNumber, err = nextDocumentNumber(ctx, q, scope.CompanyID, kind, companyCode, fiscalStart)
		if err != nil {
			return err
		}

		// The unique index is the real guard, but a pre-check turns an impossible
		// duplicate into a readable message instead of a database error string.
		taken, err := q.CountDocumentsWithNumber(ctx, db.CountDocumentsWithNumberParams{
			CompanyID:      scope.CompanyID,
			DocumentNumber: documentNumber,
		})
		if err != nil {
			return err
		}
		if taken > 0 {
			return errNumberTaken
		}

		newPublicID, _ := db.NewPublicID()
		documentPublicID = newPublicID
		created, err := q.CreateDocument(ctx, db.CreateDocumentParams{
			PublicID:        newPublicID,
			CompanyID:       scope.CompanyID,
			DocumentTypeID:  kind.ID,
			FolderID:        folder.ID,
			DocumentNumber:  documentNumber,
			Title:           title,
			Description:     toNullString(strings.TrimSpace(req.Description)),
			ReferenceNumber: toNullString(strings.TrimSpace(req.ReferenceNumber)),
			IssuedBy:        toNullString(strings.TrimSpace(req.IssuedBy)),
			Status:          documents.StatusDraft,
			Confidentiality: confidentiality,
			IssueDate:       issueDate,
			EffectiveDate:   effectiveDate,
			ExpiryDate:      expiryDate,
			OwnerUserID:     ownerUserID,
			CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		rowID, err := created.LastInsertId()
		if err != nil {
			return err
		}
		documentID = uint64(rowID)

		if hasFile {
			versionPublicIDBytes, _ := db.NewPublicID()
			versionResult, err := q.CreateDocumentVersion(ctx, db.CreateDocumentVersionParams{
				PublicID:         versionPublicIDBytes,
				CompanyID:        scope.CompanyID,
				DocumentID:       documentID,
				VersionNumber:    1,
				FileID:           fileID,
				ChangeNote:       sql.NullString{},
				UploadedByUserID: scope.UserID,
			})
			if err != nil {
				return err
			}
			versionID, err := versionResult.LastInsertId()
			if err != nil {
				return err
			}
			currentVersionID = sql.NullInt64{Int64: versionID, Valid: true}
			if err := q.SetDocumentCurrentVersion(ctx, db.SetDocumentCurrentVersionParams{
				VersionID: currentVersionID,
				CompanyID: scope.CompanyID,
				ID:        documentID,
			}); err != nil {
				return err
			}
		}

		if err := applyTags(ctx, q, scope.CompanyID, documentID, tagNames); err != nil {
			return err
		}

		return q.CreateAuditLog(ctx, db.CreateAuditLogParams{
			PublicID:       newSeedPublicID(),
			CompanyID:      sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
			UserID:         sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			Action:         ActionDocumentCreate,
			EntityType:     EntityDocument,
			EntityPublicID: sql.NullString{String: db.UUIDString(documentPublicID), Valid: true},
			Metadata:       documentAuditMetadata(documentNumber, kind.Code, title, fileAttached),
		})
	})
	if err != nil {
		switch {
		case errors.Is(err, errNumberTaken):
			writeDocumentError(w, err, "")
		case errors.Is(err, numbering.ErrNoCompanyCode):
			writeDocumentError(w, err, "")
		default:
			slog.ErrorContext(ctx, "create document: transaction failed", "error", err)
			httpx.WriteInternalError(w)
		}
		return
	}

	detail, err := h.buildDetail(ctx, scope, accessFor(ctx, scope), documentPublicID)
	if err != nil {
		slog.ErrorContext(ctx, "create document: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, detail)
}

// GetDocument returns one document with its versions, approvals, shares and tags.
// GET /v1/documents/{public_id}
func (h *DocumentsHandler) GetDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	publicIDBytes, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}

	detail, err := h.buildDetail(ctx, scope, accessFor(ctx, scope), publicIDBytes)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "document")
			return
		}
		slog.ErrorContext(ctx, "get document: read failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, detail)
}

// UpdateDocumentRequest patches the metadata. Every field is optional and an
// omitted one is left alone, which is what COALESCE does in the query.
type UpdateDocumentRequest struct {
	Title           *string   `json:"title,omitempty"`
	Description     *string   `json:"description,omitempty"`
	ReferenceNumber *string   `json:"reference_number,omitempty"`
	IssuedBy        *string   `json:"issued_by,omitempty"`
	Confidentiality *string   `json:"confidentiality,omitempty"`
	IssueDate       *string   `json:"issue_date,omitempty"`
	EffectiveDate   *string   `json:"effective_date,omitempty"`
	ExpiryDate      *string   `json:"expiry_date,omitempty"`
	FolderID        *string   `json:"folder_id,omitempty"`
	OwnerID         *string   `json:"owner_id,omitempty"`
	Tags            *[]string `json:"tags,omitempty"`
}

// UpdateDocument edits the metadata and the filing. PATCH /v1/documents/{public_id}
//
// Two different freedoms are separated here on purpose (doc 6.2): what a document
// is called and where it sits can change while it is being reviewed, but the
// content-bearing fields belong to a draft. Changing an approved document means a
// new version, which is what the versions endpoint is for.
func (h *DocumentsHandler) UpdateDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	access := accessFor(ctx, scope)

	documentPublicID, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, found := h.loadDocument(ctx, scope.CompanyID, access, documentPublicID)
	if !found {
		httpx.WriteNotFound(w, "document")
		return
	}

	var req UpdateDocumentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	params := db.UpdateDocumentMetadataParams{CompanyID: scope.CompanyID, ID: row.ID}

	// The content fields follow the stricter rule.
	if req.Description != nil || req.ReferenceNumber != nil || req.IssuedBy != nil ||
		req.IssueDate != nil || req.EffectiveDate != nil || req.ExpiryDate != nil ||
		req.Title != nil {
		if !documents.CanEditContent(row.Status) {
			httpx.WriteError(w, http.StatusConflict,
				"a document that is "+row.Status+" keeps the details its reviewers saw; upload a new version instead")
			return
		}
	}
	if !documents.CanFile(row.Status) {
		httpx.WriteError(w, http.StatusConflict, "an archived document is a closed record and cannot be re-filed")
		return
	}

	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			httpx.WriteBadRequest(w, "title cannot be empty")
			return
		}
		if len(title) > 255 {
			httpx.WriteBadRequest(w, "title must be 255 characters or fewer")
			return
		}
		params.Title = sql.NullString{String: title, Valid: true}
	}
	if req.Description != nil {
		params.Description = sql.NullString{String: strings.TrimSpace(*req.Description), Valid: true}
	}
	if req.ReferenceNumber != nil {
		params.ReferenceNumber = sql.NullString{String: strings.TrimSpace(*req.ReferenceNumber), Valid: true}
	}
	if req.IssuedBy != nil {
		params.IssuedBy = sql.NullString{String: strings.TrimSpace(*req.IssuedBy), Valid: true}
	}
	if req.Confidentiality != nil {
		value := strings.TrimSpace(*req.Confidentiality)
		if !documents.ValidConfidentiality(value) {
			httpx.WriteBadRequest(w, "confidentiality must be internal or restricted")
			return
		}
		params.Confidentiality = sql.NullString{String: value, Valid: true}
	}
	if req.IssueDate != nil {
		value, err := parseDateField("issue_date", *req.IssueDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		params.IssueDate = value
	}
	if req.EffectiveDate != nil {
		value, err := parseDateField("effective_date", *req.EffectiveDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		params.EffectiveDate = value
	}
	if req.ExpiryDate != nil {
		value, err := parseDateField("expiry_date", *req.ExpiryDate)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		params.ExpiryDate = value
	}
	if req.FolderID != nil {
		folder, bad := h.resolveFolderForCompany(ctx, w, scope.CompanyID, *req.FolderID)
		if bad {
			return
		}
		params.FolderID = sql.NullInt64{Int64: int64(folder.ID), Valid: true}
	}
	if req.OwnerID != nil {
		id, ok := parsePublicID(w, strings.TrimSpace(*req.OwnerID))
		if !ok {
			return
		}
		member, found := h.resolveMemberInCompany(ctx, scope.CompanyID, id)
		if !found {
			httpx.WriteBadRequest(w, "that owner is not a member of this company")
			return
		}
		params.OwnerUserID = sql.NullInt64{Int64: int64(member.UserID), Valid: true}
	}

	tagList := req.Tags != nil
	var tagNames []string
	if tagList {
		tagNames = documents.SplitTagList(strings.Join(*req.Tags, ","))
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.UpdateDocumentMetadata(ctx, params); err != nil {
			return err
		}
		if tagList {
			if err := q.DeleteDocumentTagsForDocument(ctx, db.DeleteDocumentTagsForDocumentParams{
				DocumentID: row.ID,
				CompanyID:  scope.CompanyID,
			}); err != nil {
				return err
			}
			if err := applyTags(ctx, q, scope.CompanyID, row.ID, tagNames); err != nil {
				return err
			}
		}
		// An edit to something that is waiting for a decision changes what the
		// reviewer is being asked about, so the open request is withdrawn.
		if row.Status == documents.StatusInReview {
			return q.CancelPendingApprovals(ctx, db.CancelPendingApprovalsParams{
				CompanyID:  scope.CompanyID,
				DocumentID: row.ID,
			})
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "update document: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDocumentUpdate, EntityDocument, publicID(row.PublicID), map[string]any{
		"document_number": row.DocumentNumber,
	})

	detail, err := h.buildDetail(ctx, scope, access, row.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "update document: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, detail)
}

// DeleteDocument soft-deletes a document. DELETE /v1/documents/{public_id}
//
// The number stays consumed and the bytes stay on disk (doc 10): a deleted
// document must never be able to hand its number to a later one, and removing
// files inline would turn a mistake into data loss.
func (h *DocumentsHandler) DeleteDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	access := accessFor(ctx, scope)

	documentPublicID, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	row, found := h.loadDocument(ctx, scope.CompanyID, access, documentPublicID)
	if !found {
		httpx.WriteNotFound(w, "document")
		return
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if err := q.SoftDeleteDocument(ctx, db.SoftDeleteDocumentParams{
			CompanyID: scope.CompanyID,
			ID:        row.ID,
		}); err != nil {
			return err
		}
		// A withdrawn document must not sit on somebody's approval queue.
		return q.CancelPendingApprovals(ctx, db.CancelPendingApprovalsParams{
			CompanyID:  scope.CompanyID,
			DocumentID: row.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete document: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDocumentDelete, EntityDocument, publicID(row.PublicID), map[string]any{
		"document_number": row.DocumentNumber,
		"title":           row.Title,
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"deleted": true})
}

// ListExpiringDocuments powers the dashboard widget.
// GET /v1/documents/expiring?days=60
//
// It is registered before the {public_id} route, and the literal segment wins in
// net/http's mux, so the two never compete for a request.
func (h *DocumentsHandler) ListExpiringDocuments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	access := accessFor(ctx, scope)

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	days := 30
	if raw := first(r.URL.Query(), "days"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 || parsed > 3650 {
			httpx.WriteBadRequest(w, "days must be a whole number between 0 and 3650")
			return
		}
		days = parsed
	}

	// The horizon is computed here rather than with INTERVAL in SQL, because the
	// tenant's day boundary is what "expiring within 30 days" refers to.
	horizon := tenantToday().AddDate(0, 0, days)

	listParams := db.ListExpiringDocumentsParams{
		CompanyID:         scope.CompanyID,
		Horizon:           sql.NullTime{Time: horizon, Valid: true},
		UserID:            access.UserID,
		CanViewRestricted: access.CanViewRestricted,
		ShareUserID:       access.ShareUserID,
		ShareRoleID:       access.ShareRoleID,
		Limit:             int32(page.Limit),
		Offset:            int32(page.Offset),
	}
	rows, err := h.q.ListExpiringDocuments(ctx, listParams)
	if err != nil {
		slog.ErrorContext(ctx, "list expiring: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountExpiringDocuments(ctx, db.CountExpiringDocumentsParams{
		CompanyID:         scope.CompanyID,
		Horizon:           sql.NullTime{Time: horizon, Valid: true},
		UserID:            access.UserID,
		CanViewRestricted: access.CanViewRestricted,
		ShareUserID:       access.ShareUserID,
		ShareRoleID:       access.ShareRoleID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list expiring: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]ExpiringDocumentView, 0, len(rows))
	for _, row := range rows {
		views = append(views, expiringViewOf(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"documents": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// ExpiringDocumentView is one row of the expiry list and of the dashboard widget.
type ExpiringDocumentView struct {
	PublicID        string  `json:"public_id"`
	DocumentNumber  string  `json:"document_number"`
	Title           string  `json:"title"`
	ExpiryDate      string  `json:"expiry_date"`
	DaysUntilExpiry int32   `json:"days_until_expiry"`
	IsExpired       bool    `json:"is_expired"`
	Status          string  `json:"status"`
	Confidentiality string  `json:"confidentiality"`
	TypeName        string  `json:"type_name"`
	TypePublicID    string  `json:"type_public_id"`
	FolderPublicID  string  `json:"folder_public_id"`
	Owner           UserRef `json:"owner"`
}

func expiringViewOf(row db.ListExpiringDocumentsRow) ExpiringDocumentView {
	return ExpiringDocumentView{
		PublicID:        publicID(row.PublicID),
		DocumentNumber:  row.DocumentNumber,
		Title:           row.Title,
		ExpiryDate:      dateOnly(row.ExpiryDate.Time),
		DaysUntilExpiry: row.DaysUntilExpiry,
		IsExpired:       row.DaysUntilExpiry < 0,
		Status:          row.Status,
		Confidentiality: row.Confidentiality,
		TypeName:        row.TypeName,
		TypePublicID:    publicID(row.TypePublicID),
		FolderPublicID:  row.FolderPublicID,
		Owner:           UserRef{PublicID: row.OwnerPublicID, Name: strings.TrimSpace(row.OwnerName)},
	}
}

// resolveFolderForCompany turns an optional folder public id into a row, falling
// back to the company's root folder when the caller did not name one. It sits on
// the store because filing a document and creating a folder both need it, and the
// fallback they agree on has to be the same one.
func (h *store) resolveFolderForCompany(ctx context.Context, w http.ResponseWriter, companyID uint64, raw string) (db.DocumentFolder, bool) {
	if strings.TrimSpace(raw) == "" {
		root, err := h.companyRootFolder(ctx, companyID)
		if err != nil {
			slog.ErrorContext(ctx, "resolve folder: root lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return db.DocumentFolder{}, true
		}
		return root, false
	}

	id, err := db.UUIDBytes(raw)
	if err != nil {
		httpx.WriteBadRequest(w, "folder_id is not a valid public id")
		return db.DocumentFolder{}, true
	}
	folder, err := h.q.GetFolderByPublicID(ctx, db.GetFolderByPublicIDParams{CompanyID: companyID, PublicID: id})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteBadRequest(w, "that folder does not exist in this company")
		return db.DocumentFolder{}, true
	}
	if err != nil {
		slog.ErrorContext(ctx, "resolve folder: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.DocumentFolder{}, true
	}
	return folder, false
}

// resolveUploadFile turns the optional file public id into the numeric id, again
// only ever inside this company (doc 13 rule 1).
func (h *DocumentsHandler) resolveUploadFile(ctx context.Context, companyID uint64, raw string) (fileID uint64, found, failed bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false, false
	}
	id, err := db.UUIDBytes(raw)
	if err != nil {
		return 0, false, true
	}
	file, ok := h.resolveFileInCompany(ctx, companyID, id)
	if !ok {
		return 0, false, true
	}
	return file.ID, true, false
}

// numberingContext gathers the inputs a format can depend on that live outside the
// document row: the company code for {CO} and the fiscal year start for {FY}.
// Missing settings fall back to the defaults a new company is given, so a
// half-migrated tenant still gets a number instead of an error. It sits on the
// store because the document-type preview renders numbers with it too.
func (h *store) numberingContext(ctx context.Context, companyID uint64) (companyCode string, fiscalStart int) {
	companyCode = ""
	fiscalStart = 7

	settings, err := h.q.GetCompanySetting(ctx, companyID)
	if errors.Is(err, sql.ErrNoRows) {
		return companyCode, fiscalStart
	}
	if err != nil {
		slog.ErrorContext(ctx, "numbering context: settings read failed", "error", err)
		return companyCode, fiscalStart
	}
	// The format itself lives on the document type. company_settings.number_format
	// is the money and quantity format from Phase 1, so it is deliberately not
	// consulted here; the row is read for the code and the fiscal year only.
	companyCode = settings.CompanyCode.String
	if settings.FiscalYearStartMonth > 0 {
		fiscalStart = int(settings.FiscalYearStartMonth)
	}
	return companyCode, fiscalStart
}

// nextDocumentNumber bumps the type's counter and renders the number, inside the
// caller's transaction (doc 5.3). The UPDATE holds the row lock until commit, so
// two people filing the same kind of document in the same second get 0007 and
// 0008 rather than both being told they were first.
func nextDocumentNumber(ctx context.Context, q *db.Queries, companyID uint64, kind db.DocumentType, companyCode string, fiscalStart int) (string, error) {
	at := tenantNow()
	period, err := numbering.PeriodKey(kind.SequenceReset, at)
	if err != nil {
		return "", err
	}

	params := db.EnsureSequenceRowParams{
		CompanyID:      companyID,
		DocumentTypeID: kind.ID,
		PeriodKey:      period,
	}
	if err := q.EnsureSequenceRow(ctx, params); err != nil {
		return "", err
	}
	increment := db.IncrementSequenceParams(params)
	if err := q.IncrementSequence(ctx, increment); err != nil {
		return "", err
	}
	seq, err := q.GetSequenceValue(ctx, db.GetSequenceValueParams(params))
	if err != nil {
		return "", err
	}

	return numbering.Render(kind.NumberFormat, numbering.Vars{
		Prefix:               kind.Prefix,
		CompanyCode:          companyCode,
		Time:                 at,
		Seq:                  seq,
		FiscalYearStartMonth: fiscalStart,
	})
}

// applyTags attaches the named tags, creating any that the company does not have
// yet. Tagging is deliberately forgiving: a name typed twice is one tag, and the
// unique index on (company_id, name) is what makes that true.
func applyTags(ctx context.Context, q *db.Queries, companyID, documentID uint64, names []string) error {
	for _, name := range names {
		tag, err := q.GetTagByName(ctx, db.GetTagByNameParams{CompanyID: companyID, Name: name})
		if errors.Is(err, sql.ErrNoRows) {
			publicIDBytes, _ := db.NewPublicID()
			created, err := q.CreateTag(ctx, db.CreateTagParams{
				PublicID:  publicIDBytes,
				CompanyID: companyID,
				Name:      name,
			})
			if err != nil {
				return err
			}
			id, err := created.LastInsertId()
			if err != nil {
				return err
			}
			tag.ID = uint64(id)
		} else if err != nil {
			return err
		}

		if err := q.AddDocumentTag(ctx, db.AddDocumentTagParams{
			DocumentID: documentID,
			TagID:      tag.ID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// newSeedPublicID is a short alias for the audit row's own id.
func newSeedPublicID() []byte {
	publicID, _ := db.NewPublicID()
	return publicID
}

// documentAuditMetadata keeps the audit payload to what a person reading the log
// would want: which number was issued, under which type, and whether bytes came
// with it.
func documentAuditMetadata(number, typeCode, title string, hasFile bool) json.RawMessage {
	payload, err := json.Marshal(map[string]any{
		"document_number": number,
		"type":            typeCode,
		"title":           title,
		"file_attached":   hasFile,
	})
	if err != nil {
		// A fixed map of four plain values cannot fail to marshal, so an error
		// here is a bug rather than input, and the row is still worth writing.
		return nil
	}
	return payload
}
