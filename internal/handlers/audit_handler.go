package handlers

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// AuditHandler serves the append-only audit log (doc 6, security tables).
type AuditHandler struct {
	store
}

// NewAuditHandler wires the audit handler to its dependencies.
func NewAuditHandler(s store) *AuditHandler {
	return &AuditHandler{store: s}
}

// AuditEntryView is one audit row. The actor is identified by public_id and
// name only; nothing numeric leaves the process.
type AuditEntryView struct {
	PublicID       string          `json:"public_id"`
	Action         string          `json:"action"`
	Module         string          `json:"module"`
	EntityType     string          `json:"entity_type"`
	EntityPublicID any             `json:"entity_public_id"`
	Actor          *ActorView      `json:"actor"`
	Metadata       json.RawMessage `json:"metadata"`
	IPAddress      any             `json:"ip_address"`
	UserAgent      any             `json:"user_agent"`
	CreatedAt      string          `json:"created_at"`
}

// ActorView is the person who performed the action.
type ActorView struct {
	PublicID string `json:"public_id"`
	Name     string `json:"name"`
	Email    any    `json:"email"`
}

// ListAuditLogs GET /v1/audit-logs
//
// Filters: action, module, entity_type, entity_public_id, from, to. Every
// filter is combined with the caller's company, which comes from the token and
// never from the query string (doc 9).
func (h *AuditHandler) ListAuditLogs(w http.ResponseWriter, r *http.Request) {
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
	from, err := parseFilterTime(query.Get("from"))
	if err != nil {
		httpx.WriteBadRequest(w, "from must be an RFC3339 timestamp")
		return
	}
	to, err := parseFilterTime(query.Get("to"))
	if err != nil {
		httpx.WriteBadRequest(w, "to must be an RFC3339 timestamp")
		return
	}

	filters := db.ListAuditLogsParams{
		CompanyID:      sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true},
		Action:         toNullString(strings.TrimSpace(query.Get("action"))),
		Module:         toNullString(strings.TrimSpace(query.Get("module"))),
		EntityType:     toNullString(strings.TrimSpace(query.Get("entity_type"))),
		EntityPublicID: toNullString(strings.TrimSpace(query.Get("entity_public_id"))),
		FromDate:       from,
		ToDate:         to,
		Limit:          int32(page.Limit),
		Offset:         int32(page.Offset),
	}

	rows, err := h.q.ListAuditLogs(ctx, filters)
	if err != nil {
		slog.ErrorContext(ctx, "list audit logs: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountAuditLogs(ctx, db.CountAuditLogsParams{
		CompanyID:      filters.CompanyID,
		Action:         filters.Action,
		Module:         filters.Module,
		EntityType:     filters.EntityType,
		EntityPublicID: filters.EntityPublicID,
		FromDate:       filters.FromDate,
		ToDate:         filters.ToDate,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list audit logs: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	entries := make([]AuditEntryView, 0, len(rows))
	for _, row := range rows {
		var actor *ActorView
		if row.ActorPublicID.Valid {
			// sqlc types a nullable BINARY(16) as a string, so the value is the raw
			// 16 bytes. It must be rendered as a UUID before it goes into JSON.
			actor = &ActorView{
				PublicID: publicID([]byte(row.ActorPublicID.String)),
				Name:     strings.TrimSpace(row.ActorName),
				Email:    nullStr(row.ActorEmail),
			}
		}

		entries = append(entries, AuditEntryView{
			PublicID:       publicID(row.PublicID),
			Action:         row.Action,
			Module:         moduleOfAction(row.Action),
			EntityType:     row.EntityType,
			EntityPublicID: nullStr(row.EntityPublicID),
			Actor:          actor,
			Metadata:       row.Metadata,
			IPAddress:      nullStr(row.IpAddress),
			UserAgent:      nullStr(row.UserAgent),
			CreatedAt:      timeRFC3339(row.CreatedAt),
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"audit_logs": entries},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// parseFilterTime accepts both a full timestamp and a plain date, because the
// desktop app filters by day far more often than by the second.
func parseFilterTime(value string) (sql.NullTime, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return sql.NullTime{}, nil
	}

	layouts := []string{time.RFC3339, "2006-01-02"}
	for _, layout := range layouts {
		if parsed, err := time.Parse(layout, value); err == nil {
			return sql.NullTime{Time: parsed.UTC(), Valid: true}, nil
		}
	}
	return sql.NullTime{}, sql.ErrNoRows
}

// moduleOfAction mirrors SUBSTRING_INDEX(action, '.', 1) so the response and the
// filter agree.
func moduleOfAction(action string) string {
	if idx := strings.IndexByte(action, '.'); idx > 0 {
		return action[:idx]
	}
	return action
}
