package handlers

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/numbering"
	"github.com/konzani/buildflow/internal/rbac"
)

// ProjectsHandler is the Phase 4 API. Like Phase 3 it stays one type spread
// over files that match the specification's groupings: projects_units_handler.go
// for units and numbering, projects_clients_handler.go, projects_suppliers_handler.go,
// projects_projects_handler.go, projects_catalog_handler.go and
// projects_approvals_handler.go for the shared approval engine.
type ProjectsHandler struct {
	store
}

// NewProjectsHandler wires the Phase 4 handler to its dependencies.
func NewProjectsHandler(s store) *ProjectsHandler {
	return &ProjectsHandler{store: s}
}

// Audit actions Phase 4 writes (doc 17).
const (
	ActionClientCreate             = "projects.client.create"
	ActionClientUpdate             = "projects.client.update"
	ActionSupplierCreate           = "projects.supplier.create"
	ActionSupplierUpdate           = "projects.supplier.update"
	ActionSupplierStatus           = "projects.supplier.status"
	ActionSupplierBankUpdate       = "projects.supplier.bank.update"
	ActionSupplierEvaluationCreate = "projects.supplier.evaluation.create"
	ActionProjectCreate            = "projects.project.create"
	ActionProjectUpdate            = "projects.project.update"
	ActionProjectStatus            = "projects.project.status"
	ActionProjectMemberUpdate      = "projects.project.member"
	ActionSiteRequestCreate        = "projects.site_request.create"
	ActionSiteReportCreate         = "projects.site_report.create"
	ActionSiteMilestoneCreate      = "projects.site_milestone.create"
	ActionSiteMilestoneUpdate      = "projects.site_milestone.progress"
	ActionSiteDocumentLink         = "projects.site_document.link"
	ActionSiteDocumentUnlink       = "projects.site_document.unlink"
	ActionSiteStaffCreate          = "projects.site_staff.create"
	ActionSiteStaffDelete          = "projects.site_staff.delete"
	ActionCatalogItemCreate        = "projects.catalog.item.create"
	ActionCatalogItemUpdate        = "projects.catalog.item.update"
	ActionCatalogItemImport        = "projects.catalog.item.import"
	ActionApprovalSubmit           = "projects.approval.submit"
	ActionApprovalDecide           = "projects.approval.decide"
	ActionApprovalRuleUpdate       = "projects.approval.rule.update"
	ActionBoqCreate                = "projects.boq.create"
	ActionBoqDelete                = "projects.boq.delete"
	ActionBoqRevisionCreate        = "projects.boq.revision.create"
	ActionBoqRevisionSave          = "projects.boq.revision.save"
	ActionBoqRevisionSubmit        = "projects.boq.revision.submit"
	ActionBoqRevisionApprove       = "projects.boq.revision.approve"
	ActionBoqImport                = "projects.boq.import"
	ActionBoqExport                = "projects.boq.export"
	ActionBoqExportPdf             = "projects.boq.export.pdf"
	ActionMRCreate                 = "projects.mr.create"
	ActionMRUpdate                 = "projects.mr.update"
	ActionMRSubmit                 = "projects.mr.submit"
	ActionMRCancel                 = "projects.mr.cancel"
	ActionPRCreate                 = "projects.pr.create"
	ActionPRUpdate                 = "projects.pr.update"
	ActionPRSubmit                 = "projects.pr.submit"
	ActionPRCancel                 = "projects.pr.cancel"
	ActionRfqCreate                = "projects.rfq.create"
	ActionRfqIssue                 = "projects.rfq.issue"
	ActionRfqPdf                   = "projects.rfq.pdf"
	ActionQuotationCreate          = "projects.quotation.create"
	ActionRfqAward                 = "projects.rfq.award"
	ActionPoCreate                 = "projects.po.create"
	ActionPoUpdate                 = "projects.po.update"
	ActionPoSubmit                 = "projects.po.submit"
	ActionPoIssue                  = "projects.po.issue"
	ActionPoAmend                  = "projects.po.amend"
	ActionPoCancel                 = "projects.po.cancel"
	ActionProcurementSettings      = "projects.procurement.settings"
	ActionProcurementPolicy        = "projects.procurement.policy"
	ActionGrnCreate                = "projects.grn.create"
	ActionGrnPost                  = "projects.grn.post"
	ActionGrnCancel                = "projects.grn.cancel"
	ActionGrtCreate                = "projects.grt.create"
	ActionInvoiceCreate            = "projects.invoice.create"
	ActionInvoiceMatch             = "projects.invoice.match"
	ActionInvoiceSubmit            = "projects.invoice.submit"
	ActionInvoiceApprove           = "projects.invoice.approve"
	ActionTenderCreate             = "projects.tender.create"
	ActionTenderUpdate             = "projects.tender.update"
	ActionTenderSubmit             = "projects.tender.submit"
	ActionTenderAward              = "projects.tender.award"
	ActionTenderDecline            = "projects.tender.decline"
	ActionTenderClose              = "projects.tender.close"
	ActionTenderCancel             = "projects.tender.cancel"
	ActionTenderDocumentLink       = "projects.tender.document.link"
	ActionTenderDocumentUnlink     = "projects.tender.document.unlink"
	ActionSiteAttendanceAssign     = "projects.site_attendance.assign"
	ActionSiteAttendanceUnassign   = "projects.site_attendance.unassign"
	ActionSiteAttendanceClockIn    = "projects.site_attendance.clock_in"
	ActionSiteAttendanceClockOut   = "projects.site_attendance.clock_out"
	ActionSiteStoreMovement        = "projects.site_store.movement"
	ActionSiteStoreMovementDelete  = "projects.site_store.movement.delete"
	ActionSiteRequestSend          = "projects.site_request.send"
	ActionSiteRequestDeliver       = "projects.site_request.deliver"
	ActionSiteRequestReceive       = "projects.site_request.receive"
	ActionSiteRequestUpdate        = "projects.site_request.update"
	ActionSiteRequestDelete        = "projects.site_request.delete"
)

const (
	EntityClient              = "projects_client"
	EntitySupplier            = "projects_supplier"
	EntityProject             = "projects_project"
	EntityProjectSite         = "projects_site"
	EntitySiteRequest         = "projects_site_request"
	EntitySiteReport          = "projects_site_report"
	EntitySiteMilestone       = "projects_site_milestone"
	EntitySiteStaff           = "projects_site_staff"
	EntityCatalogItem         = "projects_catalog_item"
	EntityApprovalRule        = "projects_approval_rule"
	EntityApprovalReq         = "projects_approval_request"
	EntityBoq                 = "projects_boq"
	EntityBoqRevision         = "projects_boq_revision"
	EntityBudgetLineSet       = "projects_budget_lines"
	EntityMaterialRequest     = "projects_material_request"
	EntityPurchaseRequisition = "projects_purchase_requisition"
	EntityRfq                 = "projects_rfq"
	EntityQuotation           = "projects_quotation"
	EntityPurchaseOrder       = "projects_purchase_order"
	EntityProcurementSettings = "projects_procurement_settings"
	EntityPolicyRule          = "projects_procurement_policy_rule"
	EntityGoodsReceipt        = "projects_goods_receipt"
	EntityGoodsReturn         = "projects_goods_return"
	EntitySupplierInvoice     = "projects_supplier_invoice"
	EntitySupplierEvaluation  = "projects_supplier_evaluation"
	EntityTender              = "projects_tender"
)

// Entity types known to the approval engine (doc 4.3). 4A acts on supplier;
// the others arrive with their increments but the vocabulary is fixed here so
// rules can be seeded once.
const (
	ApprovalEntitySupplier            = "supplier"
	ApprovalEntityBOQRevision         = "boq_revision"
	ApprovalEntityMaterialRequest     = "material_request"
	ApprovalEntityPurchaseRequisition = "purchase_requisition"
	ApprovalEntityPurchaseOrder       = "purchase_order"
	ApprovalEntitySupplierInvoice     = "supplier_invoice"
	ApprovalEntitySiteRequest         = "site_request"
	ApprovalEntitySiteReport          = "site_report"
	ApprovalEntityTender              = "tender"
	ApprovalEntityPayrollRun          = "payroll_run"
	ApprovalEntityPayrollPayment      = "payroll_payment"
	ApprovalEntityFleetFuelLog        = "fleet_fuel_log"
	ApprovalEntityFleetMaintenanceLog = "fleet_maintenance_log"
)

// Series codes (doc 4.2). They share number_sequences with the HR series.
const (
	SeriesProject  = "PRJ"
	SeriesMR       = "MR"
	SeriesPR       = "PR"
	SeriesRFQ      = "RFQ"
	SeriesPO       = "PO"
	SeriesGRN      = "GRN"
	SeriesGRT      = "GRT"
	SeriesSIN      = "SIN"
	SeriesSI       = "SI"
	SeriesSR       = "SR"
	SeriesJE       = "JE"
	SeriesTRF      = "TRF"
	SeriesSTK      = "STK"
	SeriesVAL      = "VAL"
	SeriesCINV     = "CINV"
	SeriesRCPT     = "RCPT"
	SeriesSupplier = "SUP"
	SeriesClient   = "CLI"
	SeriesTender   = "TND"
	SeriesFL       = "FL"
	SeriesFM       = "FM"
)

// defaultNumberSeries is the built-in answer for a company that never edited
// number_series_settings. A missing row must never stop a document from being
// numbered, which is why the defaults live in code as well as in the seed.
type numberSeries struct {
	Prefix string
	Format string
	Reset  string
}

var defaultNumberSeries = map[string]numberSeries{
	SeriesProject:  {"PRJ", "{PREFIX}-{YYYY}-{SEQ:3}", "yearly"},
	SeriesMR:       {"MR", "{PREFIX}-{PROJ}-{SEQ:4}", "never"},
	SeriesPR:       {"PR", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesRFQ:      {"RFQ", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesPO:       {"PO", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesGRN:      {"GRN", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesGRT:      {"GRT", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesSIN:      {"SIN", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesSI:       {"SI", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesSR:       {"SR", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesJE:       {"JE", "{PREFIX}-{YYYY}-{SEQ:5}", "yearly"},
	SeriesTRF:      {"TRF", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesSTK:      {"STK", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesVAL:      {"VAL", "{PREFIX}-{PROJ}-{SEQ:3}", "never"},
	SeriesCINV:     {"CINV", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesRCPT:     {"RCPT", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesSupplier: {"SUP", "{PREFIX}-{SEQ:4}", "never"},
	SeriesClient:   {"CLI", "{PREFIX}-{SEQ:4}", "never"},
	SeriesTender:   {"TND", "{PREFIX}-{PROJ}-{SEQ:4}", "never"},
	SeriesFL:       {"FL", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
	SeriesFM:       {"FM", "{PREFIX}-{YYYY}-{SEQ:4}", "yearly"},
}

// seriesSettings reads the company's override or falls back to the default.
// q is passed so callers inside a transaction read their own writes.
func (h *ProjectsHandler) seriesSettings(ctx context.Context, q *db.Queries, companyID uint64, series string) (numberSeries, error) {
	def, ok := defaultNumberSeries[series]
	if !ok {
		return numberSeries{}, errors.New("unknown numbering series " + series)
	}
	row, err := q.GetNumberSeriesSetting(ctx, db.GetNumberSeriesSettingParams{
		CompanyID:  companyID,
		SeriesCode: series,
	})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return def, nil
	case err != nil:
		return numberSeries{}, err
	}
	return numberSeries{Prefix: row.Prefix, Format: row.NumberFormat, Reset: row.SequenceReset}, nil
}

// numberSeriesPeriodKey mirrors the hrSeriesPeriodKey rule but reads the stored
// reset column instead of sniffing the format, because number_series_settings
// declares the reset explicitly.
func numberSeriesPeriodKey(reset string, at time.Time) string {
	switch reset {
	case "monthly":
		return at.Format("2006-01")
	case "yearly":
		return at.Format("2006")
	default:
		return numbering.PeriodAll
	}
}

// nextSeriesNumber reserves and renders the next number of any Phase 4 series.
// It must run inside the caller's transaction: same gap-free rule as every
// earlier series, and {PROJ} formats (material requests) need the project code
// the caller already holds.
func (h *ProjectsHandler) nextSeriesNumber(ctx context.Context, q *db.Queries, companyID uint64, series, projectCode string) (string, error) {
	settings, err := h.seriesSettings(ctx, q, companyID, series)
	if err != nil {
		return "", err
	}

	at := tenantNow()
	period := numberSeriesPeriodKey(settings.Reset, at)

	params := db.EnsureNumberSequenceRowParams{
		CompanyID:  companyID,
		SeriesCode: series,
		PeriodKey:  period,
	}
	if err := q.EnsureNumberSequenceRow(ctx, params); err != nil {
		return "", err
	}
	if err := q.BumpNumberSequence(ctx, db.BumpNumberSequenceParams(params)); err != nil {
		return "", err
	}
	seq, err := q.ReadNumberSequence(ctx, db.ReadNumberSequenceParams(params))
	if err != nil {
		return "", err
	}

	companyCode, fiscalStart := h.numberingContext(ctx, companyID)
	return numbering.Render(settings.Format, numbering.Vars{
		Prefix:               settings.Prefix,
		CompanyCode:          companyCode,
		Time:                 at,
		Seq:                  seq,
		FiscalYearStartMonth: fiscalStart,
		Project:              projectCode,
	})
}

// projectScope resolves the caller's view-all flag for the data-scope SQL
// (doc 11). It is the permission the route already loaded, asked again at the
// query boundary so no list can accidentally widen itself.
func (h *ProjectsHandler) projectScope(ctx context.Context, scope Scope) (viewAll int64, userID uint64) {
	if h.callerHas(ctx, rbac.ProjectsViewAll) {
		viewAll = 1
	}
	return viewAll, scope.UserID
}

// canSeeProject answers the data-scope question for one numeric project id.
// It is the read-the-row path where a list query cannot help: attachments,
// members and status changes all address one project directly.
func (h *ProjectsHandler) canSeeProject(ctx context.Context, w http.ResponseWriter, scope Scope, projectID uint64) bool {
	if h.callerHas(ctx, rbac.ProjectsViewAll) {
		return true
	}
	_, err := h.q.GetProjectByIDScoped(ctx, db.GetProjectByIDScopedParams{
		CompanyID: scope.CompanyID,
		ID:        projectID,
		ViewAll:   0,
		UserID:    scope.UserID,
	})
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.ErrorContext(ctx, "project scope check failed", "error", err)
			httpx.WriteInternalError(w)
			return false
		}
		httpx.WriteForbidden(w, "membership in this project")
		return false
	}
	return true
}

// isDuplicateKey reports a MySQL duplicate-entry error (1062) without pulling
// the driver's error type into every handler.
func isDuplicateKey(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "duplicate entry")
}

// isForeignKeyConstraint reports a MySQL RESTRICT/CASCADE-blocked delete or
// update (1451/1452) so handlers can answer 409 instead of a bare 500.
func isForeignKeyConstraint(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "foreign key constraint") ||
		strings.Contains(msg, "cannot delete or update a parent row")
}
