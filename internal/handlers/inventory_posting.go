package handlers

import (
	"context"
	"database/sql"

	"github.com/konzani/buildflow/internal/db"
	"github.com/shopspring/decimal"
)

// Stock ledger posting (doc 4.3). Every quantity movement - GRN receipt,
// issue, return, transfer, adjustment - lands here: one append-only
// stock_ledger row plus the stock_balances row updated in the same
// transaction. Weighted-average cost is maintained on receipt; issues and
// outbound movements are valued at the current average.

// stockMovement is one signed quantity movement into the ledger.
type stockMovement struct {
	storeID        uint64
	locationID     sql.NullInt64
	itemID         uint64
	batchID        sql.NullInt64
	movementType   string
	quantity       decimal.Decimal // signed: positive in, negative out
	unitID         uint64
	unitCost       decimal.Decimal // receipt cost; ignored for issues (avg used)
	projectID      sql.NullInt64
	siteID         sql.NullInt64
	budgetLineID   sql.NullInt64
	taskID         sql.NullInt64
	costCodeID     sql.NullInt64
	sourceType     string
	sourceID       uint64
	reference      sql.NullString
	postedByUserID uint64
}

func (m stockMovement) isInbound() bool {
	switch m.movementType {
	case "opening", "receipt", "return_in", "transfer_in", "adjustment_in":
		return true
	default:
		return false
	}
}

// postStockMovement writes the ledger row and updates the balance. Must run
// inside the caller's transaction.
// cost4Str formats DECIMAL(18,4) cost columns.
func cost4Str(d decimal.Decimal) string { return d.Round(4).StringFixed(4) }

func postStockMovement(ctx context.Context, q *db.Queries, companyID uint64, m stockMovement) error {
	var batchKey uint64
	if m.batchID.Valid {
		batchKey = uint64(m.batchID.Int64)
	}
	balance, err := q.GetStockBalance(ctx, db.GetStockBalanceParams{
		CompanyID: companyID, StoreID: m.storeID, CatalogItemID: m.itemID,
		BatchID: batchKey,
	})
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	have := decimal.Zero
	avg := decimal.Zero
	if err == nil {
		have = decVal(balance.QtyOnHand)
		avg = decVal(balance.AvgCost)
	}

	newQty := have.Add(m.quantity)
	if newQty.IsNegative() {
		return errf("insufficient stock: %s on hand, %s requested",
			have.StringFixed(3), m.quantity.Abs().StringFixed(3))
	}

	var unitCost, totalCost, newAvg decimal.Decimal
	if m.isInbound() {
		unitCost = m.unitCost
		totalCost = m.quantity.Mul(m.unitCost)
		if newQty.IsPositive() {
			newAvg = have.Mul(avg).Add(totalCost).Div(newQty)
		}
	} else {
		// Outbound: value at the current weighted average.
		outQty := m.quantity.Abs()
		unitCost = avg
		totalCost = outQty.Mul(avg)
		newAvg = avg
	}

	if err := q.UpsertStockBalance(ctx, db.UpsertStockBalanceParams{
		CompanyID: companyID, StoreID: m.storeID, CatalogItemID: m.itemID,
		BatchID:    batchKey,
		QtyOnHand:  qtyStr(newQty),
		AvgCost:    cost4Str(newAvg),
		StockValue: moneyStr(newQty.Mul(newAvg)),
	}); err != nil {
		return err
	}

	_, err = q.InsertStockLedger(ctx, db.InsertStockLedgerParams{
		CompanyID: companyID, StoreID: m.storeID, LocationID: m.locationID,
		CatalogItemID: m.itemID, BatchID: m.batchID,
		MovementType: m.movementType, Quantity: qtyStr(m.quantity),
		UnitID: m.unitID, UnitCost: cost4Str(unitCost), TotalCost: moneyStr(totalCost),
		AvgCostAfter: cost4Str(newAvg), QtyAfter: qtyStr(newQty),
		ProjectID: m.projectID, SiteID: m.siteID, BudgetLineID: m.budgetLineID,
		TaskID: m.taskID, CostCodeID: m.costCodeID,
		SourceType: m.sourceType, SourceID: m.sourceID,
		Reference: m.reference, ReversalOfID: sql.NullInt64{},
		PostedByUserID: m.postedByUserID,
	})
	return err
}

// postGRNStockReceipt lands accepted GRN quantities into stock. Called inside
// PostGoodsReceipt's transaction: lines already moved PO qty_received; here
// the physical stock moves. Items flagged direct_to_site or not stocked are
// marked on the GRN line and skipped.
func (h *ProjectsHandler) postGRNStockReceipt(ctx context.Context, q *db.Queries,
	scope Scope, grn db.GoodsReceipt, lines []db.ListGoodsReceiptLinesRow) error {

	store, err := h.storeForGRN(ctx, q, scope.CompanyID, grn)
	if err != nil {
		return err
	}
	if store == nil {
		// No store configured: keep inventory_status pending so a later
		// store setup can still receive the stock. Do not fail the GRN.
		return nil
	}

	for _, line := range lines {
		accepted := decVal(line.QuantityAccepted)
		if !accepted.IsPositive() {
			continue
		}
		poLine, err := q.LockPurchaseOrderLine(ctx, db.LockPurchaseOrderLineParams{
			CompanyID: scope.CompanyID, ID: line.PoLineID,
		})
		if err != nil {
			return err
		}
		if !poLine.CatalogItemID.Valid {
			continue // non-catalog line (service, labour) - nothing to stock
		}
		itemID := uint64(poLine.CatalogItemID.Int64)
		setting, err := q.GetItemStockSetting(ctx, db.GetItemStockSettingParams{
			CompanyID: scope.CompanyID, CatalogItemID: itemID, StoreID: sql.NullInt64{},
		})
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == sql.ErrNoRows {
			// No stock setting row: fall back to the catalog flag.
			item, ierr := q.GetCatalogItemByID(ctx, db.GetCatalogItemByIDParams{
				CompanyID: scope.CompanyID, ID: itemID,
			})
			if ierr != nil {
				return ierr
			}
			if !item.IsStocked {
				continue
			}
		} else if !setting.IsStocked || setting.ReceiptMode == "direct_to_site" {
			if err := q.SetGRNLineInventoryStatus(ctx, db.SetGRNLineInventoryStatusParams{
				InventoryStatus: "direct_to_site", CompanyID: scope.CompanyID,
				GrnID: grn.ID, ID: line.ID,
			}); err != nil {
				return err
			}
			continue
		}

		unitCost := decVal(poLine.UnitPrice)
		err = postStockMovement(ctx, q, scope.CompanyID, stockMovement{
			storeID: store.ID, itemID: itemID,
			movementType: "receipt", quantity: accepted,
			unitID: poLine.UnitID, unitCost: unitCost,
			projectID:    sql.NullInt64{Int64: int64(grn.ProjectID.Int64), Valid: grn.ProjectID.Valid},
			siteID:       grn.SiteID,
			budgetLineID: line.BudgetLineID,
			sourceType:   "goods_receipt", sourceID: grn.ID,
			reference:      sql.NullString{String: grn.GrnNumber, Valid: true},
			postedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		if err := q.SetGRNLineInventoryStatus(ctx, db.SetGRNLineInventoryStatusParams{
			InventoryStatus: "stocked", CompanyID: scope.CompanyID,
			GrnID: grn.ID, ID: line.ID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// storeForGRN picks the receiving store: a site store when the GRN names a
// site that has one, otherwise the company default (central first).
func (h *ProjectsHandler) storeForGRN(ctx context.Context, q *db.Queries,
	companyID uint64, grn db.GoodsReceipt) (*db.Store, error) {

	if grn.SiteID.Valid {
		if store, err := q.GetStoreBySiteID(ctx, db.GetStoreBySiteIDParams{
			CompanyID: companyID, SiteID: grn.SiteID,
		}); err == nil {
			return &store, nil
		} else if err != sql.ErrNoRows {
			return nil, err
		}
	}
	store, err := q.GetDefaultStore(ctx, companyID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &store, nil
}
