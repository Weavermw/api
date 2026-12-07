package handlers

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/rbac"
	"github.com/shopspring/decimal"
)

// Stock transfers (doc 4.5): draft -> in_transit -> received. The ledger legs
// post together at receipt - transfer_out at the source store and transfer_in
// at the destination - valued at the source weighted-average cost. A received
// quantity below the dispatched quantity posts the shortfall as an
// adjustment_out so the books stay balanced and the variance is visible.

func (h *ProjectsHandler) stockManager(w http.ResponseWriter, r *http.Request) bool {
	if h.callerHas(r.Context(), rbac.InventoryManageStore) {
		return true
	}
	httpx.WriteForbidden(w, rbac.InventoryManageStore)
	return false
}

// ListStockTransfers GET /v1/stock/transfers?status=
func (h *ProjectsHandler) ListStockTransfers(w http.ResponseWriter, r *http.Request) {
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
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	rows, err := h.q.ListStockTransfers(ctx, db.ListStockTransfersParams{
		CompanyID: scope.CompanyID, Status: status,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock transfers: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountStockTransfers(ctx, db.CountStockTransfersParams{
		CompanyID: scope.CompanyID, Status: status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock transfers: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		PublicID         string  `json:"public_id"`
		TransferNumber   string  `json:"transfer_number"`
		FromStoreCode    string  `json:"from_store_code"`
		FromStoreName    string  `json:"from_store_name"`
		ToStoreCode      string  `json:"to_store_code"`
		ToStoreName      string  `json:"to_store_name"`
		Status           string  `json:"status"`
		TransferDate     string  `json:"transfer_date"`
		DispatchedAt     any     `json:"dispatched_at"`
		ReceivedAt       any     `json:"received_at"`
		DispatchedByName any     `json:"dispatched_by_name"`
		ReceivedByName   any     `json:"received_by_name"`
		LineCount        int64   `json:"line_count"`
		Notes            any     `json:"notes"`
	}
	out := make([]row, 0, len(rows))
	for _, t := range rows {
		out = append(out, row{
			PublicID: publicID(t.PublicID), TransferNumber: t.TransferNumber,
			FromStoreCode: t.FromStoreCode, FromStoreName: t.FromStoreName,
			ToStoreCode: t.ToStoreCode, ToStoreName: t.ToStoreName,
			Status: t.Status, TransferDate: t.TransferDate.Format("2006-01-02"),
			DispatchedAt: nullTimeStr(t.DispatchedAt), ReceivedAt: nullTimeStr(t.ReceivedAt),
			DispatchedByName: strOrNil(t.DispatchedByName), ReceivedByName: strOrNil(t.ReceivedByName),
			LineCount: t.LineCount, Notes: nullStr(t.Notes),
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"transfers": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetStockTransfer GET /v1/stock/transfers/{public_id}
func (h *ProjectsHandler) GetStockTransfer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	tr, err := h.q.GetStockTransferByPublicID(ctx, db.GetStockTransferByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		httpx.WriteNotFound(w, "stock transfer")
		return
	}
	lines, err := h.q.ListStockTransferLines(ctx, db.ListStockTransferLinesParams{
		CompanyID: scope.CompanyID, TransferID: tr.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock transfers: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type line struct {
		ID          uint64 `json:"id"`
		ItemCode    string `json:"item_code"`
		ItemName    string `json:"item_name"`
		Quantity    string `json:"quantity"`
		UnitCode    string `json:"unit_code"`
		QtyReceived any    `json:"qty_received"`
		Note        any    `json:"note"`
	}
	out := make([]line, 0, len(lines))
	for _, l := range lines {
		out = append(out, line{
			ID: l.ID, ItemCode: l.ItemCode, ItemName: l.ItemName,
			Quantity: l.Quantity, UnitCode: l.UnitCode,
			QtyReceived: nullStr(l.QtyReceived), Note: nullStr(l.Note),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"transfer": map[string]any{
			"public_id":        publicID(tr.PublicID),
			"transfer_number":  tr.TransferNumber,
			"from_store_id":    tr.FromStoreID,
			"to_store_id":      tr.ToStoreID,
			"status":           tr.Status,
			"transfer_date":    tr.TransferDate.Format("2006-01-02"),
			"dispatched_at":    nullTimeStr(tr.DispatchedAt),
			"received_at":      nullTimeStr(tr.ReceivedAt),
			"notes":            nullStr(tr.Notes),
			"created_at":       tr.CreatedAt.Format(time.RFC3339),
		},
		"lines": out,
	})
}

// CreateStockTransfer POST /v1/stock/transfers
// {from_store_public_id,to_store_public_id,transfer_date?,notes?,lines:[{catalog_item_public_id,quantity,unit_public_id?,note?}]}
func (h *ProjectsHandler) CreateStockTransfer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.stockManager(w, r) {
		return
	}
	var req struct {
		FromStorePublicID string `json:"from_store_public_id"`
		ToStorePublicID   string `json:"to_store_public_id"`
		TransferDate      string `json:"transfer_date"`
		Notes             string `json:"notes"`
		Lines             []struct {
			CatalogItemPublicID string `json:"catalog_item_public_id"`
			Quantity            string `json:"quantity"`
			UnitPublicID        string `json:"unit_public_id"`
			Note                string `json:"note"`
		} `json:"lines"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	fromStore, problem := h.resolveStoreByPublic(ctx, scope, req.FromStorePublicID)
	if problem != "" {
		httpx.WriteBadRequest(w, "from store: "+problem)
		return
	}
	toStore, problem := h.resolveStoreByPublic(ctx, scope, req.ToStorePublicID)
	if problem != "" {
		httpx.WriteBadRequest(w, "to store: "+problem)
		return
	}
	if fromStore.ID == toStore.ID {
		httpx.WriteBadRequest(w, "from and to stores must differ")
		return
	}
	transferDate := time.Now()
	if d := strings.TrimSpace(req.TransferDate); d != "" {
		parsed, err := time.Parse("2006-01-02", d)
		if err != nil {
			httpx.WriteBadRequest(w, "transfer_date must be YYYY-MM-DD")
			return
		}
		transferDate = parsed
	}
	if len(req.Lines) == 0 {
		httpx.WriteBadRequest(w, "at least one line is required")
		return
	}

	type resolved struct {
		itemID uint64
		qty    decimal.Decimal
		unitID uint64
		note   sql.NullString
	}
	lines := make([]resolved, 0, len(req.Lines))
	for i, in := range req.Lines {
		ib, ok := parsePublicIDValue(in.CatalogItemPublicID)
		if !ok {
			httpx.WriteBadRequest(w, "line "+itoa(i+1)+": catalog_item_public_id is required")
			return
		}
		item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: ib,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "line "+itoa(i+1)+": item is not known")
			return
		}
		qty := decVal(in.Quantity)
		if !qty.IsPositive() {
			httpx.WriteBadRequest(w, "line "+itoa(i+1)+": quantity must be positive")
			return
		}
		unitID := item.UnitID
		if raw := strings.TrimSpace(in.UnitPublicID); raw != "" {
			ub, ok := parsePublicIDValue(raw)
			if !ok {
				httpx.WriteBadRequest(w, "line "+itoa(i+1)+": unit_public_id is not a public id")
				return
			}
			unit, err := h.q.GetUnitByPublicID(ctx, ub)
			if err != nil {
				httpx.WriteBadRequest(w, "line "+itoa(i+1)+": unit is not known")
				return
			}
			unitID = unit.ID
		}
		lines = append(lines, resolved{itemID: item.ID, qty: qty, unitID: unitID,
			note: ns(strings.TrimSpace(in.Note))})
	}

	buf, _ := db.NewPublicID()
	var transferNumber string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		num, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesTRF, "")
		if err != nil {
			return err
		}
		transferNumber = num
		res, err := q.CreateStockTransfer(ctx, db.CreateStockTransferParams{
			PublicID: buf, CompanyID: scope.CompanyID, TransferNumber: num,
			FromStoreID: fromStore.ID, ToStoreID: toStore.ID,
			TransferDate: transferDate, Notes: ns(req.Notes),
		})
		if err != nil {
			return err
		}
		transferID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for _, l := range lines {
			if _, err := q.AddStockTransferLine(ctx, db.AddStockTransferLineParams{
				CompanyID: scope.CompanyID, TransferID: uint64(transferID),
				CatalogItemID: l.itemID, Quantity: qtyStr(l.qty),
				UnitID: l.unitID, Note: l.note,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "stock transfer: create failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"public_id":       publicID(buf),
		"transfer_number": transferNumber,
	})
}

// DispatchStockTransfer POST /v1/stock/transfers/{public_id}/dispatch
func (h *ProjectsHandler) DispatchStockTransfer(w http.ResponseWriter, r *http.Request) {
	h.transitionStockTransfer(w, r, "dispatch")
}

// ReceiveStockTransfer POST /v1/stock/transfers/{public_id}/receive
// {lines:[{id, qty_received}]} - omit lines to receive full quantities.
func (h *ProjectsHandler) ReceiveStockTransfer(w http.ResponseWriter, r *http.Request) {
	h.transitionStockTransfer(w, r, "receive")
}

// CancelStockTransfer POST /v1/stock/transfers/{public_id}/cancel
func (h *ProjectsHandler) CancelStockTransfer(w http.ResponseWriter, r *http.Request) {
	h.transitionStockTransfer(w, r, "cancel")
}

func (h *ProjectsHandler) transitionStockTransfer(w http.ResponseWriter, r *http.Request, action string) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.stockManager(w, r) {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	tr, err := h.q.GetStockTransferByPublicID(ctx, db.GetStockTransferByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		httpx.WriteNotFound(w, "stock transfer")
		return
	}

	if action == "receive" {
		var req struct {
			Lines []struct {
				ID          uint64 `json:"id"`
				QtyReceived string `json:"qty_received"`
			} `json:"lines"`
		}
		// Body is optional; an empty body means receive full quantities.
		if !decodeBody(w, r, &req) {
			return
		}
		received := map[uint64]decimal.Decimal{}
		for _, in := range req.Lines {
			q := decVal(in.QtyReceived)
			if q.IsNegative() {
				httpx.WriteBadRequest(w, "qty_received must not be negative")
				return
			}
			received[in.ID] = q
		}

		err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
			trNow, err := q.GetStockTransferByID(ctx, db.GetStockTransferByIDParams{
				CompanyID: scope.CompanyID, ID: tr.ID,
			})
			if err != nil {
				return err
			}
			if trNow.Status != "in_transit" {
				return errf("transfer must be in transit to receive (status %s)", trNow.Status)
			}
			lines, err := q.ListStockTransferLines(ctx, db.ListStockTransferLinesParams{
				CompanyID: scope.CompanyID, TransferID: tr.ID,
			})
			if err != nil {
				return err
			}
			ref := ns(trNow.TransferNumber)
			for _, l := range lines {
				sent := decVal(l.Quantity)
				recv, overridden := received[l.ID]
				if !overridden {
					recv = sent
				}
				if recv.GreaterThan(sent) {
					return errf("line %d: received quantity exceeds dispatched", l.ID)
				}
				// Source average cost before the outbound leg.
				avg := decimal.Zero
				if bal, err := q.GetStockBalance(ctx, db.GetStockBalanceParams{
					CompanyID: scope.CompanyID, StoreID: trNow.FromStoreID,
					CatalogItemID: l.CatalogItemID, BatchID: 0,
				}); err == nil {
					avg = decVal(bal.AvgCost)
				}
				if recv.IsPositive() {
					if err := postStockMovement(ctx, q, scope.CompanyID, stockMovement{
						storeID: trNow.FromStoreID, itemID: l.CatalogItemID,
						movementType: "transfer_out", quantity: recv.Neg(),
						unitID: l.UnitID, projectID: sql.NullInt64{},
						sourceType: "stock_transfer", sourceID: trNow.ID,
						reference: ref, postedByUserID: scope.UserID,
					}); err != nil {
						return err
					}
					if err := postStockMovement(ctx, q, scope.CompanyID, stockMovement{
						storeID: trNow.ToStoreID, itemID: l.CatalogItemID,
						movementType: "transfer_in", quantity: recv,
						unitID: l.UnitID, unitCost: avg,
						sourceType: "stock_transfer", sourceID: trNow.ID,
						reference: ref, postedByUserID: scope.UserID,
					}); err != nil {
						return err
					}
				}
				if err := q.UpdateStockTransferLineReceived(ctx, db.UpdateStockTransferLineReceivedParams{
					QtyReceived: ns(recv.StringFixed(3)),
					CompanyID: scope.CompanyID, ID: l.ID,
				}); err != nil {
					return err
				}
				// Short-ship: the difference left the books at source value.
				short := sent.Sub(recv)
				if short.IsPositive() {
					if err := postStockMovement(ctx, q, scope.CompanyID, stockMovement{
						storeID: trNow.FromStoreID, itemID: l.CatalogItemID,
						movementType: "adjustment_out", quantity: short.Neg(),
						unitID: l.UnitID,
						sourceType: "stock_transfer", sourceID: trNow.ID,
						reference: ns("short-ship " + trNow.TransferNumber),
						postedByUserID: scope.UserID,
					}); err != nil {
						return err
					}
				}
			}
			return q.UpdateStockTransferReceived(ctx, db.UpdateStockTransferReceivedParams{
				ReceivedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
				CompanyID: scope.CompanyID, ID: tr.ID,
			})
		})
		if err != nil {
			var ue *boqUserError
			if errors.As(err, &ue) {
				httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
				return
			}
			slog.ErrorContext(ctx, "stock transfer: receive failed", "error", err)
			httpx.WriteInternalError(w)
			return
		}
		httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "received"})
		return
	}

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		trNow, err := q.GetStockTransferByID(ctx, db.GetStockTransferByIDParams{
			CompanyID: scope.CompanyID, ID: tr.ID,
		})
		if err != nil {
			return err
		}
		switch action {
		case "dispatch":
			if trNow.Status != "draft" {
				return errf("only a draft transfer can be dispatched")
			}
			return q.UpdateStockTransferDispatch(ctx, db.UpdateStockTransferDispatchParams{
				DispatchedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
				CompanyID: scope.CompanyID, ID: tr.ID,
			})
		case "cancel":
			if trNow.Status != "draft" {
				return errf("only a draft transfer can be cancelled")
			}
			return q.UpdateStockTransferCancelled(ctx, db.UpdateStockTransferCancelledParams{
				CompanyID: scope.CompanyID, ID: tr.ID,
			})
		}
		return errf("unknown action")
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "stock transfer: "+action+" failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": action + "ed"})
}

// --- Stocktakes ----------------------------------------------------------------

// ListStocktakes GET /v1/stock/stocktakes?status=
func (h *ProjectsHandler) ListStocktakes(w http.ResponseWriter, r *http.Request) {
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
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	rows, err := h.q.ListStocktakes(ctx, db.ListStocktakesParams{
		CompanyID: scope.CompanyID, Status: status,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "stocktakes: list failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountStocktakes(ctx, db.CountStocktakesParams{
		CompanyID: scope.CompanyID, Status: status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "stocktakes: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type row struct {
		PublicID         string `json:"public_id"`
		StocktakeNumber  string `json:"stocktake_number"`
		StoreCode        string `json:"store_code"`
		StoreName        string `json:"store_name"`
		Status           string `json:"status"`
		PlannedDate      string `json:"planned_date"`
		CountedAt        any    `json:"counted_at"`
		PostedAt         any    `json:"posted_at"`
		CountedByName    any    `json:"counted_by_name"`
		Notes            any    `json:"notes"`
	}
	out := make([]row, 0, len(rows))
	for _, s := range rows {
		out = append(out, row{
			PublicID: publicID(s.PublicID), StocktakeNumber: s.StocktakeNumber,
			StoreCode: s.StoreCode, StoreName: s.StoreName,
			Status: s.Status, PlannedDate: s.PlannedDate.Format("2006-01-02"),
			CountedAt: nullTimeStr(s.CountedAt), PostedAt: nullTimeStr(s.PostedAt),
			CountedByName: strOrNil(s.CountedByName), Notes: nullStr(s.Notes),
		})
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"stocktakes": out},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// GetStocktake GET /v1/stock/stocktakes/{public_id} - header + lines.
func (h *ProjectsHandler) GetStocktake(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	st, err := h.q.GetStocktakeByPublicID(ctx, db.GetStocktakeByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		httpx.WriteNotFound(w, "stocktake")
		return
	}
	lines, err := h.q.ListStocktakeLines(ctx, db.ListStocktakeLinesParams{
		CompanyID: scope.CompanyID, StocktakeID: st.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "stocktakes: lines failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type line struct {
		ID            uint64 `json:"id"`
		CatalogItemID string `json:"catalog_item_public_id"`
		ItemCode      string `json:"item_code"`
		ItemName      string `json:"item_name"`
		UnitCode      string `json:"unit_code"`
		SystemQty     string `json:"system_qty"`
		CountedQty    any    `json:"counted_qty"`
		Variance      any    `json:"variance"`
	}
	out := make([]line, 0, len(lines))
	for _, l := range lines {
		var variance any
		if l.CountedQty.Valid {
			v := decVal(l.CountedQty.String).Sub(decVal(l.SystemQty))
			variance = qtyStr(v)
		}
		itemPub := publicID(l.ItemPublicID)
		out = append(out, line{
			ID: l.ID, CatalogItemID: itemPub,
			ItemCode: l.ItemCode, ItemName: l.ItemName, UnitCode: l.UnitCode,
			SystemQty: l.SystemQty, CountedQty: nullStr(l.CountedQty), Variance: variance,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"stocktake": map[string]any{
			"public_id":        publicID(st.PublicID),
			"stocktake_number": st.StocktakeNumber,
			"store_id":         st.StoreID,
			"status":           st.Status,
			"planned_date":     st.PlannedDate.Format("2006-01-02"),
			"counted_at":       nullTimeStr(st.CountedAt),
			"posted_at":        nullTimeStr(st.PostedAt),
			"notes":            nullStr(st.Notes),
		},
		"lines": out,
	})
}

// CreateStocktake POST /v1/stock/stocktakes
// {store_public_id, planned_date?, notes?} - snapshots current balances as lines.
func (h *ProjectsHandler) CreateStocktake(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.stockManager(w, r) {
		return
	}
	var req struct {
		StorePublicID string `json:"store_public_id"`
		PlannedDate   string `json:"planned_date"`
		Notes         string `json:"notes"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	store, problem := h.resolveStoreByPublic(ctx, scope, req.StorePublicID)
	if problem != "" {
		httpx.WriteBadRequest(w, problem)
		return
	}
	planned := time.Now()
	if d := strings.TrimSpace(req.PlannedDate); d != "" {
		parsed, err := time.Parse("2006-01-02", d)
		if err != nil {
			httpx.WriteBadRequest(w, "planned_date must be YYYY-MM-DD")
			return
		}
		planned = parsed
	}

	balances, err := h.q.ListStockBalancesForStore(ctx, db.ListStockBalancesForStoreParams{
		CompanyID: scope.CompanyID, StoreID: store.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "stocktakes: balances failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if len(balances) == 0 {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "the store has no stock to count")
		return
	}

	buf, _ := db.NewPublicID()
	var stocktakeNumber string
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		num, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesSTK, "")
		if err != nil {
			return err
		}
		stocktakeNumber = num
		res, err := q.CreateStocktake(ctx, db.CreateStocktakeParams{
			PublicID: buf, CompanyID: scope.CompanyID, StocktakeNumber: num,
			StoreID: store.ID, PlannedDate: planned, Notes: ns(req.Notes),
		})
		if err != nil {
			return err
		}
		stkID, err := res.LastInsertId()
		if err != nil {
			return err
		}
		for _, b := range balances {
			if _, err := q.AddStocktakeLine(ctx, db.AddStocktakeLineParams{
				CompanyID: scope.CompanyID, StocktakeID: uint64(stkID),
				CatalogItemID: b.CatalogItemID,
				UnitID:        b.UnitID,
				SystemQty:     sqlDecimal(b.QtyOnHand),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		slog.ErrorContext(ctx, "stocktakes: create failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"public_id":        publicID(buf),
		"stocktake_number": stocktakeNumber,
		"lines":            len(balances),
	})
}

// RecordStocktakeCount POST /v1/stock/stocktakes/{public_id}/count
// {counts:[{catalog_item_public_id, counted_qty}]} - records physical counts.
func (h *ProjectsHandler) RecordStocktakeCount(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.stockManager(w, r) {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	st, err := h.q.GetStocktakeByPublicID(ctx, db.GetStocktakeByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		httpx.WriteNotFound(w, "stocktake")
		return
	}
	if st.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "counts can only be recorded while the stocktake is a draft")
		return
	}
	var req struct {
		Counts []struct {
			CatalogItemPublicID string `json:"catalog_item_public_id"`
			CountedQty          string `json:"counted_qty"`
		} `json:"counts"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	type counted struct {
		itemID uint64
		qty    decimal.Decimal
	}
	counts := make([]counted, 0, len(req.Counts))
	for i, in := range req.Counts {
		ib, ok := parsePublicIDValue(in.CatalogItemPublicID)
		if !ok {
			httpx.WriteBadRequest(w, "count "+itoa(i+1)+": catalog_item_public_id is required")
			return
		}
		item, err := h.q.GetCatalogItemByPublicID(ctx, db.GetCatalogItemByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: ib,
		})
		if err != nil {
			httpx.WriteBadRequest(w, "count "+itoa(i+1)+": item is not known")
			return
		}
		qty := decVal(in.CountedQty)
		if qty.IsNegative() {
			httpx.WriteBadRequest(w, "count "+itoa(i+1)+": counted_qty must not be negative")
			return
		}
		counts = append(counts, counted{itemID: item.ID, qty: qty})
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		for _, c := range counts {
			if err := q.SetStocktakeLineCounted(ctx, db.SetStocktakeLineCountedParams{
				CountedQty:    ns(c.qty.StringFixed(3)),
				CompanyID:     scope.CompanyID,
				StocktakeID:   st.ID,
				CatalogItemID: c.itemID,
			}); err != nil {
				return err
			}
		}
		return q.UpdateStocktakeCounted(ctx, db.UpdateStocktakeCountedParams{
			CountedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			CompanyID: scope.CompanyID, ID: st.ID,
		})
	})
	if err != nil {
		slog.ErrorContext(ctx, "stocktakes: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "counted"})
}

// PostStocktake POST /v1/stock/stocktakes/{public_id}/post - posts variances.
func (h *ProjectsHandler) PostStocktake(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.stockManager(w, r) {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	if _, err := h.q.GetStocktakeByPublicID(ctx, db.GetStocktakeByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	}); err != nil {
		httpx.WriteNotFound(w, "stocktake")
		return
	}

	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		stNow, err := q.GetStocktakeByPublicID(ctx, db.GetStocktakeByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			return err
		}
		if stNow.Status != "counted" {
			return errf("stocktake must be counted before posting (status %s)", stNow.Status)
		}
		lines, err := q.ListStocktakeLines(ctx, db.ListStocktakeLinesParams{
			CompanyID: scope.CompanyID, StocktakeID: stNow.ID,
		})
		if err != nil {
			return err
		}
		for _, l := range lines {
			if !l.CountedQty.Valid {
				return errf("line %d (%s) has no counted quantity", l.ID, l.ItemCode)
			}
			variance := decVal(l.CountedQty.String).Sub(decVal(l.SystemQty))
			if variance.IsZero() {
				continue
			}
			movementType := "adjustment_in"
			qty := variance
			var unitCost decimal.Decimal
			if variance.IsNegative() {
				movementType = "adjustment_out"
				qty = variance.Neg()
			} else if bal, err := q.GetStockBalance(ctx, db.GetStockBalanceParams{
				CompanyID: scope.CompanyID, StoreID: stNow.StoreID,
				CatalogItemID: l.CatalogItemID, BatchID: 0,
			}); err == nil {
				unitCost = decVal(bal.AvgCost)
			}
			if err := postStockMovement(ctx, q, scope.CompanyID, stockMovement{
				storeID: stNow.StoreID, itemID: l.CatalogItemID,
				movementType: movementType, quantity: signedQty(movementType, qty),
				unitID: l.UnitID, unitCost: unitCost,
				sourceType: "stocktake", sourceID: stNow.ID,
				reference:      ns(stNow.StocktakeNumber),
				postedByUserID: scope.UserID,
			}); err != nil {
				return err
			}
		}
		return q.UpdateStocktakePosted(ctx, db.UpdateStocktakePostedParams{
			PostedByUserID: sql.NullInt64{Int64: int64(scope.UserID), Valid: true},
			CompanyID: scope.CompanyID, ID: stNow.ID,
		})
	})
	if err != nil {
		var ue *boqUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusUnprocessableEntity, ue.Error())
			return
		}
		slog.ErrorContext(ctx, "stocktakes: post failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "posted"})
}

// CancelStocktake POST /v1/stock/stocktakes/{public_id}/cancel
func (h *ProjectsHandler) CancelStocktake(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok || !h.stockManager(w, r) {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	st, err := h.q.GetStocktakeByPublicID(ctx, db.GetStocktakeByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		httpx.WriteNotFound(w, "stocktake")
		return
	}
	if err := h.q.UpdateStocktakeCancelled(ctx, db.UpdateStocktakeCancelledParams{
		CompanyID: scope.CompanyID, ID: st.ID,
	}); err != nil {
		slog.ErrorContext(ctx, "stocktakes: cancel failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "cancelled"})
}

func signedQty(movementType string, qty decimal.Decimal) decimal.Decimal {
	if movementType == "adjustment_out" {
		return qty.Neg()
	}
	return qty
}

func nullTimeStr(t sql.NullTime) any {
	if !t.Valid {
		return nil
	}
	return t.Time.Format(time.RFC3339)
}
