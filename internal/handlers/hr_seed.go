package handlers

import (
	"context"
	"database/sql"
	"errors"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/documents"
	"github.com/konzani/buildflow/internal/hr"
)

// seedHRCatalogue gives a brand new company the organisation, pay, leave and
// personnel-file catalogue from doc 7, plus its hr_settings row. It runs inside the
// register-company transaction, so a company is never committed without somewhere to
// file its first worker.
//
// Tenants that existed before Phase 3 are backfilled by migration
// 20261104101300_seed_hr_for_existing_companies.sql instead, because that has to
// happen before any Go code could run. The two paths read the same lists on the Go
// side of that divide, and a change to one is a change to the other.
func seedHRCatalogue(ctx context.Context, q *db.Queries, companyID uint64) error {
	// Departments are inserted first and their keys kept, because a position is
	// filed under one and the seed list refers to it by code rather than by an id
	// that could not exist yet.
	departmentIDs := make(map[string]uint64, 6)
	for _, seed := range hr.SeedDepartments() {
		publicID, _ := db.NewPublicID()
		created, err := q.InsertDepartment(ctx, db.InsertDepartmentParams{
			PublicID:  publicID,
			CompanyID: companyID,
			Code:      seed.Code,
			Name:      seed.Name,
			IsActive:  true,
		})
		if err != nil {
			return err
		}
		id, err := created.LastInsertId()
		if err != nil {
			return err
		}
		departmentIDs[seed.Code] = uint64(id)
	}

	for _, seed := range hr.SeedPositions() {
		publicID, _ := db.NewPublicID()
		params := db.InsertPositionParams{
			PublicID:        publicID,
			CompanyID:       companyID,
			Code:            seed.Code,
			Title:           seed.Title,
			DefaultPayBasis: sql.NullString{String: seed.PayBasis, Valid: true},
			IsActive:        true,
		}
		if id, ok := departmentIDs[seed.DepartmentCode]; ok {
			params.DepartmentID = sql.NullInt64{Int64: int64(id), Valid: true}
		}
		if _, err := q.InsertPosition(ctx, params); err != nil {
			return err
		}
	}

	for _, seed := range hr.SeedPayGroups() {
		publicID, _ := db.NewPublicID()
		if _, err := q.InsertPayGroup(ctx, db.InsertPayGroupParams{
			PublicID:     publicID,
			CompanyID:    companyID,
			Code:         seed.Code,
			Name:         seed.Name,
			Frequency:    seed.Frequency,
			PeriodAnchor: sql.NullString{String: seed.PeriodAnchor, Valid: seed.PeriodAnchor != ""},
			PayDayOffset: seed.PayDayOffset,
			IsActive:     true,
		}); err != nil {
			return err
		}
	}

	for _, seed := range hr.SeedPayComponents() {
		publicID, _ := db.NewPublicID()
		if _, err := q.InsertPayComponent(ctx, db.InsertPayComponentParams{
			PublicID:        publicID,
			CompanyID:       companyID,
			Code:            seed.Code,
			Name:            seed.Name,
			Kind:            seed.Kind,
			CalcMethod:      seed.CalcMethod,
			IsTaxable:       seed.Taxable,
			IsPensionable:   seed.Pensionable,
			IsFringeBenefit: false,
			IsSystem:        seed.System,
			IsActive:        true,
			SortOrder:       seed.SortOrder,
		}); err != nil {
			return err
		}
	}

	for _, seed := range hr.SeedLeaveTypes() {
		publicID, _ := db.NewPublicID()
		if _, err := q.InsertLeaveType(ctx, db.InsertLeaveTypeParams{
			PublicID:              publicID,
			CompanyID:             companyID,
			Code:                  seed.Code,
			Name:                  seed.Name,
			IsPaid:                seed.IsPaid,
			PayPercent:            seed.PayPercent,
			AnnualEntitlementDays: nullIfBlank(seed.EntitlementDays),
			EntitlementRule:       seed.EntitlementRule,
			Accrual:               seed.Accrual,
			MinServiceMonths:      int32OrNull(seed.MinServiceMonths),
			CarryOverMaxDays:      nullIfBlank(seed.CarryOverMaxDays),
			CountWeekends:         seed.CountWeekends,
			RequiresDocument:      seed.RequiresDocument,
			DocumentAfterDays:     int32OrNull(seed.DocumentAfterDays),
			GenderRestriction:     nullIfBlank(seed.GenderRestriction),
			IsStatutory:           seed.Statutory,
			IsActive:              true,
			SortOrder:             seed.SortOrder,
		}); err != nil {
			return err
		}
	}

	// The floors a configured rate can never go below are platform data, not the
	// company's, so they are read from the effective statutory table rather than
	// copied out of the seed list. A database with no statutory rows is not an error
	// here: the column defaults the migration set on hr_settings apply instead.
	rates := map[string]string{
		"ER_PENSION_MIN":  "10.00",
		"EMP_PENSION_MIN": "5.00",
		"OT_NORMAL":       "1.50",
		"OT_REST_DAY":     "2.00",
		"OT_HOLIDAY":      "2.00",
	}
	asOf := tenantNow()
	for code := range rates {
		rate, err := q.GetEffectiveStatutoryRate(ctx, db.GetEffectiveStatutoryRateParams{Code: code, AsOf: asOf})
		if errors.Is(err, sql.ErrNoRows) || err != nil {
			continue
		}
		rates[code] = rate.Value
	}

	if err := q.InsertHRSettings(ctx, db.InsertHRSettingsParams{
		CompanyID:              companyID,
		EmployeeNumberFormat:   "EMP-{SEQ:4}",
		ContractNumberFormat:   "CON-{SEQ:4}",
		PayrollRunNumberFormat: "PR-{YYYY}-{MM}-{SEQ:2}",
		EmployerPensionRate:    rates["ER_PENSION_MIN"],
		EmployeePensionRate:    rates["EMP_PENSION_MIN"],
		OvertimeNormalMult:     rates["OT_NORMAL"],
		OvertimeRestMult:       rates["OT_REST_DAY"],
		OvertimeHolidayMult:    rates["OT_HOLIDAY"],
	}); err != nil {
		return err
	}

	// Personnel paperwork (doc 5.9). The Phase 2 insert statement already fixes the
	// number format at {PREFIX}-{YYYY}-{SEQ:4} and the reminders at 90/60/30/7 for a
	// type that expires, which is what the migration's own seed writes, so the two
	// paths cannot drift on those columns.
	for _, seed := range hr.SeedDocumentTypes() {
		typePublicID, _ := db.NewPublicID()
		if err := q.InsertSeedDocumentType(ctx, db.InsertSeedDocumentTypeParams{
			PublicID:               typePublicID,
			CompanyID:              companyID,
			Code:                   seed.Code,
			Name:                   seed.Name,
			Category:               seed.Category,
			Prefix:                 seed.Prefix,
			RequiresApproval:       seed.RequiresApproval,
			RequiresExpiry:         seed.RequiresExpiry,
			DefaultConfidentiality: documents.ConfidentialityRestricted,
			SortOrder:              seed.SortOrder,
		}); err != nil {
			return err
		}
	}

	// The one folder HR files go into, under the root seedDocumentCatalogue made in
	// the same transaction. Restricted at the folder level is not what protects them
	// - the document types are what do - but a personnel file loose in "Contracts"
	// would be found by the wrong person.
	root, err := q.GetRootFolder(ctx, companyID)
	if err != nil {
		return err
	}
	folderPublicID, _ := db.NewPublicID()
	if err := q.InsertSeedFolder(ctx, db.InsertSeedFolderParams{
		PublicID:  folderPublicID,
		CompanyID: companyID,
		ParentID:  sql.NullInt64{Int64: int64(root.ID), Valid: true},
		Name:      hr.HRFolderName,
	}); err != nil {
		return err
	}

	return nil
}

// int32OrNull exists because sqlc hands a nullable INT column to Go as
// sql.NullInt32, and a zero in the seed list means "no rule", not "a rule of zero":
// a qualifying period of zero months and no qualifying period at all are the same
// thing to HR, and the leave types in doc 7 do not have a rule of zero months.
func int32OrNull(value int32) sql.NullInt32 {
	if value == 0 {
		return sql.NullInt32{}
	}
	return sql.NullInt32{Int32: value, Valid: true}
}
