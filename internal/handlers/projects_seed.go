package handlers

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/konzani/buildflow/internal/db"
)

// seedProjectCatalogue writes the Phase 4A reference data a brand-new company
// needs inside the RegisterCompany transaction (doc 18). Migration
// 20261105130900_seed_projects_for_existing.sql is the mirror for companies
// that already existed when Phase 4 arrived; keep the two lists in step.
//
// The rule sits next to the document and HR catalogues for the same reason
// they do: a company that is committed without approval rules, a catalogue or
// number prefixes cannot register its first supplier or buy its first bag of
// cement, and nothing on the login screen would reveal the gap.

// seedApprovalRule is one frozen step of the starter approval configuration:
// every threshold is wide open (0 to no ceiling) because doc 10 has the setup
// wizard ask the company for its own kwacha limits later.
type seedApprovalRule struct {
	entityType  string
	stepOrder   int32
	approverKey string // role code, or "project_role:<name>"
}

var starterApprovalRules = []seedApprovalRule{
	{ApprovalEntitySupplier, 1, "role:procurement"},
	{ApprovalEntityBOQRevision, 1, "project_role:project_manager"},
	{ApprovalEntityMaterialRequest, 1, "project_role:project_manager"},
	{ApprovalEntityPurchaseRequisition, 1, "role:procurement"},
	{ApprovalEntityPurchaseOrder, 1, "project_role:project_manager"},
	{ApprovalEntityPurchaseOrder, 2, "role:owner"},
	{ApprovalEntitySupplierInvoice, 1, "role:accountant"},
	{ApprovalEntitySiteRequest, 1, "project_role:project_manager"},
	{ApprovalEntitySiteReport, 1, "project_role:project_manager"},
	{ApprovalEntityTender, 1, "project_role:project_manager"},
	{ApprovalEntityPayrollRun, 1, "role:accountant"},
	{ApprovalEntityPayrollPayment, 1, "role:accountant"},
	{ApprovalEntityFleetFuelLog, 1, "role:accountant"},
	{ApprovalEntityFleetMaintenanceLog, 1, "role:accountant"},
}

var starterCatalogCategories = []struct {
	code string
	name string
}{
	{"CEM", "Cement and binders"},
	{"AGR", "Aggregates and sand"},
	{"BRK", "Bricks and blocks"},
	{"STL", "Steel and reinforcement"},
	{"TMB", "Timber"},
	{"ROF", "Roofing"},
	{"PLM", "Plumbing"},
	{"ELE", "Electrical"},
	{"PNT", "Paints and finishes"},
	{"DWD", "Doors and windows"},
	{"TIL", "Tiles and flooring"},
	{"HDW", "Hardware and fasteners"},
	{"FRM", "Formwork and scaffolding"},
	{"FUEL", "Fuel and lubricants"},
	{"PPE", "PPE and safety"},
	{"TLS", "Tools and small equipment"},
	{"PLANT", "Plant and equipment hire"},
	{"TRANS", "Transport"},
	{"PROF", "Professional services"},
}

func seedProjectCatalogue(ctx context.Context, q *db.Queries, companyID uint64) error {
	// 0. Approval engine v2 settings (doc 3.4): the row makes the defaults
	// explicit - missing rules block, chains are cumulative, duplicate
	// approvers are auto-satisfied - instead of relying on the absent-row
	// fallback in the engine.
	if err := q.EnsureApprovalSettings(ctx, companyID); err != nil {
		return err
	}

	// 1. Numbering series (doc 4.2). The rows are optional - the handler falls
	// back to defaultNumberSeries - but seeding them makes each prefix visible
	// and editable from day one.
	for series, def := range defaultNumberSeries {
		if err := q.UpsertNumberSeriesSetting(ctx, db.UpsertNumberSeriesSettingParams{
			CompanyID:     companyID,
			SeriesCode:    series,
			Prefix:        def.Prefix,
			NumberFormat:  def.Format,
			SequenceReset: def.Reset,
		}); err != nil {
			return err
		}
	}

	// 2. Approval rules with no amount bands. A role step whose role code the
	// company does not have is skipped rather than failed; submissions without
	// a matching rule are blocked by the approval engine.
	for _, rule := range starterApprovalRules {
		kind, ref, _ := strings.Cut(rule.approverKey, ":")
		params := db.CreateApprovalRuleParams{
			CompanyID:    companyID,
			EntityType:   rule.entityType,
			AmountFrom:   "0",
			StepOrder:    rule.stepOrder,
			ApproverKind: kind,
			StepKind:     "single",
			MinApprovals: 1,
			ChainMode:    "cumulative",
			IsActive:     true,
		}
		switch kind {
		case "role":
			role, err := q.GetCompanyRoleByCode(ctx, db.GetCompanyRoleByCodeParams{
				CompanyID: sql.NullInt64{Int64: int64(companyID), Valid: true},
				Code:      ref,
			})
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			params.ApproverRoleID = sql.NullInt64{Int64: int64(role.ID), Valid: true}
		case "project_role":
			params.ApproverProjectRole = sql.NullString{String: ref, Valid: true}
		}
		buf, _ := db.NewPublicID()
		params.PublicID = buf
		if _, err := q.CreateApprovalRule(ctx, params); err != nil {
			return err
		}
	}

	// 3. The catalogue tree starts flat; companies grow branches under it.
	// Path is a materialised id trail, so it is written from the id the insert
	// just returned, in the same transaction.
	for _, seed := range starterCatalogCategories {
		buf, _ := db.NewPublicID()
		result, err := q.CreateCatalogCategory(ctx, db.CreateCatalogCategoryParams{
			PublicID:  buf,
			CompanyID: companyID,
			ParentID:  sql.NullInt64{},
			Path:      "/",
			Code:      sql.NullString{String: seed.code, Valid: true},
			Name:      seed.name,
			IsActive:  true,
		})
		if err != nil {
			return err
		}
		id, err := result.LastInsertId()
		if err != nil {
			return err
		}
		if err := q.SetCatalogCategoryPath(ctx, db.SetCatalogCategoryPathParams{
			Path:      "/" + strconv.FormatInt(id, 10) + "/",
			CompanyID: companyID,
			ID:        uint64(id),
		}); err != nil {
			return err
		}

		// 4. The same names seed the supplier register so the two pickers
		// agree without a second list to keep in sync (doc 5.2).
		supBuf, _ := db.NewPublicID()
		if _, err := q.CreateSupplierCategory(ctx, db.CreateSupplierCategoryParams{
			PublicID:  supBuf,
			CompanyID: companyID,
			Name:      seed.name,
		}); err != nil {
			return err
		}
	}
	return nil
}
