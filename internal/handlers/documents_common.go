package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/numbering"
	"github.com/konzani/buildflow/internal/rbac"
	"github.com/konzani/buildflow/internal/storage"
)

// The audit actions Phase 2 writes. Doc 13 rule 6 names each one that must leave a
// row behind, including a plain download.
const (
	ActionDocumentCreate     = "document.create"
	ActionDocumentUpdate     = "document.update"
	ActionDocumentDelete     = "document.delete"
	ActionDocumentDownload   = "document.download"
	ActionDocumentSubmit     = "document.submit"
	ActionDocumentApprove    = "document.approve"
	ActionDocumentReject     = "document.reject"
	ActionDocumentArchive    = "document.archive"
	ActionDocumentVersion    = "document.version.create"
	ActionDocumentShare      = "document.share.update"
	ActionDocumentFileUpload = "document.file.upload"
	ActionDocumentFileDelete = "document.file.delete"
	ActionDocumentTypeCreate = "document_type.create"
	ActionDocumentTypeUpdate = "document_type.update"
	ActionFolderCreate       = "document_folder.create"
	ActionFolderUpdate       = "document_folder.update"
	ActionFolderDelete       = "document_folder.delete"
	ActionTagCreate          = "document_tag.create"

	EntityDocument     = "document"
	EntityDocumentType = "document_type"
	EntityFolder       = "document_folder"
	EntityFile         = "file"
	EntityTag          = "tag"
)

// tenantLocation is the zone every Malawian tenant's dates are judged in (doc 5.3,
// 6.3). A day is a day in Blantyre, and "expires in 12 days" has to mean the same
// thing to the person reading the dashboard.
//
// Windows has no IANA zone database, so LoadLocation fails there even though the
// code is correct on Linux. Malawi has kept UTC+2 without daylight saving since
// 1961, so a fixed zone is not an approximation - it is the answer.
var tenantLocation = sync.OnceValue(func() *time.Location {
	if loc, err := time.LoadLocation("Africa/Blantyre"); err == nil {
		return loc
	}
	return time.FixedZone("Africa/Blantyre", 2*60*60)
})

// tenantNow is the moment a document number or an expiry comparison is judged at.
func tenantNow() time.Time { return time.Now().In(tenantLocation()) }

// tenantToday is midnight in the tenant's own day, which is what an expiry DATE is
// compared against.
func tenantToday() time.Time {
	now := tenantNow()
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, tenantLocation())
}

// documentAccess is the caller's side of the confidentiality rule from doc 9. The
// four values are what every document read needs alongside the company id, and
// passing them is the only way a restricted document can be seen at all.
type documentAccess struct {
	UserID            uint64
	CanViewRestricted bool
	ShareUserID       sql.NullInt64
	ShareRoleID       sql.NullInt64
}

// accessFor builds the confidentiality arguments for this request. Require has
// already loaded the caller's permission set into the context, so the
// view_restricted check costs nothing extra (doc 13 rule 10).
func accessFor(ctx context.Context, scope Scope) documentAccess {
	permissions, _ := rbac.PermissionsFrom(ctx)
	return documentAccess{
		UserID:            scope.UserID,
		CanViewRestricted: permissions.Has(rbac.DocumentsViewRestricted),
		ShareUserID:       sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		ShareRoleID:       sql.NullInt64{Int64: int64(scope.RoleID), Valid: scope.RoleID > 0},
	}
}

// isOwnerRole reports whether the caller is the company owner, the one person who
// may approve a document they submitted themselves (doc 6.2).
func (s Scope) isOwnerRole() bool { return s.RoleCode == "owner" }

// loadDocument reads one document with the caller's access applied. A miss means
// either the document does not exist or it is restricted and this caller is not on
// it, and both answer 404 so a restricted document cannot be probed for existence
// (doc 9).
func (h *store) loadDocument(ctx context.Context, companyID uint64, access documentAccess, publicID []byte) (db.GetDocumentRow, bool) {
	row, err := h.q.GetDocument(ctx, db.GetDocumentParams{
		CompanyID:         companyID,
		PublicID:          publicID,
		UserID:            access.UserID,
		CanViewRestricted: access.CanViewRestricted,
		ShareUserID:       access.ShareUserID,
		ShareRoleID:       access.ShareRoleID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return db.GetDocumentRow{}, false
	}
	if err != nil {
		slog.ErrorContext(ctx, "load document: query failed", "error", err)
		return db.GetDocumentRow{}, false
	}
	return row, true
}

// writeDocumentError turns a rule refusal into the right status code. A rule that
// cannot be satisfied by editing the request is a 409; everything the caller could
// have typed differently is a 400.
func writeDocumentError(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, numbering.ErrUnknownToken),
		errors.Is(err, numbering.ErrNoSequence),
		errors.Is(err, numbering.ErrYearMissing),
		errors.Is(err, numbering.ErrMonthlyIncomplete),
		errors.Is(err, numbering.ErrLowercaseToken),
		errors.Is(err, numbering.ErrFormatEmpty),
		errors.Is(err, numbering.ErrPrefixInvalid),
		errors.Is(err, numbering.ErrCompanyCodeInvalid),
		errors.Is(err, numbering.ErrProjectUnavailable),
		errors.Is(err, documents.ErrUnknownStatus),
		errors.Is(err, documents.ErrUnknownAction),
		errors.Is(err, documents.ErrFileNameUnusable):
		httpx.WriteBadRequest(w, err.Error())
	case errors.Is(err, documents.ErrInvalidFlow),
		errors.Is(err, documents.ErrAlreadyArchived),
		errors.Is(err, numbering.ErrNoCompanyCode),
		errors.Is(err, storage.ErrPresignUnsupported):
		httpx.WriteError(w, http.StatusConflict, err.Error())
	case errors.Is(err, errNumberTaken):
		// The sequence is the guard, so this only happens when a format genuinely
		// repeats: two types sharing a prefix and a period, or a format that drops a
		// token after numbers have already been issued under it.
		httpx.WriteError(w, http.StatusConflict, "that document number has already been issued; check the number format of this type")
	default:
		slog.Error("document rule failed", "error", err, "context", fallback)
		httpx.WriteBadRequest(w, fallback)
	}
}

// errNumberTaken aborts a create transaction whose generated number is already in
// use. Rolling back gives the sequence value straight back, so the counter stays
// gap-free instead of burning a number that no document holds.
var errNumberTaken = errors.New("document number already issued")

// --- response views -----------------------------------------------------------

// UserRef is a person, by public ID and name only.
type UserRef struct {
	PublicID string `json:"public_id"`
	Name     string `json:"name"`
}

// FolderRef is where a document sits in the tree.
type FolderRef struct {
	PublicID string `json:"public_id"`
	Name     string `json:"name"`
}

// TypeRef is the document's type, with the two flags the UI needs to decide what
// to offer next: an approval that is not required means submit goes straight to
// approved.
type TypeRef struct {
	PublicID         string `json:"public_id"`
	Code             string `json:"code"`
	Name             string `json:"name"`
	Category         string `json:"category"`
	RequiresApproval bool   `json:"requires_approval"`
}

// VersionRef is one stored file as a document sees it.
type VersionRef struct {
	PublicID      string  `json:"public_id"`
	VersionNumber uint32  `json:"version_number"`
	FileName      string  `json:"file_name"`
	MimeType      string  `json:"mime_type"`
	Extension     string  `json:"extension"`
	SizeBytes     uint64  `json:"size_bytes"`
	Checksum      string  `json:"checksum_sha256"`
	ChangeNote    any     `json:"change_note"`
	UploadedBy    UserRef `json:"uploaded_by"`
	CreatedAt     string  `json:"created_at"`
	DownloadURL   string  `json:"download_url"`
}

// ApprovalRef is one step of the approval history.
type ApprovalRef struct {
	PublicID    string  `json:"public_id"`
	Status      string  `json:"status"`
	Comment     any     `json:"comment"`
	RequestedBy UserRef `json:"requested_by"`
	Approver    any     `json:"approver"`
	CreatedAt   string  `json:"created_at"`
	DecidedAt   any     `json:"decided_at"`
}

// ShareRef is one entry on a restricted document.
type ShareRef struct {
	PublicID  string `json:"public_id"`
	Access    string `json:"access"`
	Subject   any    `json:"subject"`
	Email     any    `json:"email"`
	Kind      string `json:"kind"`
	GrantedBy string `json:"granted_by"`
	CreatedAt string `json:"created_at"`
}

// TagRef is a label.
type TagRef struct {
	PublicID string `json:"public_id"`
	Name     string `json:"name"`
}

// DocumentSummary is one row of the list.
type DocumentSummary struct {
	PublicID        string    `json:"public_id"`
	DocumentNumber  string    `json:"document_number"`
	Title           string    `json:"title"`
	Status          string    `json:"status"`
	Confidentiality string    `json:"confidentiality"`
	Type            TypeRef   `json:"type"`
	Folder          FolderRef `json:"folder"`
	Owner           UserRef   `json:"owner"`
	IssueDate       any       `json:"issue_date"`
	ExpiryDate      any       `json:"expiry_date"`
	ExpiresInDays   any       `json:"expires_in_days"`
	IsExpired       bool      `json:"is_expired"`
	CurrentVersion  any       `json:"current_version"`
	FileName        any       `json:"file_name"`
	FileMimeType    any       `json:"file_mime_type"`
	FileSizeBytes   any       `json:"file_size_bytes"`
	CreatedAt       string    `json:"created_at"`
	UpdatedAt       string    `json:"updated_at"`
}

// DocumentDetail is everything the detail screen shows in one round trip: the
// metadata, the version history, the approval trail, the share list and the tags.
type DocumentDetail struct {
	DocumentSummary
	Description        any           `json:"description"`
	ReferenceNumber    any           `json:"reference_number"`
	IssuedBy           any           `json:"issued_by"`
	EffectiveDate      any           `json:"effective_date"`
	CreatedBy          UserRef       `json:"created_by"`
	TypeRequiresExpiry bool          `json:"type_requires_expiry"`
	VersionCount       int64         `json:"version_count"`
	CurrentVersionID   any           `json:"current_version_id"`
	ScanStatus         any           `json:"scan_status"`
	FolderID           string        `json:"folder_public_id"`
	Versions           []VersionRef  `json:"versions"`
	Approvals          []ApprovalRef `json:"approvals"`
	Shares             []ShareRef    `json:"shares"`
	Tags               []TagRef      `json:"tags"`
	// Actions is what this caller may do to this document right now, so the desktop
	// app does not have to reimplement the status machine (doc 14). The server still
	// checks every one of them.
	Actions DocumentActions `json:"actions"`
}

// DocumentActions is the set of lifecycle steps available to the caller.
type DocumentActions struct {
	CanEditContent bool `json:"can_edit_content"`
	CanFile        bool `json:"can_file"`
	CanAddVersion  bool `json:"can_add_version"`
	CanSubmit      bool `json:"can_submit"`
	CanDecide      bool `json:"can_decide"`
	CanArchive     bool `json:"can_archive"`
	CanDelete      bool `json:"can_delete"`
	CanShare       bool `json:"can_share"`
}

// expiringIn answers "12 days" for the dashboard widget and the list badge. A
// document with no expiry date has no number to show.
func expiringIn(expiry sql.NullTime) (days any, expired bool) {
	if !expiry.Valid {
		return nil, false
	}
	expiryDay := time.Date(expiry.Time.Year(), expiry.Time.Month(), expiry.Time.Day(), 0, 0, 0, 0, tenantLocation())
	diff := int(todayDiffDays(tenantToday(), expiryDay))
	return diff, diff < 0
}

// todayDiffDays counts whole days between two midnights in the tenant's zone.
func todayDiffDays(from, to time.Time) int64 {
	return int64(to.Sub(from).Hours()) / 24
}

// summaryOf maps a list row onto the response shape.
func summaryOf(row db.ListDocumentsRow) DocumentSummary {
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
		Folder: FolderRef{PublicID: publicIDOrEmpty(row.FolderPublicID), Name: nullStrStr(row.FolderName)},
		Owner:  UserRef{PublicID: row.OwnerPublicID, Name: strings.TrimSpace(row.OwnerName)},
		// Dates are DATE columns, so only the day is meaningful.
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

// CurrentVersion reference for a list row. A document filed without a file has
// no current version, and the UI has to be able to tell that apart from a version
// it is not allowed to see.
func (s *DocumentSummary) setCurrentVersion(row db.ListDocumentsRow) {
	versionID := publicIDOrEmpty(row.CurrentVersionPublicID)
	if versionID == "" {
		s.CurrentVersion = nil
		return
	}
	s.CurrentVersion = map[string]any{
		"public_id":      versionID,
		"version_number": row.CurrentVersionNumber.Int32,
		"file_name":      nullStr(row.FileName),
		"mime_type":      nullStr(row.FileMimeType),
		"size_bytes":     nullInt(row.FileSizeBytes),
	}
}

// publicIDOrEmpty renders a BINARY(16) that arrived through a LEFT JOIN.
//
// Those columns are selected raw rather than with BIN_TO_UUID, because sqlc types
// the result of a function call NOT NULL and the driver then fails to scan the
// NULL a missing parent, missing version or role share produces. sqlc hands the
// raw bytes to us as a sql.NullString, so the rendering belongs here. Anything
// that is not a full 16 bytes reads as absent, which is the answer the caller
// wants rather than the nil UUID dressed up as an identity.
func publicIDOrEmpty(s sql.NullString) string {
	if !s.Valid || len(s.String) != 16 {
		return ""
	}
	return db.UUIDString([]byte(s.String))
}

// nullPublicID is publicIDOrEmpty for the JSON fields that must go out as null
// instead of an empty string.
func nullPublicID(s sql.NullString) any {
	if id := publicIDOrEmpty(s); id != "" {
		return id
	}
	return nil
}

// nullDateOnly renders a DATE column as YYYY-MM-DD. Storing a date as UTC midnight
// and returning RFC3339 would make a certificate look like it expires the evening
// before it does, in every viewer that shifts the zone.
func nullDateOnly(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.In(tenantLocation()).Format("2006-01-02")
}

// dateOnly is the same for a non-null time.
func dateOnly(t time.Time) string {
	return t.In(tenantLocation()).Format("2006-01-02")
}

// downloadPathFor builds the URL the desktop app must call to get one version. It
// is a path, not a host, so the app can use whatever base URL it is configured
// with and the link stays valid behind any proxy.
func downloadPathFor(documentPublicID string, versionNumber uint32) string {
	return fmt.Sprintf("/v1/documents/%s/versions/%d/download", documentPublicID, versionNumber)
}

// parseDateField reads the YYYY-MM-DD a date input sends and stores it as midnight
// UTC, which is how every other DATE column in this schema is written.
func parseDateField(field, value string) (sql.NullTime, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullTime{}, nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		return sql.NullTime{}, fmt.Errorf("%s must be a date in YYYY-MM-DD form", field)
	}
	return sql.NullTime{Time: parsed.UTC(), Valid: true}, nil
}

// requireBody helper: read a public id out of the path.
func pathPublicID(w http.ResponseWriter, r *http.Request, segment string) ([]byte, bool) {
	raw := r.PathValue(segment)
	if raw == "" {
		httpx.WriteBadRequest(w, "a "+segment+" is required")
		return nil, false
	}
	return parsePublicID(w, raw)
}

// resolveFileInCompany turns a file public_id from a request into the row, having
// proved it belongs to this company (doc 13 rule 1).
func (h *store) resolveFileInCompany(ctx context.Context, companyID uint64, filePublicID []byte) (db.File, bool) {
	file, err := h.q.GetFileByPublicID(ctx, db.GetFileByPublicIDParams{CompanyID: companyID, PublicID: filePublicID})
	if errors.Is(err, sql.ErrNoRows) {
		return db.File{}, false
	}
	if err != nil {
		slog.ErrorContext(ctx, "resolve file: query failed", "error", err)
		return db.File{}, false
	}
	return file, true
}

// resolveMemberInCompany turns a user public_id into the numeric id the document
// and share queries need, inside this company only.
func (h *store) resolveMemberInCompany(ctx context.Context, companyID uint64, userPublicID []byte) (db.GetCompanyMemberByUserPublicIDRow, bool) {
	member, err := h.q.GetCompanyMemberByUserPublicID(ctx, db.GetCompanyMemberByUserPublicIDParams{
		CompanyID:    companyID,
		UserPublicID: userPublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return db.GetCompanyMemberByUserPublicIDRow{}, false
	}
	if err != nil {
		slog.ErrorContext(ctx, "resolve member: query failed", "error", err)
		return db.GetCompanyMemberByUserPublicIDRow{}, false
	}
	return member, true
}

// companyLimits reads the plan ceilings that govern an upload. A company with no
// subscription row is not an error here: development databases and tenants that
// have not been billed yet both land in that state, so the server's own defaults
// apply instead of refusing every upload.
func (h *store) companyLimits(ctx context.Context, companyID uint64) (maxFileBytes, maxStorageMB int64) {
	maxFileBytes = h.uploads.MaxFileBytes
	maxStorageMB = h.uploads.DefaultMaxStorageMB

	subscription, err := h.q.GetSubscriptionByCompany(ctx, companyID)
	if errors.Is(err, sql.ErrNoRows) {
		return maxFileBytes, maxStorageMB
	}
	if err != nil {
		slog.ErrorContext(ctx, "company limits: subscription read failed, applying server defaults", "error", err)
		return maxFileBytes, maxStorageMB
	}

	if planLimit := documents.MaxUploadBytes(int64(subscription.PlanMaxFileSizeMb)); planLimit < maxFileBytes {
		maxFileBytes = planLimit
	}
	if subscription.PlanMaxStorageMb > 0 {
		maxStorageMB = int64(subscription.PlanMaxStorageMb)
	}
	return maxFileBytes, maxStorageMB
}
