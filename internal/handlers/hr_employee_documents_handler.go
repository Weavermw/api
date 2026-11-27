package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Employee document attachments (doc 5.3, 11).
//
// These endpoints own the link only. A CV, an offer letter or a scanned contract is a
// Phase 2 document in every respect - it is filed, numbered, versioned, made
// confidential and downloaded through /v1/documents, and none of that is duplicated
// here. What an attachment adds is the fact that a document belongs on one person's
// file, under an HR heading. That is why the read joins back to the document tables
// rather than copying their columns, and why "detach" removes only the link and leaves
// the document standing.
//
// The document is referenced by its public_id with no foreign key, exactly as
// employment_contracts.document_id is: doc 4 made document identity a UUID, so an HR
// row cannot hold a numeric reference to it. refHRDocument's rule is reused - a link is
// only written once GetHRDocumentRef has proved the document is in this company.

// The HR-side headings, kept deliberately narrower than the document-type list so the
// Attachments tab groups a file into the six things a person's record needs without the
// library having to know anything about employees. "other" is the escape hatch for a scan
// that fits none of them.
var employeeDocumentCategories = []string{
	"cv", "national_id", "qualification", "medical", "offer_letter", "contract", "other",
}

// EmployeeDocumentRef is the document as an attachment sees it: enough to identify and
// open it, not the whole record (which GET /v1/documents/{id} still owns).
type EmployeeDocumentRef struct {
	PublicID        string `json:"public_id"`
	DocumentNumber  string `json:"document_number"`
	Title           string `json:"title"`
	Status          string `json:"status"`
	Confidentiality string `json:"confidentiality"`
	Type            struct {
		Code string `json:"code"`
		Name string `json:"name"`
	} `json:"type"`
	ExpiryDate    any `json:"expiry_date"`
	IssueDate     any `json:"issue_date"`
	FileName      any `json:"file_name"`
	MimeType      any `json:"file_mime_type"`
	SizeBytes     any `json:"file_size_bytes"`
	VersionNumber any `json:"version_number"`
	// DownloadURL is the path the desktop app calls to get the current version. It is
	// null for a document filed without a file, which the UI has to be able to tell
	// apart from one it is simply not allowed to fetch.
	DownloadURL any `json:"download_url"`
}

// EmployeeDocumentView is one attachment: the link's own identity and heading, and the
// document it points at.
type EmployeeDocumentView struct {
	PublicID   string              `json:"public_id"`
	Category   string              `json:"category"`
	Note       any                 `json:"note"`
	AttachedAt string              `json:"attached_at"`
	Document   EmployeeDocumentRef `json:"document"`
}

// buildEmployeeDocumentView maps a joined row onto the response. The list and the
// read-back return the same columns, so both feed through here rather than each keeping a
// copy of the mapping; a field added to the SELECT is added once.
func buildEmployeeDocumentView(
	linkPublicID []byte, category string, note sql.NullString, attachedAt time.Time,
	docPublicID []byte, documentNumber, title, status, confidentiality string,
	expiryDate, issueDate sql.NullTime, typeCode, typeName string,
	versionNumber sql.NullInt32, fileName, mimeType sql.NullString, sizeBytes sql.NullInt64,
) EmployeeDocumentView {
	docPublicIDStr := publicID(docPublicID)

	view := EmployeeDocumentView{
		PublicID:   publicID(linkPublicID),
		Category:   category,
		Note:       nullStr(note),
		AttachedAt: timeRFC3339(attachedAt),
	}
	view.Document = EmployeeDocumentRef{
		PublicID:        docPublicIDStr,
		DocumentNumber:  documentNumber,
		Title:           title,
		Status:          status,
		Confidentiality: confidentiality,
		ExpiryDate:      nullDateOnly(expiryDate),
		IssueDate:       nullDateOnly(issueDate),
		FileName:        nullStr(fileName),
		MimeType:        nullStr(mimeType),
		SizeBytes:       nullInt(sizeBytes),
	}
	view.Document.Type.Code = typeCode
	view.Document.Type.Name = typeName

	if versionNumber.Valid {
		view.Document.VersionNumber = versionNumber.Int32
		view.Document.DownloadURL = downloadPathFor(docPublicIDStr, uint32(versionNumber.Int32))
	}
	return view
}

// ListEmployeeDocuments GET /v1/hr/employees/{public_id}/documents
func (h *HRHandler) ListEmployeeDocuments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	employee, ok := h.loadEmployee(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	total, err := h.q.CountEmployeeDocuments(ctx, db.CountEmployeeDocumentsParams{
		CompanyID:  scope.CompanyID,
		EmployeeID: employee.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list employee documents: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	rows, err := h.q.ListEmployeeDocuments(ctx, db.ListEmployeeDocumentsParams{
		CompanyID:  scope.CompanyID,
		EmployeeID: employee.ID,
		Limit:      int32(page.Limit),
		Offset:     int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list employee documents: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]EmployeeDocumentView, 0, len(rows))
	for _, row := range rows {
		views = append(views, buildEmployeeDocumentView(
			row.LinkPublicID, row.Category, row.Note, row.AttachedAt,
			row.DocumentPublicID, row.DocumentNumber, row.Title, row.Status, row.Confidentiality,
			row.ExpiryDate, row.IssueDate, row.TypeCode, row.TypeName,
			row.VersionNumber, row.FileName, row.MimeType, row.SizeBytes,
		))
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{
		"employee_id":     publicID(employee.PublicID),
		"employee_number": employee.EmployeeNumber,
		"documents":       views,
	}, httpx.NewPagination(page.Limit, page.Offset, total))
}

// AttachEmployeeDocumentRequest names the document to link and the heading to file it
// under. The document itself has already been uploaded and created through the Phase 2
// endpoints; this only records that it belongs on this employee's file.
type AttachEmployeeDocumentRequest struct {
	DocumentID string `json:"document_id"`
	Category   string `json:"category"`
	Note       string `json:"note,omitempty"`
}

// AttachEmployeeDocument POST /v1/hr/employees/{public_id}/documents
func (h *HRHandler) AttachEmployeeDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	employee, ok := h.loadEmployee(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}

	var req AttachEmployeeDocumentRequest
	if !decodeBody(w, r, &req) {
		return
	}

	category := strings.ToLower(strings.TrimSpace(req.Category))
	if !slices.Contains(employeeDocumentCategories, category) {
		httpx.WriteBadRequest(w, "category must be one of "+strings.Join(employeeDocumentCategories, ", "))
		return
	}

	note := strings.TrimSpace(req.Note)
	if len(note) > 500 {
		httpx.WriteBadRequest(w, "note must be 500 characters or fewer")
		return
	}

	// The document is proved to exist here before the link is written. A public_id from
	// another company, or of a document already soft-deleted, is refused as the caller's
	// mistake (400), not carried through to a foreign-key failure.
	docPublicID, ok := parsePublicID(w, strings.TrimSpace(req.DocumentID))
	if !ok {
		return
	}
	if len(docPublicID) == 0 {
		httpx.WriteBadRequest(w, "document_id is required")
		return
	}
	doc, err := h.q.GetHRDocumentRef(ctx, db.GetHRDocumentRefParams{CompanyID: scope.CompanyID, PublicID: docPublicID})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteBadRequest(w, "that document does not belong to this company")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "attach employee document: reference failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	already, err := h.q.CountEmployeeDocumentLink(ctx, db.CountEmployeeDocumentLinkParams{
		CompanyID:        scope.CompanyID,
		EmployeeID:       employee.ID,
		DocumentPublicID: docPublicID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "attach employee document: duplicate check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if already > 0 {
		httpx.WriteError(w, http.StatusConflict, "that document is already attached to this employee")
		return
	}

	linkPublicID, _ := db.NewPublicID()
	var noteNull sql.NullString
	if note != "" {
		noteNull = sql.NullString{String: note, Valid: true}
	}
	_, err = h.q.InsertEmployeeDocument(ctx, db.InsertEmployeeDocumentParams{
		PublicID:         linkPublicID,
		CompanyID:        scope.CompanyID,
		EmployeeID:       employee.ID,
		DocumentPublicID: docPublicID,
		Category:         category,
		Note:             noteNull,
		AttachedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "attach employee document: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	view, ok := h.readBackEmployeeDocument(ctx, w, scope.CompanyID, employee.ID, docPublicID)
	if !ok {
		return
	}

	h.auditOf(r, scope, ActionEmployeeDocumentAttach, EntityEmployeeDocument,
		publicID(linkPublicID), map[string]interface{}{
			"employee_id":     publicID(employee.PublicID),
			"employee_number": employee.EmployeeNumber,
			"document_id":     publicID(doc.PublicID),
			"document_title":  doc.Title,
			"category":        category,
		})

	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// DetachEmployeeDocument DELETE /v1/hr/employees/{public_id}/documents/{document_public_id}
//
// Unlinks the document; the document row and its bytes stay in the library, because the
// attachment was never what kept them.
func (h *HRHandler) DetachEmployeeDocument(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	id, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}
	employee, ok := h.loadEmployee(ctx, w, scope.CompanyID, id)
	if !ok {
		return
	}
	docPublicID, ok := pathPublicID(w, r, "document_public_id")
	if !ok {
		return
	}

	held, err := h.q.CountEmployeeDocumentLink(ctx, db.CountEmployeeDocumentLinkParams{
		CompanyID:        scope.CompanyID,
		EmployeeID:       employee.ID,
		DocumentPublicID: docPublicID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "detach employee document: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if held == 0 {
		httpx.WriteNotFound(w, "attachment")
		return
	}

	if err := h.q.DeleteEmployeeDocument(ctx, db.DeleteEmployeeDocumentParams{
		CompanyID:        scope.CompanyID,
		EmployeeID:       employee.ID,
		DocumentPublicID: docPublicID,
	}); err != nil {
		slog.ErrorContext(ctx, "detach employee document: delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionEmployeeDocumentDetach, EntityEmployeeDocument,
		publicID(docPublicID), map[string]interface{}{
			"employee_id":     publicID(employee.PublicID),
			"employee_number": employee.EmployeeNumber,
		})

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"deleted": true})
}

// readBackEmployeeDocument returns the view for a link just written. The row is guaranteed
// present (the insert committed), so a failure here is a genuine read problem and not a
// miss the caller can act on.
func (h *HRHandler) readBackEmployeeDocument(ctx context.Context, w http.ResponseWriter,
	companyID, employeeID uint64, docPublicID []byte) (EmployeeDocumentView, bool) {
	row, err := h.q.GetEmployeeDocument(ctx, db.GetEmployeeDocumentParams{
		CompanyID:        companyID,
		EmployeeID:       employeeID,
		DocumentPublicID: docPublicID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "attach employee document: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return EmployeeDocumentView{}, false
	}
	return buildEmployeeDocumentView(
		row.LinkPublicID, row.Category, row.Note, row.AttachedAt,
		row.DocumentPublicID, row.DocumentNumber, row.Title, row.Status, row.Confidentiality,
		row.ExpiryDate, row.IssueDate, row.TypeCode, row.TypeName,
		row.VersionNumber, row.FileName, row.MimeType, row.SizeBytes,
	), true
}
