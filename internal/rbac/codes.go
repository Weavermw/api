package rbac

// The Phase 1 permission catalog (doc 7.3). Codes are `module.action` and are
// seeded by migrations only - tenants never create them. Routes are guarded
// with these constants instead of string literals.
const (
	CompanyView        = "company.view"
	CompanyUpdate      = "company.update"
	CompanyDelete      = "company.delete"
	UsersView          = "users.view"
	UsersInvite        = "users.invite"
	UsersUpdate        = "users.update"
	UsersRemove        = "users.remove"
	RolesView          = "roles.view"
	RolesManage        = "roles.manage"
	SubscriptionView   = "subscription.view"
	SubscriptionManage = "subscription.manage"
	AuditView          = "audit.view"
)

// The Phase 2 document catalogue (doc 8). Added by migration
// 20261101120500_documents_permissions.sql to the same permissions table, with the
// same module.action shape.
const (
	DocumentsView           = "documents.view"
	DocumentsCreate         = "documents.create"
	DocumentsUpdate         = "documents.update"
	DocumentsDelete         = "documents.delete"
	DocumentsDownload       = "documents.download"
	DocumentsApprove        = "documents.approve"
	DocumentsShare          = "documents.share"
	DocumentsViewRestricted = "documents.view_restricted"
	DocumentsManageTypes    = "documents.manage_types"
	DocumentsManageFolders  = "documents.manage_folders"
)

// The Phase 3 HR and payroll catalogue (doc 10). Added by migration
// 20261104101200_hr_permissions_and_roles.sql, which is the only authority for
// what an HR permission means - the fourteen hr.* codes init.sql seeded were a
// draft of a shape this module does not use and are wiped by the schema reset.
//
// The split between hr.* and self.* is not cosmetic: hr.* is permission over
// other people's employment records, self.* is permission over your own. A
// directory query guarded by an hr. code must never be reachable with a self.
// code, which is why the two namespaces are kept apart instead of reusing
// hr.employees.view for "see myself".
const (
	HREmployeesView          = "hr.employees.view"
	HREmployeesCreate        = "hr.employees.create"
	HREmployeesUpdate        = "hr.employees.update"
	HREmployeesTerminate     = "hr.employees.terminate"
	HREmployeesViewSensitive = "hr.employees.view_sensitive"
	HRContractsManage        = "hr.contracts.manage"
	HRPayView                = "hr.pay.view"
	HRPayManage              = "hr.pay.manage"
	HRPayApprove             = "hr.pay.approve"
	HRAttendanceView         = "hr.attendance.view"
	HRAttendanceRecord       = "hr.attendance.record"
	HRAttendanceApprove      = "hr.attendance.approve"
	HRPieceworkRecord        = "hr.piecework.record"
	HRPieceworkApprove       = "hr.piecework.approve"
	HRLeaveView              = "hr.leave.view"
	HRLeaveApprove           = "hr.leave.approve"
	HRLeaveApproveAny        = "hr.leave.approve_any"
	HRLeaveAdjust            = "hr.leave.adjust"
	HRLoansManage            = "hr.loans.manage"
	HRPayrollView            = "hr.payroll.view"
	HRPayrollRun             = "hr.payroll.run"
	HRPayrollApprove         = "hr.payroll.approve"
	HRPayrollPay             = "hr.payroll.pay"
	HRDisciplinaryManage     = "hr.disciplinary.manage"
	HRReportsView            = "hr.reports.view"
	HRSettingsManage         = "hr.settings.manage"
)

// The self-service codes (doc 10). Every system role holds these three, because
// an HR manager and a payroll officer are themselves employees with leave and
// payslips of their own.
const (
	SelfProfileView  = "self.profile.view"
	SelfLeaveRequest = "self.leave.request"
	SelfPayslipsView = "self.payslips.view"
)

// The Phase 4 catalogue (projects doc 12). Added by migration
// 20261105130800_projects_permissions.sql. The namespaces map to the document
// flow: clients and suppliers are the trading partners, projects is the data
// scope root, catalog the item vocabulary, boq the plan, and mr/pr/rfq/po/grn/
// invoice are the stages of one purchase, with procurement.* covering the
// cross-stage reads, reports and settings.
const (
	ClientsView           = "clients.view"
	ClientsManage         = "clients.manage"
	SuppliersView         = "suppliers.view"
	SuppliersManage       = "suppliers.manage"
	SuppliersApprove      = "suppliers.approve"
	SuppliersViewBank     = "suppliers.view_bank"
	ProjectsView          = "projects.view"
	ProjectsViewAll       = "projects.view_all"
	ProjectsCreate        = "projects.create"
	ProjectsUpdate        = "projects.update"
	ProjectsManageMembers = "projects.manage_members"
	CatalogView           = "catalog.view"
	CatalogManage         = "catalog.manage"
	BOQView               = "boq.view"
	BOQViewRates          = "boq.view_rates"
	BOQEdit               = "boq.edit"
	BOQApprove            = "boq.approve"
	MRCreate              = "mr.create"
	MRApprove             = "mr.approve"
	PRCreate              = "pr.create"
	PRApprove             = "pr.approve"
	RFQManage             = "rfq.manage"
	RFQAward              = "rfq.award"
	POCreate              = "po.create"
	POApprove             = "po.approve"
	POIssue               = "po.issue"
	GRNManage             = "grn.manage"
	InvoiceCapture        = "invoice.capture"
	InvoiceApprove        = "invoice.approve"
	ProcurementView       = "procurement.view"
	ProcurementReports    = "procurement.reports"
	ProcurementSettings   = "procurement.settings"
	SitesView             = "sites.view"
	SiteRequestsCreate    = "sites.requests.create"
	SiteReportsCreate     = "sites.reports.create"
	SitesReportsView      = "sites.reports.view"
	SiteMilestonesManage  = "sites.milestones.manage"
	SiteRequestsApprove   = "sites.requests.approve"
	SitesStaffManage      = "sites.staff.manage"
	SitesAttendanceView   = "sites.attendance.view"
	SitesAttendanceManage = "sites.attendance.manage"
	SitesAttendanceSelf   = "sites.attendance.self"
	SitesStoreManage      = "sites.store.manage"

	// Phase 6: inventory, equipment and tools (phase-6-7 doc section 4.7).
	InventoryView            = "inventory.view"
	InventoryViewCost        = "inventory.view_cost"
	InventoryManageStore     = "inventory.manage_stores"
	InventoryReceive         = "inventory.receive"
	InventoryIssue           = "inventory.issue"
	InventoryIssueApprove    = "inventory.issue_approve"
	InventoryTransfer        = "inventory.transfer"
	InventoryTransferApprove = "inventory.transfer_approve"
	InventoryStocktake       = "inventory.stocktake"
	InventoryAdjust          = "inventory.adjust"
	InventoryAdjustApprove   = "inventory.adjust_approve"
	InventoryReports         = "inventory.reports"
	EquipmentView            = "equipment.view"
	EquipmentManage          = "equipment.manage"
	EquipmentLogUsage        = "equipment.log_usage"
	ToolsCheckout            = "tools.checkout"

	// Phase 7: finance (phase-6-7 doc section 5.11).
	FinanceView                  = "finance.view"
	FinanceAccountsManage        = "finance.accounts_manage"
	FinanceJournalCreate         = "finance.journal_create"
	FinanceJournalApprove        = "finance.journal_approve"
	FinanceAPView                = "finance.ap_view"
	FinancePaymentPrepare        = "finance.payment_prepare"
	FinancePaymentApprove        = "finance.payment_approve"
	FinancePaymentRelease        = "finance.payment_release"
	FinanceViewBank              = "finance.view_bank"
	FinanceBankReconcile         = "finance.bank_reconcile"
	FinanceARView                = "finance.ar_view"
	FinanceValuationPrepare      = "finance.valuation_prepare"
	FinanceValuationApprove      = "finance.valuation_approve"
	FinanceInvoiceIssue          = "finance.invoice_issue"
	FinanceReceiptRecord         = "finance.receipt_record"
	FinanceRetentionManage       = "finance.retention_manage"
	FinanceExpenseClaim          = "finance.expense_claim"
	FinanceExpenseApprove        = "finance.expense_approve"
	FinanceAssetsManage          = "finance.assets_manage"
	FinanceTaxView               = "finance.tax_view"
	FinanceTaxManage             = "finance.tax_manage"
	FinancePeriodClose           = "finance.period_close"
	FinanceReports               = "finance.reports"
	FinanceProjectCostView       = "finance.project_cost_view"
	FinanceSettings              = "finance.settings"
	FinancePayrollPaymentPrepare = "finance.payroll_payment_prepare"

	TendersView    = "tenders.view"
	TendersManage  = "tenders.manage"
	TendersApprove = "tenders.approve"

	FleetView   = "fleet.view"
	FleetManage = "fleet.manage"
)
