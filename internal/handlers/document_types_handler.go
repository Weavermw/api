package handlers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/numbering"
)

// DocumentTypesHandler is the settings screen behind which a company's prefixes
// and number formats live (doc 4.1, 11).
type DocumentTypesHandler struct {
	store
}

// NewDocumentTypesHandler wires the document-type handler to its dependencies.
func NewDocumentTypesHandler(s store) *DocumentTypesHandler {
	return &DocumentTypesHandler{store: s}
}

// codePattern is the shape of a type code: the stable machine name that also keeps
// a seeded catalogue recognisable across tenants.
var codePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9_]{1,39}$`)

// DocumentTypeView is one row of the catalogue as the settings screen needs it.
type DocumentTypeView struct {
	PublicID               string `json:"public_id"`
	Code                   string `json:"code"`
	Name                   string `json:"name"`
	Category               string `json:"category"`
	Prefix                 string `json:"prefix"`
	NumberFormat           string `json:"number_format"`
	SequenceReset          string `json:"sequence_reset"`
	RequiresApproval       bool   `json:"requires_approval"`
	RequiresExpiry         bool   `json:"requires_expiry"`
	ReminderDays           []int  `json:"reminder_days"`
	DefaultConfidentiality string `json:"default_confidentiality"`
	IsSystem               bool   `json:"is_system"`
	IsActive               bool   `json:"is_active"`
	SortOrder              int32  `json:"sort_order"`
	DocumentCount          int64  `json:"document_count"`
	CreatedAt              string `json:"created_at"`
	UpdatedAt              string `json:"updated_at"`
}

// ListDocumentTypes GET /v1/document-types?category=&q=
func (h *DocumentTypesHandler) ListDocumentTypes(w http.ResponseWriter, r *http.Request) {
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

	query := r.URL.Query()
	var category sql.NullString
	if raw := first(query, "category"); raw != "" {
		if !documents.ValidCategory(raw) {
			httpx.WriteBadRequest(w, "category must be compliance, commercial, technical or admin")
			return
		}
		category = sql.NullString{String: raw, Valid: true}
	}

	rows, err := h.q.ListDocumentTypes(ctx, db.ListDocumentTypesParams{
		CompanyID: scope.CompanyID,
		Category:  category,
		Search:    nilIfEmpty(strings.ToLower(strings.TrimSpace(first(query, "q")))),
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list document types: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountDocumentTypes(ctx, db.CountDocumentTypesParams{
		CompanyID: scope.CompanyID,
		Category:  category,
		Search:    nilIfEmpty(strings.ToLower(strings.TrimSpace(first(query, "q")))),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list document types: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]DocumentTypeView, 0, len(rows))
	for _, row := range rows {
		views = append(views, DocumentTypeView{
			PublicID:               publicID(row.PublicID),
			Code:                   row.Code,
			Name:                   row.Name,
			Category:               row.Category,
			Prefix:                 row.Prefix,
			NumberFormat:           row.NumberFormat,
			SequenceReset:          row.SequenceReset,
			RequiresApproval:       row.RequiresApproval,
			RequiresExpiry:         row.RequiresExpiry,
			ReminderDays:           reminderDaysOf(row.ReminderDays),
			DefaultConfidentiality: row.DefaultConfidentiality,
			IsSystem:               row.IsSystem,
			IsActive:               row.IsActive,
			SortOrder:              row.SortOrder,
			DocumentCount:          row.DocumentCount,
			CreatedAt:              timeRFC3339(row.CreatedAt),
			UpdatedAt:              timeRFC3339(row.UpdatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"document_types": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreateDocumentTypeRequest is a new custom type. The code and prefix are the two
// fields a company is most likely to type carelessly, so both are normalised
// before they are checked, and both have to be free inside this company.
type CreateDocumentTypeRequest struct {
	Code                   string `json:"code"`
	Name                   string `json:"name"`
	Category               string `json:"category"`
	Prefix                 string `json:"prefix"`
	NumberFormat           string `json:"number_format,omitempty"`
	SequenceReset          string `json:"sequence_reset,omitempty"`
	RequiresApproval       bool   `json:"requires_approval"`
	RequiresExpiry         bool   `json:"requires_expiry"`
	ReminderDays           []int  `json:"reminder_days,omitempty"`
	DefaultConfidentiality string `json:"default_confidentiality,omitempty"`
}

// CreateDocumentType POST /v1/document-types
func (h *DocumentTypesHandler) CreateDocumentType(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreateDocumentTypeRequest
	if !decodeBody(w, r, &req) {
		return
	}

	code := strings.ToUpper(strings.TrimSpace(req.Code))
	if !codePattern.MatchString(code) {
		httpx.WriteBadRequest(w, "code must be 2 to 40 characters of A-Z, 0-9 and underscore, starting with a letter")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 120 {
		httpx.WriteBadRequest(w, "name is required and must be 120 characters or fewer")
		return
	}

	if !documents.ValidCategory(req.Category) {
		httpx.WriteBadRequest(w, "category must be compliance, commercial, technical or admin")
		return
	}

	prefix := numbering.NormalisePrefix(req.Prefix)
	if err := numbering.ValidatePrefix(prefix); err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	format := strings.TrimSpace(req.NumberFormat)
	if format == "" {
		format = documents.DefaultNumberFormat
	}
	reset := strings.TrimSpace(req.SequenceReset)
	if reset == "" {
		reset = documents.DefaultSequenceReset
	}
	if err := numbering.ValidateFormat(format, reset); err != nil {
		writeDocumentError(w, err, "that number format cannot be used")
		return
	}

	confidentiality := strings.TrimSpace(req.DefaultConfidentiality)
	if confidentiality == "" {
		confidentiality = documents.ConfidentialityInternal
	}
	if !documents.ValidConfidentiality(confidentiality) {
		httpx.WriteBadRequest(w, "default_confidentiality must be internal or restricted")
		return
	}

	days, err := reminderPayload(req.RequiresExpiry, req.ReminderDays)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	taken, err := h.q.CountTypesWithCode(ctx, db.CountTypesWithCodeParams{
		CompanyID: scope.CompanyID,
		Code:      code,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create document type: code check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if taken > 0 {
		httpx.WriteError(w, http.StatusConflict, "a document type called "+code+" already exists")
		return
	}
	if clash, err := h.prefixIsTaken(ctx, scope.CompanyID, prefix, code); err != nil {
		slog.ErrorContext(ctx, "create document type: prefix check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	} else if clash {
		httpx.WriteError(w, http.StatusConflict,
			"another document type already uses the prefix "+prefix+"; numbers would collide")
		return
	}

	maxOrder, err := h.q.MaxDocumentTypeSortOrder(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "create document type: sort order failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	result, err := h.q.CreateDocumentType(ctx, db.CreateDocumentTypeParams{
		PublicID:               publicIDBytes,
		CompanyID:              scope.CompanyID,
		Code:                   code,
		Name:                   name,
		Category:               req.Category,
		Prefix:                 prefix,
		NumberFormat:           format,
		SequenceReset:          reset,
		RequiresApproval:       req.RequiresApproval,
		RequiresExpiry:         req.RequiresExpiry,
		ReminderDays:           days,
		DefaultConfidentiality: confidentiality,
		SortOrder:              int32(maxOrder) + 1,
	})
	if err != nil {
		slog.ErrorContext(ctx, "create document type: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	id, err := result.LastInsertId()
	if err != nil {
		slog.ErrorContext(ctx, "create document type: id unreadable", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDocumentTypeCreate, EntityDocumentType, publicID(publicIDBytes), map[string]interface{}{
		"code":   code,
		"name":   name,
		"prefix": prefix,
	})

	view, err := h.typeView(ctx, scope.CompanyID, uint64(id))
	if err != nil {
		slog.ErrorContext(ctx, "create document type: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// UpdateDocumentTypeRequest patches a type. The code is not one of the fields:
// it is the stable key the seeded catalogue and the backfill migration both
// identify a type by (doc 7), so it is permanent once issued.
type UpdateDocumentTypeRequest struct {
	Name                   *string `json:"name,omitempty"`
	Prefix                 *string `json:"prefix,omitempty"`
	NumberFormat           *string `json:"number_format,omitempty"`
	SequenceReset          *string `json:"sequence_reset,omitempty"`
	RequiresApproval       *bool   `json:"requires_approval,omitempty"`
	RequiresExpiry         *bool   `json:"requires_expiry,omitempty"`
	ReminderDays           *[]int  `json:"reminder_days,omitempty"`
	DefaultConfidentiality *string `json:"default_confidentiality,omitempty"`
	IsActive               *bool   `json:"is_active,omitempty"`
	SortOrder              *int32  `json:"sort_order,omitempty"`
}

// UpdateDocumentType PATCH /v1/document-types/{public_id}
//
// Changing a prefix or a format does not rewrite numbers already issued: a document
// that says CON-2026-0004 keeps that number forever, and only the next filing uses
// the new shape (doc 5.4). That is why this is allowed on a type that already has
// documents, and why a format that would repeat an issued number is refused later,
// at filing time, rather than guessed at here.
func (h *DocumentTypesHandler) UpdateDocumentType(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	typePublicID, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}

	kind, err := h.q.GetDocumentTypeByPublicID(ctx, db.GetDocumentTypeByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  typePublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "document type")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "update document type: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	var req UpdateDocumentTypeRequest
	if !decodeBody(w, r, &req) {
		return
	}

	params := db.UpdateDocumentTypeParams{CompanyID: scope.CompanyID, ID: kind.ID}

	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len(name) > 120 {
			httpx.WriteBadRequest(w, "name is required and must be 120 characters or fewer")
			return
		}
		params.Name = sql.NullString{String: name, Valid: true}
	}

	newPrefix := kind.Prefix
	if req.Prefix != nil {
		newPrefix = numbering.NormalisePrefix(*req.Prefix)
		if err := numbering.ValidatePrefix(newPrefix); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		params.Prefix = sql.NullString{String: newPrefix, Valid: true}
	}

	// The prefix query excludes a code rather than an id, because the row being
	// edited is the one that owns that code: an edit that keeps its own prefix is
	// not a clash.
	if newPrefix != kind.Prefix {
		clash, err := h.prefixIsTaken(ctx, scope.CompanyID, newPrefix, kind.Code)
		if err != nil {
			slog.ErrorContext(ctx, "update document type: prefix check failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if clash {
			httpx.WriteError(w, http.StatusConflict,
				"another document type already uses the prefix "+newPrefix+"; numbers would collide")
			return
		}
	}

	newFormat := kind.NumberFormat
	if req.NumberFormat != nil {
		newFormat = strings.TrimSpace(*req.NumberFormat)
		params.NumberFormat = sql.NullString{String: newFormat, Valid: true}
	}
	newReset := kind.SequenceReset
	if req.SequenceReset != nil {
		newReset = strings.TrimSpace(*req.SequenceReset)
		if !documents.ValidSequenceReset(newReset) {
			httpx.WriteBadRequest(w, "sequence_reset must be never, yearly or monthly")
			return
		}
		params.SequenceReset = sql.NullString{String: newReset, Valid: true}
	}
	if newFormat != kind.NumberFormat || newReset != kind.SequenceReset {
		if err := numbering.ValidateFormat(newFormat, newReset); err != nil {
			writeDocumentError(w, err, "that number format cannot be used")
			return
		}
	}

	requiresExpiry := kind.RequiresExpiry
	if req.RequiresExpiry != nil {
		requiresExpiry = *req.RequiresExpiry
		params.RequiresExpiry = sql.NullBool{Bool: requiresExpiry, Valid: true}
	}
	if req.RequiresApproval != nil {
		params.RequiresApproval = sql.NullBool{Bool: *req.RequiresApproval, Valid: true}
	}

	// A JSON column cannot be handed a nil value, and a COALESCE in the query
	// cannot tell "leave it alone" from an absent parameter because the driver
	// sends an empty string for one. So the value always goes: the new list when
	// the caller sent one, otherwise what the row already holds, with NULL
	// normalised to the empty array every reader already treats as "no reminders".
	switch {
	case req.ReminderDays != nil:
		days, err := reminderPayload(requiresExpiry, *req.ReminderDays)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		params.ReminderDays = days
	default:
		params.ReminderDays = reminderOrNil(kind.ReminderDays)
	}

	if req.DefaultConfidentiality != nil {
		value := strings.TrimSpace(*req.DefaultConfidentiality)
		if !documents.ValidConfidentiality(value) {
			httpx.WriteBadRequest(w, "default_confidentiality must be internal or restricted")
			return
		}
		params.DefaultConfidentiality = sql.NullString{String: value, Valid: true}
	}
	if req.IsActive != nil {
		params.IsActive = sql.NullBool{Bool: *req.IsActive, Valid: true}
	}
	if req.SortOrder != nil {
		params.SortOrder = sql.NullInt32{Int32: *req.SortOrder, Valid: true}
	}

	if err := h.q.UpdateDocumentType(ctx, params); err != nil {
		slog.ErrorContext(ctx, "update document type: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionDocumentTypeUpdate, EntityDocumentType, publicID(kind.PublicID), map[string]interface{}{
		"code":   kind.Code,
		"prefix": newPrefix,
		"format": newFormat,
		"reset":  newReset,
	})

	view, err := h.typeView(ctx, scope.CompanyID, kind.ID)
	if err != nil {
		slog.ErrorContext(ctx, "update document type: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// PreviewNumber shows the next number a type would issue, without consuming it.
// GET /v1/document-types/{public_id}/preview-number
//
// A settings screen that cannot show what a format will produce is a screen where
// people save changes they have not seen, so this is the one place a number is
// rendered outside a create. It reads the counter instead of moving it: a preview
// that burned a number would leave the gap the design refuses to have (doc 5.3).
func (h *DocumentTypesHandler) PreviewNumber(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	typePublicID, ok := pathPublicID(w, r, "public_id")
	if !ok {
		return
	}

	kind, err := h.q.GetDocumentTypeByPublicID(ctx, db.GetDocumentTypeByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  typePublicID,
	})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "document type")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "preview number: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	companyCode, fiscalStart := h.numberingContext(ctx, scope.CompanyID)
	at := tenantNow()
	period, err := numbering.PeriodKey(kind.SequenceReset, at)
	if err != nil {
		writeDocumentError(w, err, "")
		return
	}

	issued, err := h.q.PeekSequenceValue(ctx, db.PeekSequenceValueParams{
		CompanyID:      scope.CompanyID,
		DocumentTypeID: kind.ID,
		PeriodKey:      period,
	})
	if err != nil {
		slog.ErrorContext(ctx, "preview number: counter read failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// The preview is what the next filing would produce, so it renders the counter
	// plus one rather than the highest number already out.
	number, err := numbering.Render(kind.NumberFormat, numbering.Vars{
		Prefix:               kind.Prefix,
		CompanyCode:          companyCode,
		Time:                 at,
		Seq:                  uint64(issued + 1),
		FiscalYearStartMonth: fiscalStart,
	})
	if err != nil {
		writeDocumentError(w, err, "")
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"document_type_id": publicID(kind.PublicID),
		"preview":          number,
		"number_format":    kind.NumberFormat,
		"period_key":       period,
		"issued_in_period": issued,
	})
}

// prefixIsTaken reports whether another type in this company already holds the
// prefix. The named code is excluded, so a row can be saved without changing its
// own prefix.
func (h *DocumentTypesHandler) prefixIsTaken(ctx context.Context, companyID uint64, prefix, code string) (bool, error) {
	count, err := h.q.CountTypesWithPrefix(ctx, db.CountTypesWithPrefixParams{
		CompanyID: companyID,
		Prefix:    prefix,
		Code:      code,
	})
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// typeView reads a row back so a response always describes what is stored, and
// carries the document count the settings screen shows beside a type.
func (h *DocumentTypesHandler) typeView(ctx context.Context, companyID, typeID uint64) (DocumentTypeView, error) {
	kind, err := h.q.GetDocumentTypeByID(ctx, db.GetDocumentTypeByIDParams{CompanyID: companyID, ID: typeID})
	if err != nil {
		return DocumentTypeView{}, err
	}
	docCount, err := h.q.CountDocumentsOfType(ctx, db.CountDocumentsOfTypeParams{
		CompanyID: companyID,
		TypeID:    typeID,
	})
	if err != nil {
		return DocumentTypeView{}, err
	}
	return DocumentTypeView{
		PublicID:               publicID(kind.PublicID),
		Code:                   kind.Code,
		Name:                   kind.Name,
		Category:               kind.Category,
		Prefix:                 kind.Prefix,
		NumberFormat:           kind.NumberFormat,
		SequenceReset:          kind.SequenceReset,
		RequiresApproval:       kind.RequiresApproval,
		RequiresExpiry:         kind.RequiresExpiry,
		ReminderDays:           reminderDaysOf(kind.ReminderDays),
		DefaultConfidentiality: kind.DefaultConfidentiality,
		IsSystem:               kind.IsSystem,
		IsActive:               kind.IsActive,
		SortOrder:              kind.SortOrder,
		DocumentCount:          docCount,
		CreatedAt:              timeRFC3339(kind.CreatedAt),
		UpdatedAt:              timeRFC3339(kind.UpdatedAt),
	}, nil
}

// reminderDaysOf reads the thresholds back into the list the UI edits. A NULL and
// an empty array both mean "no reminders", and neither is worth distinguishing on
// screen.
func reminderDaysOf(raw json.RawMessage) []int {
	if len(raw) == 0 {
		return []int{}
	}
	var days []int
	if err := json.Unmarshal(raw, &days); err != nil {
		return []int{}
	}
	if days == nil {
		return []int{}
	}
	return days
}

// reminderPayload validates the thresholds and encodes them for the JSON column.
// A type that does not expire cannot have reminders, so the list is emptied rather
// than refused: the same screen turns expiry off and leaves nothing to clean up by
// hand.
func reminderPayload(requiresExpiry bool, days []int) (json.RawMessage, error) {
	if !requiresExpiry {
		return documents.EmptyReminderDays, nil
	}

	cleaned := make([]int, 0, len(days))
	seen := make(map[int]struct{}, len(days))
	for _, day := range days {
		if day < 0 || day > 3650 {
			return nil, errors.New("reminder days must be whole numbers between 0 and 3650")
		}
		if _, done := seen[day]; done {
			continue
		}
		seen[day] = struct{}{}
		cleaned = append(cleaned, day)
	}
	// Highest first, because that is the order the reminders fire in and the order
	// a person wants to read on the screen.
	sort.Sort(sort.Reverse(sort.IntSlice(cleaned)))

	return documents.ReminderDaysJSON(cleaned)
}

// reminderOrNil is reminderPayload for the "caller did not change the reminders"
// case, where what the row already holds is what has to go back.
func reminderOrNil(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return documents.EmptyReminderDays
	}
	return raw
}
