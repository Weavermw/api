package handlers

// Fleet management: the vehicle register and the fuel/maintenance expense logs
// that run against it. Both log types are purchases, so they travel the same
// path as every other spend - a recorder writes a draft, submits it into the
// approval engine, and approval enqueues the finance posting event. Nothing
// here posts a journal directly; the posting rules configured in Settings ->
// Posting Rules decide which accounts the money moves between.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/shopspring/decimal"
)

// Audit actions the fleet module writes.
const (
	ActionFleetVehicleCreate    = "fleet.vehicle.create"
	ActionFleetVehicleUpdate    = "fleet.vehicle.update"
	ActionFleetFuelCreate       = "fleet.fuel_log.create"
	ActionFleetFuelSubmit       = "fleet.fuel_log.submit"
	ActionFleetFuelDelete       = "fleet.fuel_log.delete"
	ActionFleetMaintenanceCreate = "fleet.maintenance_log.create"
	ActionFleetMaintenanceSubmit = "fleet.maintenance_log.submit"
	ActionFleetMaintenanceDelete = "fleet.maintenance_log.delete"
)

var (
	fleetFuelTypes        = map[string]bool{"petrol": true, "diesel": true, "electric": true, "hybrid": true, "other": true}
	fleetVehicleStatuses  = map[string]bool{"active": true, "maintenance": true, "retired": true}
	fleetMaintenanceTypes = map[string]bool{"service": true, "repair": true, "tyres": true, "inspection": true, "other": true}
)

// fleetUserError carries a message the API may show verbatim (validation that
// only makes sense against live data, like the odometer floor).
type fleetUserError struct{ msg string }

func (e *fleetUserError) Error() string { return e.msg }

var errFleetLogNotDraft = errors.New("only a draft log can be changed or deleted")

// --- request bodies ---------------------------------------------------------

type fleetVehicleRequest struct {
	RegistrationNumber    string  `json:"registration_number"`
	Make                  *string `json:"make"`
	Model                 *string `json:"model"`
	Year                  *int    `json:"year"`
	Color                 *string `json:"color"`
	FuelType              *string `json:"fuel_type"`
	TankCapacityLitres    *string `json:"tank_capacity_litres"`
	OdometerKm            *string `json:"odometer_km"`
	DriverEmployeeID      *string `json:"driver_employee_id"`
	Status                *string `json:"status"`
	PurchaseDate          *string `json:"purchase_date"`
	PurchaseCost          *string `json:"purchase_cost"`
	Notes                 *string `json:"notes"`
}

type fleetFuelLogRequest struct {
	VehicleID     string  `json:"vehicle_id"`
	LogDate       string  `json:"log_date"`
	OdometerKm    string  `json:"odometer_km"`
	Litres        string  `json:"litres"`
	PricePerLitre string  `json:"price_per_litre"`
	StationName   *string `json:"station_name"`
	ReceiptRef    *string `json:"receipt_ref"`
	Notes         *string `json:"notes"`
}

type fleetMaintenanceLogRequest struct {
	VehicleID       string  `json:"vehicle_id"`
	LogDate         string  `json:"log_date"`
	MaintenanceType string  `json:"maintenance_type"`
	Description     string  `json:"description"`
	Cost            string  `json:"cost"`
	GarageName      *string `json:"garage_name"`
	InvoiceRef      *string `json:"invoice_ref"`
	OdometerKm      *string `json:"odometer_km"`
	Notes           *string `json:"notes"`
}

// --- JSON views -------------------------------------------------------------

func fleetVehicleJSON(v db.Vehicle, driverPublicID sql.NullString, driverName string) map[string]any {
	return map[string]any{
		"id":                    publicID(v.PublicID),
		"registration_number":   v.RegistrationNumber,
		"make":                  nullStr(v.Make),
		"model":                 nullStr(v.Model),
		"year":                  v.Year,
		"color":                 nullStr(v.Color),
		"fuel_type":             v.FuelType,
		"tank_capacity_litres":  nullStr(v.TankCapacityLitres),
		"current_odometer_km":   v.CurrentOdometerKm,
		"driver_employee_id":    nullPublicID(driverPublicID),
		"driver_name":           driverName,
		"status":                v.Status,
		"purchase_date":         nullDateOnly(v.PurchaseDate),
		"purchase_cost":         nullStr(v.PurchaseCost),
		"notes":                 nullStr(v.Notes),
		"created_at":            v.CreatedAt,
		"updated_at":            v.UpdatedAt,
	}
}

func fleetFuelLogJSON(f db.VehicleFuelLog, vehicleReg string, vehiclePublic []byte, approvalRequestPublicID sql.NullString) map[string]any {
	return map[string]any{
		"id":                     publicID(f.PublicID),
		"log_number":             f.LogNumber,
		"vehicle_id":             publicID(vehiclePublic),
		"vehicle_registration":   vehicleReg,
		"log_date":               f.LogDate.Format("2006-01-02"),
		"odometer_km":            f.OdometerKm,
		"litres":                 f.Litres,
		"price_per_litre":        f.PricePerLitre,
		"total_cost":             f.TotalCost,
		"distance_since_last_km": nullStr(f.DistanceSinceLastKm),
		"litres_per_100km":       nullStr(f.LitresPer100km),
		"station_name":           nullStr(f.StationName),
		"receipt_ref":            nullStr(f.ReceiptRef),
		"notes":                  nullStr(f.Notes),
		"status":                 f.Status,
		"approval_request_id":    nullPublicID(approvalRequestPublicID),
		"resolution":             nullStr(f.Resolution),
		"submitted_at":           nullTimeRFC3339(f.SubmittedAt),
		"resolved_at":            nullTimeRFC3339(f.ResolvedAt),
		"created_at":             f.CreatedAt,
	}
}

func fleetMaintenanceLogJSON(m db.VehicleMaintenanceLog, vehicleReg string, vehiclePublic []byte, approvalRequestPublicID sql.NullString) map[string]any {
	return map[string]any{
		"id":                   publicID(m.PublicID),
		"log_number":           m.LogNumber,
		"vehicle_id":           publicID(vehiclePublic),
		"vehicle_registration": vehicleReg,
		"log_date":             m.LogDate.Format("2006-01-02"),
		"maintenance_type":     m.MaintenanceType,
		"description":          m.Description,
		"cost":                 m.Cost,
		"garage_name":          nullStr(m.GarageName),
		"invoice_ref":          nullStr(m.InvoiceRef),
		"odometer_km":          nullStr(m.OdometerKm),
		"notes":                nullStr(m.Notes),
		"status":               m.Status,
		"approval_request_id":  nullPublicID(approvalRequestPublicID),
		"resolution":           nullStr(m.Resolution),
		"submitted_at":         nullTimeRFC3339(m.SubmittedAt),
		"resolved_at":          nullTimeRFC3339(m.ResolvedAt),
		"created_at":           m.CreatedAt,
	}
}

// The joined list/get queries return flattened row structs rather than the
// bare models; these converters rebuild the model so the JSON views stay
// single-sourced.

func vehicleModelFromListRow(r db.ListVehiclesRow) db.Vehicle {
	return db.Vehicle{
		ID: r.ID, PublicID: r.PublicID, CompanyID: r.CompanyID,
		RegistrationNumber: r.RegistrationNumber, Make: r.Make, Model: r.Model,
		Year: r.Year, Color: r.Color, FuelType: r.FuelType,
		TankCapacityLitres: r.TankCapacityLitres, CurrentOdometerKm: r.CurrentOdometerKm,
		AssignedDriverEmployeeID: r.AssignedDriverEmployeeID, Status: r.Status,
		PurchaseDate: r.PurchaseDate, PurchaseCost: r.PurchaseCost, Notes: r.Notes,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, DeletedAt: r.DeletedAt,
	}
}

func vehicleModelFromGetRow(r db.GetVehicleByPublicIDRow) db.Vehicle {
	return db.Vehicle{
		ID: r.ID, PublicID: r.PublicID, CompanyID: r.CompanyID,
		RegistrationNumber: r.RegistrationNumber, Make: r.Make, Model: r.Model,
		Year: r.Year, Color: r.Color, FuelType: r.FuelType,
		TankCapacityLitres: r.TankCapacityLitres, CurrentOdometerKm: r.CurrentOdometerKm,
		AssignedDriverEmployeeID: r.AssignedDriverEmployeeID, Status: r.Status,
		PurchaseDate: r.PurchaseDate, PurchaseCost: r.PurchaseCost, Notes: r.Notes,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, DeletedAt: r.DeletedAt,
	}
}

func fuelLogModelFromListRow(r db.ListFuelLogsRow) db.VehicleFuelLog {
	return db.VehicleFuelLog{
		ID: r.ID, PublicID: r.PublicID, CompanyID: r.CompanyID, VehicleID: r.VehicleID,
		LogNumber: r.LogNumber, LogDate: r.LogDate, OdometerKm: r.OdometerKm,
		Litres: r.Litres, PricePerLitre: r.PricePerLitre, TotalCost: r.TotalCost,
		DistanceSinceLastKm: r.DistanceSinceLastKm, LitresPer100km: r.LitresPer100km,
		StationName: r.StationName, ReceiptRef: r.ReceiptRef, Notes: r.Notes,
		Status: r.Status, ApprovalRequestID: r.ApprovalRequestID,
		Resolution: r.Resolution, RecordedByUserID: r.RecordedByUserID,
		ResolvedByUserID: r.ResolvedByUserID, SubmittedAt: r.SubmittedAt,
		ResolvedAt: r.ResolvedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func fuelLogModelFromGetRow(r db.GetFuelLogByPublicIDRow) db.VehicleFuelLog {
	return db.VehicleFuelLog{
		ID: r.ID, PublicID: r.PublicID, CompanyID: r.CompanyID, VehicleID: r.VehicleID,
		LogNumber: r.LogNumber, LogDate: r.LogDate, OdometerKm: r.OdometerKm,
		Litres: r.Litres, PricePerLitre: r.PricePerLitre, TotalCost: r.TotalCost,
		DistanceSinceLastKm: r.DistanceSinceLastKm, LitresPer100km: r.LitresPer100km,
		StationName: r.StationName, ReceiptRef: r.ReceiptRef, Notes: r.Notes,
		Status: r.Status, ApprovalRequestID: r.ApprovalRequestID,
		Resolution: r.Resolution, RecordedByUserID: r.RecordedByUserID,
		ResolvedByUserID: r.ResolvedByUserID, SubmittedAt: r.SubmittedAt,
		ResolvedAt: r.ResolvedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func maintenanceLogModelFromListRow(r db.ListMaintenanceLogsRow) db.VehicleMaintenanceLog {
	return db.VehicleMaintenanceLog{
		ID: r.ID, PublicID: r.PublicID, CompanyID: r.CompanyID, VehicleID: r.VehicleID,
		LogNumber: r.LogNumber, LogDate: r.LogDate, MaintenanceType: r.MaintenanceType,
		Description: r.Description, Cost: r.Cost, GarageName: r.GarageName,
		InvoiceRef: r.InvoiceRef, OdometerKm: r.OdometerKm, Notes: r.Notes,
		Status: r.Status, ApprovalRequestID: r.ApprovalRequestID,
		Resolution: r.Resolution, RecordedByUserID: r.RecordedByUserID,
		ResolvedByUserID: r.ResolvedByUserID, SubmittedAt: r.SubmittedAt,
		ResolvedAt: r.ResolvedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

func maintenanceLogModelFromGetRow(r db.GetMaintenanceLogByPublicIDRow) db.VehicleMaintenanceLog {
	return db.VehicleMaintenanceLog{
		ID: r.ID, PublicID: r.PublicID, CompanyID: r.CompanyID, VehicleID: r.VehicleID,
		LogNumber: r.LogNumber, LogDate: r.LogDate, MaintenanceType: r.MaintenanceType,
		Description: r.Description, Cost: r.Cost, GarageName: r.GarageName,
		InvoiceRef: r.InvoiceRef, OdometerKm: r.OdometerKm, Notes: r.Notes,
		Status: r.Status, ApprovalRequestID: r.ApprovalRequestID,
		Resolution: r.Resolution, RecordedByUserID: r.RecordedByUserID,
		ResolvedByUserID: r.ResolvedByUserID, SubmittedAt: r.SubmittedAt,
		ResolvedAt: r.ResolvedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// --- small parsing helpers --------------------------------------------------

func fleetParseDate(raw string) (time.Time, error) {
	return time.Parse("2006-01-02", strings.TrimSpace(raw))
}

func fleetParseDecimal(raw string, field string) (decimal.Decimal, error) {
	d, err := decimal.NewFromString(strings.TrimSpace(raw))
	if err != nil {
		return decimal.Zero, fmt.Errorf("%s must be a number", field)
	}
	return d, nil
}

func fleetOptStr(p *string) sql.NullString {
	if p == nil {
		return sql.NullString{}
	}
	s := strings.TrimSpace(*p)
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func fleetNullDate(raw *string) (sql.NullTime, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return sql.NullTime{}, nil
	}
	t, err := fleetParseDate(*raw)
	if err != nil {
		return sql.NullTime{}, errors.New("purchase_date must be YYYY-MM-DD")
	}
	return sql.NullTime{Time: t, Valid: true}, nil
}

// fleetResolveVehicle turns the public id the API speaks into the internal id,
// and refuses retired vehicles for new logs.
func (h *ProjectsHandler) fleetResolveVehicle(ctx context.Context, companyID uint64, publicIDRaw string, forLog bool) (db.Vehicle, error) {
	idBytes, ok := parsePublicIDBytes(publicIDRaw)
	if !ok {
		return db.Vehicle{}, errors.New("vehicle_id is invalid")
	}
	vehicle, err := h.q.GetVehicleByPublicID(ctx, db.GetVehicleByPublicIDParams{
		CompanyID: companyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return db.Vehicle{}, errors.New("vehicle does not exist")
		}
		return db.Vehicle{}, err
	}
	model := vehicleModelFromGetRow(vehicle)
	if forLog && model.Status == "retired" {
		return db.Vehicle{}, errors.New("cannot log expenses against a retired vehicle")
	}
	return model, nil
}

// fleetResolveDriver maps the employee public id to the internal id, or NULL.
func (h *ProjectsHandler) fleetResolveDriver(ctx context.Context, companyID uint64, raw *string) (sql.NullInt64, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return sql.NullInt64{}, nil
	}
	idBytes, ok := parsePublicIDBytes(*raw)
	if !ok {
		return sql.NullInt64{}, errors.New("driver_employee_id is invalid")
	}
	emp, err := h.q.GetEmployeeRecordByPublicID(ctx, db.GetEmployeeRecordByPublicIDParams{
		CompanyID: companyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return sql.NullInt64{}, errors.New("driver employee does not exist")
		}
		return sql.NullInt64{}, err
	}
	return sql.NullInt64{Int64: int64(emp.ID), Valid: true}, nil
}

// --- vehicles ----------------------------------------------------------------

// ListVehicles GET /v1/fleet/vehicles?status=&q=
func (h *ProjectsHandler) ListVehicles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListVehicles(ctx, db.ListVehiclesParams{
		CompanyID: scope.CompanyID, Column2: status, Status: status,
		Column4: q, CONCAT: q, CONCAT_2: q, CONCAT_3: q,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: list vehicles", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountVehicles(ctx, db.CountVehiclesParams{
		CompanyID: scope.CompanyID, Column2: status, Status: status,
		Column4: q, CONCAT: q, CONCAT_2: q, CONCAT_3: q,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: count vehicles", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, fleetVehicleJSON(vehicleModelFromListRow(row), row.DriverPublicID, row.DriverName))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"vehicles": out},
		httpx.Pagination{Limit: page.Limit, Offset: page.Offset, Total: total})
}

// CreateVehicle POST /v1/fleet/vehicles
func (h *ProjectsHandler) CreateVehicle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req fleetVehicleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	reg := strings.ToUpper(strings.TrimSpace(req.RegistrationNumber))
	if reg == "" {
		httpx.WriteBadRequest(w, "registration_number is required")
		return
	}
	fuelType := "diesel"
	if req.FuelType != nil && strings.TrimSpace(*req.FuelType) != "" {
		fuelType = strings.ToLower(strings.TrimSpace(*req.FuelType))
	}
	if !fleetFuelTypes[fuelType] {
		httpx.WriteBadRequest(w, "fuel_type must be petrol, diesel, electric, hybrid or other")
		return
	}
	status := "active"
	if req.Status != nil && strings.TrimSpace(*req.Status) != "" {
		status = strings.ToLower(strings.TrimSpace(*req.Status))
	}
	if !fleetVehicleStatuses[status] {
		httpx.WriteBadRequest(w, "status must be active, maintenance or retired")
		return
	}
	driverID, err := h.fleetResolveDriver(ctx, scope.CompanyID, req.DriverEmployeeID)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	purchaseDate, err := fleetNullDate(req.PurchaseDate)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	var purchaseCost sql.NullString
	if req.PurchaseCost != nil && strings.TrimSpace(*req.PurchaseCost) != "" {
		cost, err := fleetParseDecimal(*req.PurchaseCost, "purchase_cost")
		if err != nil || cost.IsNegative() {
			httpx.WriteBadRequest(w, "purchase_cost must be a positive number")
			return
		}
		purchaseCost = sql.NullString{String: moneyStr(cost), Valid: true}
	}
	var tank sql.NullString
	if req.TankCapacityLitres != nil && strings.TrimSpace(*req.TankCapacityLitres) != "" {
		cap, err := fleetParseDecimal(*req.TankCapacityLitres, "tank_capacity_litres")
		if err != nil || cap.IsNegative() {
			httpx.WriteBadRequest(w, "tank_capacity_litres must be a positive number")
			return
		}
		tank = sql.NullString{String: cap.StringFixed(2), Valid: true}
	}
	var year sql.NullInt16
	if req.Year != nil {
		if *req.Year < 1900 || *req.Year > 2100 {
			httpx.WriteBadRequest(w, "year is out of range")
			return
		}
		year = sql.NullInt16{Int16: int16(*req.Year), Valid: true}
	}
	var odo string
	if req.OdometerKm != nil && strings.TrimSpace(*req.OdometerKm) != "" {
		d, err := fleetParseDecimal(*req.OdometerKm, "odometer_km")
		if err != nil || d.IsNegative() {
			httpx.WriteBadRequest(w, "odometer_km must be a positive number")
			return
		}
		odo = d.StringFixed(1)
	}
	publicIDBytes, _ := db.NewPublicID()
	var stored db.Vehicle
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.CreateVehicle(ctx, db.CreateVehicleParams{
			PublicID:                 publicIDBytes,
			CompanyID:                scope.CompanyID,
			RegistrationNumber:       reg,
			Make:                     fleetOptStr(req.Make),
			Model:                    fleetOptStr(req.Model),
			Year:                     year,
			Color:                    fleetOptStr(req.Color),
			FuelType:                 fuelType,
			TankCapacityLitres:       tank,
			CurrentOdometerKm:        odo,
			AssignedDriverEmployeeID: driverID,
			Status:                   status,
			PurchaseDate:             purchaseDate,
			PurchaseCost:             purchaseCost,
			Notes:                    fleetOptStr(req.Notes),
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		stored, err = q.GetVehicleByID(ctx, db.GetVehicleByIDParams{
			CompanyID: scope.CompanyID, ID: uint64(id),
		})
		return err
	})
	if err != nil {
		if strings.Contains(err.Error(), "uq_vehicle_reg") || strings.Contains(err.Error(), "Duplicate entry") {
			httpx.WriteError(w, http.StatusConflict, "a vehicle with this registration number already exists")
			return
		}
		slog.ErrorContext(ctx, "fleet: create vehicle", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionFleetVehicleCreate, "vehicle", publicID(stored.PublicID), map[string]any{
		"registration_number": reg,
	})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{"vehicle": fleetVehicleJSON(stored, sql.NullString{}, "")})
}

// GetVehicle GET /v1/fleet/vehicles/{public_id} — register row plus history.
func (h *ProjectsHandler) GetVehicle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	vehicle, err := h.q.GetVehicleByPublicID(ctx, db.GetVehicleByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "vehicle")
			return
		}
		slog.ErrorContext(ctx, "fleet: get vehicle", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	fuelHistory, err := h.q.ListVehicleFuelHistory(ctx, db.ListVehicleFuelHistoryParams{
		CompanyID: scope.CompanyID, VehicleID: vehicle.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: vehicle fuel history", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	mntHistory, err := h.q.ListVehicleMaintenanceHistory(ctx, db.ListVehicleMaintenanceHistoryParams{
		CompanyID: scope.CompanyID, VehicleID: vehicle.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: vehicle maintenance history", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	fuelTotal, err := h.q.SumVehicleFuelCost(ctx, db.SumVehicleFuelCostParams{
		CompanyID: scope.CompanyID, VehicleID: vehicle.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: vehicle fuel total", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	mntTotal, err := h.q.SumVehicleMaintenanceCost(ctx, db.SumVehicleMaintenanceCostParams{
		CompanyID: scope.CompanyID, VehicleID: vehicle.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: vehicle maintenance total", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	fuelOut := make([]map[string]any, 0, len(fuelHistory))
	for _, f := range fuelHistory {
		fuelOut = append(fuelOut, fleetFuelLogJSON(f, vehicle.RegistrationNumber, vehicle.PublicID, sql.NullString{}))
	}
	mntOut := make([]map[string]any, 0, len(mntHistory))
	for _, m := range mntHistory {
		mntOut = append(mntOut, fleetMaintenanceLogJSON(m, vehicle.RegistrationNumber, vehicle.PublicID, sql.NullString{}))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"vehicle": fleetVehicleJSON(vehicleModelFromGetRow(vehicle), vehicle.DriverPublicID, vehicle.DriverName),
		"fuel_logs": fuelOut, "maintenance_logs": mntOut,
		"total_fuel_cost": fuelTotal, "total_maintenance_cost": mntTotal,
	})
}

// UpdateVehicle PATCH /v1/fleet/vehicles/{public_id}
func (h *ProjectsHandler) UpdateVehicle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	var req fleetVehicleRequest
	if !decodeBody(w, r, &req) {
		return
	}
	var stored db.Vehicle
	var driverPublic sql.NullString
	var driverName string
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		vehicle, err := q.GetVehicleByPublicID(ctx, db.GetVehicleByPublicIDParams{
			CompanyID: scope.CompanyID, PublicID: idBytes,
		})
		if err != nil {
			return err
		}
		reg := vehicle.RegistrationNumber
		if strings.TrimSpace(req.RegistrationNumber) != "" {
			reg = strings.ToUpper(strings.TrimSpace(req.RegistrationNumber))
		}
		fuelType := vehicle.FuelType
		if req.FuelType != nil && strings.TrimSpace(*req.FuelType) != "" {
			fuelType = strings.ToLower(strings.TrimSpace(*req.FuelType))
		}
		if !fleetFuelTypes[fuelType] {
			return errors.New("fuel_type must be petrol, diesel, electric, hybrid or other")
		}
		status := vehicle.Status
		if req.Status != nil && strings.TrimSpace(*req.Status) != "" {
			status = strings.ToLower(strings.TrimSpace(*req.Status))
		}
		if !fleetVehicleStatuses[status] {
			return errors.New("status must be active, maintenance or retired")
		}
		driverID := vehicle.AssignedDriverEmployeeID
		if req.DriverEmployeeID != nil {
			resolved, err := h.fleetResolveDriver(ctx, scope.CompanyID, req.DriverEmployeeID)
			if err != nil {
				return err
			}
			driverID = resolved
		}
		purchaseDate := vehicle.PurchaseDate
		if req.PurchaseDate != nil {
			pd, err := fleetNullDate(req.PurchaseDate)
			if err != nil {
				return err
			}
			purchaseDate = pd
		}
		purchaseCost := vehicle.PurchaseCost
		if req.PurchaseCost != nil {
			if strings.TrimSpace(*req.PurchaseCost) == "" {
				purchaseCost = sql.NullString{}
			} else {
				cost, err := fleetParseDecimal(*req.PurchaseCost, "purchase_cost")
				if err != nil || cost.IsNegative() {
					return errors.New("purchase_cost must be a positive number")
				}
				purchaseCost = sql.NullString{String: moneyStr(cost), Valid: true}
			}
		}
		tank := vehicle.TankCapacityLitres
		if req.TankCapacityLitres != nil {
			if strings.TrimSpace(*req.TankCapacityLitres) == "" {
				tank = sql.NullString{}
			} else {
				cap, err := fleetParseDecimal(*req.TankCapacityLitres, "tank_capacity_litres")
				if err != nil || cap.IsNegative() {
					return errors.New("tank_capacity_litres must be a positive number")
				}
				tank = sql.NullString{String: cap.StringFixed(2), Valid: true}
			}
		}
		year := vehicle.Year
		if req.Year != nil {
			if *req.Year < 1900 || *req.Year > 2100 {
				return errors.New("year is out of range")
			}
			year = sql.NullInt16{Int16: int16(*req.Year), Valid: true}
		}
		pick := func(cur sql.NullString, next *string) sql.NullString {
			if next == nil {
				return cur
			}
			return fleetOptStr(next)
		}
		if err := q.UpdateVehicle(ctx, db.UpdateVehicleParams{
			RegistrationNumber:       reg,
			Make:                     pick(vehicle.Make, req.Make),
			Model:                    pick(vehicle.Model, req.Model),
			Year:                     year,
			Color:                    pick(vehicle.Color, req.Color),
			FuelType:                 fuelType,
			TankCapacityLitres:       tank,
			AssignedDriverEmployeeID: driverID,
			Status:                   status,
			PurchaseDate:             purchaseDate,
			PurchaseCost:             purchaseCost,
			Notes:                    pick(vehicle.Notes, req.Notes),
			CompanyID:                scope.CompanyID,
			ID:                       vehicle.ID,
		}); err != nil {
			return err
		}
		stored, err = q.GetVehicleByID(ctx, db.GetVehicleByIDParams{
			CompanyID: scope.CompanyID, ID: vehicle.ID,
		})
		return err
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "vehicle")
			return
		}
		if strings.Contains(err.Error(), "Duplicate entry") {
			httpx.WriteError(w, http.StatusConflict, "a vehicle with this registration number already exists")
			return
		}
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	// Refresh the joined driver fields for the response.
	if full, err := h.q.GetVehicleByPublicID(ctx, db.GetVehicleByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: stored.PublicID,
	}); err == nil {
		stored = vehicleModelFromGetRow(full)
		driverPublic, driverName = full.DriverPublicID, full.DriverName
	}
	h.auditOf(r, scope, ActionFleetVehicleUpdate, "vehicle", publicID(stored.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"vehicle": fleetVehicleJSON(stored, driverPublic, driverName)})
}

// --- fuel logs ----------------------------------------------------------------

// ListFuelLogs GET /v1/fleet/fuel-logs?vehicle_id=&status=
func (h *ProjectsHandler) ListFuelLogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var vehicleID uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("vehicle_id")); raw != "" {
		vehicle, err := h.fleetResolveVehicle(ctx, scope.CompanyID, raw, false)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		vehicleID = vehicle.ID
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListFuelLogs(ctx, db.ListFuelLogsParams{
		CompanyID: scope.CompanyID, Column2: vehicleID, VehicleID: vehicleID,
		Column4: status, FINDINSET: status,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: list fuel logs", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountFuelLogs(ctx, db.CountFuelLogsParams{
		CompanyID: scope.CompanyID, Column2: vehicleID, VehicleID: vehicleID,
		Column4: status, FINDINSET: status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: count fuel logs", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, fleetFuelLogJSON(fuelLogModelFromListRow(row), row.VehicleRegistration, row.VehiclePublicID, row.ApprovalRequestPublicID))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"fuel_logs": out},
		httpx.Pagination{Limit: page.Limit, Offset: page.Offset, Total: total})
}

// CreateFuelLog POST /v1/fleet/fuel-logs — always lands as a draft.
func (h *ProjectsHandler) CreateFuelLog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req fleetFuelLogRequest
	if !decodeBody(w, r, &req) {
		return
	}
	vehicle, err := h.fleetResolveVehicle(ctx, scope.CompanyID, req.VehicleID, true)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	logDate, err := fleetParseDate(req.LogDate)
	if err != nil {
		httpx.WriteBadRequest(w, "log_date must be YYYY-MM-DD")
		return
	}
	odo, err := fleetParseDecimal(req.OdometerKm, "odometer_km")
	if err != nil || odo.IsNegative() {
		httpx.WriteBadRequest(w, "odometer_km must be a positive number")
		return
	}
	litres, err := fleetParseDecimal(req.Litres, "litres")
	if err != nil || !litres.IsPositive() {
		httpx.WriteBadRequest(w, "litres must be greater than zero")
		return
	}
	price, err := fleetParseDecimal(req.PricePerLitre, "price_per_litre")
	if err != nil || price.IsNegative() {
		httpx.WriteBadRequest(w, "price_per_litre must be a positive number")
		return
	}
	total := litres.Mul(price).Round(2)

	var stored db.VehicleFuelLog
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// Odometer sanity: the reading cannot go backwards against the latest
		// non-cancelled log or the register's current figure.
		latest, err := q.GetLatestFuelLogOdometer(ctx, db.GetLatestFuelLogOdometerParams{
			CompanyID: scope.CompanyID, VehicleID: vehicle.ID,
		})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		floor := decVal(vehicle.CurrentOdometerKm)
		if err == nil {
			if d := decVal(latest); d.GreaterThan(floor) {
				floor = d
			}
		}
		if odo.LessThan(floor) {
			return &fleetUserError{msg: fmt.Sprintf("odometer_km cannot be lower than the last recorded reading (%s km)", floor.StringFixed(1))}
		}
		var distance, consumption sql.NullString
		if floor.IsPositive() {
			d := odo.Sub(floor)
			if d.IsPositive() {
				distance = sql.NullString{String: d.StringFixed(1), Valid: true}
				consumption = sql.NullString{String: litres.Mul(decimal.NewFromInt(100)).Div(d).Round(2).StringFixed(2), Valid: true}
			}
		}
		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesFL, "")
		if err != nil {
			return err
		}
		publicIDBytes, _ := db.NewPublicID()
		result, err := q.CreateFuelLog(ctx, db.CreateFuelLogParams{
			PublicID:            publicIDBytes,
			CompanyID:           scope.CompanyID,
			VehicleID:           vehicle.ID,
			LogNumber:           number,
			LogDate:             logDate,
			OdometerKm:          odo.StringFixed(1),
			Litres:              litres.StringFixed(2),
			PricePerLitre:       price.StringFixed(2),
			TotalCost:           moneyStr(total),
			DistanceSinceLastKm: distance,
			LitresPer100km:      consumption,
			StationName:         fleetOptStr(req.StationName),
			ReceiptRef:          fleetOptStr(req.ReceiptRef),
			Notes:               fleetOptStr(req.Notes),
			RecordedByUserID:    scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		stored, err = q.GetFuelLogByID(ctx, db.GetFuelLogByIDParams{
			CompanyID: scope.CompanyID, ID: uint64(id),
		})
		return err
	})
	if err != nil {
		var ue *fleetUserError
		if errors.As(err, &ue) {
			httpx.WriteError(w, http.StatusConflict, ue.msg)
			return
		}
		slog.ErrorContext(ctx, "fleet: create fuel log", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionFleetFuelCreate, "fleet_fuel_log", publicID(stored.PublicID), map[string]any{
		"vehicle_id": publicID(vehicle.PublicID), "total_cost": moneyStr(total),
	})
	vehiclePublic := vehicle.PublicID
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"fuel_log": fleetFuelLogJSON(stored, vehicle.RegistrationNumber, vehiclePublic, sql.NullString{}),
	})
}

// GetFuelLog GET /v1/fleet/fuel-logs/{public_id}
func (h *ProjectsHandler) GetFuelLog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	row, err := h.q.GetFuelLogByPublicID(ctx, db.GetFuelLogByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "fuel log")
			return
		}
		slog.ErrorContext(ctx, "fleet: get fuel log", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"fuel_log": fleetFuelLogJSON(fuelLogModelFromGetRow(row), row.VehicleRegistration, row.VehiclePublicID, row.ApprovalRequestPublicID),
	})
}

// DeleteFuelLog DELETE /v1/fleet/fuel-logs/{public_id} — drafts only.
func (h *ProjectsHandler) DeleteFuelLog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	row, err := h.q.GetFuelLogByPublicID(ctx, db.GetFuelLogByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "fuel log")
			return
		}
		slog.ErrorContext(ctx, "fleet: get fuel log for delete", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if row.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft fuel log can be deleted")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.DeleteFuelLog(ctx, db.DeleteFuelLogParams{
			CompanyID: scope.CompanyID, ID: row.ID,
		})
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return errFleetLogNotDraft
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errFleetLogNotDraft) {
			httpx.WriteError(w, http.StatusConflict, "only a draft fuel log can be deleted")
			return
		}
		slog.ErrorContext(ctx, "fleet: delete fuel log", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionFleetFuelDelete, "fleet_fuel_log", publicID(row.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// SubmitFuelLog POST /v1/fleet/fuel-logs/{public_id}/submit — opens the
// approval request. The log stays a draft in the database until the engine
// decides; 'pending' is the submitted state.
func (h *ProjectsHandler) SubmitFuelLog(w http.ResponseWriter, r *http.Request) {
	h.submitFleetLog(w, r, ApprovalEntityFleetFuelLog, func(ctx context.Context, q *db.Queries, companyID, logID uint64) (string, error) {
		log, err := q.GetFuelLogByID(ctx, db.GetFuelLogByIDParams{CompanyID: companyID, ID: logID})
		if err != nil {
			return "", err
		}
		return log.TotalCost, nil
	}, func(ctx context.Context, q *db.Queries, companyID, userID, logID, requestID uint64) error {
		return q.SubmitFuelLog(ctx, db.SubmitFuelLogParams{
			ApprovalRequestID: sql.NullInt64{Int64: int64(requestID), Valid: true},
			CompanyID:         companyID, ID: logID,
		})
	}, ActionFleetFuelSubmit, "fuel log")
}

// --- maintenance logs ---------------------------------------------------------

// ListMaintenanceLogs GET /v1/fleet/maintenance-logs?vehicle_id=&status=
func (h *ProjectsHandler) ListMaintenanceLogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var vehicleID uint64
	if raw := strings.TrimSpace(r.URL.Query().Get("vehicle_id")); raw != "" {
		vehicle, err := h.fleetResolveVehicle(ctx, scope.CompanyID, raw, false)
		if err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		vehicleID = vehicle.ID
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}
	rows, err := h.q.ListMaintenanceLogs(ctx, db.ListMaintenanceLogsParams{
		CompanyID: scope.CompanyID, Column2: vehicleID, VehicleID: vehicleID,
		Column4: status, FINDINSET: status,
		Limit: int32(page.Limit), Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: list maintenance logs", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	total, err := h.q.CountMaintenanceLogs(ctx, db.CountMaintenanceLogsParams{
		CompanyID: scope.CompanyID, Column2: vehicleID, VehicleID: vehicleID,
		Column4: status, FINDINSET: status,
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: count maintenance logs", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, fleetMaintenanceLogJSON(maintenanceLogModelFromListRow(row), row.VehicleRegistration, row.VehiclePublicID, row.ApprovalRequestPublicID))
	}
	httpx.WriteList(w, http.StatusOK, map[string]any{"maintenance_logs": out},
		httpx.Pagination{Limit: page.Limit, Offset: page.Offset, Total: total})
}

// CreateMaintenanceLog POST /v1/fleet/maintenance-logs — always a draft.
func (h *ProjectsHandler) CreateMaintenanceLog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	var req fleetMaintenanceLogRequest
	if !decodeBody(w, r, &req) {
		return
	}
	vehicle, err := h.fleetResolveVehicle(ctx, scope.CompanyID, req.VehicleID, true)
	if err != nil {
		httpx.WriteBadRequest(w, err.Error())
		return
	}
	logDate, err := fleetParseDate(req.LogDate)
	if err != nil {
		httpx.WriteBadRequest(w, "log_date must be YYYY-MM-DD")
		return
	}
	mtype := strings.ToLower(strings.TrimSpace(req.MaintenanceType))
	if !fleetMaintenanceTypes[mtype] {
		httpx.WriteBadRequest(w, "maintenance_type must be service, repair, tyres, inspection or other")
		return
	}
	description := strings.TrimSpace(req.Description)
	if description == "" {
		httpx.WriteBadRequest(w, "description is required")
		return
	}
	cost, err := fleetParseDecimal(req.Cost, "cost")
	if err != nil || cost.IsNegative() {
		httpx.WriteBadRequest(w, "cost must be a positive number")
		return
	}
	var odo sql.NullString
	if req.OdometerKm != nil && strings.TrimSpace(*req.OdometerKm) != "" {
		d, err := fleetParseDecimal(*req.OdometerKm, "odometer_km")
		if err != nil || d.IsNegative() {
			httpx.WriteBadRequest(w, "odometer_km must be a positive number")
			return
		}
		odo = sql.NullString{String: d.StringFixed(1), Valid: true}
	}
	var stored db.VehicleMaintenanceLog
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		number, err := h.nextSeriesNumber(ctx, q, scope.CompanyID, SeriesFM, "")
		if err != nil {
			return err
		}
		publicIDBytes, _ := db.NewPublicID()
		result, err := q.CreateMaintenanceLog(ctx, db.CreateMaintenanceLogParams{
			PublicID:        publicIDBytes,
			CompanyID:       scope.CompanyID,
			VehicleID:       vehicle.ID,
			LogNumber:       number,
			LogDate:         logDate,
			MaintenanceType: mtype,
			Description:     description,
			Cost:            moneyStr(cost),
			GarageName:      fleetOptStr(req.GarageName),
			InvoiceRef:      fleetOptStr(req.InvoiceRef),
			OdometerKm:      odo,
			Notes:           fleetOptStr(req.Notes),
			RecordedByUserID: scope.UserID,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		stored, err = q.GetMaintenanceLogByID(ctx, db.GetMaintenanceLogByIDParams{
			CompanyID: scope.CompanyID, ID: uint64(id),
		})
		return err
	})
	if err != nil {
		slog.ErrorContext(ctx, "fleet: create maintenance log", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionFleetMaintenanceCreate, "fleet_maintenance_log", publicID(stored.PublicID), map[string]any{
		"vehicle_id": publicID(vehicle.PublicID), "cost": moneyStr(cost),
	})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{
		"maintenance_log": fleetMaintenanceLogJSON(stored, vehicle.RegistrationNumber, vehicle.PublicID, sql.NullString{}),
	})
}

// GetMaintenanceLog GET /v1/fleet/maintenance-logs/{public_id}
func (h *ProjectsHandler) GetMaintenanceLog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	row, err := h.q.GetMaintenanceLogByPublicID(ctx, db.GetMaintenanceLogByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "maintenance log")
			return
		}
		slog.ErrorContext(ctx, "fleet: get maintenance log", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{
		"maintenance_log": fleetMaintenanceLogJSON(maintenanceLogModelFromGetRow(row), row.VehicleRegistration, row.VehiclePublicID, row.ApprovalRequestPublicID),
	})
}

// DeleteMaintenanceLog DELETE /v1/fleet/maintenance-logs/{public_id} — drafts only.
func (h *ProjectsHandler) DeleteMaintenanceLog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	row, err := h.q.GetMaintenanceLogByPublicID(ctx, db.GetMaintenanceLogByPublicIDParams{
		CompanyID: scope.CompanyID, PublicID: idBytes,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, "maintenance log")
			return
		}
		slog.ErrorContext(ctx, "fleet: get maintenance log for delete", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	if row.Status != "draft" {
		httpx.WriteError(w, http.StatusConflict, "only a draft maintenance log can be deleted")
		return
	}
	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		result, err := q.DeleteMaintenanceLog(ctx, db.DeleteMaintenanceLogParams{
			CompanyID: scope.CompanyID, ID: row.ID,
		})
		if err != nil {
			return err
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if affected == 0 {
			return errFleetLogNotDraft
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errFleetLogNotDraft) {
			httpx.WriteError(w, http.StatusConflict, "only a draft maintenance log can be deleted")
			return
		}
		slog.ErrorContext(ctx, "fleet: delete maintenance log", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, ActionFleetMaintenanceDelete, "fleet_maintenance_log", publicID(row.PublicID), nil)
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// SubmitMaintenanceLog POST /v1/fleet/maintenance-logs/{public_id}/submit
func (h *ProjectsHandler) SubmitMaintenanceLog(w http.ResponseWriter, r *http.Request) {
	h.submitFleetLog(w, r, ApprovalEntityFleetMaintenanceLog, func(ctx context.Context, q *db.Queries, companyID, logID uint64) (string, error) {
		log, err := q.GetMaintenanceLogByID(ctx, db.GetMaintenanceLogByIDParams{CompanyID: companyID, ID: logID})
		if err != nil {
			return "", err
		}
		return log.Cost, nil
	}, func(ctx context.Context, q *db.Queries, companyID, userID, logID, requestID uint64) error {
		return q.SubmitMaintenanceLog(ctx, db.SubmitMaintenanceLogParams{
			ApprovalRequestID: sql.NullInt64{Int64: int64(requestID), Valid: true},
			CompanyID:         companyID, ID: logID,
		})
	}, ActionFleetMaintenanceSubmit, "maintenance log")
}

// --- shared submit + outcome --------------------------------------------------

// submitFleetLog is the draft -> approval hand-off shared by both log types.
// amountOf reads the spend figure the approval rules band on; markSubmitted
// flips the row to pending with the request link.
func (h *ProjectsHandler) submitFleetLog(w http.ResponseWriter, r *http.Request,
	entityType string,
	amountOf func(ctx context.Context, q *db.Queries, companyID, logID uint64) (string, error),
	markSubmitted func(ctx context.Context, q *db.Queries, companyID, userID, logID, requestID uint64) error,
	auditAction, noun string) {

	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	idBytes, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	var outcome string
	var approvalPublic string
	var logPublic []byte
	err := db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// Resolve the entity row first so a bad id is a 404, not a rule error,
		// and refuse anything that is not still a draft.
		var logID uint64
		var publicIDBytes []byte
		var logStatus string
		switch entityType {
		case ApprovalEntityFleetFuelLog:
			row, err := q.GetFuelLogByPublicID(ctx, db.GetFuelLogByPublicIDParams{
				CompanyID: scope.CompanyID, PublicID: idBytes,
			})
			if err != nil {
				return err
			}
			logID, publicIDBytes, logStatus = row.ID, row.PublicID, row.Status
		case ApprovalEntityFleetMaintenanceLog:
			row, err := q.GetMaintenanceLogByPublicID(ctx, db.GetMaintenanceLogByPublicIDParams{
				CompanyID: scope.CompanyID, PublicID: idBytes,
			})
			if err != nil {
				return err
			}
			logID, publicIDBytes, logStatus = row.ID, row.PublicID, row.Status
		}
		if logStatus != "draft" {
			return errFleetLogNotDraft
		}
		logPublic = publicIDBytes
		amount, err := amountOf(ctx, q, scope.CompanyID, logID)
		if err != nil {
			return err
		}
		if !approvalAmountPattern.MatchString(amount) {
			return errors.New("log amount cannot be used for approval")
		}
		request, err := h.submitApproval(ctx, q, scope.CompanyID, scope.UserID,
			entityType, logID, sql.NullInt64{}, amount)
		if err != nil {
			return err
		}
		if err := markSubmitted(ctx, q, scope.CompanyID, scope.UserID, logID, request.ID); err != nil {
			return err
		}
		// An auto-approved submission (no-rule auto_approve behaviour) never
		// passes through the decision path, so the business outcome is applied
		// here in the same transaction.
		if request.Status == "approved" {
			if err := h.applyFleetLogOutcome(ctx, q, request, "approved",
				sql.NullInt64{Int64: int64(scope.UserID), Valid: true}, ""); err != nil {
				return err
			}
		}
		outcome = request.Status
		approvalPublic = publicID(request.PublicID)
		return nil
	})
	if err != nil {
		if writeApprovalRuleError(w, err) {
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			httpx.WriteNotFound(w, noun)
			return
		}
		if errors.Is(err, errFleetLogNotDraft) {
			httpx.WriteError(w, http.StatusConflict, "only a draft "+noun+" can be submitted")
			return
		}
		slog.ErrorContext(ctx, "fleet: submit "+noun, "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, auditAction, entityType, publicID(logPublic), map[string]any{
		"approval_request_id": approvalPublic,
	})
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{
		"status": outcome, "approval_request_id": approvalPublic,
	})
}

// applyFleetLogOutcome writes the engine's verdict back onto the log row and,
// on approval, performs the two side effects that make the spend real: the
// vehicle odometer advances (fuel only) and the finance posting event is
// enqueued so the configured posting rules can build the journal.
func (h *ProjectsHandler) applyFleetLogOutcome(ctx context.Context, q *db.Queries,
	request db.ApprovalRequest, status string,
	actedByUserID sql.NullInt64, comment string) error {

	companyID := request.CompanyID
	requestID := sql.NullInt64{Int64: int64(request.ID), Valid: true}
	actorID := uint64(0)
	if actedByUserID.Valid {
		actorID = uint64(actedByUserID.Int64)
	}

	switch request.EntityType {
	case ApprovalEntityFleetFuelLog:
		if status == "cancelled" {
			return q.ResetFuelLogAfterApprovalCancel(ctx, db.ResetFuelLogAfterApprovalCancelParams{
				CompanyID: companyID, ApprovalRequestID: requestID,
			})
		}
		log, err := q.GetFuelLogByID(ctx, db.GetFuelLogByIDParams{
			CompanyID: companyID, ID: request.EntityID,
		})
		if err != nil {
			return err
		}
		// The request link is written after submitApproval returns, so an
		// auto-approved submission reaches this function before the row points
		// at it. Skipping here keeps the outcome single-apply: the submitter's
		// own post-link call does the real work.
		if !log.ApprovalRequestID.Valid || log.ApprovalRequestID.Int64 != int64(request.ID) {
			return nil
		}
		if err := q.UpdateFuelLogApprovalOutcome(ctx, db.UpdateFuelLogApprovalOutcomeParams{
			Status:           status,
			Resolution:       sql.NullString{String: comment, Valid: comment != ""},
			ResolvedByUserID: actedByUserID,
			CompanyID:        companyID,
			ApprovalRequestID: requestID,
		}); err != nil {
			return err
		}
		if status != "approved" {
			return nil
		}
		if err := q.SetVehicleOdometer(ctx, db.SetVehicleOdometerParams{
			GREATEST:  log.OdometerKm,
			CompanyID: companyID, ID: log.VehicleID,
		}); err != nil {
			return err
		}
		if actorID == 0 {
			actorID = log.RecordedByUserID
		}
		return enqueueFinancePostingEvent(ctx, q, companyID, "fleet_fuel_expense",
			"fleet_fuel_log", log.ID, decVal(log.TotalCost), log.LogDate,
			"Fuel log "+log.LogNumber, actorID, 0, 0, 0)

	case ApprovalEntityFleetMaintenanceLog:
		if status == "cancelled" {
			return q.ResetMaintenanceLogAfterApprovalCancel(ctx, db.ResetMaintenanceLogAfterApprovalCancelParams{
				CompanyID: companyID, ApprovalRequestID: requestID,
			})
		}
		log, err := q.GetMaintenanceLogByID(ctx, db.GetMaintenanceLogByIDParams{
			CompanyID: companyID, ID: request.EntityID,
		})
		if err != nil {
			return err
		}
		if !log.ApprovalRequestID.Valid || log.ApprovalRequestID.Int64 != int64(request.ID) {
			return nil
		}
		if err := q.UpdateMaintenanceLogApprovalOutcome(ctx, db.UpdateMaintenanceLogApprovalOutcomeParams{
			Status:           status,
			Resolution:       sql.NullString{String: comment, Valid: comment != ""},
			ResolvedByUserID: actedByUserID,
			CompanyID:        companyID,
			ApprovalRequestID: requestID,
		}); err != nil {
			return err
		}
		if status != "approved" {
			return nil
		}
		if actorID == 0 {
			actorID = log.RecordedByUserID
		}
		return enqueueFinancePostingEvent(ctx, q, companyID, "fleet_maintenance_expense",
			"fleet_maintenance_log", log.ID, decVal(log.Cost), log.LogDate,
			"Maintenance log "+log.LogNumber+" · "+log.Description, actorID, 0, 0, 0)
	}
	return nil
}
