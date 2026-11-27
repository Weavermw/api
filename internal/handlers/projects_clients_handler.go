package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4A: clients (doc 5.1).
//
// A client code is issued from the CLI series inside the create transaction, so
// an abandoned create burns nothing. TPIN uniqueness is enforced in code rather
// than by a database constraint because a blank TPIN must stay blank for every
// client, and MySQL treats duplicate NULLs as distinct anyway.

var clientTypes = map[string]bool{
	"government": true, "ngo": true, "private": true, "individual": true, "other": true,
}

type clientView struct {
	PublicID           string `json:"public_id"`
	ClientCode         string `json:"client_code"`
	Name               string `json:"name"`
	ClientType         string `json:"client_type"`
	Tpin               any    `json:"tpin"`
	VatNumber          any    `json:"vat_number"`
	RegistrationNumber any    `json:"registration_number"`
	Email              any    `json:"email"`
	Phone              any    `json:"phone"`
	AddressLine        any    `json:"address_line"`
	City               any    `json:"city"`
	District           any    `json:"district"`
	PaymentTermsDays   int32  `json:"payment_terms_days"`
	Status             string `json:"status"`
	Notes              any    `json:"notes"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

func clientToView(c db.Client) clientView {
	return clientView{
		PublicID:           publicID(c.PublicID),
		ClientCode:         c.ClientCode,
		Name:               c.Name,
		ClientType:         c.ClientType,
		Tpin:               nullStr(c.Tpin),
		VatNumber:          nullStr(c.VatNumber),
		RegistrationNumber: nullStr(c.RegistrationNumber),
		Email:              nullStr(c.Email),
		Phone:              nullStr(c.Phone),
		AddressLine:        nullStr(c.AddressLine),
		City:               nullStr(c.City),
		District:           nullStr(c.District),
		PaymentTermsDays:   c.PaymentTermsDays,
		Status:             c.Status,
		Notes:              nullStr(c.Notes),
		CreatedAt:          timeRFC3339(c.CreatedAt),
		UpdatedAt:          timeRFC3339(c.UpdatedAt),
	}
}

type clientContactView struct {
	PublicID  string `json:"public_id"`
	Name      string `json:"name"`
	JobTitle  any    `json:"job_title"`
	Phone     any    `json:"phone"`
	Email     any    `json:"email"`
	IsPrimary bool   `json:"is_primary"`
}

func clientContactToView(c db.ClientContact) clientContactView {
	return clientContactView{
		PublicID:  publicID(c.PublicID),
		Name:      c.Name,
		JobTitle:  nullStr(c.JobTitle),
		Phone:     nullStr(c.Phone),
		Email:     nullStr(c.Email),
		IsPrimary: c.IsPrimary,
	}
}

// ListClients GET /v1/clients
func (h *ProjectsHandler) ListClients(w http.ResponseWriter, r *http.Request) {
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

	var status sql.NullString
	switch raw := first(r.URL.Query(), "status"); raw {
	case "", "all":
	case "active", "inactive":
		status = sql.NullString{String: raw, Valid: true}
	default:
		httpx.WriteBadRequest(w, "status must be active, inactive or all")
		return
	}

	var search any
	if term := strings.TrimSpace(first(r.URL.Query(), "search")); term != "" {
		search = term
	}

	listParams := db.ListClientsParams{
		CompanyID: scope.CompanyID,
		Status:    status,
		Search:    search,
		Limit:     int32(page.Limit),
		Offset:    int32(page.Offset),
	}
	rows, err := h.q.ListClients(ctx, listParams)
	if err != nil {
		slog.ErrorContext(ctx, "list clients: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountClients(ctx, db.CountClientsParams{CompanyID: scope.CompanyID, Status: status, Search: search})
	if err != nil {
		slog.ErrorContext(ctx, "list clients: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	views := make([]clientView, 0, len(rows))
	for _, row := range rows {
		views = append(views, clientToView(row))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"clients": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

type clientRequest struct {
	Name               string `json:"name"`
	ClientType         string `json:"client_type"`
	Tpin               string `json:"tpin"`
	VatNumber          string `json:"vat_number"`
	RegistrationNumber string `json:"registration_number"`
	Email              string `json:"email"`
	Phone              string `json:"phone"`
	AddressLine        string `json:"address_line"`
	City               string `json:"city"`
	District           string `json:"district"`
	PaymentTermsDays   *int32 `json:"payment_terms_days"`
	Notes              string `json:"notes"`
}

// validate fills the create params and reports the first problem in the body.
func (req *clientRequest) validate() (db.CreateClientParams, string) {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 200 {
		return db.CreateClientParams{}, "name is required, 200 characters at most"
	}
	ct := strings.TrimSpace(req.ClientType)
	if ct == "" {
		ct = "private"
	}
	if !clientTypes[ct] {
		return db.CreateClientParams{}, "client_type must be government, ngo, private, individual or other"
	}
	if len(strings.TrimSpace(req.Tpin)) > 30 {
		return db.CreateClientParams{}, "tpin must be 30 characters at most"
	}
	terms := int32(30)
	if req.PaymentTermsDays != nil {
		terms = *req.PaymentTermsDays
	}
	if terms < 0 || terms > 365 {
		return db.CreateClientParams{}, "payment_terms_days must be between 0 and 365"
	}

	return db.CreateClientParams{
		Name:               req.Name,
		ClientType:         ct,
		Tpin:               nullIfBlank(strings.ToUpper(strings.TrimSpace(req.Tpin))),
		VatNumber:          nullIfBlank(strings.TrimSpace(req.VatNumber)),
		RegistrationNumber: nullIfBlank(strings.TrimSpace(req.RegistrationNumber)),
		Email:              nullIfBlank(strings.ToLower(strings.TrimSpace(req.Email))),
		Phone:              nullIfBlank(strings.TrimSpace(req.Phone)),
		AddressLine:        nullIfBlank(strings.TrimSpace(req.AddressLine)),
		City:               nullIfBlank(strings.TrimSpace(req.City)),
		District:           nullIfBlank(strings.TrimSpace(req.District)),
		PaymentTermsDays:   terms,
		Status:             "active",
		Notes:              nullIfBlank(strings.TrimSpace(req.Notes)),
	}, ""
}

// CreateClient POST /v1/clients
func (h *ProjectsHandler) CreateClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ClientsManage) {
		httpx.WriteForbidden(w, rbac.ClientsManage)
		return
	}

	var req clientRequest
	if !decodeBody(w, r, &req) {
		return
	}
	params, problem := req.validate()
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	var created db.Client
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		code, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesClient, "")
		if err != nil {
			return err
		}

		buf, _ := db.NewPublicID()
		params.PublicID = buf
		params.CompanyID = scope.CompanyID
		params.ClientCode = code

		result, err := q.CreateClient(ctx, params)
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		created, err = q.GetClientByID(ctx, db.GetClientByIDParams{CompanyID: scope.CompanyID, ID: uint64(id)})
		return err
	})
	if err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a client with that TPIN already exists")
			return
		}
		h.writeSeriesOrDatabaseError(ctx, w, "create client", err)
		return
	}

	h.auditOf(r, scope, ActionClientCreate, EntityClient, publicID(created.PublicID),
		map[string]interface{}{"client_code": created.ClientCode, "name": created.Name})
	httpx.WriteSuccess(w, http.StatusCreated, clientToView(created))
}

// GetClient GET /v1/clients/{public_id}
func (h *ProjectsHandler) GetClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	client, ok := h.loadClient(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	contacts, err := h.q.ListClientContacts(ctx, db.ListClientContactsParams{
		CompanyID: scope.CompanyID,
		ClientID:  client.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "get client: contacts failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	contactViews := make([]clientContactView, 0, len(contacts))
	for _, c := range contacts {
		contactViews = append(contactViews, clientContactToView(c))
	}

	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"client":   clientToView(client),
		"contacts": contactViews,
	})
}

func (h *ProjectsHandler) loadClient(ctx context.Context, w http.ResponseWriter, companyID uint64, idBytes []byte) (db.Client, bool) {
	client, err := h.q.GetClientByPublicID(ctx, db.GetClientByPublicIDParams{CompanyID: companyID, PublicID: idBytes})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "client")
			return db.Client{}, false
		}
		slog.ErrorContext(ctx, "load client: query failed", "error", err)
		httpx.WriteInternalError(w)
		return db.Client{}, false
	}
	return client, true
}

type updateClientRequest struct {
	clientRequest
	Status *string `json:"status"`
}

// UpdateClient PATCH /v1/clients/{public_id}
func (h *ProjectsHandler) UpdateClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ClientsManage) {
		httpx.WriteForbidden(w, rbac.ClientsManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	client, ok := h.loadClient(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	var req updateClientRequest
	if !decodeBody(w, r, &req) {
		return
	}
	params, problem := req.validate()
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	status := client.Status
	if req.Status != nil {
		switch *req.Status {
		case "active", "inactive":
			status = *req.Status
		default:
			httpx.WriteBadRequest(w, "status must be active or inactive")
			return
		}
	}

	if err := h.q.UpdateClient(ctx, db.UpdateClientParams{
		Name:               params.Name,
		ClientType:         params.ClientType,
		Tpin:               params.Tpin,
		VatNumber:          params.VatNumber,
		RegistrationNumber: params.RegistrationNumber,
		Email:              params.Email,
		Phone:              params.Phone,
		AddressLine:        params.AddressLine,
		City:               params.City,
		District:           params.District,
		PaymentTermsDays:   params.PaymentTermsDays,
		Status:             status,
		Notes:              params.Notes,
		CompanyID:          scope.CompanyID,
		ID:                 client.ID,
	}); err != nil {
		if isDuplicateKey(err) {
			httpx.WriteError(w, http.StatusConflict, "a client with that TPIN already exists")
			return
		}
		slog.ErrorContext(ctx, "update client: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionClientUpdate, EntityClient, publicID(client.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteClient DELETE /v1/clients/{public_id}
//
// Soft only, and only while no project trades against the client: history is
// the reason the row exists, so removal is a signal, not an erase (doc 5.1).
func (h *ProjectsHandler) DeleteClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ClientsManage) {
		httpx.WriteForbidden(w, rbac.ClientsManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	client, ok := h.loadClient(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	inUse, err := h.q.CountProjectsForClient(ctx, db.CountProjectsForClientParams{
		CompanyID: scope.CompanyID,
		ClientID:  sql.NullInt64{Int64: int64(client.ID), Valid: true},
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete client: usage check failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if inUse > 0 {
		httpx.WriteError(w, http.StatusConflict, "this client has projects; set it inactive instead of deleting it")
		return
	}

	if err := h.q.SoftDeleteClient(ctx, db.SoftDeleteClientParams{CompanyID: scope.CompanyID, ID: client.ID}); err != nil {
		slog.ErrorContext(ctx, "delete client: soft delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionClientUpdate, EntityClient, publicID(client.PublicID),
		map[string]interface{}{"deleted": true})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Client contacts ---------------------------------------------------------

type clientContactRequest struct {
	Name      string `json:"name"`
	JobTitle  string `json:"job_title"`
	Phone     string `json:"phone"`
	Email     string `json:"email"`
	IsPrimary bool   `json:"is_primary"`
}

func (req *clientContactRequest) normalize() string {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 120 {
		return "name is required, 120 characters at most"
	}
	return ""
}

// updateClientContactRequest differs from create only in is_primary: absent
// means "leave this contact's primary flag alone", and a plain bool cannot tell
// absent from false.
type updateClientContactRequest struct {
	Name      string `json:"name"`
	JobTitle  string `json:"job_title"`
	Phone     string `json:"phone"`
	Email     string `json:"email"`
	IsPrimary *bool  `json:"is_primary"`
}

// AddClientContact POST /v1/clients/{public_id}/contacts
func (h *ProjectsHandler) AddClientContact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ClientsManage) {
		httpx.WriteForbidden(w, rbac.ClientsManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	client, ok := h.loadClient(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}

	var req clientContactRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if problem := req.normalize(); problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}

	buf, _ := db.NewPublicID()
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if req.IsPrimary {
			if err := q.ClearPrimaryClientContact(ctx, db.ClearPrimaryClientContactParams{
				CompanyID: scope.CompanyID,
				ClientID:  client.ID,
			}); err != nil {
				return err
			}
		}
		_, err := q.CreateClientContact(ctx, db.CreateClientContactParams{
			PublicID:  buf,
			CompanyID: scope.CompanyID,
			ClientID:  client.ID,
			Name:      req.Name,
			JobTitle:  nullIfBlank(strings.TrimSpace(req.JobTitle)),
			Phone:     nullIfBlank(strings.TrimSpace(req.Phone)),
			Email:     nullIfBlank(strings.ToLower(strings.TrimSpace(req.Email))),
			IsPrimary: req.IsPrimary,
		})
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "add client contact: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionClientUpdate, EntityClient, publicID(client.PublicID),
		map[string]interface{}{"contact_added": true})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"public_id": publicID(buf)})
}

// UpdateClientContact PATCH /v1/clients/{public_id}/contacts/{contact_public_id}
func (h *ProjectsHandler) UpdateClientContact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ClientsManage) {
		httpx.WriteForbidden(w, rbac.ClientsManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	client, ok := h.loadClient(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}
	contactBytes, ok := parsePublicID(w, r.PathValue("contact_public_id"))
	if !ok {
		return
	}

	contact, err := h.q.GetClientContactByPublicID(ctx, db.GetClientContactByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  contactBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "contact")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if contact.ClientID != client.ID {
		httpx.WriteNotFound(w, "contact")
		return
	}

	var req updateClientContactRequest
	if !decodeBody(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 120 {
		httpx.WriteBadRequest(w, "name is required, 120 characters at most")
		return
	}
	isPrimary := contact.IsPrimary
	if req.IsPrimary != nil {
		isPrimary = *req.IsPrimary
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		if isPrimary && !contact.IsPrimary {
			if err := q.ClearPrimaryClientContact(ctx, db.ClearPrimaryClientContactParams{
				CompanyID: scope.CompanyID,
				ClientID:  client.ID,
			}); err != nil {
				return err
			}
		}
		return q.UpdateClientContact(ctx, db.UpdateClientContactParams{
			Name:      req.Name,
			JobTitle:  nullIfBlank(strings.TrimSpace(req.JobTitle)),
			Phone:     nullIfBlank(strings.TrimSpace(req.Phone)),
			Email:     nullIfBlank(strings.ToLower(strings.TrimSpace(req.Email))),
			IsPrimary: isPrimary,
			CompanyID: scope.CompanyID,
			ID:        contact.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "update client contact: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "updated"})
}

// DeleteClientContact DELETE /v1/clients/{public_id}/contacts/{contact_public_id}
func (h *ProjectsHandler) DeleteClientContact(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	if !h.callerHas(ctx, rbac.ClientsManage) {
		httpx.WriteForbidden(w, rbac.ClientsManage)
		return
	}

	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	client, ok := h.loadClient(ctx, w, scope.CompanyID, idBytes)
	if !ok {
		return
	}
	contactBytes, ok := parsePublicID(w, r.PathValue("contact_public_id"))
	if !ok {
		return
	}

	contact, err := h.q.GetClientContactByPublicID(ctx, db.GetClientContactByPublicIDParams{
		CompanyID: scope.CompanyID,
		PublicID:  contactBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "contact")
			return
		}
		httpx.WriteInternalError(w)
		return
	}
	if contact.ClientID != client.ID {
		httpx.WriteNotFound(w, "contact")
		return
	}

	if err := h.q.DeleteClientContact(ctx, db.DeleteClientContactParams{
		CompanyID: scope.CompanyID,
		ID:        contact.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "delete client contact: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// writeSeriesOrDatabaseError answers a create transaction that failed: a
// duplicate business key is the caller's conflict, anything else is ours.
func (h *ProjectsHandler) writeSeriesOrDatabaseError(ctx context.Context, w http.ResponseWriter, what string, err error) {
	if isDuplicateKey(err) {
		httpx.WriteError(w, http.StatusConflict, "a client with that TPIN already exists")
		return
	}
	slog.ErrorContext(ctx, what+": transaction failed", "error", err)
	httpx.WriteInternalError(w)
}
