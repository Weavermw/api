package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/shopspring/decimal"

	"github.com/konzani/buildflow/internal/db"
)

var errBoqScheduleImpactInvalid = errors.New("project schedule impact is invalid")

// Phase 4B: what an approval verdict does to a BOQ revision (doc 6.2/6.3).
//
// Approval is the only way a revision becomes the current one, and the whole
// transition - freeze the old approved snapshot, publish the new one, rewrite
// the budget lines, refresh the project's contract sum - happens in the
// decider's transaction, so a project never sits between two budgets.

func (h *ProjectsHandler) applyBoqRevisionOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string, actedByUserID sql.NullInt64) error {

	rev, err := q.GetBoqRevision(ctx, db.GetBoqRevisionParams{
		CompanyID: request.CompanyID, ID: request.EntityID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil // the entity is gone; there is no outcome left to apply
		}
		return err
	}
	boq, err := q.GetBoq(ctx, db.GetBoqParams{CompanyID: request.CompanyID, ID: rev.BoqID})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}

	switch status {
	case "approved":
		if err := q.SetBoqRevisionOutcome(ctx, db.SetBoqRevisionOutcomeParams{
			Status:           "approved",
			ApprovedByUserID: actedByUserID,
			ApprovedAt:       sql.NullTime{Time: tenantNow(), Valid: true},
			CompanyID:        request.CompanyID, ID: rev.ID,
		}); err != nil {
			return err
		}
		if err := q.SupersedeBoqRevisions(ctx, db.SupersedeBoqRevisionsParams{
			CompanyID: request.CompanyID, BoqID: boq.ID, KeepID: rev.ID,
		}); err != nil {
			return err
		}
		if err := q.SetBoqCurrentRevision(ctx, db.SetBoqCurrentRevisionParams{
			CurrentRevisionID: sql.NullInt64{Int64: int64(rev.ID), Valid: true},
			CompanyID:         request.CompanyID, ID: boq.ID,
		}); err != nil {
			return err
		}
		if boq.Status == "draft" {
			if err := q.SetBoqStatus(ctx, db.SetBoqStatusParams{
				Status: "active", CompanyID: request.CompanyID, ID: boq.ID,
			}); err != nil {
				return err
			}
		}
		if boq.ProjectID.Valid {
			if err := syncBudgetLines(ctx, h.q, q, request.CompanyID, boq, rev); err != nil {
				return err
			}
			if boq.BoqType == "contract" {
				if err := q.UpdateProjectContractSum(ctx, db.UpdateProjectContractSumParams{
					ContractSum: decVal(rev.TotalExclVat).StringFixed(2),
					CompanyID:   request.CompanyID, ID: uint64(boq.ProjectID.Int64),
				}); err != nil {
					return err
				}
				if rev.ScheduleImpactDays != 0 {
					result, err := q.ApplyBoqRevisionScheduleImpact(ctx, db.ApplyBoqRevisionScheduleImpactParams{
						Days: int64(rev.ScheduleImpactDays), CompanyID: request.CompanyID, ID: uint64(boq.ProjectID.Int64),
					})
					if err != nil {
						return err
					}
					affected, err := result.RowsAffected()
					if err != nil {
						return err
					}
					if affected != 1 {
						return errBoqScheduleImpactInvalid
					}
				}
			}
		}
		return nil
	case "rejected":
		return q.SetBoqRevisionOutcome(ctx, db.SetBoqRevisionOutcomeParams{
			Status: "rejected", ApprovedByUserID: sql.NullInt64{}, ApprovedAt: sql.NullTime{},
			CompanyID: request.CompanyID, ID: rev.ID,
		})
	case "cancelled":
		// Withdrawal unlocks the draft again; the rejected approval request
		// stays as history and resubmission opens a fresh one.
		return q.SetBoqRevisionOutcome(ctx, db.SetBoqRevisionOutcomeParams{
			Status: "draft", ApprovedByUserID: sql.NullInt64{}, ApprovedAt: sql.NullTime{},
			CompanyID: request.CompanyID, ID: rev.ID,
		})
	default:
		return nil
	}
}

// catalogBudgetType maps a catalog item_type onto the resource_type vocabulary
// budget_lines speak (doc 6.2 check constraint).
func catalogBudgetType(itemType string) string {
	switch itemType {
	case "equipment_hire":
		return "plant"
	case "service":
		return "subcontract"
	case "material", "consumable", "tool":
		return "material"
	default:
		return "other"
	}
}

// syncBudgetLines rewrites the project's budget for the newly approved
// revision. Matching is on resource_key; original_qty of an existing line is
// never touched, and lines the new revision no longer asks for go 'removed' by
// being the ones the sync did not stamp with this revision id (doc 6.2).
//
// The "below the quantity already ordered" guard (doc 6.2 rule 3) needs the
// purchase_order_lines table, which arrives with increment 4C; it is applied
// there at submit time.
func syncBudgetLines(ctx context.Context, reader, q *db.Queries, companyID uint64,
	boq db.Boq, rev db.BoqRevision) error {

	items, err := q.ListBoqItems(ctx, db.ListBoqItemsParams{CompanyID: companyID, RevisionID: rev.ID})
	if err != nil {
		return err
	}
	resources, err := q.ListBoqResourcesForRevision(ctx, db.ListBoqResourcesForRevisionParams{
		CompanyID: companyID, RevisionID: rev.ID,
	})
	if err != nil {
		return err
	}
	byItem := make(map[uint64][]db.BoqItemResource)
	for _, res := range resources {
		byItem[res.ItemID] = append(byItem[res.ItemID], res)
	}

	unitCache := make(map[uint64]uint64) // catalog item id -> its unit id
	catalogUnit := func(id uint64) (uint64, bool) {
		if u, ok := unitCache[id]; ok {
			return u, true
		}
		ci, err := reader.GetCatalogItem(ctx, db.GetCatalogItemParams{CompanyID: companyID, ID: id})
		if err != nil {
			return 0, false
		}
		unitCache[id] = ci.UnitID
		return ci.UnitID, true
	}
	catalogType := func(id uint64) string {
		ci, err := reader.GetCatalogItem(ctx, db.GetCatalogItemParams{CompanyID: companyID, ID: id})
		if err != nil {
			return "other"
		}
		return catalogBudgetType(ci.ItemType)
	}

	hundred := decimal.NewFromInt(100)
	one := decimal.NewFromInt(1)

	upsert := func(key []byte, item db.ListBoqItemsRow, resType string, desc string,
		unitID uint64, catalogID sql.NullInt64, qty, rate decimal.Decimal) error {
		_, err := q.InsertBudgetLine(ctx, db.InsertBudgetLineParams{
			PublicID: newKeyBytes(), CompanyID: companyID,
			ProjectID: uint64(boq.ProjectID.Int64), BoqID: boq.ID, ResourceKey: key,
			SourceItemKey:    sql.NullString{String: string(item.ItemKey), Valid: true},
			SourceItemNumber: sql.NullString{String: item.ItemNumber, Valid: true},
			CatalogItemID:    catalogID, Description: desc, UnitID: unitID, ResourceType: resType,
			OriginalQty: qty.StringFixed(3), BudgetQty: qty.StringFixed(3),
			BudgetRate: rate.Round(4).String(), BudgetAmount: moneyStr(qty.Mul(rate)),
			LastRevisionID: rev.ID,
		})
		return err
	}

	for _, it := range items {
		if it.ItemKind == "heading" || it.ItemKind == "note" {
			continue
		}
		if it.CatalogItemID.Valid {
			// Supply item: the line is the item itself.
			if !it.Quantity.Valid {
				continue // a supply row without a quantity asks for nothing
			}
			unitID := uint64(0)
			switch {
			case it.UnitID.Valid:
				unitID = uint64(it.UnitID.Int64)
			default:
				if u, ok := catalogUnit(uint64(it.CatalogItemID.Int64)); ok {
					unitID = u
				} else {
					slog.WarnContext(ctx, "budget sync: line without a resolvable unit skipped",
						"item", it.ItemNumber)
					continue
				}
			}
			qty := decNullVal(it.Quantity)
			rate := decNullVal(it.CostRate)
			if err := upsert(it.ItemKey, it, catalogType(uint64(it.CatalogItemID.Int64)),
				it.Description, unitID, it.CatalogItemID, qty, rate); err != nil {
				return err
			}
			continue
		}
		for _, res := range byItem[it.ID] {
			if !res.IsProcurable || !it.Quantity.Valid {
				continue
			}
			unitID := uint64(0)
			switch {
			case res.UnitID.Valid:
				unitID = uint64(res.UnitID.Int64)
			case it.UnitID.Valid:
				unitID = uint64(it.UnitID.Int64)
			case res.CatalogItemID.Valid:
				if u, ok := catalogUnit(uint64(res.CatalogItemID.Int64)); ok {
					unitID = u
				}
			case it.CatalogItemID.Valid:
				if u, ok := catalogUnit(uint64(it.CatalogItemID.Int64)); ok {
					unitID = u
				}
			}
			if unitID == 0 {
				slog.WarnContext(ctx, "budget sync: resource without a resolvable unit skipped",
					"item", it.ItemNumber, "resource", res.Description)
				continue
			}
			coef := decVal(res.Coefficient)
			wastage := decVal(res.WastagePercent).Div(hundred).Add(one)
			qty := decNullVal(it.Quantity).Mul(coef).Mul(wastage)
			if err := upsert(res.ResourceKey, it, res.ResourceType, res.Description,
				unitID, res.CatalogItemID, qty, decVal(res.UnitCost)); err != nil {
				return err
			}
		}
	}

	return q.MarkBudgetLinesRemovedExcept(ctx, db.MarkBudgetLinesRemovedExceptParams{
		CompanyID: companyID, ProjectID: uint64(boq.ProjectID.Int64),
		BoqID: boq.ID, KeepRevisionID: rev.ID,
	})
}
