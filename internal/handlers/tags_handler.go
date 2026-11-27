package handlers

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/httpx"
)

// TagsHandler serves the tag vocabulary a company labels its documents with
// (doc 4.9, 11).
type TagsHandler struct {
	store
}

// NewTagsHandler wires the tag handler to its dependencies.
func NewTagsHandler(s store) *TagsHandler {
	return &TagsHandler{store: s}
}

// TagView is one tag. A tag that has never been used is still worth listing,
// because the vocabulary is the thing the screen is showing: the count only says
// how much of it has been picked up so far.
type TagView struct {
	PublicID      string `json:"public_id"`
	Name          string `json:"name"`
	DocumentCount int64  `json:"document_count"`
}

// ListTags GET /v1/tags?limit=&offset=
//
// Ordered by name, which is the order a person scanning a list of labels expects
// and the order the tag picker in the upload dialog wants.
func (h *TagsHandler) ListTags(w http.ResponseWriter, r *http.Request) {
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

	rows, err := h.q.ListCompanyTags(ctx, db.ListCompanyTagsParams{
		CompanyID: scope.CompanyID,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list tags: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountCompanyTags(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "list tags: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]TagView, 0, len(rows))
	for _, row := range rows {
		views = append(views, TagView{
			PublicID:      publicID(row.PublicID),
			Name:          row.Name,
			DocumentCount: row.DocumentCount,
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]any{"tags": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// CreateTagRequest is a new label.
type CreateTagRequest struct {
	Name string `json:"name"`
}

// CreateTag POST /v1/tags
//
// Filing a document also creates any tag it names, so this endpoint exists for the
// settings screen that shows the vocabulary on its own. It answers 409 rather than
// returning the existing tag, because a person typing a label here means to add one
// and silence about a name already taken would leave them looking for it.
func (h *TagsHandler) CreateTag(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req CreateTagRequest
	if !decodeBody(w, r, &req) {
		return
	}

	name, err := documents.ValidTagName(req.Name)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}

	_, err = h.q.GetTagByName(ctx, db.GetTagByNameParams{
		CompanyID: scope.CompanyID,
		Name:      name,
	})
	if err == nil {
		httpx.WriteError(w, http.StatusConflict, "this company already has a tag called "+name)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		slog.ErrorContext(ctx, "create tag: name check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	publicIDBytes, _ := db.NewPublicID()
	if _, err := h.q.CreateTag(ctx, db.CreateTagParams{
		PublicID:  publicIDBytes,
		CompanyID: scope.CompanyID,
		Name:      name,
	}); err != nil {
		slog.ErrorContext(ctx, "create tag: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionTagCreate, EntityTag, publicID(publicIDBytes), map[string]interface{}{
		"name": name,
	})

	httpx.WriteSuccess(w, http.StatusCreated, TagView{
		PublicID:      publicID(publicIDBytes),
		Name:          name,
		DocumentCount: 0,
	})
}
