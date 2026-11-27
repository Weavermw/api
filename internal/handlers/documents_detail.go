package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
	"github.com/konzani/buildflow/internal/storage"
)

// buildDetail reads one document and everything the detail screen shows, in the
// company and with the confidentiality rule already applied.
func (h *DocumentsHandler) buildDetail(ctx context.Context, scope Scope, access documentAccess, documentPublicID []byte) (DocumentDetail, error) {
	row, found := h.loadDocument(ctx, scope.CompanyID, access, documentPublicID)
	if !found {
		// The same answer for "not yours" and "not there" is the point (doc 9), and
		// every handler on this path turns it into a 404.
		return DocumentDetail{}, sql.ErrNoRows
	}

	versions, err := h.q.ListDocumentVersions(ctx, db.ListDocumentVersionsParams{
		CompanyID:  scope.CompanyID,
		DocumentID: row.ID,
	})
	if err != nil {
		return DocumentDetail{}, err
	}
	approvals, err := h.q.ListDocumentApprovals(ctx, db.ListDocumentApprovalsParams{
		CompanyID:  scope.CompanyID,
		DocumentID: row.ID,
	})
	if err != nil {
		return DocumentDetail{}, err
	}
	shares, err := h.q.ListDocumentShares(ctx, db.ListDocumentSharesParams{
		CompanyID:  scope.CompanyID,
		DocumentID: row.ID,
	})
	if err != nil {
		return DocumentDetail{}, err
	}
	tags, err := h.q.ListDocumentTags(ctx, row.ID)
	if err != nil {
		return DocumentDetail{}, err
	}

	summary := summaryFromDetail(row)
	if versionID := publicIDOrEmpty(row.CurrentVersionPublicID); versionID != "" {
		// A document with no file yet has no current version, and the UI has to be
		// able to tell that from a version it cannot see.
		summary.CurrentVersion = map[string]any{
			"public_id":      versionID,
			"version_number": row.CurrentVersionNumber.Int32,
			"file_name":      nullStr(row.FileName),
			"mime_type":      nullStr(row.FileMimeType),
			"size_bytes":     nullInt(row.FileSizeBytes),
		}
	}

	permissions, _ := rbac.PermissionsFrom(ctx)
	isReviewer := permissions.Has(rbac.DocumentsApprove)

	detail := DocumentDetail{
		DocumentSummary:    summary,
		Description:        nullStr(row.Description),
		ReferenceNumber:    nullStr(row.ReferenceNumber),
		IssuedBy:           nullStr(row.IssuedBy),
		EffectiveDate:      nullDateOnly(row.EffectiveDate),
		CreatedBy:          UserRef{PublicID: row.CreatedByPublicID, Name: strings.TrimSpace(row.CreatedByName)},
		TypeRequiresExpiry: row.TypeRequiresExpiry,
		VersionCount:       row.VersionCount,
		CurrentVersionID:   nullInt(row.CurrentVersionID),
		ScanStatus:         nullStr(row.FileScanStatus),
		FolderID:           publicIDOrEmpty(row.FolderPublicID),
		Versions:           versionRefs(versions, summary.PublicID),
		Approvals:          approvalRefs(approvals),
		Shares:             shareRefs(shares),
		Tags:               tagRefs(tags),
	}

	// The action list is a convenience for the desktop app, which would otherwise
	// have to carry a copy of the status machine (doc 14). Every one of these is
	// still checked by the server when it is used.
	detail.Actions = DocumentActions{
		CanEditContent: documents.CanEditContent(row.Status),
		CanFile:        documents.CanFile(row.Status),
		CanAddVersion:  documents.CanAddVersion(row.Status),
		CanSubmit:      row.Status == documents.StatusDraft || row.Status == documents.StatusRejected,
		CanDecide: isReviewer && row.Status == documents.StatusInReview &&
			(scope.isOwnerRole() || !sameRequester(approvals, scope.UserPublicID.String())),
		CanArchive: row.Status == documents.StatusApproved,
		CanDelete:  permissions.Has(rbac.DocumentsDelete),
		CanShare:   permissions.Has(rbac.DocumentsShare),
	}
	return detail, nil
}

// sameRequester reports whether the open approval was raised by this caller, which
// is the separation of duties in doc 6.2 read from the pending row. The comparison
// is on public ids because that is what the trail query carries.
func sameRequester(approvals []db.ListDocumentApprovalsRow, userPublicID string) bool {
	for _, a := range approvals {
		if a.Status == documents.StatusPending {
			return publicID(a.RequestedByPublicID) == userPublicID
		}
	}
	return false
}

// summaryFromDetail maps the single-document row onto the list shape, so a card
// and the detail screen describe the same document with the same words.
func summaryFromDetail(row db.GetDocumentRow) DocumentSummary {
	days, expired := expiringIn(row.ExpiryDate)
	return DocumentSummary{
		PublicID:        publicID(row.PublicID),
		DocumentNumber:  row.DocumentNumber,
		Title:           row.Title,
		Status:          row.Status,
		Confidentiality: row.Confidentiality,
		Type: TypeRef{
			PublicID:         publicID(row.TypePublicID),
			Code:             row.TypeCode,
			Name:             row.TypeName,
			Category:         row.TypeCategory,
			RequiresApproval: row.TypeRequiresApproval,
		},
		Folder:        FolderRef{PublicID: publicIDOrEmpty(row.FolderPublicID), Name: nullStrStr(row.FolderName)},
		Owner:         UserRef{PublicID: row.OwnerPublicID, Name: strings.TrimSpace(row.OwnerName)},
		IssueDate:     nullDateOnly(row.IssueDate),
		ExpiryDate:    nullDateOnly(row.ExpiryDate),
		ExpiresInDays: days,
		IsExpired:     expired,
		FileName:      nullStr(row.FileName),
		FileMimeType:  nullStr(row.FileMimeType),
		FileSizeBytes: nullInt(row.FileSizeBytes),
		CreatedAt:     timeRFC3339(row.CreatedAt),
		UpdatedAt:     timeRFC3339(row.UpdatedAt),
	}
}

// versionRefs maps the version history, newest first as the query returns it.
func versionRefs(rows []db.ListDocumentVersionsRow, documentPublicID string) []VersionRef {
	views := make([]VersionRef, 0, len(rows))
	for _, v := range rows {
		views = append(views, VersionRef{
			PublicID:      publicID(v.PublicID),
			VersionNumber: v.VersionNumber,
			FileName:      v.FileName,
			MimeType:      v.MimeType,
			Extension:     v.Extension,
			SizeBytes:     v.SizeBytes,
			Checksum:      v.ChecksumSha256,
			ChangeNote:    nullStr(v.ChangeNote),
			UploadedBy:    UserRef{PublicID: publicID(v.UploadedByPublicID), Name: strings.TrimSpace(v.UploadedByName)},
			CreatedAt:     timeRFC3339(v.CreatedAt),
			DownloadURL:   downloadPathFor(documentPublicID, v.VersionNumber),
		})
	}
	return views
}

// approvalRefs maps the approval trail. An undecided request has no approver and
// no decision time, and both stay null rather than becoming a placeholder.
func approvalRefs(rows []db.ListDocumentApprovalsRow) []ApprovalRef {
	views := make([]ApprovalRef, 0, len(rows))
	for _, a := range rows {
		var approver any
		if approverID := publicIDOrEmpty(a.ApproverPublicID); approverID != "" {
			approver = UserRef{PublicID: approverID, Name: strings.TrimSpace(a.ApproverName)}
		}
		views = append(views, ApprovalRef{
			PublicID:    publicID(a.PublicID),
			Status:      a.Status,
			Comment:     nullStr(a.Comment),
			RequestedBy: UserRef{PublicID: publicID(a.RequestedByPublicID), Name: strings.TrimSpace(a.RequestedByName)},
			Approver:    approver,
			CreatedAt:   timeRFC3339(a.CreatedAt),
			DecidedAt:   nullTimeRFC3339(a.DecidedAt),
		})
	}
	return views
}

// shareRefs maps who may see a restricted document. A share names either a person
// or a role, and `kind` tells the UI which one it is looking at.
func shareRefs(rows []db.ListDocumentSharesRow) []ShareRef {
	views := make([]ShareRef, 0, len(rows))
	for _, s := range rows {
		view := ShareRef{
			PublicID:  publicID(s.PublicID),
			Access:    s.Access,
			CreatedAt: timeRFC3339(s.CreatedAt),
			GrantedBy: publicID(s.GrantedByPublicID),
		}
		switch {
		case publicIDOrEmpty(s.UserPublicID) != "":
			view.Kind = "user"
			view.Subject = map[string]any{"public_id": publicIDOrEmpty(s.UserPublicID), "name": strings.TrimSpace(s.UserName)}
			view.Email = nullStr(s.UserEmail)
		case publicIDOrEmpty(s.RolePublicID) != "":
			view.Kind = "role"
			view.Subject = map[string]any{"public_id": publicIDOrEmpty(s.RolePublicID), "name": nullStr(s.RoleName), "code": nullStr(s.RoleCode)}
		}
		views = append(views, view)
	}
	return views
}

// tagRefs maps the labels on one document.
func tagRefs(rows []db.ListDocumentTagsRow) []TagRef {
	views := make([]TagRef, 0, len(rows))
	for _, t := range rows {
		views = append(views, TagRef{PublicID: publicID(t.PublicID), Name: t.Name})
	}
	return views
}

// loadOr404 is the shared opening for every endpoint that acts on one document:
// resolve the caller, resolve the document under the confidentiality rule, and
// answer 404 when either fails.
func (h *DocumentsHandler) loadOr404(w http.ResponseWriter, r *http.Request) (Scope, documentAccess, db.GetDocumentRow, bool) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return scope, documentAccess{}, db.GetDocumentRow{}, false
	}
	access := accessFor(ctx, scope)

	documentPublicID, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return scope, access, db.GetDocumentRow{}, false
	}
	row, found := h.loadDocument(ctx, scope.CompanyID, access, documentPublicID)
	if !found {
		writeDocumentNotFound(w)
		return scope, access, db.GetDocumentRow{}, false
	}
	return scope, access, row, true
}

// writeDocumentNotFound keeps the 404 wording in one place.
func writeDocumentNotFound(w http.ResponseWriter) {
	httpx.WriteNotFound(w, "document")
}

// storageKeyForVersion resolves where a version's bytes live, refusing a row that
// was written by a driver this server is not configured with. That is a server
// misconfiguration, never the caller's problem, so it says so plainly instead of
// answering 404 for a document the database insists exists.
func (h *DocumentsHandler) storageKeyForVersion(ctx context.Context, version db.GetDocumentVersionByNumberRow) (string, error) {
	if version.StorageDriver != h.objects.Driver() {
		slog.ErrorContext(ctx, "stored file belongs to another storage driver",
			"file_driver", version.StorageDriver, "configured_driver", h.objects.Driver())
		return "", errors.New("the stored file was written by a different storage driver")
	}
	if err := storage.ValidKey(version.StorageKey); err != nil {
		return "", err
	}
	return version.StorageKey, nil
}
