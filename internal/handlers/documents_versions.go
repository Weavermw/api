package handlers

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/storage"
)

// maxChangeNoteLen matches document_versions.change_note.
const maxChangeNoteLen = 500

// AddVersionRequest is the JSON form of a new version: attach a file that step 1
// of doc 6.1 has already stored.
type AddVersionRequest struct {
	FileID     string `json:"file_public_id"`
	ChangeNote string `json:"change_note,omitempty"`
}

// AddVersion appends a version to a document.
// POST /v1/documents/{public_id}/versions
//
// It accepts either JSON with a file_public_id or a direct multipart upload,
// because the desktop app wants one round trip while a script wants two small
// ones. Both end in the same insert, and both go through the same acceptance
// rules in ingestUpload.
//
// Versions are append-only (doc 13 rule 4): nothing here rewrites or removes an
// older row, and the document's current_version_id moves forward. A revision of
// something already approved goes back to review, because the person who approved
// version 3 has not seen version 4 (doc 6.2).
func (h *DocumentsHandler) AddVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, access, row, ok := h.loadOr404(w, r)
	if !ok {
		return
	}
	if !documents.CanAddVersion(row.Status) {
		httpx.WriteError(w, http.StatusConflict,
			"an archived document is a closed record; file a new document instead of adding a version")
		return
	}

	fileID, changeNote, bad := h.versionSource(ctx, w, r, scope)
	if bad {
		return
	}

	newStatus, approvalNeeded, err := versionOutcome(row.Status, row.TypeRequiresApproval)
	if err != nil {
		writeDocumentError(w, err, "")
		return
	}

	var versionNumber uint32
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		highest, err := q.MaxVersionNumber(ctx, db.MaxVersionNumberParams{
			CompanyID:  scope.CompanyID,
			DocumentID: row.ID,
		})
		if err != nil {
			return err
		}
		// The counter follows the highest version that exists, not the current one,
		// so a document whose current version is an older revision still cannot have
		// two versions numbered the same.
		versionNumber = uint32(highest) + 1

		publicIDBytes, _ := db.NewPublicID()
		result, err := q.CreateDocumentVersion(ctx, db.CreateDocumentVersionParams{
			PublicID:         publicIDBytes,
			CompanyID:        scope.CompanyID,
			DocumentID:       row.ID,
			VersionNumber:    versionNumber,
			FileID:           fileID,
			ChangeNote:       toNullString(changeNote),
			UploadedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		versionID, err := result.LastInsertId()
		if err != nil {
			return err
		}

		if err := q.SetDocumentCurrentVersion(ctx, db.SetDocumentCurrentVersionParams{
			VersionID: sql.NullInt64{Int64: versionID, Valid: true},
			CompanyID: scope.CompanyID,
			ID:        row.ID,
		}); err != nil {
			return err
		}

		// The request that was open was a question about the previous bytes, so it
		// is withdrawn and a fresh one is raised against the version that now exists.
		if approvalNeeded {
			if err := q.CancelPendingApprovals(ctx, db.CancelPendingApprovalsParams{
				CompanyID:  scope.CompanyID,
				DocumentID: row.ID,
			}); err != nil {
				return err
			}
			approvalPublicID, _ := db.NewPublicID()
			if _, err := q.CreateDocumentApproval(ctx, db.CreateDocumentApprovalParams{
				PublicID:          approvalPublicID,
				CompanyID:         scope.CompanyID,
				DocumentID:        row.ID,
				VersionID:         sql.NullInt64{Int64: versionID, Valid: true},
				RequestedByUserID: scope.UserID,
			}); err != nil {
				return err
			}
		}

		if newStatus != row.Status {
			return q.SetDocumentStatus(ctx, db.SetDocumentStatusParams{
				Status:    newStatus,
				CompanyID: scope.CompanyID,
				ID:        row.ID,
			})
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "add version: transaction failed", "error", err,
			"document", row.DocumentNumber)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDocumentVersion, EntityDocument, publicID(row.PublicID), map[string]interface{}{
		"document_number": row.DocumentNumber,
		"version_number":  versionNumber,
		"status":          newStatus,
	})

	detail, err := h.buildDetail(ctx, scope, access, row.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "add version: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, detail)
}

// versionSource works out which file the new version carries. A multipart request
// stores the bytes here and now; a JSON request names a file that already went
// through POST /v1/files.
func (h *DocumentsHandler) versionSource(ctx context.Context, w http.ResponseWriter, r *http.Request, scope Scope) (fileID uint64, changeNote string, failed bool) {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		stored, ok := h.ingestUpload(ctx, w, r, scope)
		if !ok {
			return 0, "", true
		}
		return stored.fileID, noteFromForm(r), false
	}

	var req AddVersionRequest
	if !decodeBody(w, r, &req) {
		return 0, "", true
	}
	publicIDBytes, ok := parsePublicID(w, strings.TrimSpace(req.FileID))
	if !ok {
		return 0, "", true
	}
	if len(publicIDBytes) == 0 {
		httpx.WriteBadRequest(w, "file_public_id is required")
		return 0, "", true
	}
	file, found := h.resolveFileInCompany(ctx, scope.CompanyID, publicIDBytes)
	if !found {
		// Another company's file and a file that never existed get the same answer,
		// so this cannot be used to find out whether an id is real (doc 13 rule 1).
		httpx.WriteBadRequest(w, "that file does not exist in this company")
		return 0, "", true
	}

	note := strings.TrimSpace(req.ChangeNote)
	if len(note) > maxChangeNoteLen {
		httpx.WriteBadRequest(w, "change_note must be 500 characters or fewer")
		return 0, "", true
	}
	return file.ID, note, false
}

// noteFromForm reads the change note of a multipart upload. The file field has
// already been consumed by ingestUpload, and ParseMultipartForm has cached the
// other values, so asking for the form again here does not re-read the body.
func noteFromForm(r *http.Request) string {
	if err := r.ParseMultipartForm(uploadMemoryBudget); err != nil {
		return ""
	}
	note := strings.TrimSpace(r.FormValue("change_note"))
	if len(note) > maxChangeNoteLen {
		return note[:maxChangeNoteLen]
	}
	return note
}

// versionOutcome decides what a new version does to the lifecycle. The rules are
// in internal/documents so they can be tested without a database; this only turns
// "does it need a decision" into "and raise the request".
func versionOutcome(status string, requiresApproval bool) (newStatus string, approvalNeeded bool, err error) {
	if !documents.CanAddVersion(status) {
		return "", false, documents.ErrAlreadyArchived
	}
	return documents.AfterVersionStatus(status, requiresApproval),
		documents.RequiresNewApproval(status, requiresApproval), nil
}

// DownloadVersion serves the bytes of one version.
// GET /v1/documents/{public_id}/versions/{version}/download
//
// The whole document is loaded under the confidentiality rule first, so a
// restricted document that this caller is not on answers 404 here exactly as it
// does everywhere else. The download is audited (doc 13 rule 6): who took a
// copy of a signed document is a question the log has to be able to answer.
func (h *DocumentsHandler) DownloadVersion(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, _, row, ok := h.loadOr404(w, r)
	if !ok {
		return
	}

	raw := strings.TrimSpace(r.PathValue("version"))
	versionNumber, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || versionNumber == 0 {
		httpx.WriteBadRequest(w, "version must be a whole number starting at 1")
		return
	}

	version, err := h.q.GetDocumentVersionByNumber(ctx, db.GetDocumentVersionByNumberParams{
		CompanyID:     scope.CompanyID,
		DocumentID:    row.ID,
		VersionNumber: uint32(versionNumber),
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "document version")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "download: version lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	key, err := h.storageKeyForVersion(ctx, version)
	if err != nil {
		// Either the row was written by a driver this server is not configured with,
		// or the stored key is not a path this server will touch. Both are a
		// misconfiguration rather than anything the caller can fix, and
		// storageKeyForVersion has already written the log line that says which.
		httpx.WriteError(w, http.StatusConflict, err.Error())
		return
	}

	reader, size, err := h.objects.Get(ctx, key)
	if errors.Is(err, storage.ErrNotFound) {
		slog.ErrorContext(ctx, "download: stored object missing", "key", key,
			"document", row.DocumentNumber, "version", versionNumber)
		httpx.WriteInternalError(w)
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "download: object read failed", "error", err, "key", key)
		httpx.WriteInternalError(w)
		return
	}
	defer reader.Close()

	h.auditOf(r, scope, ActionDocumentDownload, EntityDocument, publicID(row.PublicID), map[string]interface{}{
		"document_number": row.DocumentNumber,
		"version_number":  versionNumber,
		"file_name":       version.FileName,
		"size_bytes":      size,
	})

	// ?inline=1 asks for a preview instead of a save: PDFs, images and text are
	// served inline so a webview can render them; anything else still arrives
	// as an attachment because the browser could not display it anyway.
	inline := r.URL.Query().Get("inline") == "1" && previewableMime(version.FileMimeType)
	disposition := attachmentDisposition(version.FileName)
	if inline {
		disposition = inlineDisposition(version.FileName)
	}

	w.Header().Set("Content-Type", downloadContentType(version.FileMimeType))
	w.Header().Set("Content-Length", strconv.FormatInt(orSize(size, int64(version.FileSizeBytes)), 10))
	w.Header().Set("Content-Disposition", disposition)
	// Bytes the server did not generate are never allowed to be interpreted: no
	// sniffing, no script, and a download always comes as an attachment.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Checksum-Sha256", version.ChecksumSha256)
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)

	if _, err := io.Copy(w, reader); err != nil {
		// The status line is already sent, so the only thing left is to say what
		// happened in the log and let the client notice the short body.
		slog.ErrorContext(ctx, "download: transfer failed", "error", err,
			"document", row.DocumentNumber, "version", versionNumber)
	}
}

// orSize prefers what the driver reported, falling back to what the row promised
// when a driver cannot know the length in advance.
func orSize(driverSize, storedSize int64) int64 {
	if driverSize > 0 {
		return driverSize
	}
	return storedSize
}

// attachmentDisposition quotes a file name for a header. The sanitiser already
// removed the characters that could break the quoting, but the value came from a
// client, so it is put through the same filter one more time rather than trusted.
func attachmentDisposition(fileName string) string {
	clean := strings.NewReplacer("\"", "", "\\", "", "\r", "", "\n", "").Replace(fileName)
	if clean == "" {
		clean = "download"
	}
	return `attachment; filename="` + clean + `"`
}

// previewableMime answers whether a browser can render the type natively.
// Everything outside this list keeps the attachment disposition even when the
// caller asked for inline - a .dwg or .zip preview would just be a broken tab.
func previewableMime(mimeType string) bool {
	mediaType, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return false
	}
	return mediaType == "application/pdf" ||
		strings.HasPrefix(mediaType, "image/") ||
		strings.HasPrefix(mediaType, "text/")
}

// inlineDisposition quotes a file name for an inline (preview) response. Same
// sanitising rule as attachmentDisposition.
func inlineDisposition(fileName string) string {
	clean := strings.NewReplacer("\"", "", "\\", "", "\r", "", "\n", "").Replace(fileName)
	if clean == "" {
		clean = "preview"
	}
	return `inline; filename="` + clean + `"`
}
