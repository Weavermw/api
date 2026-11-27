package handlers

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	"github.com/gabriel-vasile/mimetype"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/storage"
)

// FilesHandler owns step 1 of the upload flow in doc 6.1: take the bytes, prove
// what they really are, store them and hand back a public_id. Nothing in here
// knows about documents, which is what lets any later module reuse the same
// storage under the same rules.
type FilesHandler struct {
	store
}

// NewFilesHandler wires the upload handler to its dependencies.
func NewFilesHandler(s store) *FilesHandler {
	return &FilesHandler{store: s}
}

// uploadFormFile is the multipart field name the desktop app sends.
const uploadFormFile = "file"

// sniffBytes is how much of the file the content check looks at. The mimetype
// package documents 3072 bytes as enough to reach a decision for every type it
// can identify.
const sniffBytes = 3072

// uploadMemoryBudget is the slice of the form kept in RAM. Everything larger
// spills to a temporary file that Go removes when the request ends, so a 50 MB
// drawing does not also become a 50 MB allocation.
const uploadMemoryBudget = 8 << 20

// FileView is a stored object as the client sees it. There is no storage key in
// it: that is where the bytes live, which is the server's business alone.
type FileView struct {
	PublicID      string `json:"public_id"`
	FileName      string `json:"file_name"`
	MimeType      string `json:"mime_type"`
	Extension     string `json:"extension"`
	SizeBytes     uint64 `json:"size_bytes"`
	Checksum      string `json:"checksum_sha256"`
	ScanStatus    string `json:"scan_status"`
	StorageDriver string `json:"storage_driver"`
	CreatedAt     string `json:"created_at"`
}

// storedUpload is one file that has passed every check and is now on disk.
type storedUpload struct {
	fileID    uint64
	publicID  string
	name      string
	mimeType  string
	extension string
	size      int64
	checksum  string
	driver    string
}

// UploadFile stores one file. POST /v1/files (multipart/form-data, field "file").
//
// Every rule from doc 10 runs before a byte is written: size against the plan,
// quota against what the company already holds, the extension against the
// allow-list, and the sniffed content against what that extension may be.
func (h *FilesHandler) UploadFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	stored, ok := h.ingestUpload(ctx, w, r, scope)
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, h.fileView(ctx, scope.CompanyID, stored.fileID, stored))
}

// ingestUpload is step 1 of doc 6.1 kept in one place: it applies every rule that
// has to hold before a byte is written, stores the object, and inserts the files
// row. POST /v1/files and a new-version upload both come through here, so the two
// can never disagree about what this server accepts. The value returned carries
// both ids of the row that now exists; a false second result means the reply has
// already been written.
func (h *store) ingestUpload(ctx context.Context, w http.ResponseWriter, r *http.Request, scope Scope) (*storedUpload, bool) {
	maxFileBytes, maxStorageMB := h.companyLimits(ctx, scope.CompanyID)

	// A body bigger than the plan allows is refused by the reader itself, so a
	// client that understates its size cannot make the server hold it. The slack
	// is for the multipart framing around the file, not for the file.
	r.Body = http.MaxBytesReader(w, r.Body, maxFileBytes+(1<<20))

	if err := r.ParseMultipartForm(uploadMemoryBudget); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge,
				fmt.Sprintf("the upload is over the %.1f MB limit for this account",
					float64(maxFileBytes)/(1<<20)))
			return nil, false
		}
		httpx.WriteBadRequest(w, "expected multipart/form-data with a \""+uploadFormFile+"\" field: "+err.Error())
		return nil, false
	}
	defer func() {
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
	}()

	upload, header, err := r.FormFile(uploadFormFile)
	if err != nil {
		httpx.WriteBadRequest(w, "a \""+uploadFormFile+"\" field is required")
		return nil, false
	}
	defer upload.Close()

	if err := documents.CheckSize(header.Size, maxFileBytes); err != nil {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, err.Error())
		return nil, false
	}

	fileName, err := documents.SanitiseFileName(header.Filename)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return nil, false
	}

	// The quota is checked before the write, because doc 13 rule 9 says a file
	// that cannot be kept must never reach storage at all.
	usedBytes, err := h.q.SumCompanyFileBytes(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "upload: storage total failed", "error", err)
		httpx.WriteInternalError(w)
		return nil, false
	}
	if err := documents.CheckQuota(usedBytes, header.Size, maxStorageMB); err != nil {
		httpx.WriteError(w, http.StatusInsufficientStorage, err.Error())
		return nil, false
	}

	filePublicID, filePublicIDStr := db.NewPublicID()
	key, err := storage.KeyFor(scope.CompanyPublicID.String(), tenantNow(), filePublicIDStr)
	if err != nil {
		slog.ErrorContext(ctx, "upload: storage key failed", "error", err)
		httpx.WriteInternalError(w)
		return nil, false
	}

	stored, err := h.storeBytes(ctx, key, upload, header.Size, fileName)
	if err != nil {
		// Every failure here is a property of the file the caller chose, so it
		// stays a 400. storeBytes has already removed anything half-written.
		httpx.WriteBadRequest(w, err.Error())
		return nil, false
	}

	result, err := h.q.CreateFile(ctx, db.CreateFileParams{
		PublicID:       filePublicID,
		CompanyID:      scope.CompanyID,
		StorageDriver:  stored.driver,
		StorageKey:     key,
		OriginalName:   stored.name,
		Extension:      stored.extension,
		MimeType:       stored.mimeType,
		SizeBytes:      uint64(stored.size),
		ChecksumSha256: stored.checksum,
		// Nothing looks at these bytes for malware yet, because the scanner arrives
		// with a later phase. "skipped" is a state the column allows and the UI can
		// explain; a silent "clean" would be a lie.
		ScanStatus:       "skipped",
		UploadedByUserID: scope.UserID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "upload: files row failed", "error", err)
		// The bytes are already stored, so an orphan would be a silent leak. The
		// nightly job is the safety net, not the plan.
		_ = h.objects.Delete(ctx, key)
		httpx.WriteInternalError(w)
		return nil, false
	}
	fileID, err := result.LastInsertId()
	if err != nil {
		slog.ErrorContext(ctx, "upload: file id unreadable", "error", err)
		_ = h.objects.Delete(ctx, key)
		httpx.WriteInternalError(w)
		return nil, false
	}
	stored.fileID = uint64(fileID)
	stored.publicID = filePublicIDStr

	h.auditOf(r, scope, ActionDocumentFileUpload, EntityFile, filePublicIDStr, map[string]interface{}{
		"file_name":  stored.name,
		"size_bytes": stored.size,
		"mime_type":  stored.mimeType,
	})

	return stored, true
}

// storeBytes reads the uploaded part once. Its first bytes decide what it really
// is, and the SHA-256 is taken from exactly the bytes that land in storage, so
// the value in the database describes the stored object rather than what the
// client claimed to have sent.
func (h *store) storeBytes(ctx context.Context, key string, body io.Reader, size int64, fileName string) (*storedUpload, error) {
	prefix := make([]byte, sniffBytes)
	read, err := io.ReadFull(body, prefix)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("the file could not be read: %w", err)
	}
	if read == 0 {
		return nil, errors.New("the uploaded file is empty")
	}
	// Detect only what was really read: judging a short file against the zero
	// bytes that fill the rest of the buffer would invent a signature.
	sniffed := mimetype.Detect(prefix[:read]).String()

	extension, err := documents.CheckUploadPair(fileName, sniffed)
	if err != nil {
		return nil, err
	}

	hasher := sha256.New()
	// The bytes already consumed for the sniff are put back in front, so the
	// stored object is the whole file and its checksum covers the whole file.
	reader := io.TeeReader(io.MultiReader(bytes.NewReader(prefix[:read]), body), hasher)

	if err := h.objects.Put(ctx, key, reader, size, sniffed); err != nil {
		// A failure here has left something partial behind, and a driver cannot
		// always know how much. Removing the key is cheap and makes the next
		// attempt start from nothing.
		_ = h.objects.Delete(ctx, key)
		return nil, fmt.Errorf("the file could not be stored: %w", err)
	}

	return &storedUpload{
		name:      fileName,
		mimeType:  sniffed,
		extension: extension,
		size:      size,
		checksum:  hex.EncodeToString(hasher.Sum(nil)),
		driver:    h.objects.Driver(),
	}, nil
}

// fileView reads the row back, so a response can never disagree with what was
// stored. If the read fails the upload has still succeeded, so the reply carries
// what this function knows rather than turning a good upload into a 500.
func (h *store) fileView(ctx context.Context, companyID, fileID uint64, stored *storedUpload) FileView {
	file, err := h.q.GetFileByID(ctx, db.GetFileByIDParams{CompanyID: companyID, ID: fileID})
	if err != nil {
		slog.ErrorContext(ctx, "upload: file read-back failed", "error", err)
		return FileView{
			PublicID:      stored.publicID,
			FileName:      stored.name,
			MimeType:      stored.mimeType,
			Extension:     stored.extension,
			SizeBytes:     uint64(stored.size),
			Checksum:      stored.checksum,
			ScanStatus:    "skipped",
			StorageDriver: stored.driver,
		}
	}
	return fileViewOf(file)
}

// fileViewOf maps a stored file onto the response shape.
func fileViewOf(f db.File) FileView {
	return FileView{
		PublicID:      publicID(f.PublicID),
		FileName:      f.OriginalName,
		MimeType:      f.MimeType,
		Extension:     f.Extension,
		SizeBytes:     f.SizeBytes,
		Checksum:      f.ChecksumSha256,
		ScanStatus:    f.ScanStatus,
		StorageDriver: f.StorageDriver,
		CreatedAt:     timeRFC3339(f.CreatedAt),
	}
}

// downloadContentType picks the header a stored file is served with. The sniffed
// type is the authority, but a text type has to say which charset, or a desktop
// webview will guess and can render UTF-8 names as mojibake.
func downloadContentType(mimeType string) string {
	if mediaType, _, err := mime.ParseMediaType(mimeType); err == nil {
		mimeType = mediaType
	}
	if strings.HasPrefix(mimeType, "text/") && !strings.Contains(mimeType, "charset") {
		return mimeType + "; charset=utf-8"
	}
	return mimeType
}
