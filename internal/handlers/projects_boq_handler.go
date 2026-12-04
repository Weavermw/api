package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
)

// Phase 4B: BOQs and the budget bridge (doc 6).
//
// A revision is a copy-on-write snapshot; nothing under an approved revision is
// ever updated in place, so comparing two revisions is a plain join on the
// stable item_key. Every amount that leaves or enters this handler is computed
// here with decimal and half-up rounding - the client's amounts are ignored and
// the CHECK on boq_items is the backstop (doc 22.2 and 22.16).
//
// Rate hiding (doc 6.3) is a property of the view, not of the query: a caller
// without boq.view_rates gets structure and quantities, and every money field
// marshals as null.

var boqTypes = map[string]bool{"tender": true, "contract": true, "budget": true}

var boqItemKinds = map[string]bool{
	"measured": true, "lump_sum": true, "provisional_sum": true, "prime_cost_sum": true,
	"daywork": true, "provisional_qty": true, "heading": true, "note": true,
}

var boqResourceTypes = map[string]bool{
	"material": true, "labour": true, "plant": true, "subcontract": true, "other": true,
}

// showBoqRates is the one gate every BOQ view passes through.
func (h *ProjectsHandler) showBoqRates(ctx context.Context) bool {
	return h.callerHas(ctx, rbac.BOQViewRates)
}

// --- decimal plumbing ----------------------------------------------------------

func decVal(s string) decimal.Decimal {
	d, err := decimal.NewFromString(strings.TrimSpace(s))
	if err != nil {
		return decimal.Zero
	}
	return d
}

func decNullVal(s sql.NullString) decimal.Decimal {
	if !s.Valid {
		return decimal.Zero
	}
	return decVal(s.String)
}

func boqRevisionCostImpact(revisedTotal, approvedTotal string) decimal.Decimal {
	return decVal(revisedTotal).Sub(decVal(approvedTotal))
}

func moneyStr(d decimal.Decimal) string { return d.Round(2).StringFixed(2) }

func qtyStr(d decimal.Decimal) string { return d.Round(3).StringFixed(3) }

func keyHex(b []byte) string { return publicID(b) }

func canonicalBoqKey(raw string) (string, bool) {
	key, err := db.UUIDBytes(strings.TrimSpace(raw))
	if err != nil {
		return "", false
	}
	return keyHex(key), true
}

// --- views ---------------------------------------------------------------------

type boqView struct {
	PublicID         string            `json:"public_id"`
	ProjectPublicID  any               `json:"project_public_id"`
	Name             string            `json:"name"`
	BoqType          string            `json:"boq_type"`
	IsTemplate       bool              `json:"is_template"`
	TemplateCategory any               `json:"template_category"`
	Currency         string            `json:"currency"`
	Status           string            `json:"status"`
	CurrentRevision  *boqRevisionView  `json:"current_revision"`
	Revisions        []boqRevisionView `json:"revisions,omitempty"`
	CreatedAt        string            `json:"created_at"`
	UpdatedAt        string            `json:"updated_at"`
}

type boqRevisionView struct {
	PublicID           string `json:"public_id"`
	RevisionNumber     int32  `json:"revision_number"`
	Status             string `json:"status"`
	Reason             any    `json:"reason"`
	RejectionComment   any    `json:"rejection_comment"`
	VariationReference any    `json:"variation_reference"`
	EffectiveDate      any    `json:"effective_date"`
	CostImpact         any    `json:"cost_impact"`
	ScheduleImpactDays int32  `json:"schedule_impact_days"`
	// Every field below is money: nil for callers without boq.view_rates.
	Subtotal           any    `json:"subtotal"`
	MarkupPercent      any    `json:"markup_percent"`
	MarkupAmount       any    `json:"markup_amount"`
	ContingencyPercent any    `json:"contingency_percent"`
	ContingencyAmount  any    `json:"contingency_amount"`
	TotalExclVat       any    `json:"total_excl_vat"`
	VatPercent         any    `json:"vat_percent"`
	VatAmount          any    `json:"vat_amount"`
	TotalInclVat       any    `json:"total_incl_vat"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

type boqSectionView struct {
	Key       string `json:"key"`
	ParentKey any    `json:"parent_key"`
	Code      any    `json:"code"`
	Title     string `json:"title"`
	SortOrder int32  `json:"sort_order"`
	Subtotal  any    `json:"subtotal"`
}

type boqResourceView struct {
	Key            string `json:"key"`
	ResourceType   string `json:"resource_type"`
	Description    string `json:"description"`
	UnitCode       any    `json:"unit_code"`
	Coefficient    any    `json:"coefficient"`
	WastagePercent any    `json:"wastage_percent"`
	UnitCost       any    `json:"unit_cost"`
	LineBudget     any    `json:"line_budget"`
	IsProcurable   bool   `json:"is_procurable"`
}

type boqItemView struct {
	Key             string            `json:"key"`
	SectionKey      any               `json:"section_key"`
	ItemNumber      string            `json:"item_number"`
	Description     string            `json:"description"`
	ItemKind        string            `json:"item_kind"`
	UnitCode        any               `json:"unit_code"`
	UnitName        any               `json:"unit_name"`
	Quantity        any               `json:"quantity"`
	Rate            any               `json:"rate"`
	Amount          any               `json:"amount"`
	CatalogItemCode any               `json:"catalog_item_code"`
	CatalogItemName any               `json:"catalog_item_name"`
	CostRate        any               `json:"cost_rate"`
	CostAmount      any               `json:"cost_amount"`
	SortOrder       int32             `json:"sort_order"`
	Remarks         any               `json:"remarks"`
	Resources       []boqResourceView `json:"resources,omitempty"`
}

func boqRevisionToView(rev db.BoqRevision, showRates bool) boqRevisionView {
	v := boqRevisionView{
		PublicID:           publicID(rev.PublicID),
		RevisionNumber:     rev.RevisionNumber,
		Status:             rev.Status,
		Reason:             nullStr(rev.Reason),
		VariationReference: nullStr(rev.VariationReference),
		EffectiveDate:      nullDate(rev.EffectiveDate),
		ScheduleImpactDays: rev.ScheduleImpactDays,
		CreatedAt:          timeRFC3339(rev.CreatedAt),
		UpdatedAt:          timeRFC3339(rev.UpdatedAt),
	}
	if showRates {
		if rev.CostImpact.Valid {
			v.CostImpact = decNullVal(rev.CostImpact).StringFixed(2)
		}
		v.Subtotal = decVal(rev.Subtotal).StringFixed(2)
		v.MarkupPercent = decVal(rev.MarkupPercent).String()
		v.MarkupAmount = decVal(rev.MarkupAmount).StringFixed(2)
		v.ContingencyPercent = decVal(rev.ContingencyPercent).String()
		v.ContingencyAmount = decVal(rev.ContingencyAmount).StringFixed(2)
		v.TotalExclVat = decVal(rev.TotalExclVat).StringFixed(2)
		v.VatPercent = decVal(rev.VatPercent).String()
		v.VatAmount = decVal(rev.VatAmount).StringFixed(2)
		v.TotalInclVat = decVal(rev.TotalInclVat).StringFixed(2)
	}
	return v
}

func boqItemRowToView(it db.ListBoqItemsRow, showRates bool) boqItemView {
	v := boqItemView{
		Key:             keyHex(it.ItemKey),
		ItemNumber:      it.ItemNumber,
		Description:     it.Description,
		ItemKind:        it.ItemKind,
		UnitCode:        nullStr(it.UnitCode),
		UnitName:        nullStr(it.UnitName),
		CatalogItemCode: nullStr(it.CatalogItemCode),
		CatalogItemName: nullStr(it.CatalogItemName),
		SortOrder:       it.SortOrder,
		Remarks:         nullStr(it.Remarks),
	}
	if it.Quantity.Valid {
		v.Quantity = decNullVal(it.Quantity).String()
	}
	if showRates {
		if it.Rate.Valid {
			v.Rate = decNullVal(it.Rate).String()
		}
		v.Amount = decVal(it.Amount).StringFixed(2)
		if it.CostRate.Valid {
			v.CostRate = decNullVal(it.CostRate).String()
		}
		if it.CostAmount.Valid {
			v.CostAmount = decNullVal(it.CostAmount).StringFixed(2)
		}
	}
	return v
}

func (h *ProjectsHandler) boqTreeView(ctx context.Context, w http.ResponseWriter, scope Scope,
	boq db.Boq, rev db.BoqRevision, showRates bool) (map[string]any, bool) {

	sections, err := h.q.ListBoqSections(ctx, db.ListBoqSectionsParams{
		CompanyID: scope.CompanyID, RevisionID: rev.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "boq tree: sections failed", "error", err)
		httpx.WriteInternalError(w)
		return nil, false
	}
	items, err := h.q.ListBoqItems(ctx, db.ListBoqItemsParams{
		CompanyID: scope.CompanyID, RevisionID: rev.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "boq tree: items failed", "error", err)
		httpx.WriteInternalError(w)
		return nil, false
	}

	sectionKeyByID := make(map[uint64]string, len(sections))
	sectionViews := make([]boqSectionView, 0, len(sections))
	for _, s := range sections {
		sectionKeyByID[s.ID] = keyHex(s.SectionKey)
		sv := boqSectionView{
			Key: keyHex(s.SectionKey), Code: nullStr(s.Code), Title: s.Title, SortOrder: s.SortOrder,
		}
		if s.ParentSectionID.Valid {
			sv.ParentKey = sectionKeyByID[uint64(s.ParentSectionID.Int64)]
		}
		if showRates {
			sv.Subtotal = decVal(s.Subtotal).StringFixed(2)
		}
		sectionViews = append(sectionViews, sv)
	}

	var resourcesByItem map[uint64][]boqResourceView
	var unitCodes map[uint64]string
	if showRates {
		resources, err := h.q.ListBoqResourcesForRevision(ctx, db.ListBoqResourcesForRevisionParams{
			CompanyID: scope.CompanyID, RevisionID: rev.ID,
		})
		if err != nil {
			slog.ErrorContext(ctx, "boq tree: resources failed", "error", err)
			httpx.WriteInternalError(w)
			return nil, false
		}
		unitRows, err := h.q.ListUnits(ctx, db.ListUnitsParams{
			CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true}, ActiveOnly: 0,
		})
		if err != nil {
			slog.ErrorContext(ctx, "boq tree: units failed", "error", err)
			httpx.WriteInternalError(w)
			return nil, false
		}
		unitCodes = make(map[uint64]string, len(unitRows))
		for _, u := range unitRows {
			unitCodes[u.ID] = u.Code
		}
		resourcesByItem = make(map[uint64][]boqResourceView)
		for _, res := range resources {
			rv := boqResourceView{
				Key: keyHex(res.ResourceKey), ResourceType: res.ResourceType,
				Description:    res.Description,
				Coefficient:    decVal(res.Coefficient).String(),
				WastagePercent: decVal(res.WastagePercent).String(),
				UnitCost:       decVal(res.UnitCost).StringFixed(4),
				IsProcurable:   res.IsProcurable,
			}
			if res.UnitID.Valid {
				rv.UnitCode = unitCodes[uint64(res.UnitID.Int64)]
			}
			resourcesByItem[res.ItemID] = append(resourcesByItem[res.ItemID], rv)
		}
	}

	itemViews := make([]boqItemView, 0, len(items))
	for _, it := range items {
		iv := boqItemRowToView(it, showRates)
		if it.SectionID.Valid {
			iv.SectionKey = sectionKeyByID[uint64(it.SectionID.Int64)]
		}
		if showRates {
			iv.Resources = resourcesByItem[it.ID]
		}
		itemViews = append(itemViews, iv)
	}

	return map[string]any{
		"boq_id":     publicID(boq.PublicID),
		"revision":   boqRevisionToView(rev, showRates),
		"sections":   sectionViews,
		"items":      itemViews,
		"show_rates": showRates,
	}, true
}

// --- loading helpers -------------------------------------------------------------

// resolveBoq loads a BOQ by public id and applies the project data scope.
func (h *ProjectsHandler) resolveBoq(ctx context.Context, w http.ResponseWriter, scope Scope, raw string) (db.Boq, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.Boq{}, false
	}
	boq, err := h.q.GetBoqByPublicID(ctx, db.GetBoqByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "boq")
			return db.Boq{}, false
		}
		httpx.WriteInternalError(w)
		return db.Boq{}, false
	}
	if boq.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(boq.ProjectID.Int64)) {
		return db.Boq{}, false
	}
	return boq, true
}

func (h *ProjectsHandler) resolveBoqRevision(ctx context.Context, w http.ResponseWriter,
	scope Scope, raw string) (db.Boq, db.BoqRevision, bool) {
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.Boq{}, db.BoqRevision{}, false
	}
	rev, err := h.q.GetBoqRevisionByPublicID(ctx, db.GetBoqRevisionByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "boq revision")
			return db.Boq{}, db.BoqRevision{}, false
		}
		httpx.WriteInternalError(w)
		return db.Boq{}, db.BoqRevision{}, false
	}
	boq, err := h.q.GetBoq(ctx, db.GetBoqParams{CompanyID: scope.CompanyID, ID: rev.BoqID})
	if err != nil {
		httpx.WriteInternalError(w)
		return db.Boq{}, db.BoqRevision{}, false
	}
	if boq.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(boq.ProjectID.Int64)) {
		return db.Boq{}, db.BoqRevision{}, false
	}
	return boq, rev, true
}

func revisionIsEditable(rev db.BoqRevision) bool {
	return rev.Status == "draft" || rev.Status == "rejected"
}

// --- endpoints ---------------------------------------------------------------------

// CreateBoq POST /v1/projects/{id}/boqs
func (h *ProjectsHandler) CreateBoq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	projectIDBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, projectIDBytes)
	if !ok {
		return
	}

	var req struct {
		Name              string  `json:"name"`
		BoqType           *string `json:"boq_type"`
		Currency          *string `json:"currency"`
		TemplatePublicID  *string `json:"template_public_id"`
		SourceBoqPublicID *string `json:"source_boq_public_id"`
	}
	if r.ContentLength > 0 && !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		httpx.WriteBadRequest(w, "name is required")
		return
	}
	boqType := "contract"
	if req.BoqType != nil {
		boqType = strings.TrimSpace(*req.BoqType)
		if !boqTypes[boqType] {
			httpx.WriteBadRequest(w, "boq_type must be tender, contract or budget")
			return
		}
	}
	currency := "MWK"
	if req.Currency != nil && strings.TrimSpace(*req.Currency) != "" {
		currency = strings.ToUpper(strings.TrimSpace(*req.Currency))
	}

	// The clone source resolves before the transaction: a template must be a
	// template, and another project's BOQ must be visible to this caller.
	var source *db.Boq
	if raw := firstString(req.TemplatePublicID, req.SourceBoqPublicID); raw != "" {
		idBytes, ok := parsePublicIDValue(raw)
		if !ok {
			httpx.WriteBadRequest(w, "invalid source boq id")
			return
		}
		found, err := h.q.GetBoqByPublicID(ctx, db.GetBoqByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				httpx.WriteNotFound(w, "source boq")
				return
			}
			httpx.WriteInternalError(w)
			return
		}
		if req.TemplatePublicID != nil && !found.IsTemplate {
			httpx.WriteBadRequest(w, "template_public_id must name a template")
			return
		}
		if found.ProjectID.Valid && !h.canSeeProject(ctx, w, scope, uint64(found.ProjectID.Int64)) {
			return
		}
		source = &found
	}

	var created db.Boq
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		publicIDBytes, _ := db.NewPublicID()
		res, err := q.CreateBoq(ctx, db.CreateBoqParams{
			PublicID: publicIDBytes, CompanyID: scope.CompanyID,
			ProjectID: sql.NullInt64{Int64: int64(project.ID), Valid: true},
			Name:      name, BoqType: boqType, IsTemplate: false,
			TemplateCategory: sql.NullString{}, Currency: currency,
			Status: "draft", CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		created = db.Boq{
			ID: uint64(id), PublicID: publicIDBytes, CompanyID: scope.CompanyID,
			ProjectID: sql.NullInt64{Int64: int64(project.ID), Valid: true},
			Name:      name, BoqType: boqType, Currency: currency, Status: "draft",
			CreatedByUserID: scope.UserID, CreatedAt: tenantNow(), UpdatedAt: tenantNow(),
		}

		if err := h.openInitialRevision(ctx, q, scope.CompanyID, created, source); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "create boq: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionBoqCreate, EntityBoq, publicID(created.PublicID), map[string]interface{}{
		"project": publicID(project.PublicID), "boq_type": boqType,
	})
	view := h.boqFullView(ctx, w, scope, created, false)
	if view == nil {
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, view)
}

// DeleteBoq DELETE /v1/boqs/{id}
func (h *ProjectsHandler) DeleteBoq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	idBytes, ok := parsePublicIDValue(r.PathValue("public_id"))
	if !ok {
		httpx.WriteBadRequest(w, "invalid boq id")
		return
	}

	boq, err := h.q.GetBoqByPublicID(ctx, db.GetBoqByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "boq")
			return
		}
		httpx.WriteInternalError(w)
		return
	}

	// Check if the BOQ has any approved revisions - don't allow deletion if it does
	revs, err := h.q.ListBoqRevisions(ctx, db.ListBoqRevisionsParams{
		CompanyID: scope.CompanyID, BoqID: boq.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	hasApproved := false
	for _, rev := range revs {
		if rev.Status == "approved" {
			hasApproved = true
			break
		}
	}
	if hasApproved {
		httpx.WriteBadRequest(w, "cannot delete BOQ with approved revisions")
		return
	}

	err = h.q.DeleteBoq(ctx, db.DeleteBoqParams{
		CompanyID: scope.CompanyID, ID: boq.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "delete boq: failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionBoqDelete, EntityBoq, publicID(boq.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusNoContent, nil)
}

// openInitialRevision creates revision 0 (draft) and clones the source tree.
func (h *ProjectsHandler) openInitialRevision(ctx context.Context, q *db.Queries, companyID uint64,
	boq db.Boq, source *db.Boq) error {

	revRes, err := q.CreateBoqRevision(ctx, db.CreateBoqRevisionParams{
		PublicID: newKeyBytes(), CompanyID: companyID, BoqID: boq.ID, RevisionNumber: 0,
		Status: "draft", Reason: sql.NullString{}, VariationReference: sql.NullString{},
		EffectiveDate: sql.NullTime{}, MarkupPercent: "0", ContingencyPercent: "0",
		VatPercent: "0", CreatedByUserID: boq.CreatedByUserID,
	})
	if err != nil {
		return err
	}
	revID, err := insertID(revRes)
	if err != nil {
		return err
	}
	if source == nil {
		// Set the new revision as the current revision
		err = q.SetBoqCurrentRevision(ctx, db.SetBoqCurrentRevisionParams{
			CompanyID: companyID, ID: boq.ID, CurrentRevisionID: sql.NullInt64{Int64: int64(revID), Valid: true},
		})
		if err != nil {
			return err
		}
		return nil
	}
	srcRev, err := h.latestUsableRevision(ctx, q, companyID, *source)
	if err != nil {
		return err
	}
	if srcRev.ID == 0 {
		// Set the new revision as the current revision
		err = q.SetBoqCurrentRevision(ctx, db.SetBoqCurrentRevisionParams{
			CompanyID: companyID, ID: boq.ID, CurrentRevisionID: sql.NullInt64{Int64: int64(revID), Valid: true},
		})
		if err != nil {
			return err
		}
		return nil
	}
	if err := cloneRevisionTree(ctx, q, companyID, srcRev.ID, revID); err != nil {
		return err
	}
	rev, err := q.GetBoqRevision(ctx, db.GetBoqRevisionParams{CompanyID: companyID, ID: revID})
	if err != nil {
		return err
	}
	if err := h.finaliseRevisionTotals(ctx, q, companyID, rev, &boqTreeRequest{}); err != nil {
		return err
	}
	// Set the new revision as the current revision
	return q.SetBoqCurrentRevision(ctx, db.SetBoqCurrentRevisionParams{
		CompanyID: companyID, ID: boq.ID, CurrentRevisionID: sql.NullInt64{Int64: int64(revID), Valid: true},
	})
}

// latestUsableRevision is the clone donor: the current revision if there is
// one, otherwise the highest-numbered approved row, otherwise nothing.
func (h *ProjectsHandler) latestUsableRevision(ctx context.Context, q *db.Queries, companyID uint64,
	boq db.Boq) (db.BoqRevision, error) {
	if boq.CurrentRevisionID.Valid {
		return q.GetBoqRevision(ctx, db.GetBoqRevisionParams{CompanyID: companyID, ID: uint64(boq.CurrentRevisionID.Int64)})
	}
	revs, err := q.ListBoqRevisions(ctx, db.ListBoqRevisionsParams{CompanyID: companyID, BoqID: boq.ID})
	if err != nil {
		return db.BoqRevision{}, err
	}
	for _, rev := range revs { // ordered by revision_number DESC
		if rev.Status == "approved" {
			return rev, nil
		}
	}
	return db.BoqRevision{}, nil
}

// cloneRevisionTree copies sections, items and resources between revisions of
// the same company. The keys travel with the rows, which is what lets the
// comparison see a copied item as the same item.
func cloneRevisionTree(ctx context.Context, q *db.Queries, companyID, srcRevID, dstRevID uint64) error {
	sections, err := q.ListBoqSections(ctx, db.ListBoqSectionsParams{CompanyID: companyID, RevisionID: srcRevID})
	if err != nil {
		return err
	}
	sectionIDs := make(map[uint64]uint64, len(sections))
	for _, s := range sections {
		var parent sql.NullInt64
		if s.ParentSectionID.Valid {
			if id, ok := sectionIDs[uint64(s.ParentSectionID.Int64)]; ok {
				parent = sql.NullInt64{Int64: int64(id), Valid: true}
			}
		}
		res, err := q.CreateBoqSection(ctx, db.CreateBoqSectionParams{
			CompanyID: companyID, RevisionID: dstRevID, SectionKey: s.SectionKey,
			ParentSectionID: parent, Path: "/", Code: s.Code, Title: s.Title, SortOrder: s.SortOrder,
		})
		if err != nil {
			return err
		}
		id, err := insertID(res)
		if err != nil {
			return err
		}
		sectionIDs[s.ID] = id
		if err := q.SetBoqSectionPath(ctx, db.SetBoqSectionPathParams{
			Path: s.Path, CompanyID: companyID, ID: id,
		}); err != nil {
			return err
		}
	}

	items, err := q.ListBoqItems(ctx, db.ListBoqItemsParams{CompanyID: companyID, RevisionID: srcRevID})
	if err != nil {
		return err
	}
	itemIDs := make(map[uint64]uint64, len(items))
	for _, it := range items {
		var section sql.NullInt64
		if it.SectionID.Valid {
			if id, ok := sectionIDs[uint64(it.SectionID.Int64)]; ok {
				section = sql.NullInt64{Int64: int64(id), Valid: true}
			}
		}
		res, err := q.CreateBoqItem(ctx, db.CreateBoqItemParams{
			PublicID: it.PublicID, CompanyID: companyID, RevisionID: dstRevID, SectionID: section,
			ItemKey: it.ItemKey, ItemNumber: it.ItemNumber, Description: it.Description,
			ItemKind: it.ItemKind, UnitID: it.UnitID, Quantity: it.Quantity, Rate: it.Rate,
			Amount: it.Amount, CatalogItemID: it.CatalogItemID, CostRate: it.CostRate,
			CostAmount: it.CostAmount, SortOrder: it.SortOrder, Remarks: it.Remarks,
		})
		if err != nil {
			return err
		}
		id, err := insertID(res)
		if err != nil {
			return err
		}
		itemIDs[it.ID] = id
	}

	for _, it := range items {
		resources, err := q.ListBoqItemResources(ctx, db.ListBoqItemResourcesParams{
			CompanyID: companyID, ItemID: it.ID,
		})
		if err != nil {
			return err
		}
		for _, res := range resources {
			if _, err := q.CreateBoqItemResource(ctx, db.CreateBoqItemResourceParams{
				CompanyID: companyID, ItemID: itemIDs[it.ID], ResourceKey: res.ResourceKey,
				ResourceType: res.ResourceType, CatalogItemID: res.CatalogItemID,
				Description: res.Description, UnitID: res.UnitID, Coefficient: res.Coefficient,
				WastagePercent: res.WastagePercent, UnitCost: res.UnitCost, IsProcurable: res.IsProcurable,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// ListBoqsForProject GET /v1/projects/{id}/boqs
func (h *ProjectsHandler) ListBoqsForProject(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	projectIDBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, projectIDBytes)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	// The path project is the filter; the public id travels back in each view.
	projectPublicID := publicID(project.PublicID)
	rows, err := h.q.ListBoqsForProject(ctx, db.ListBoqsForProjectParams{
		CompanyID:     scope.CompanyID,
		ProjectID:     sql.NullInt64{Int64: int64(project.ID), Valid: true},
		TemplatesOnly: 0, Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list boqs: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountBoqsForProject(ctx, db.CountBoqsForProjectParams{
		CompanyID:     scope.CompanyID,
		ProjectID:     sql.NullInt64{Int64: int64(project.ID), Valid: true},
		TemplatesOnly: 0,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list boqs: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	showRates := h.showBoqRates(ctx)

	views := make([]boqView, 0, len(rows))
	for _, b := range rows {
		v := boqToView(b, projectPublicID)
		if b.CurrentRevisionID.Valid {
			if rev, err := h.q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
				CompanyID: scope.CompanyID, ID: uint64(b.CurrentRevisionID.Int64),
			}); err == nil {
				rv := boqRevisionToView(rev, showRates)
				v.CurrentRevision = &rv
			}
		}
		views = append(views, v)
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"boqs": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// ListBoqTemplates GET /v1/boq-templates
func (h *ProjectsHandler) ListBoqTemplates(w http.ResponseWriter, r *http.Request) {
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
	rows, err := h.q.ListBoqsForProject(ctx, db.ListBoqsForProjectParams{
		CompanyID: scope.CompanyID, ProjectID: sql.NullInt64{},
		TemplatesOnly: 1, Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list boq templates: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountBoqsForProject(ctx, db.CountBoqsForProjectParams{
		CompanyID: scope.CompanyID, ProjectID: sql.NullInt64{}, TemplatesOnly: 1,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	views := make([]boqView, 0, len(rows))
	for _, b := range rows {
		views = append(views, boqToView(b, nil))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"boqs": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

func boqToView(b db.Boq, projectPublic any) boqView {
	return boqView{
		PublicID: publicID(b.PublicID), ProjectPublicID: projectPublic, Name: b.Name,
		BoqType: b.BoqType, IsTemplate: b.IsTemplate, TemplateCategory: nullStr(b.TemplateCategory),
		Currency: b.Currency, Status: b.Status,
		CreatedAt: timeRFC3339(b.CreatedAt), UpdatedAt: timeRFC3339(b.UpdatedAt),
	}
}

// GetBoq GET /v1/boqs/{id}
func (h *ProjectsHandler) GetBoq(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, ok := h.resolveBoq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, h.boqFullView(ctx, w, scope, boq, true))
}

// boqFullView assembles a BOQ with its revision history (and, with wantTree,
// the current revision contents). Internal helper; returns nil on failure
// after having written the error response.
func (h *ProjectsHandler) boqFullView(ctx context.Context, w http.ResponseWriter, scope Scope,
	boq db.Boq, wantHistory bool) map[string]any {
	var projectPublic any
	if boq.ProjectID.Valid {
		p, err := h.q.GetProjectByID(ctx, db.GetProjectByIDParams{CompanyID: scope.CompanyID, ID: uint64(boq.ProjectID.Int64)})
		if err == nil {
			projectPublic = publicID(p.PublicID)
		}
	}
	showRates := h.showBoqRates(ctx)
	v := boqToView(boq, projectPublic)
	revs, err := h.q.ListBoqRevisions(ctx, db.ListBoqRevisionsParams{CompanyID: scope.CompanyID, BoqID: boq.ID})
	if err != nil {
		slog.ErrorContext(ctx, "boq view: revisions failed", "error", err)
		httpx.WriteInternalError(w)
		return nil
	}
	history := make([]boqRevisionView, 0, len(revs))
	for _, rev := range revs {
		rv := boqRevisionToView(rev, showRates)
		if rev.Status == "rejected" && rev.ApprovalRequestID.Valid {
			steps, err := h.q.ListApprovalSteps(ctx, db.ListApprovalStepsParams{
				CompanyID: scope.CompanyID,
				RequestID: uint64(rev.ApprovalRequestID.Int64),
			})
			if err != nil {
				slog.ErrorContext(ctx, "boq view: rejection comment read failed", "revision_id", rev.ID, "error", err)
				httpx.WriteInternalError(w)
				return nil
			}
			for _, step := range steps {
				if step.Status == "rejected" && step.Comment.Valid {
					rv.RejectionComment = step.Comment.String
					break
				}
			}
		}
		if wantHistory {
			history = append(history, rv)
		}
		if boq.CurrentRevisionID.Valid && rev.ID == uint64(boq.CurrentRevisionID.Int64) {
			copied := rv
			v.CurrentRevision = &copied
		}
	}
	if wantHistory {
		v.Revisions = history
	}
	out := map[string]any{"boq": v}
	return out
}

// GetBoqRevision GET /v1/boq-revisions/{id}
func (h *ProjectsHandler) GetBoqRevision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, rev, ok := h.resolveBoqRevision(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	view, ok := h.boqTreeView(ctx, w, scope, boq, rev, h.showBoqRates(ctx))
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

// NewBoqRevision POST /v1/boqs/{id}/revisions
func (h *ProjectsHandler) NewBoqRevision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, ok := h.resolveBoq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}

	var req struct {
		Reason             string  `json:"reason"`
		VariationReference *string `json:"variation_reference"`
		EffectiveDate      *string `json:"effective_date"`
		ScheduleImpactDays int32   `json:"schedule_impact_days"`
	}
	if r.ContentLength > 0 && !decodeBody(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Reason) == "" {
		httpx.WriteBadRequest(w, "reason is required - a revision without a reason is an audit question waiting to happen")
		return
	}
	if req.ScheduleImpactDays < -3650 || req.ScheduleImpactDays > 3650 {
		httpx.WriteBadRequest(w, "schedule_impact_days must be between -3650 and 3650")
		return
	}
	if req.ScheduleImpactDays != 0 {
		if boq.BoqType != "contract" || !boq.ProjectID.Valid {
			httpx.WriteBadRequest(w, "schedule impact is only supported for contract BOQs linked to a project")
			return
		}
		project, err := h.q.GetProjectByID(ctx, db.GetProjectByIDParams{
			CompanyID: scope.CompanyID, ID: uint64(boq.ProjectID.Int64),
		})
		if err != nil {
			slog.ErrorContext(ctx, "new boq revision: project schedule lookup failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		if !project.PlannedEndDate.Valid {
			httpx.WriteError(w, http.StatusConflict, "set a planned project completion date before adding schedule impact")
			return
		}
		revisedEnd := project.PlannedEndDate.Time.AddDate(0, 0, int(req.ScheduleImpactDays))
		if project.StartDate.Valid && revisedEnd.Before(project.StartDate.Time) {
			httpx.WriteBadRequest(w, "schedule impact cannot move the planned completion date before the project start date")
			return
		}
	}

	drafts, err := h.q.CountDraftRevisionsForBoq(ctx, db.CountDraftRevisionsForBoqParams{
		CompanyID: scope.CompanyID, BoqID: boq.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if drafts > 0 {
		httpx.WriteError(w, http.StatusConflict, "this boq already has an open revision or pending approval")
		return
	}
	if !boq.CurrentRevisionID.Valid {
		httpx.WriteError(w, http.StatusConflict, "there is no approved revision to revise; keep editing the current draft instead")
		return
	}
	source, err := h.q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
		CompanyID: scope.CompanyID, ID: uint64(boq.CurrentRevisionID.Int64),
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	maxNum, err := h.q.MaxBoqRevisionNumber(ctx, db.MaxBoqRevisionNumberParams{
		CompanyID: scope.CompanyID, BoqID: boq.ID,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	effective, err := parseDateField("effective_date", stringValue(req.EffectiveDate))
	if err != nil {
		httpx.WriteBadRequest(w, "effective_date must be a date in YYYY-MM-DD form")
		return
	}

	var created db.BoqRevision
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		res, err := q.CreateBoqRevision(ctx, db.CreateBoqRevisionParams{
			PublicID: newKeyBytes(), CompanyID: scope.CompanyID, BoqID: boq.ID,
			RevisionNumber: int32(toInt64(maxNum)) + 1, Status: "draft",
			Reason:             sql.NullString{String: strings.TrimSpace(req.Reason), Valid: true},
			VariationReference: nullIfBlank(stringValue(req.VariationReference)),
			EffectiveDate:      effective,
			ScheduleImpactDays: req.ScheduleImpactDays,
			MarkupPercent:      decVal(source.MarkupPercent).String(),
			ContingencyPercent: decVal(source.ContingencyPercent).String(),
			VatPercent:         decVal(source.VatPercent).String(),
			CreatedByUserID:    scope.UserID,
		})
		if err != nil {
			return err
		}
		revID, err := insertID(res)
		if err != nil {
			return err
		}
		if err := cloneRevisionTree(ctx, q, scope.CompanyID, source.ID, revID); err != nil {
			return err
		}
		rev, err := q.GetBoqRevision(ctx, db.GetBoqRevisionParams{CompanyID: scope.CompanyID, ID: revID})
		if err == nil {
			created = rev
		}
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "new boq revision: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionBoqRevisionCreate, EntityBoqRevision, publicID(created.PublicID),
		map[string]interface{}{"boq": publicID(boq.PublicID), "revision_number": created.RevisionNumber})
	httpx.WriteSuccess(w, http.StatusCreated, boqRevisionToView(created, h.showBoqRates(ctx)))
}

// SubmitBoqRevision POST /v1/boq-revisions/{id}/submit
func (h *ProjectsHandler) SubmitBoqRevision(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, rev, ok := h.resolveBoqRevision(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if rev.Status == "pending_approval" {
		httpx.WriteError(w, http.StatusConflict, "this revision is already awaiting approval")
		return
	}
	if !revisionIsEditable(rev) {
		httpx.WriteError(w, http.StatusConflict, "only a draft or rejected revision can be submitted")
		return
	}
	items, err := h.q.ListBoqItems(ctx, db.ListBoqItemsParams{CompanyID: scope.CompanyID, RevisionID: rev.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if len(items) == 0 {
		httpx.WriteBadRequest(w, "the revision has no items to approve")
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		currentRevision, err := q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
			CompanyID: scope.CompanyID, ID: rev.ID,
		})
		if err != nil {
			return err
		}
		costImpact := decVal(currentRevision.TotalExclVat)
		if boq.CurrentRevisionID.Valid {
			currentApproved, err := q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
				CompanyID: scope.CompanyID, ID: uint64(boq.CurrentRevisionID.Int64),
			})
			if err != nil {
				return err
			}
			costImpact = boqRevisionCostImpact(currentRevision.TotalExclVat, currentApproved.TotalExclVat)
		}
		if err := q.SetBoqRevisionCostImpact(ctx, db.SetBoqRevisionCostImpactParams{
			CostImpact: sql.NullString{String: costImpact.StringFixed(2), Valid: true},
			CompanyID:  scope.CompanyID, ID: rev.ID,
		}); err != nil {
			return err
		}
		request, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			ApprovalEntityBOQRevision, rev.ID, boq.ProjectID, costImpact.Abs().StringFixed(2))
		if err != nil {
			return err
		}
		if request.Status != "approved" {
			return q.SetBoqRevisionApprovalRequest(ctx, db.SetBoqRevisionApprovalRequestParams{
				ApprovalRequestID: sql.NullInt64{Int64: int64(request.ID), Valid: true},
				CompanyID:         scope.CompanyID, ID: rev.ID,
			})
		}
		return nil
	})
	if writeApprovalRuleError(w, err) {
		return
	}
	if isDuplicateKey(err) {
		httpx.WriteError(w, http.StatusConflict, "approval rules changed mid-flight; try again")
		return
	}
	if err != nil {
		// A rule error surfaces as 409 too: the amount is real, the chain is
		// not configured, and the fix belongs in approval-rules.
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteError(w, http.StatusConflict, "no approval rule chain could be frozen for this amount")
			return
		}
		if errors.Is(err, errBoqScheduleImpactInvalid) {
			httpx.WriteError(w, http.StatusConflict, "the project completion date changed; review the schedule impact and try again")
			return
		}
		slog.ErrorContext(ctx, "submit boq revision: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionBoqRevisionSubmit, EntityBoqRevision, publicID(rev.PublicID),
		map[string]interface{}{"boq": publicID(boq.PublicID)})
	updated, err := h.q.GetBoqRevision(ctx, db.GetBoqRevisionParams{CompanyID: scope.CompanyID, ID: rev.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, boqRevisionToView(updated, h.showBoqRates(ctx)))
}

// --- tree replacement --------------------------------------------------------------

type boqTreeSectionInput struct {
	Key    *string `json:"key"`
	Code   *string `json:"code"`
	Title  string  `json:"title"`
	Parent *string `json:"parent_key"`
}

type boqTreeResourceInput struct {
	Key            *string          `json:"key"`
	ResourceType   string           `json:"resource_type"`
	Description    string           `json:"description"`
	UnitCode       *string          `json:"unit_code"`
	Coefficient    *decimal.Decimal `json:"coefficient"`
	WastagePercent *decimal.Decimal `json:"wastage_percent"`
	UnitCost       *decimal.Decimal `json:"unit_cost"`
	IsProcurable   *bool            `json:"is_procurable"`
}

type boqTreeItemInput struct {
	Key             *string                `json:"key"`
	ItemNumber      string                 `json:"item_number"`
	Description     string                 `json:"description"`
	ItemKind        string                 `json:"item_kind"`
	UnitCode        *string                `json:"unit_code"`
	CatalogItemCode *string                `json:"catalog_item_code"`
	SectionKey      *string                `json:"section_key"`
	Quantity        *decimal.Decimal       `json:"quantity"`
	Rate            *decimal.Decimal       `json:"rate"`
	CostRate        *decimal.Decimal       `json:"cost_rate"`
	Remarks         *string                `json:"remarks"`
	Resources       []boqTreeResourceInput `json:"resources"`
}

type boqTreeRequest struct {
	Sections           *[]boqTreeSectionInput `json:"sections"`
	Items              *[]boqTreeItemInput    `json:"items"`
	MarkupPercent      *decimal.Decimal       `json:"markup_percent"`
	ContingencyPercent *decimal.Decimal       `json:"contingency_percent"`
	VatPercent         *decimal.Decimal       `json:"vat_percent"`
}

// PutBoqRevisionTree PUT /v1/boq-revisions/{id}/items
//
// Bulk save of a draft: the items (and optionally the sections) arrive whole
// and are rewritten whole, so the request is idempotent and the client cannot
// lose a row to a partial update. Amounts always come from quantity x rate.
func (h *ProjectsHandler) PutBoqRevisionTree(w http.ResponseWriter, r *http.Request) {
	h.saveBoqTree(w, r, true)
}

// PutBoqRevisionSections PUT /v1/boq-revisions/{id}/sections
//
// Section-only save, only legal while the draft has no items: deleting a
// section would cascade-delete the items sitting in it, and an endpoint that
// silently deleted priced rows is not one to ship.
func (h *ProjectsHandler) PutBoqRevisionSections(w http.ResponseWriter, r *http.Request) {
	h.saveBoqTree(w, r, false)
}

func (h *ProjectsHandler) saveBoqTree(w http.ResponseWriter, r *http.Request, allowItems bool) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, rev, ok := h.resolveBoqRevision(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	if !revisionIsEditable(rev) {
		httpx.WriteError(w, http.StatusConflict, "an approved or pending revision is immutable; open a new revision instead")
		return
	}

	var req boqTreeRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Items != nil && !allowItems {
		httpx.WriteBadRequest(w, "this endpoint saves sections only; use PUT items for a bulk save")
		return
	}
	if req.Items == nil && req.Sections == nil {
		httpx.WriteBadRequest(w, "nothing to save")
		return
	}
	if req.Items == nil && allowItems {
		httpx.WriteBadRequest(w, "items are required for a bulk save")
		return
	}
	var items []boqTreeItemInput
	if req.Items != nil {
		items = *req.Items
	}
	if !allowItems {
		existing, err := h.q.ListBoqItems(ctx, db.ListBoqItemsParams{CompanyID: scope.CompanyID, RevisionID: rev.ID})
		if err != nil {
			httpx.WriteInternalError(w)
			return
		}
		if len(existing) > 0 {
			httpx.WriteError(w, http.StatusConflict, "the revision already has items; save the whole tree through PUT items")
			return
		}
		items = nil
	}

	// Validate everything before touching the database.
	for i, it := range items {
		if strings.TrimSpace(it.ItemNumber) == "" {
			httpx.WriteBadRequest(w, "item "+strconv.Itoa(i+1)+" has no item_number")
			return
		}
		if strings.TrimSpace(it.Description) == "" {
			httpx.WriteBadRequest(w, "item "+it.ItemNumber+" has no description")
			return
		}
		if it.ItemKind == "" {
			it.ItemKind = "measured"
			items[i] = it
		}
		if !boqItemKinds[it.ItemKind] {
			httpx.WriteBadRequest(w, "item "+it.ItemNumber+" has an unknown item_kind")
			return
		}
		if it.Quantity != nil && it.Quantity.IsNegative() {
			httpx.WriteBadRequest(w, "item "+it.ItemNumber+": quantity cannot be negative")
			return
		}
		if it.Rate != nil && it.Rate.IsNegative() {
			httpx.WriteBadRequest(w, "item "+it.ItemNumber+": rate cannot be negative")
			return
		}
		for j, res := range it.Resources {
			if !boqResourceTypes[res.ResourceType] {
				httpx.WriteBadRequest(w, "item "+it.ItemNumber+" resource "+strconv.Itoa(j+1)+" has an unknown resource_type")
				return
			}
			if strings.TrimSpace(res.Description) == "" {
				httpx.WriteBadRequest(w, "item "+it.ItemNumber+" resource "+strconv.Itoa(j+1)+" has no description")
				return
			}
		}
	}

	units, err := h.q.ListUnits(ctx, db.ListUnitsParams{
		CompanyID: sql.NullInt64{Int64: int64(scope.CompanyID), Valid: true}, ActiveOnly: 1,
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	unitByCode := make(map[string]uint64, len(units))
	for _, u := range units {
		unitByCode[strings.ToUpper(strings.TrimSpace(u.Code))] = u.ID
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// Clear the parts being rewritten; deleting the items cascades to
		// their resources.
		if err := q.DeleteBoqItemsForRevision(ctx, db.DeleteBoqItemsForRevisionParams{
			CompanyID: scope.CompanyID, RevisionID: rev.ID,
		}); err != nil {
			return err
		}
		sectionByKey := make(map[string]uint64)
		if req.Sections != nil {
			if err := q.DeleteBoqSectionsForRevision(ctx, db.DeleteBoqSectionsForRevisionParams{
				CompanyID: scope.CompanyID, RevisionID: rev.ID,
			}); err != nil {
				return err
			}
			ids, err := insertBoqSections(ctx, q, scope.CompanyID, rev.ID, *req.Sections)
			if err != nil {
				return err
			}
			sectionByKey = ids
		} else {
			existing, err := q.ListBoqSections(ctx, db.ListBoqSectionsParams{
				CompanyID: scope.CompanyID, RevisionID: rev.ID,
			})
			if err != nil {
				return err
			}
			for _, s := range existing {
				if len(s.SectionKey) > 0 {
					sectionByKey[keyHex(s.SectionKey)] = s.ID
				}
			}
		}

		if err := h.insertBoqItems(ctx, q, scope.CompanyID, rev, items, sectionByKey, unitByCode); err != nil {
			return err
		}
		return h.finaliseRevisionTotals(ctx, q, scope.CompanyID, rev, &req)
	})
	if err != nil {
		var userErr *boqUserError
		if errors.As(err, &userErr) {
			httpx.WriteBadRequest(w, userErr.Error())
			return
		}
		slog.ErrorContext(ctx, "save boq tree: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionBoqRevisionSave, EntityBoqRevision, publicID(rev.PublicID),
		map[string]interface{}{"boq": publicID(boq.PublicID), "items": len(items)})
	savedRev, err := h.q.GetBoqRevision(ctx, db.GetBoqRevisionParams{CompanyID: scope.CompanyID, ID: rev.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	view, ok := h.boqTreeView(ctx, w, scope, boq, savedRev, h.showBoqRates(ctx))
	if !ok {
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, view)
}

func (h *ProjectsHandler) finaliseRevisionTotals(ctx context.Context, q *db.Queries, companyID uint64,
	rev db.BoqRevision, req *boqTreeRequest) error {

	// Section subtotals roll up their own items through the whole subtree.
	sections, err := q.ListBoqSections(ctx, db.ListBoqSectionsParams{CompanyID: companyID, RevisionID: rev.ID})
	if err != nil {
		return err
	}
	children := make(map[uint64][]uint64)
	for _, s := range sections {
		if s.ParentSectionID.Valid {
			pid := uint64(s.ParentSectionID.Int64)
			children[pid] = append(children[pid], s.ID)
		}
	}
	var rollup func(id uint64) (decimal.Decimal, error)
	cache := make(map[uint64]string)
	rollup = func(id uint64) (decimal.Decimal, error) {
		if cached, ok := cache[id]; ok {
			return decVal(cached), nil
		}
		own, err := q.SumBoqSectionAmounts(ctx, db.SumBoqSectionAmountsParams{
			CompanyID: companyID, RevisionID: rev.ID, SectionID: sql.NullInt64{Int64: int64(id), Valid: true},
		})
		if err != nil {
			return decimal.Zero, err
		}
		total := decVal(numStr(own))
		for _, child := range children[id] {
			c, err := rollup(child)
			if err != nil {
				return decimal.Zero, err
			}
			total = total.Add(c)
		}
		str := total.StringFixed(2)
		cache[id] = str
		if err := q.SetBoqSectionSubtotal(ctx, db.SetBoqSectionSubtotalParams{
			Subtotal: str, CompanyID: companyID, ID: id,
		}); err != nil {
			return decimal.Zero, err
		}
		return total, nil
	}
	for _, s := range sections {
		if _, err := rollup(s.ID); err != nil {
			return err
		}
	}

	subtotalRaw, err := q.SumBoqItemAmounts(ctx, db.SumBoqItemAmountsParams{CompanyID: companyID, RevisionID: rev.ID})
	if err != nil {
		return err
	}
	subtotal := decimal.Zero
	if subtotalRaw != nil {
		subtotal = decVal(numStr(subtotalRaw))
	}

	one := decimal.NewFromInt(100)
	markupPct := decVal(rev.MarkupPercent)
	contingencyPct := decVal(rev.ContingencyPercent)
	vatPct := decVal(rev.VatPercent)
	if req.MarkupPercent != nil {
		markupPct = *req.MarkupPercent
	}
	if req.ContingencyPercent != nil {
		contingencyPct = *req.ContingencyPercent
	}
	if req.VatPercent != nil {
		vatPct = *req.VatPercent
	}
	if markupPct.IsNegative() || contingencyPct.IsNegative() || vatPct.IsNegative() {
		return errf("percentages cannot be negative")
	}

	markupAmount := subtotal.Mul(markupPct).Div(one)
	contingencyAmount := subtotal.Mul(contingencyPct).Div(one)
	totalExcl := subtotal.Add(markupAmount).Add(contingencyAmount)
	vatAmount := totalExcl.Mul(vatPct).Div(one)
	totalIncl := totalExcl.Add(vatAmount)

	return q.UpdateBoqRevisionTotals(ctx, db.UpdateBoqRevisionTotalsParams{
		Subtotal:     subtotal.StringFixed(2),
		MarkupAmount: markupAmount.StringFixed(2), ContingencyAmount: contingencyAmount.StringFixed(2),
		TotalExclVat: totalExcl.StringFixed(2), VatAmount: vatAmount.StringFixed(2),
		TotalInclVat:  totalIncl.StringFixed(2),
		MarkupPercent: markupPct.String(), ContingencyPercent: contingencyPct.String(), VatPercent: vatPct.String(),
		CompanyID: companyID, ID: rev.ID,
	})
}

// insertBoqSections writes a flat list that references parents by key, in
// dependency order, materialises the /<id>/ path once every id is known, and
// returns section_key -> database id.
func insertBoqSections(ctx context.Context, q *db.Queries, companyID, revID uint64,
	input []boqTreeSectionInput) (map[string]uint64, error) {

	if len(input) == 0 {
		return make(map[string]uint64), nil
	}

	type row struct {
		in  boqTreeSectionInput
		key []byte
		id  uint64
	}
	rows := make([]row, 0, len(input))
	for _, in := range input {
		key := newKeyBytes()
		if in.Key != nil && strings.TrimSpace(*in.Key) != "" {
			parsed, ok := parsePublicIDValue(strings.TrimSpace(*in.Key))
			if !ok {
				return nil, errf("section %s has a malformed key", in.Title)
			}
			key = parsed
		}
		rows = append(rows, row{in: in, key: key})
	}
	index := make(map[string]int, len(rows))
	for i, r := range rows {
		if len(r.key) > 0 {
			index[keyHex(r.key)] = i
		}
	}

	pending := make([]int, len(rows))
	for i := range pending {
		pending[i] = i
	}
	placed := make(map[int]bool, len(rows))
	for len(pending) > 0 {
		progress := false
		next := pending[:0:0]
		for _, i := range pending {
			r := rows[i]
			var parent sql.NullInt64
			if r.in.Parent != nil && strings.TrimSpace(*r.in.Parent) != "" {
				parentKey, ok := canonicalBoqKey(*r.in.Parent)
				if !ok {
					return nil, errf("section %s has a malformed parent_key", r.in.Title)
				}
				pi, ok := index[parentKey]
				if !ok || !placed[pi] {
					next = append(next, i)
					continue
				}
				if rows[pi].id == 0 {
					next = append(next, i)
					continue
				}
				parent = sql.NullInt64{Int64: int64(rows[pi].id), Valid: true}
			}
			res, err := q.CreateBoqSection(ctx, db.CreateBoqSectionParams{
				CompanyID: companyID, RevisionID: revID, SectionKey: r.key,
				ParentSectionID: parent, Path: "/", Code: nullIfBlank(stringValue(r.in.Code)),
				Title: strings.TrimSpace(r.in.Title), SortOrder: int32(i + 1),
			})
			if err != nil {
				return nil, err
			}
			id, err := insertID(res)
			if err != nil {
				return nil, err
			}
			rows[i].id = id
			placed[i] = true
			progress = true
		}
		if !progress {
			return nil, errf("sections form a cycle or reference an unknown parent_key")
		}
		pending = next
	}

	for i := range rows {
		var ids []string
		cur := i
		for {
			ids = append([]string{strconv.FormatUint(rows[cur].id, 10)}, ids...)
			parent := rows[cur].in.Parent
			if parent == nil || strings.TrimSpace(*parent) == "" {
				break
			}
			parentKey, ok := canonicalBoqKey(*parent)
			if !ok {
				return nil, errf("section %s has a malformed parent_key", rows[cur].in.Title)
			}
			pi, ok := index[parentKey]
			if !ok {
				break
			}
			cur = pi
		}
		if err := q.SetBoqSectionPath(ctx, db.SetBoqSectionPathParams{
			Path: "/" + strings.Join(ids, "/") + "/", CompanyID: companyID, ID: rows[i].id,
		}); err != nil {
			return nil, err
		}
	}

	out := make(map[string]uint64, len(rows))
	for _, r := range rows {
		out[keyHex(r.key)] = r.id
	}
	return out, nil
}

// --- budget lines ---------------------------------------------------------------

type budgetLineView struct {
	PublicID         string `json:"public_id"`
	Description      string `json:"description"`
	UnitCode         any    `json:"unit_code"`
	UnitName         any    `json:"unit_name"`
	ResourceType     string `json:"resource_type"`
	CatalogItemCode  any    `json:"catalog_item_code"`
	CatalogItemName  any    `json:"catalog_item_name"`
	SourceItemNumber any    `json:"source_item_number"`
	OriginalQty      any    `json:"original_qty"`
	BudgetQty        any    `json:"budget_qty"`
	BudgetRate       any    `json:"budget_rate"`
	BudgetAmount     any    `json:"budget_amount"`
	QtyRequested     any    `json:"qty_requested"`
	QtyOrdered       any    `json:"qty_ordered"`
	QtyReceived      any    `json:"qty_received"`
	Remaining        any    `json:"remaining"`
	Status           string `json:"status"`
}

func budgetLineRowToView(bl db.ListBudgetLinesRow, showRates bool) budgetLineView {
	v := budgetLineView{
		PublicID: publicID(bl.PublicID), Description: bl.Description,
		UnitCode: nullStr(bl.UnitCode), UnitName: nullStr(bl.UnitName),
		ResourceType: bl.ResourceType, CatalogItemCode: nullStr(bl.CatalogItemCode),
		CatalogItemName: nullStr(bl.CatalogItemName), SourceItemNumber: nullStr(bl.SourceItemNumber),
		Status: bl.Status,
	}
	v.OriginalQty = decVal(bl.OriginalQty).String()
	v.BudgetQty = decVal(bl.BudgetQty).String()
	// The quantity chain (doc 9.1): requested (approved MR lines), ordered
	// (live PO lines) and received (posted GRN lines), then what is left of the
	// budget once the ordered quantity is taken off.
	qtyOrdered := decVal(numStr(bl.QtyOrdered))
	v.QtyRequested = decVal(numStr(bl.QtyRequested)).String()
	v.QtyOrdered = qtyOrdered.String()
	v.QtyReceived = decVal(numStr(bl.QtyReceived)).String()
	v.Remaining = decVal(bl.BudgetQty).Sub(qtyOrdered).String()
	if showRates {
		v.BudgetRate = decVal(bl.BudgetRate).String()
		v.BudgetAmount = decVal(bl.BudgetAmount).StringFixed(2)
	}
	return v
}

// ListBudgetLines GET /v1/projects/{id}/budget-lines
//
// Each line carries the quantity chain (doc 9.1): qty_requested, qty_ordered,
// qty_received and remaining (budget quantity less what is on order).
func (h *ProjectsHandler) ListBudgetLines(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	projectIDBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	project, ok := h.loadProject(ctx, w, scope, projectIDBytes)
	if !ok {
		return
	}
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	status := first(r.URL.Query(), "status")
	switch status {
	case "", "active":
		status = "active"
	case "all":
	default:
		httpx.WriteBadRequest(w, "status must be active or all")
		return
	}
	activeOnly := 1
	if status == "all" {
		activeOnly = 0
	}

	var resourceType sql.NullString
	if raw := strings.TrimSpace(first(r.URL.Query(), "resource_type")); raw != "" {
		if !boqResourceTypes[raw] {
			httpx.WriteBadRequest(w, "unknown resource_type")
			return
		}
		resourceType = sql.NullString{String: raw, Valid: true}
	}
	var search any
	if term := strings.TrimSpace(first(r.URL.Query(), "search")); term != "" {
		search = term
	}
	viewAll := 0
	if h.callerHas(ctx, rbac.ProjectsViewAll) {
		viewAll = 1
	}

	params := db.ListBudgetLinesParams{
		CompanyID: scope.CompanyID, ProjectID: uint64(project.ID), ActiveOnly: activeOnly,
		ResourceType: resourceType, Search: search, ViewAll: viewAll,
		MemberUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
		Limit:        int32(page.Limit), Offset: int32(page.Offset),
	}
	rows, err := h.q.ListBudgetLines(ctx, params)
	if err != nil {
		slog.ErrorContext(ctx, "list budget lines: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountBudgetLines(ctx, db.CountBudgetLinesParams{
		CompanyID: scope.CompanyID, ProjectID: uint64(project.ID), ActiveOnly: activeOnly,
		ResourceType: resourceType, Search: search, ViewAll: viewAll,
		MemberUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
	})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	showRates := h.showBoqRates(ctx)
	views := make([]budgetLineView, 0, len(rows))
	for _, row := range rows {
		views = append(views, budgetLineRowToView(row, showRates))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"budget_lines": views},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// --- comparison -------------------------------------------------------------------

type boqDiffEntry struct {
	Key         string `json:"key"`
	ItemNumber  string `json:"item_number"`
	Description string `json:"description"`
	UnitCode    any    `json:"unit_code"`
	Quantity    any    `json:"quantity"`
	Rate        any    `json:"rate"`
	Amount      any    `json:"amount"`
	OldQuantity any    `json:"old_quantity,omitempty"`
	OldRate     any    `json:"old_rate,omitempty"`
	OldAmount   any    `json:"old_amount,omitempty"`
	DeltaAmount any    `json:"delta_amount,omitempty"`
}

// CompareBoqRevisions GET /v1/boqs/{id}/compare?from=&to=
func (h *ProjectsHandler) CompareBoqRevisions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, ok := h.resolveBoq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	fromRev, ok := h.comparisonRevision(ctx, w, scope, boq, first(r.URL.Query(), "from"))
	if !ok {
		return
	}
	toRev, ok := h.comparisonRevision(ctx, w, scope, boq, first(r.URL.Query(), "to"))
	if !ok {
		return
	}
	fromItems, err := h.q.ListBoqItems(ctx, db.ListBoqItemsParams{CompanyID: scope.CompanyID, RevisionID: fromRev.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	toItems, err := h.q.ListBoqItems(ctx, db.ListBoqItemsParams{CompanyID: scope.CompanyID, RevisionID: toRev.ID})
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	showRates := h.showBoqRates(ctx)
	byFrom := make(map[string]db.ListBoqItemsRow, len(fromItems))
	for _, it := range fromItems {
		byFrom[keyHex(it.ItemKey)] = it
	}
	byTo := make(map[string]db.ListBoqItemsRow, len(toItems))
	for _, it := range toItems {
		byTo[keyHex(it.ItemKey)] = it
	}

	var added, removed, changed []boqDiffEntry
	for _, it := range toItems {
		k := keyHex(it.ItemKey)
		old, existed := byFrom[k]
		if !existed {
			e := diffEntryOf(it, showRates)
			added = append(added, e)
			continue
		}
		quantityChanged := !decNullVal(old.Quantity).Equal(decNullVal(it.Quantity))
		rateChanged := !decNullVal(old.Rate).Equal(decNullVal(it.Rate))
		amountChanged := !decVal(old.Amount).Equal(decVal(it.Amount))
		descChanged := old.Description != it.Description
		if quantityChanged || rateChanged || amountChanged || descChanged {
			e := diffEntryOf(it, showRates)
			e.OldQuantity = nullableQty(old.Quantity)
			if showRates {
				e.OldRate = nullableDec(old.Rate)
				e.OldAmount = moneyStr(decVal(old.Amount))
				e.DeltaAmount = moneyStr(decVal(it.Amount).Sub(decVal(old.Amount)))
			}
			changed = append(changed, e)
		}
	}
	for _, it := range fromItems {
		if _, still := byTo[keyHex(it.ItemKey)]; !still {
			removed = append(removed, diffEntryOf(it, showRates))
		}
	}
	sortDiff(&added)
	sortDiff(&removed)
	sortDiff(&changed)

	out := map[string]any{
		"from":  map[string]any{"public_id": publicID(fromRev.PublicID), "revision_number": fromRev.RevisionNumber},
		"to":    map[string]any{"public_id": publicID(toRev.PublicID), "revision_number": toRev.RevisionNumber},
		"added": added, "removed": removed, "changed": changed,
	}
	if showRates {
		out["from_total"] = decVal(fromRev.TotalExclVat).StringFixed(2)
		out["to_total"] = decVal(toRev.TotalExclVat).StringFixed(2)
		out["delta_total"] = moneyStr(decVal(toRev.TotalExclVat).Sub(decVal(fromRev.TotalExclVat)))
	}
	httpx.WriteSuccess(w, http.StatusOK, out)
}

func (h *ProjectsHandler) comparisonRevision(ctx context.Context, w http.ResponseWriter,
	scope Scope, boq db.Boq, raw string) (db.BoqRevision, bool) {
	if strings.TrimSpace(raw) == "" {
		httpx.WriteBadRequest(w, "from and to must both name a revision of this boq")
		return db.BoqRevision{}, false
	}
	idBytes, ok := parsePublicID(w, raw)
	if !ok {
		return db.BoqRevision{}, false
	}
	rev, err := h.q.GetBoqRevisionByPublicID(ctx, db.GetBoqRevisionByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil || rev.BoqID != boq.ID {
		httpx.WriteNotFound(w, "boq revision")
		return db.BoqRevision{}, false
	}
	return rev, true
}

func diffEntryOf(it db.ListBoqItemsRow, showRates bool) boqDiffEntry {
	e := boqDiffEntry{
		Key: keyHex(it.ItemKey), ItemNumber: it.ItemNumber, Description: it.Description,
		UnitCode: nullStr(it.UnitCode), Quantity: nullableQty(it.Quantity),
	}
	if showRates {
		e.Rate = nullableDec(it.Rate)
		e.Amount = moneyStr(decVal(it.Amount))
	}
	return e
}

func nullableQty(s sql.NullString) any {
	if !s.Valid {
		return nil
	}
	return decVal(s.String).String()
}

func nullableDec(s sql.NullString) any {
	if !s.Valid {
		return nil
	}
	return decVal(s.String).String()
}

func sortDiff(entries *[]boqDiffEntry) {
	sort.Slice(*entries, func(i, j int) bool {
		return (*entries)[i].ItemNumber < (*entries)[j].ItemNumber
	})
}

// CloneBoqAsTemplate POST /v1/boqs/{id}/clone-as-template
func (h *ProjectsHandler) CloneBoqAsTemplate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	boq, ok := h.resolveBoq(ctx, w, scope, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req struct {
		Name             string  `json:"name"`
		TemplateCategory *string `json:"template_category"`
	}
	if r.ContentLength > 0 && !decodeBody(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		httpx.WriteBadRequest(w, "name is required")
		return
	}

	source, err := h.latestUsableRevision(ctx, h.q, scope.CompanyID, boq)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}
	if source.ID == 0 {
		httpx.WriteError(w, http.StatusConflict, "this boq has no revision to clone")
		return
	}

	var created db.Boq
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		publicIDBytes, _ := db.NewPublicID()
		res, err := q.CreateBoq(ctx, db.CreateBoqParams{
			PublicID: publicIDBytes, CompanyID: scope.CompanyID, ProjectID: sql.NullInt64{},
			Name: name, BoqType: boq.BoqType, IsTemplate: true,
			TemplateCategory: nullIfBlank(stringValue(req.TemplateCategory)),
			Currency:         boq.Currency, Status: "draft", CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := insertID(res)
		if err != nil {
			return err
		}
		revRes, err := q.CreateBoqRevision(ctx, db.CreateBoqRevisionParams{
			PublicID: newKeyBytes(), CompanyID: scope.CompanyID, BoqID: id, RevisionNumber: 0,
			Status: "draft", Reason: sql.NullString{}, VariationReference: sql.NullString{},
			EffectiveDate: sql.NullTime{}, MarkupPercent: decVal(source.MarkupPercent).String(),
			ContingencyPercent: decVal(source.ContingencyPercent).String(),
			VatPercent:         decVal(source.VatPercent).String(), CreatedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		revID, err := insertID(revRes)
		if err != nil {
			return err
		}
		if err := cloneRevisionTree(ctx, q, scope.CompanyID, source.ID, revID); err != nil {
			return err
		}
		created = db.Boq{ID: id, PublicID: publicIDBytes, CompanyID: scope.CompanyID,
			Name: name, BoqType: boq.BoqType, IsTemplate: true, Currency: boq.Currency, Status: "draft"}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "clone boq as template: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, ActionBoqCreate, EntityBoq, publicID(created.PublicID),
		map[string]interface{}{"cloned_from": publicID(boq.PublicID), "as_template": true})
	httpx.WriteSuccess(w, http.StatusCreated, boqToView(created, nil))
}

// insertBoqItems writes the item rows (and their build-ups) of a tree save.
// Amounts and cost rollups are computed here, never taken from the payload.
func (h *ProjectsHandler) insertBoqItems(ctx context.Context, q *db.Queries, companyID uint64,
	rev db.BoqRevision, items []boqTreeItemInput, sectionByKey map[string]uint64,
	unitByCode map[string]uint64) error {
	for idx, it := range items {
		sectionID := sql.NullInt64{}
		if it.SectionKey != nil && strings.TrimSpace(*it.SectionKey) != "" {
			sectionKey, validKey := canonicalBoqKey(*it.SectionKey)
			if !validKey {
				return errf("item %s has a malformed section_key", it.ItemNumber)
			}
			id, ok := sectionByKey[sectionKey]
			if !ok {
				return errf("item %s references unknown section_key %s", it.ItemNumber, *it.SectionKey)
			}
			sectionID = sql.NullInt64{Int64: int64(id), Valid: true}
		}

		unitID := sql.NullInt64{}
		if it.UnitCode != nil && strings.TrimSpace(*it.UnitCode) != "" {
			id, ok := unitByCode[strings.ToUpper(strings.TrimSpace(*it.UnitCode))]
			if !ok {
				return errf("item %s has unknown unit %s", it.ItemNumber, *it.UnitCode)
			}
			unitID = sql.NullInt64{Int64: int64(id), Valid: true}
		}
		catalogID := sql.NullInt64{}
		if it.CatalogItemCode != nil && strings.TrimSpace(*it.CatalogItemCode) != "" {
			code := strings.ToUpper(strings.TrimSpace(*it.CatalogItemCode))
			ci, err := q.GetCatalogItemByCode(ctx, db.GetCatalogItemByCodeParams{
				CompanyID: companyID, ItemCode: code,
			})
			if err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return errf("item %s references unknown catalog item %s", it.ItemNumber, code)
				}
				return err
			}
			catalogID = sql.NullInt64{Int64: int64(ci.ID), Valid: true}
			if !unitID.Valid {
				unitID = sql.NullInt64{Int64: int64(ci.UnitID), Valid: true}
			}
		}
		if !unitID.Valid && it.ItemKind != "heading" && it.ItemKind != "note" &&
			it.ItemKind != "lump_sum" && it.ItemKind != "provisional_sum" {
			return errf("item %s needs a unit", it.ItemNumber)
		}

		quantity := sql.NullString{}
		rate := sql.NullString{}
		amount := decimal.Zero
		if it.Quantity != nil {
			quantity = sql.NullString{String: it.Quantity.String(), Valid: true}
		}
		if it.Rate != nil {
			rate = sql.NullString{String: it.Rate.String(), Valid: true}
		}
		if it.Quantity != nil && it.Rate != nil {
			amount = it.Quantity.Mul(*it.Rate)
		}

		// Cost rollup: explicit cost_rate wins; otherwise build it from
		// the resource lines the same way the budget sync will.
		var costRate, costAmount sql.NullString
		rollup := decimal.Zero
		hasRollup := false
		for _, res := range it.Resources {
			coef := decimal.Zero
			if res.Coefficient != nil {
				coef = *res.Coefficient
			}
			cost := decimal.Zero
			if res.UnitCost != nil {
				cost = *res.UnitCost
			}
			wastage := decimal.Zero
			if res.WastagePercent != nil {
				wastage = *res.WastagePercent
			}
			rollup = rollup.Add(coef.Mul(decimal.NewFromInt(1).Add(wastage.Div(decimal.NewFromInt(100)))).Mul(cost))
			hasRollup = true
		}
		if it.CostRate != nil {
			costRate = sql.NullString{String: it.CostRate.String(), Valid: true}
			if it.Quantity != nil {
				costAmount = sql.NullString{String: moneyStr(it.CostRate.Mul(*it.Quantity)), Valid: true}
			}
		} else if hasRollup {
			costRate = sql.NullString{String: rollup.Round(4).String(), Valid: true}
			if it.Quantity != nil {
				costAmount = sql.NullString{String: moneyStr(rollup.Mul(*it.Quantity)), Valid: true}
			}
		}

		sortOrder := int32((idx + 1) * 10)
		keyBytes := newKeyBytes()
		if it.Key != nil && strings.TrimSpace(*it.Key) != "" {
			parsed, ok := parsePublicIDValue(strings.TrimSpace(*it.Key))
			if !ok {
				return errf("item %s has a malformed key", it.ItemNumber)
			}
			keyBytes = parsed
		}
		itemRes, err := q.CreateBoqItem(ctx, db.CreateBoqItemParams{
			PublicID: newKeyBytes(), CompanyID: companyID, RevisionID: rev.ID,
			SectionID: sectionID, ItemKey: keyBytes, ItemNumber: strings.TrimSpace(it.ItemNumber),
			Description: strings.TrimSpace(it.Description), ItemKind: it.ItemKind,
			UnitID: unitID, Quantity: quantity, Rate: rate, Amount: moneyStr(amount),
			CatalogItemID: catalogID, CostRate: costRate, CostAmount: costAmount,
			SortOrder: sortOrder, Remarks: nullIfBlank(stringValue(it.Remarks)),
		})
		if err != nil {
			if isDuplicateKey(err) {
				return errf("duplicate item key in the payload")
			}
			return err
		}
		itemID, err := insertID(itemRes)
		if err != nil {
			return err
		}

		for _, res := range it.Resources {
			resUnit := sql.NullInt64{}
			if res.UnitCode != nil && strings.TrimSpace(*res.UnitCode) != "" {
				id, ok := unitByCode[strings.ToUpper(strings.TrimSpace(*res.UnitCode))]
				if !ok {
					return errf("resource %s of item %s has unknown unit %s", res.Description, it.ItemNumber, *res.UnitCode)
				}
				resUnit = sql.NullInt64{Int64: int64(id), Valid: true}
			}
			coef := decimal.Zero
			if res.Coefficient != nil {
				coef = *res.Coefficient
			}
			wastage := decimal.Zero
			if res.WastagePercent != nil {
				wastage = *res.WastagePercent
			}
			cost := decimal.Zero
			if res.UnitCost != nil {
				cost = *res.UnitCost
			}
			procurable := true
			if res.IsProcurable != nil {
				procurable = *res.IsProcurable
			}
			if res.ResourceType == "labour" && res.IsProcurable == nil {
				procurable = false // doc 6.1: labour is costed, not procured
			}
			resKey := newKeyBytes()
			if res.Key != nil && strings.TrimSpace(*res.Key) != "" {
				parsed, ok := parsePublicIDValue(strings.TrimSpace(*res.Key))
				if !ok {
					return errf("resource of item %s has a malformed key", it.ItemNumber)
				}
				resKey = parsed
			}
			if _, err := q.CreateBoqItemResource(ctx, db.CreateBoqItemResourceParams{
				CompanyID: companyID, ItemID: itemID, ResourceKey: resKey,
				ResourceType: res.ResourceType, CatalogItemID: sql.NullInt64{},
				Description: strings.TrimSpace(res.Description), UnitID: resUnit,
				Coefficient: coef.String(), WastagePercent: wastage.String(),
				UnitCost: cost.String(), IsProcurable: procurable,
			}); err != nil {
				return err
			}
		}
	}

	return nil
}
