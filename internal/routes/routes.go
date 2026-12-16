package routes

import (
	"net/http"

	"github.com/konzani/buildflow/internal/auth"
	"github.com/konzani/buildflow/internal/brand"
	"github.com/konzani/buildflow/internal/handlers"
	"github.com/konzani/buildflow/internal/rbac"
)

// Handlers groups every Phase 1 and Phase 2 handler so route registration stays in one
// place and the wiring order is impossible to miss.
type Handlers struct {
	Auth        *handlers.AuthHandler
	Company     *handlers.CompanyHandler
	Users       *handlers.UserHandler
	Invitations *handlers.InvitationHandler
	Roles       *handlers.RoleHandler
	Permissions *handlers.PermissionHandler
	Audit       *handlers.AuditHandler
	Sessions    *handlers.SessionHandler
	// Phase 2: Documents
	Documents     *handlers.DocumentsHandler
	DocumentTypes *handlers.DocumentTypesHandler
	Folders       *handlers.FoldersHandler
	Files         *handlers.FilesHandler
	Tags          *handlers.TagsHandler
	// Phase 3: HR
	HR *handlers.HRHandler
	// Phase 4: projects, catalog and procurement
	Projects *handlers.ProjectsHandler
}

// RegisterRoutes mounts the Phase 1 API (doc 8).
//
// Every protected route runs auth first and then the permission check, in that
// order, because rbac reads the identity out of the verified token. A route with
// an empty permission code only has to be signed in - that is deliberate for
// things a member must be able to do to themselves (logout, /v1/me, sessions).
func RegisterRoutes(mux *http.ServeMux, h Handlers, authMiddleware *auth.Middleware, permissions *rbac.Service) {
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	})
	// Platform health checks hit /; answer 200 with a service descriptor so the
	// app is never marked down for a missing route.
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"service":"weaver360-api","status":"ok"}`))
	})

	// --- Public ---------------------------------------------------------------
	// No token here by design: registration, sign-in and recovery are how a
	// token is obtained, and accepting an invitation is authenticated by its
	// single-use token.
	mux.HandleFunc("POST /v1/auth/login", h.Auth.Login)
	mux.HandleFunc("POST /v1/auth/refresh", h.Auth.Refresh)
	mux.HandleFunc("POST /v1/auth/register-company", h.Company.RegisterCompany)
	mux.HandleFunc("POST /v1/demo-requests", h.Company.SubmitDemoRequest)
	mux.HandleFunc("GET /v1/public/billing", h.Company.PublicBilling)
	mux.HandleFunc("GET /v1/public/config", h.Company.PublicConfig)
	// Public brand logo so emails can render <img> headers.
	mux.HandleFunc("GET /v1/public/brand-logo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(brand.LogoPNG)
	})
	mux.HandleFunc("GET /v1/subscription/payments/gateway/callback", h.Company.GatewayCallback)
	mux.HandleFunc("POST /v1/auth/forgot-password", h.Auth.ForgotPassword)
	mux.HandleFunc("POST /v1/auth/reset-password", h.Auth.ResetPassword)
	mux.HandleFunc("POST /v1/auth/verify-email", h.Auth.VerifyEmail)
	mux.HandleFunc("GET /v1/auth/verify-email", h.Auth.VerifyEmailLink)
	mux.HandleFunc("POST /v1/invitations/accept", h.Invitations.AcceptInvitation)

	// --- Signed in, no specific permission ------------------------------------
	mux.Handle("POST /v1/auth/logout", authMiddleware.Required(http.HandlerFunc(h.Auth.Logout)))
	mux.Handle("POST /v1/auth/logout-all", authMiddleware.Required(http.HandlerFunc(h.Auth.LogoutAll)))
	mux.Handle("POST /v1/auth/switch-company", authMiddleware.Required(http.HandlerFunc(h.Auth.SwitchCompany)))
	mux.Handle("GET /v1/me", authMiddleware.Required(http.HandlerFunc(h.Auth.Me)))
	mux.Handle("POST /v1/auth/resend-verification", authMiddleware.Required(http.HandlerFunc(h.Auth.ResendVerification)))
	mux.Handle("GET /v1/companies", authMiddleware.Required(http.HandlerFunc(h.Company.ListMyCompanies)))
	mux.Handle("GET /v1/sessions", authMiddleware.Required(http.HandlerFunc(h.Sessions.ListSessions)))
	mux.Handle("DELETE /v1/sessions/{public_id}", authMiddleware.Required(http.HandlerFunc(h.Sessions.RevokeSession)))

	// --- Company --------------------------------------------------------------
	protect(mux, authMiddleware, permissions, "GET", "/v1/company", rbac.CompanyView, h.Company.GetCompany)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/company", rbac.CompanyUpdate, h.Company.UpdateCompany)
	protect(mux, authMiddleware, permissions, "POST", "/v1/company/logo", rbac.CompanyUpdate, h.Company.UploadCompanyLogo)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/company/logo", rbac.CompanyUpdate, h.Company.DeleteCompanyLogo)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/company", rbac.CompanyDelete, h.Company.CloseCompany)
	protect(mux, authMiddleware, permissions, "GET", "/v1/company/settings", rbac.CompanyView, h.Company.GetSettings)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/company/settings", rbac.CompanyUpdate, h.Company.UpdateSettings)

	// --- Members and invitations ---------------------------------------------
	protect(mux, authMiddleware, permissions, "GET", "/v1/users/members", rbac.UsersView, h.Users.ListMembers)
	protect(mux, authMiddleware, permissions, "POST", "/v1/users/members", rbac.UsersInvite, h.Users.AddMember)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/users/members/{public_id}", rbac.UsersUpdate, h.Users.UpdateMember)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/users/members/{public_id}", rbac.UsersRemove, h.Users.RemoveMember)
	protect(mux, authMiddleware, permissions, "POST", "/v1/users/members/{public_id}/reset-password", rbac.UsersUpdate, h.Users.ResetMemberPassword)
	protect(mux, authMiddleware, permissions, "POST", "/v1/users/invite", rbac.UsersInvite, h.Invitations.InviteUser)
	protect(mux, authMiddleware, permissions, "GET", "/v1/invitations", rbac.UsersView, h.Invitations.ListInvitations)
	protect(mux, authMiddleware, permissions, "POST", "/v1/invitations/{public_id}/revoke", rbac.UsersInvite, h.Invitations.RevokeInvitation)

	// --- Roles and permissions ------------------------------------------------
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/permissions", []string{rbac.RolesView, rbac.RolesManage}, h.Permissions.ListPermissions)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/permissions/modules", []string{rbac.RolesView, rbac.RolesManage}, h.Permissions.ListModules)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/roles", []string{rbac.RolesView, rbac.RolesManage}, h.Roles.ListRoles)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/system-roles", []string{rbac.RolesView, rbac.RolesManage}, h.Roles.ListSystemRoles)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/roles/{public_id}", []string{rbac.RolesView, rbac.RolesManage}, h.Roles.GetRole)
	protect(mux, authMiddleware, permissions, "POST", "/v1/roles", rbac.RolesManage, h.Roles.CreateRole)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/roles/{public_id}", rbac.RolesManage, h.Roles.UpdateRole)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/roles/{public_id}", rbac.RolesManage, h.Roles.DeleteRole)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/roles/{public_id}/permissions", rbac.RolesManage, h.Roles.ReplacePermissions)
	protect(mux, authMiddleware, permissions, "POST", "/v1/roles/{public_id}/duplicate", rbac.RolesManage, h.Roles.DuplicateRole)

	// --- Subscription and audit ----------------------------------------------
	protect(mux, authMiddleware, permissions, "GET", "/v1/subscription", rbac.SubscriptionView, h.Company.GetSubscription)
	protect(mux, authMiddleware, permissions, "GET", "/v1/plans", rbac.SubscriptionView, h.Company.ListPlans)
	mux.Handle("GET /v1/admin/companies", authMiddleware.Required(http.HandlerFunc(h.Company.AdminCompanies)))
	mux.Handle("GET /v1/admin/payments", authMiddleware.Required(http.HandlerFunc(h.Company.AdminPayments)))
	mux.Handle("GET /v1/admin/pending-approvals", authMiddleware.Required(http.HandlerFunc(h.Company.AdminPendingApprovals)))
	mux.Handle("POST /v1/admin/companies/{public_id}/status", authMiddleware.Required(http.HandlerFunc(h.Company.AdminSetCompanyStatus)))
	mux.Handle("GET /v1/admin/subscriptions", authMiddleware.Required(http.HandlerFunc(h.Company.AdminSubscriptions)))
	mux.Handle("POST /v1/admin/payments/{public_id}/confirm", authMiddleware.Required(http.HandlerFunc(h.Company.AdminConfirmPayment)))
	mux.Handle("POST /v1/admin/payments/{public_id}/resend-invoice", authMiddleware.Required(http.HandlerFunc(h.Company.AdminResendInvoice)))
	mux.Handle("POST /v1/admin/payments/{public_id}/cancel", authMiddleware.Required(http.HandlerFunc(h.Company.AdminCancelPayment)))
	mux.Handle("POST /v1/admin/companies/{public_id}/subscription", authMiddleware.Required(http.HandlerFunc(h.Company.AdminSwitchSubscription)))
	mux.Handle("PUT /v1/admin/companies/{public_id}/limits", authMiddleware.Required(http.HandlerFunc(h.Company.AdminUpdateCompanyLimits)))
	mux.Handle("GET /v1/admin/payment-settings", authMiddleware.Required(http.HandlerFunc(h.Company.AdminGetPaymentSettings)))
	mux.Handle("PUT /v1/admin/payment-settings", authMiddleware.Required(http.HandlerFunc(h.Company.AdminUpdatePaymentSettings)))
	mux.Handle("PUT /v1/admin/plans/{code}", authMiddleware.Required(http.HandlerFunc(h.Company.AdminUpdatePlanPricing)))
	mux.Handle("GET /v1/admin/plans/{code}/pricing-history", authMiddleware.Required(http.HandlerFunc(h.Company.AdminPlanPricingHistory)))
	mux.Handle("POST /v1/admin/plans", authMiddleware.Required(http.HandlerFunc(h.Company.AdminCreatePlan)))
	mux.Handle("GET /v1/admin/demo-requests", authMiddleware.Required(http.HandlerFunc(h.Company.AdminListDemoRequests)))
	mux.Handle("POST /v1/admin/demo-requests/{id}/status", authMiddleware.Required(http.HandlerFunc(h.Company.AdminUpdateDemoRequestStatus)))
	protect(mux, authMiddleware, permissions, "GET", "/v1/plans/{code}/pricing", rbac.SubscriptionView, h.Company.GetPlanPricing)
	protect(mux, authMiddleware, permissions, "POST", "/v1/subscription/change-plan", rbac.SubscriptionManage, h.Company.ChangePlan)
	protect(mux, authMiddleware, permissions, "POST", "/v1/subscription/payments/{public_id}/submit", rbac.SubscriptionManage, h.Company.SubmitPaymentDetails)
	protect(mux, authMiddleware, permissions, "POST", "/v1/subscription/payments/{public_id}/pay", rbac.SubscriptionManage, h.Company.InitiateGatewayPayment)
	protect(mux, authMiddleware, permissions, "POST", "/v1/subscription/payments/{public_id}/cancel", rbac.SubscriptionManage, h.Company.CancelPayment)
	protect(mux, authMiddleware, permissions, "GET", "/v1/subscription/payments", rbac.SubscriptionView, h.Company.ListPayments)
	protect(mux, authMiddleware, permissions, "GET", "/v1/subscription/invoices", rbac.SubscriptionView, h.Company.ListInvoices)
	protect(mux, authMiddleware, permissions, "GET", "/v1/subscription/invoices/{public_id}", rbac.SubscriptionView, h.Company.GetInvoice)
	protect(mux, authMiddleware, permissions, "GET", "/v1/subscription/invoices/{public_id}/pdf", rbac.SubscriptionView, h.Company.GetInvoicePDF)
	protect(mux, authMiddleware, permissions, "POST", "/v1/subscription/cancel", rbac.SubscriptionManage, h.Company.CancelSubscription)
	protect(mux, authMiddleware, permissions, "GET", "/v1/audit-logs", rbac.AuditView, h.Audit.ListAuditLogs)

	// --- Phase 2: Documents --------------------------------------------------
	// Document types
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/document-types", []string{rbac.DocumentsView, rbac.SitesView}, h.DocumentTypes.ListDocumentTypes)
	protect(mux, authMiddleware, permissions, "POST", "/v1/document-types", rbac.DocumentsManageTypes, h.DocumentTypes.CreateDocumentType)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/document-types/{public_id}", rbac.DocumentsManageTypes, h.DocumentTypes.UpdateDocumentType)
	protect(mux, authMiddleware, permissions, "GET", "/v1/document-types/{public_id}/preview-number", rbac.DocumentsManageTypes, h.DocumentTypes.PreviewNumber)

	// Folders
	protect(mux, authMiddleware, permissions, "GET", "/v1/folders", rbac.DocumentsView, h.Folders.ListFolders)
	protect(mux, authMiddleware, permissions, "POST", "/v1/folders", rbac.DocumentsManageFolders, h.Folders.CreateFolder)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/folders/{public_id}", rbac.DocumentsManageFolders, h.Folders.UpdateFolder)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/folders/{public_id}", rbac.DocumentsManageFolders, h.Folders.DeleteFolder)

	// Files
	protect(mux, authMiddleware, permissions, "POST", "/v1/files", rbac.DocumentsCreate, h.Files.UploadFile)

	// Documents
	protect(mux, authMiddleware, permissions, "GET", "/v1/documents/expiring", rbac.DocumentsView, h.Documents.ListExpiringDocuments)
	protect(mux, authMiddleware, permissions, "GET", "/v1/documents", rbac.DocumentsView, h.Documents.ListDocuments)
	protect(mux, authMiddleware, permissions, "POST", "/v1/documents", rbac.DocumentsCreate, h.Documents.CreateDocument)
	// Document lifecycle (submit, approve, reject, archive) - must be before general document routes
	protect(mux, authMiddleware, permissions, "POST", "/v1/documents/{public_id}/submit", rbac.DocumentsUpdate, h.Documents.SubmitDocument)
	protect(mux, authMiddleware, permissions, "POST", "/v1/documents/{public_id}/approve", rbac.DocumentsApprove, h.Documents.ApproveDocument)
	protect(mux, authMiddleware, permissions, "POST", "/v1/documents/{public_id}/reject", rbac.DocumentsApprove, h.Documents.RejectDocument)
	protect(mux, authMiddleware, permissions, "POST", "/v1/documents/{public_id}/archive", rbac.DocumentsUpdate, h.Documents.ArchiveDocument)
	// Document versions - must be before general document routes
	protect(mux, authMiddleware, permissions, "POST", "/v1/documents/{public_id}/versions", rbac.DocumentsCreate, h.Documents.AddVersion)
	protect(mux, authMiddleware, permissions, "GET", "/v1/documents/{public_id}/versions/{version}/download", rbac.DocumentsDownload, h.Documents.DownloadVersion)
	// Document shares
	protect(mux, authMiddleware, permissions, "PUT", "/v1/documents/{public_id}/shares", rbac.DocumentsShare, h.Documents.SetShares)
	// General document routes - must be after specific routes
	protect(mux, authMiddleware, permissions, "GET", "/v1/documents/{public_id}", rbac.DocumentsView, h.Documents.GetDocument)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/documents/{public_id}", rbac.DocumentsUpdate, h.Documents.UpdateDocument)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/documents/{public_id}", rbac.DocumentsDelete, h.Documents.DeleteDocument)

	// Tags
	protect(mux, authMiddleware, permissions, "GET", "/v1/tags", rbac.DocumentsView, h.Tags.ListTags)
	protect(mux, authMiddleware, permissions, "POST", "/v1/tags", rbac.DocumentsCreate, h.Tags.CreateTag)

	// --- Phase 3: HR ---------------------------------------------------------
	//
	// The read/write split on the reference lists is deliberate. Departments and
	// positions are guarded by hr.employees.view rather than hr.settings.manage,
	// because a site manager opening the employee screen needs the two pickers filled
	// and holds no settings permission; pay groups, pension funds, pay components and
	// pay setups are guarded by hr.pay.view, because they answer "what does this person
	// cost", which the manager's role does not get to ask. Leave types sit under
	// hr.leave.view for the same reason departments do - every approver has to be able
	// to read the rule before deciding against it.
	//
	// Doc 16's separation of duties is enforced inside the handlers rather than here,
	// because it is about which row a caller may touch and not about which code they
	// hold: a pay change can only be approved by somebody other than the person who
	// requested it, and a payroll run cannot be approved or paid by whoever built it.

	// Departments
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/departments", rbac.HREmployeesView, h.HR.ListDepartments)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/departments", rbac.HRSettingsManage, h.HR.CreateDepartment)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/departments/{public_id}", rbac.HRSettingsManage, h.HR.UpdateDepartment)

	// Job positions
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/positions", rbac.HREmployeesView, h.HR.ListPositions)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/positions", rbac.HRSettingsManage, h.HR.CreatePosition)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/positions/{public_id}", rbac.HRSettingsManage, h.HR.UpdatePosition)

	// Pay groups
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/pay-groups", rbac.HRPayView, h.HR.ListPayGroups)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pay-groups", rbac.HRSettingsManage, h.HR.CreatePayGroup)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/pay-groups/{public_id}", rbac.HRSettingsManage, h.HR.UpdatePayGroup)

	// Pension funds
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/pension-funds", rbac.HRPayView, h.HR.ListPensionFunds)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pension-funds", rbac.HRSettingsManage, h.HR.CreatePensionFund)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/pension-funds/{public_id}", rbac.HRSettingsManage, h.HR.UpdatePensionFund)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/pension-funds/{public_id}/rates", rbac.HRPayView, h.HR.ListPensionFundRates)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pension-funds/{public_id}/rates", rbac.HRSettingsManage, h.HR.CreatePensionFundRate)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pension-fund-rates/{public_id}/versions", rbac.HRSettingsManage, h.HR.CreatePensionFundRateVersion)

	// HR settings (numbering formats, approval switches, statutory toggles)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/settings", rbac.HRSettingsManage, h.HR.GetSettings)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/settings", rbac.HRSettingsManage, h.HR.UpdateSettings)

	// Employees. GetEmployee answers with a national ID only for a caller who also
	// holds hr.employees.view_sensitive and audits the read either way, so the route
	// guard stays on the ordinary view code.
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/employees", rbac.HREmployeesView, h.HR.ListEmployees)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/employees", rbac.HREmployeesCreate, h.HR.CreateEmployee)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/employees/{public_id}", rbac.HREmployeesView, h.HR.GetEmployee)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/employees/{public_id}", rbac.HREmployeesUpdate, h.HR.UpdateEmployee)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/employees/{public_id}/terminate", rbac.HREmployeesTerminate, h.HR.TerminateEmployee)
	// Bringing somebody back is the same weight of decision as letting them go, and
	// there is no separate code in doc 11 for it.
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/employees/{public_id}/biometrics", rbac.HREmployeesView, h.HR.ListEmployeeBiometrics)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/employees/{public_id}/biometrics", rbac.HREmployeesUpdate, h.HR.EnrolEmployeeBiometric)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/hr/employees/{public_id}/biometrics/{biometric_public_id}", rbac.HREmployeesUpdate, h.HR.DeleteEmployeeBiometric)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/employees/{public_id}/reactivate", rbac.HREmployeesTerminate, h.HR.ReactivateEmployee)

	// Employee documents: the CV, ID copy, certificate, offer letter and signed contract
	// filed on a person's record. Reading the list is the ordinary employee-view
	// permission; attaching or detaching is the same weight as editing the record. The
	// document bytes themselves stay governed by the Phase 2 /v1/documents endpoints, so
	// these routes only move the link and never expose content a caller could not already
	// download.
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/employees/{public_id}/documents", rbac.HREmployeesView, h.HR.ListEmployeeDocuments)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/employees/{public_id}/documents", rbac.HREmployeesUpdate, h.HR.AttachEmployeeDocument)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/hr/employees/{public_id}/documents/{document_public_id}", rbac.HREmployeesUpdate, h.HR.DetachEmployeeDocument)

	// Contracts
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/contracts", rbac.HRContractsManage, h.HR.ListContracts)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/employees/{public_id}/contracts", rbac.HRContractsManage, h.HR.CreateEmployeeContract)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/employees/{public_id}/contracts", rbac.HRContractsManage, h.HR.ListEmployeeContracts)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/contracts/{public_id}", rbac.HRContractsManage, h.HR.GetContract)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/contracts/{public_id}", rbac.HRContractsManage, h.HR.UpdateContract)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/contracts/{public_id}/activate", rbac.HRContractsManage, h.HR.ActivateContract)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/contracts/{public_id}/end", rbac.HRContractsManage, h.HR.EndContract)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/hr/contracts/{public_id}", rbac.HRContractsManage, h.HR.DeleteContract)

	// Pay components: the payslip catalogue
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/pay-components", rbac.HRPayView, h.HR.ListPayComponents)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pay-components", rbac.HRPayManage, h.HR.CreatePayComponent)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/pay-components/{public_id}", rbac.HRPayManage, h.HR.UpdatePayComponent)

	// What one employee draws from the catalogue
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/employees/{public_id}/pay-components", rbac.HRPayView, h.HR.ListEmployeePayComponents)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/hr/employees/{public_id}/pay-components", rbac.HRPayManage, h.HR.PutEmployeePayComponent)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/hr/employees/{public_id}/pay-components/{entry_public_id}", rbac.HRPayManage, h.HR.DeleteEmployeePayComponent)

	// Pay setups: the rate a person is paid on and the approval behind it
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/pay-setups", rbac.HRPayView, h.HR.ListPaySetups)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pay-setups", rbac.HRPayManage, h.HR.CreatePaySetup)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/employees/{public_id}/pay-setups", rbac.HRPayView, h.HR.ListEmployeePaySetups)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/employees/{public_id}/pay-setups", rbac.HRPayManage, h.HR.CreateEmployeePaySetup)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/pay-setups/{public_id}", rbac.HRPayView, h.HR.GetPaySetup)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pay-setups/{public_id}/approve", rbac.HRPayApprove, h.HR.ApprovePaySetup)

	// Payroll runs: draft → calculated → approved → paid
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/payroll/runs", rbac.HRPayrollView, h.HR.ListPayrollRuns)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/payroll/runs", rbac.HRPayrollRun, h.HR.CreatePayrollRun)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/payroll/runs/{public_id}", rbac.HRPayrollView, h.HR.GetPayrollRun)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/payroll/runs/{public_id}/calculate", rbac.HRPayrollRun, h.HR.CalculatePayrollRun)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/payroll/runs/{public_id}/approve", rbac.HRPayrollApprove, h.HR.ApprovePayrollRun)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/payroll/runs/{public_id}/pay", rbac.HRPayrollPay, h.HR.MarkPayrollRunPaid)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/payroll/runs/{public_id}/payment-account", rbac.HRPayrollPay, h.HR.SetPayrollPaymentAccount)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/payroll/runs/{public_id}/cancel", rbac.HRPayrollRun, h.HR.CancelPayrollRun)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/hr/payroll/runs/{public_id}", rbac.HRPayrollRun, h.HR.DeletePayrollRun)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pay-setups/{public_id}/cancel", rbac.HRPayManage, h.HR.CancelPaySetup)

	// Statutory tax tables (platform-managed) and the pay estimate that mirrors
	// payroll calculation for the pay setup form. Writes publish new versions;
	// old schedules stay for payroll history.
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/tax-tables", rbac.HRPayView, h.HR.ListTaxTables)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/tax-tables", rbac.HRSettingsManage, h.HR.CreateTaxTable)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/tax-tables/{id}/versions", rbac.HRSettingsManage, h.HR.CreateTaxTableVersion)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/pay-estimate", rbac.HRPayView, h.HR.EstimatePay)

	// Leave types: the rules behind a balance
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/leave-types", rbac.HRLeaveView, h.HR.ListLeaveTypes)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/leave-types", rbac.HRSettingsManage, h.HR.CreateLeaveType)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/leave-types/{public_id}", rbac.HRLeaveView, h.HR.GetLeaveType)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/hr/leave-types/{public_id}", rbac.HRSettingsManage, h.HR.UpdateLeaveType)

	// --- Fleet: vehicles, fuel logs, maintenance logs ------------------------
	//
	// fleet.view reads the register and the logs; fleet.manage writes them and
	// submits them into the approval engine. Approval itself is not a fleet
	// permission - the seeded approval rules route fuel and maintenance spend
	// to the approver roles, and the outcome handlers post the finance events.

	// Vehicles
	protect(mux, authMiddleware, permissions, "GET", "/v1/fleet/vehicles", rbac.FleetView, h.Projects.ListVehicles)
	protect(mux, authMiddleware, permissions, "POST", "/v1/fleet/vehicles", rbac.FleetManage, h.Projects.CreateVehicle)
	protect(mux, authMiddleware, permissions, "GET", "/v1/fleet/vehicles/{public_id}", rbac.FleetView, h.Projects.GetVehicle)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/fleet/vehicles/{public_id}", rbac.FleetManage, h.Projects.UpdateVehicle)

	// Fuel logs: draft -> submit -> approval -> posted (finance event)
	protect(mux, authMiddleware, permissions, "GET", "/v1/fleet/fuel-logs", rbac.FleetView, h.Projects.ListFuelLogs)
	protect(mux, authMiddleware, permissions, "POST", "/v1/fleet/fuel-logs", rbac.FleetManage, h.Projects.CreateFuelLog)
	protect(mux, authMiddleware, permissions, "GET", "/v1/fleet/fuel-logs/{public_id}", rbac.FleetView, h.Projects.GetFuelLog)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/fleet/fuel-logs/{public_id}", rbac.FleetManage, h.Projects.DeleteFuelLog)
	protect(mux, authMiddleware, permissions, "POST", "/v1/fleet/fuel-logs/{public_id}/submit", rbac.FleetManage, h.Projects.SubmitFuelLog)

	// Maintenance logs: same lifecycle as fuel
	protect(mux, authMiddleware, permissions, "GET", "/v1/fleet/maintenance-logs", rbac.FleetView, h.Projects.ListMaintenanceLogs)
	protect(mux, authMiddleware, permissions, "POST", "/v1/fleet/maintenance-logs", rbac.FleetManage, h.Projects.CreateMaintenanceLog)
	protect(mux, authMiddleware, permissions, "GET", "/v1/fleet/maintenance-logs/{public_id}", rbac.FleetView, h.Projects.GetMaintenanceLog)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/fleet/maintenance-logs/{public_id}", rbac.FleetManage, h.Projects.DeleteMaintenanceLog)
	protect(mux, authMiddleware, permissions, "POST", "/v1/fleet/maintenance-logs/{public_id}/submit", rbac.FleetManage, h.Projects.SubmitMaintenanceLog)

	// --- Phase 4A: clients, suppliers, projects, catalog, approvals ---------
	//
	// The handlers enforce their own finer rules (bank-number reads, approval
	// eligibility, data scope), so these guards carry the module.code a role
	// matrix entry answers, mirroring doc 12.

	// Units of measure
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/catalog/units", []string{rbac.CatalogView, rbac.SitesView}, h.Projects.ListUnits)
	protect(mux, authMiddleware, permissions, "POST", "/v1/catalog/units", rbac.CatalogManage, h.Projects.CreateUnit)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/catalog/units/{public_id}", rbac.CatalogManage, h.Projects.UpdateUnit)

	// Numbering series settings
	protect(mux, authMiddleware, permissions, "GET", "/v1/procurement/number-series", rbac.ProcurementSettings, h.Projects.ListNumberSeries)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/procurement/number-series", rbac.ProcurementSettings, h.Projects.PutNumberSeries)

	// Clients
	protect(mux, authMiddleware, permissions, "GET", "/v1/clients", rbac.ClientsView, h.Projects.ListClients)
	protect(mux, authMiddleware, permissions, "POST", "/v1/clients", rbac.ClientsManage, h.Projects.CreateClient)
	protect(mux, authMiddleware, permissions, "GET", "/v1/clients/{public_id}", rbac.ClientsView, h.Projects.GetClient)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/clients/{public_id}", rbac.ClientsManage, h.Projects.UpdateClient)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/clients/{public_id}", rbac.ClientsManage, h.Projects.DeleteClient)
	protect(mux, authMiddleware, permissions, "POST", "/v1/clients/{public_id}/contacts", rbac.ClientsManage, h.Projects.AddClientContact)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/clients/{public_id}/contacts/{contact_public_id}", rbac.ClientsManage, h.Projects.UpdateClientContact)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/clients/{public_id}/contacts/{contact_public_id}", rbac.ClientsManage, h.Projects.DeleteClientContact)

	// Suppliers. GetSupplier additionally gates the sealed bank numbers on
	// suppliers.view_bank inside the handler and audits the read.
	protect(mux, authMiddleware, permissions, "GET", "/v1/suppliers", rbac.SuppliersView, h.Projects.ListSuppliers)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers", rbac.SuppliersManage, h.Projects.CreateSupplier)
	protect(mux, authMiddleware, permissions, "GET", "/v1/suppliers/{public_id}", rbac.SuppliersView, h.Projects.GetSupplier)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/suppliers/{public_id}", rbac.SuppliersManage, h.Projects.UpdateSupplier)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers/{public_id}/status", rbac.SuppliersApprove, h.Projects.SetSupplierStatus)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers/{public_id}/approve", rbac.SuppliersApprove, h.Projects.ApproveSupplier)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers/{public_id}/suspend", rbac.SuppliersApprove, h.Projects.SuspendSupplier)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers/{public_id}/blacklist", rbac.SuppliersApprove, h.Projects.BlacklistSupplier)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers/{public_id}/contacts", rbac.SuppliersManage, h.Projects.AddSupplierContact)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/suppliers/{public_id}/contacts/{contact_public_id}", rbac.SuppliersManage, h.Projects.UpdateSupplierContact)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/suppliers/{public_id}/contacts/{contact_public_id}", rbac.SuppliersManage, h.Projects.DeleteSupplierContact)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers/{public_id}/payment-accounts", rbac.SuppliersManage, h.Projects.PutPaymentAccount)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/suppliers/{public_id}/payment-accounts/{account_public_id}", rbac.SuppliersManage, h.Projects.UpdatePaymentAccount)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/suppliers/{public_id}/payment-accounts/{account_public_id}", rbac.SuppliersManage, h.Projects.DeletePaymentAccount)
	// Supplier evaluations: the ratings the spend-and-ranking report averages.
	// Reading them is the ordinary supplier view; recording one is the same
	// weight as editing the register entry.
	protect(mux, authMiddleware, permissions, "GET", "/v1/suppliers/{public_id}/evaluations", rbac.SuppliersView, h.Projects.ListSupplierEvaluations)
	protect(mux, authMiddleware, permissions, "POST", "/v1/suppliers/{public_id}/evaluations", rbac.SuppliersManage, h.Projects.CreateSupplierEvaluation)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/suppliers/{public_id}/categories", rbac.SuppliersManage, h.Projects.SetSupplierCategories)
	protect(mux, authMiddleware, permissions, "GET", "/v1/supplier-categories", rbac.SuppliersView, h.Projects.ListSupplierCategories)
	protect(mux, authMiddleware, permissions, "POST", "/v1/supplier-categories", rbac.ProcurementSettings, h.Projects.CreateSupplierCategory)

	// Projects. List and Get answer inside the caller's data scope (doc 11):
	// projects.view sees your own projects, projects.view_all sees every one.
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects", rbac.ProjectsView, h.Projects.ListProjects)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects", rbac.ProjectsCreate, h.Projects.CreateProject)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}", rbac.ProjectsView, h.Projects.GetProject)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/projects/{public_id}", rbac.ProjectsUpdate, h.Projects.UpdateProject)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/status", rbac.ProjectsUpdate, h.Projects.ChangeProjectStatus)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/projects/{public_id}", rbac.ProjectsUpdate, h.Projects.DeleteProject)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/sites", rbac.ProjectsView, h.Projects.ListProjectSites)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/sites", rbac.ProjectsUpdate, h.Projects.CreateProjectSite)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/projects/{public_id}/sites/{site_public_id}", rbac.ProjectsUpdate, h.Projects.UpdateProjectSite)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/projects/{public_id}/sites/{site_public_id}", rbac.ProjectsUpdate, h.Projects.DeleteProjectSite)
	// Company-wide site picker for site staff - scoped to their assignments.
	protect(mux, authMiddleware, permissions, "GET", "/v1/sites", rbac.SitesView, h.Projects.ListCompanySites)
	// Company-wide site reports list for the Reports module - reviewer roles
	// only (sites.reports.view); site staff file reports but don't review them.
	protect(mux, authMiddleware, permissions, "GET", "/v1/site-reports", rbac.SitesReportsView, h.Projects.ListCompanySiteReports)
	// Field operations tied to a project and one of its registered sites.
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-requests", rbac.SitesView, h.Projects.ListSiteRequests)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-requests", rbac.SiteRequestsCreate, h.Projects.CreateSiteRequest)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/projects/{public_id}/site-requests/{request_public_id}", rbac.SiteRequestsCreate, h.Projects.UpdateSiteRequest)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/projects/{public_id}/site-requests/{request_public_id}", rbac.SiteRequestsCreate, h.Projects.DeleteSiteRequest)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-requests/{request_public_id}/send", rbac.SiteRequestsCreate, h.Projects.SendSiteRequest)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-requests/{request_public_id}/submit", rbac.SiteRequestsCreate, h.Projects.SubmitSiteRequest)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-requests/{request_public_id}/deliver", rbac.SiteReportsCreate, h.Projects.DeliverSiteRequest)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-requests/{request_public_id}/receive", rbac.SitesStoreManage, h.Projects.ReceiveSiteRequest)

	// HR routed site requests (approved labour/access requests awaiting HR action)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/site-requests", rbac.HREmployeesView, h.Projects.ListHRSiteRequests)
	protect(mux, authMiddleware, permissions, "GET", "/v1/hr/site-attendance", rbac.HRAttendanceView, h.Projects.ListHRSiteAttendanceDay)
	protect(mux, authMiddleware, permissions, "POST", "/v1/hr/site-requests/{public_id}/fulfil", rbac.HREmployeesUpdate, h.Projects.FulfilSiteRequest)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-reports", rbac.SitesView, h.Projects.ListSiteReports)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-reports", rbac.SiteReportsCreate, h.Projects.CreateSiteReport)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-milestones", rbac.SitesView, h.Projects.ListSiteMilestones)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-milestones", rbac.SiteMilestonesManage, h.Projects.CreateSiteMilestone)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-milestones/{milestone_public_id}/progress", rbac.SiteMilestonesManage, h.Projects.UpdateSiteMilestoneProgress)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-milestones/{milestone_public_id}/updates", rbac.SitesView, h.Projects.ListSiteMilestoneUpdates)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-staff", rbac.SitesView, h.Projects.ListSiteStaff)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-staff", rbac.SitesStaffManage, h.Projects.CreateSiteStaff)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/site-staff/{public_id}", rbac.SitesStaffManage, h.Projects.DeleteSiteStaff)
	// Tenders: procurement opportunities issued against a project. Reads ride
	// tenders.view; edits and document links tenders.manage; the lifecycle
	// verbs (award/decline/close/cancel-past-draft) need tenders.approve.
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/tenders", rbac.TendersView, h.Projects.ListTenders)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tenders", rbac.TendersManage, h.Projects.CreateTender)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/tenders/{tender_public_id}", rbac.TendersView, h.Projects.GetTender)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/projects/{public_id}/tenders/{tender_public_id}", rbac.TendersManage, h.Projects.UpdateTender)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tenders/{tender_public_id}/submit", rbac.TendersManage, h.Projects.SubmitTender)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tenders/{tender_public_id}/award", rbac.TendersApprove, h.Projects.AwardTender)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tenders/{tender_public_id}/decline", rbac.TendersApprove, h.Projects.DeclineTender)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tenders/{tender_public_id}/close", rbac.TendersApprove, h.Projects.CloseTender)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tenders/{tender_public_id}/cancel", rbac.TendersManage, h.Projects.CancelTender)
	// Attendance registers and assignments are manager permissions. Workers may
	// punch only their own linked employee record through sites.attendance.self.
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-attendance/employees", rbac.SitesAttendanceView, h.Projects.ListAttendanceEmployees)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-attendance/assignments", rbac.SitesAttendanceView, h.Projects.ListSiteAttendanceAssignments)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-attendance/assignments", rbac.SitesAttendanceManage, h.Projects.AssignEmployeeToSite)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/projects/{public_id}/site-attendance/assignments/{assignment_public_id}", rbac.SitesAttendanceManage, h.Projects.UnassignEmployeeFromSite)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/projects/{public_id}/site-attendance/assignments/{assignment_public_id}", rbac.SitesAttendanceManage, h.Projects.UpdateEmployeeSiteAssignmentRole)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-attendance", rbac.SitesAttendanceView, h.Projects.ListSiteAttendanceDay)
	protectAny(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-attendance/clock-in", []string{rbac.SitesAttendanceManage, rbac.SitesAttendanceSelf}, h.Projects.ClockInSiteAttendance)
	protectAny(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-attendance/clock-out", []string{rbac.SitesAttendanceManage, rbac.SitesAttendanceSelf}, h.Projects.ClockOutSiteAttendance)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-attendance/biometric-employees", rbac.SitesAttendanceView, h.Projects.ListSiteBiometricEmployees)
	protectAny(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-attendance/biometric-clock-in", []string{rbac.SitesAttendanceManage, rbac.SitesAttendanceSelf}, h.Projects.BiometricClockInSiteAttendance)
	// Site store movements have their own grant so stock clerks do not also gain
	// permission to file site reports or manage attendance.
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-store/stock", rbac.SitesView, h.Projects.ListSiteStoreStock)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/site-store/movements", rbac.SitesView, h.Projects.ListSiteStoreMovements)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/site-store/movements", rbac.SitesStoreManage, h.Projects.CreateSiteStoreMovement)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/projects/{public_id}/site-store/movements/{movement_public_id}", rbac.SitesStoreManage, h.Projects.DeleteSiteStoreMovement)

	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/tenders/{tender_public_id}/documents", rbac.TendersView, h.Projects.TenderDocuments)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tenders/{tender_public_id}/documents", rbac.TendersManage, h.Projects.LinkTenderDocument)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/projects/{public_id}/tenders/{tender_public_id}/documents/{document_public_id}", rbac.TendersManage, h.Projects.UnlinkTenderDocument)
	protect(mux, authMiddleware, permissions, "GET", "/v1/site-records/{record_type}/{record_public_id}/documents", rbac.SitesView, h.Projects.SiteRecordDocuments)
	protect(mux, authMiddleware, permissions, "POST", "/v1/site-records/{record_type}/{record_public_id}/documents", rbac.SitesView, h.Projects.LinkSiteRecordDocument)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/site-records/{record_type}/{record_public_id}/documents/{document_public_id}", rbac.SitesView, h.Projects.UnlinkSiteRecordDocument)
	protect(mux, authMiddleware, permissions, "POST", "/v1/notify/task-assigned", rbac.ProjectsView, h.Projects.NotifyTaskAssigned)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/members", rbac.ProjectsView, h.Projects.ListProjectMembers)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/members", rbac.ProjectsManageMembers, h.Projects.AddProjectMember)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/members/{member_public_id}/end", rbac.ProjectsManageMembers, h.Projects.EndProjectMember)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/phases", rbac.ProjectsView, h.Projects.ListProjectPhases)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/phases", rbac.ProjectsUpdate, h.Projects.CreateProjectPhase)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/projects/{public_id}/phases/{phase_public_id}", rbac.ProjectsUpdate, h.Projects.UpdateProjectPhase)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/projects/{public_id}/phases/{phase_public_id}", rbac.ProjectsUpdate, h.Projects.DeleteProjectPhase)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/tracker/tasks", rbac.ProjectsView, h.Projects.ListProjectTrackerTasks)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tracker/tasks", rbac.ProjectsUpdate, h.Projects.CreateProjectTrackerTask)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/projects/{public_id}/tracker/tasks/{task_public_id}", rbac.ProjectsUpdate, h.Projects.UpdateProjectTrackerTask)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/tracker/tasks/{task_public_id}/updates", rbac.ProjectsView, h.Projects.ListProjectTrackerTaskUpdates)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/tracker/tasks/{task_public_id}/updates", rbac.ProjectsUpdate, h.Projects.UpdateProjectTrackerTaskProgress)

	// Catalog
	protect(mux, authMiddleware, permissions, "GET", "/v1/catalog/categories", rbac.CatalogView, h.Projects.ListCatalogCategories)
	protect(mux, authMiddleware, permissions, "POST", "/v1/catalog/categories", rbac.CatalogManage, h.Projects.CreateCatalogCategory)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/catalog/categories/{public_id}", rbac.CatalogManage, h.Projects.UpdateCatalogCategory)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/catalog/categories/{public_id}", rbac.CatalogManage, h.Projects.DeleteCatalogCategory)
	protect(mux, authMiddleware, permissions, "GET", "/v1/catalog/items", rbac.CatalogView, h.Projects.ListCatalogItems)
	protect(mux, authMiddleware, permissions, "POST", "/v1/catalog/items", rbac.CatalogManage, h.Projects.CreateCatalogItem)
	protect(mux, authMiddleware, permissions, "POST", "/v1/catalog/items/import", rbac.CatalogManage, h.Projects.ImportCatalogItems)
	protect(mux, authMiddleware, permissions, "GET", "/v1/catalog/items/{public_id}", rbac.CatalogView, h.Projects.GetCatalogItem)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/catalog/items/{public_id}", rbac.CatalogManage, h.Projects.UpdateCatalogItem)
	protect(mux, authMiddleware, permissions, "GET", "/v1/catalog/items/{public_id}/prices", rbac.CatalogView, h.Projects.ListCatalogItemPrices)
	protect(mux, authMiddleware, permissions, "POST", "/v1/catalog/items/{public_id}/prices", rbac.CatalogManage, h.Projects.AddCatalogItemPrice)
	protect(mux, authMiddleware, permissions, "GET", "/v1/catalog/items/{public_id}/unit-conversions", rbac.CatalogView, h.Projects.ListUnitConversions)
	protect(mux, authMiddleware, permissions, "POST", "/v1/catalog/items/{public_id}/unit-conversions", rbac.InventoryManageStore, h.Projects.CreateUnitConversion)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/catalog/items/{public_id}/unit-conversions", rbac.InventoryManageStore, h.Projects.DeleteUnitConversion)

	// BOQs and budget lines (Phase 4B, doc 6 and 19). Revisions are
	// copy-on-write; every money column is server-computed and hidden from
	// callers without boq.view_rates. Approval of a revision is the engine's
	// job (boq.approve decides the steps), submission happens here.
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/boqs", rbac.BOQView, h.Projects.ListBoqsForProject)
	protect(mux, authMiddleware, permissions, "POST", "/v1/projects/{public_id}/boqs", rbac.BOQEdit, h.Projects.CreateBoq)
	protect(mux, authMiddleware, permissions, "GET", "/v1/boq-templates", rbac.BOQView, h.Projects.ListBoqTemplates)
	protect(mux, authMiddleware, permissions, "GET", "/v1/boq-units", rbac.BOQView, h.Projects.ListUnits)
	protect(mux, authMiddleware, permissions, "GET", "/v1/boqs/{public_id}", rbac.BOQView, h.Projects.GetBoq)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/boqs/{public_id}", rbac.BOQEdit, h.Projects.DeleteBoq)
	protect(mux, authMiddleware, permissions, "POST", "/v1/boqs/{public_id}/revisions", rbac.BOQEdit, h.Projects.NewBoqRevision)
	protect(mux, authMiddleware, permissions, "GET", "/v1/boqs/{public_id}/compare", rbac.BOQView, h.Projects.CompareBoqRevisions)
	protect(mux, authMiddleware, permissions, "POST", "/v1/boqs/{public_id}/clone-as-template", rbac.BOQEdit, h.Projects.CloneBoqAsTemplate)
	protect(mux, authMiddleware, permissions, "GET", "/v1/boq-revisions/{public_id}", rbac.BOQView, h.Projects.GetBoqRevision)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/boq-revisions/{public_id}/sections", rbac.BOQEdit, h.Projects.PutBoqRevisionSections)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/boq-revisions/{public_id}/items", rbac.BOQEdit, h.Projects.PutBoqRevisionTree)
	protect(mux, authMiddleware, permissions, "POST", "/v1/boq-revisions/{public_id}/submit", rbac.BOQEdit, h.Projects.SubmitBoqRevision)
	protect(mux, authMiddleware, permissions, "POST", "/v1/boq-revisions/{public_id}/import", rbac.BOQEdit, h.Projects.ImportBoqRevision)
	protect(mux, authMiddleware, permissions, "GET", "/v1/boq-revisions/{public_id}/export.xlsx", rbac.BOQView, h.Projects.ExportBoqRevision)
	protect(mux, authMiddleware, permissions, "GET", "/v1/boq-revisions/{public_id}/export.pdf", rbac.BOQView, h.Projects.ExportBoqRevisionPDF)
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/budget-lines", rbac.BOQView, h.Projects.ListBudgetLines)
	// The budget-versus-actual view is a report, so it sits on
	// procurement.reports rather than the plain budget read.
	protect(mux, authMiddleware, permissions, "GET", "/v1/projects/{public_id}/boq-vs-actual", rbac.ProcurementReports, h.Projects.BoqVsActual)

	// The buying chain (Phase 4C, doc 7.2-7.4). Create, edit and submit sit on
	// the document's own create code - whether a submission is approved is the
	// engine's decision, not a route guard - while every read is
	// procurement.view. Awarding an RFQ and issuing a PO are guarded
	// separately because they commit money to a supplier.
	protect(mux, authMiddleware, permissions, "GET", "/v1/material-requests", rbac.ProcurementView, h.Projects.ListMaterialRequests)
	protect(mux, authMiddleware, permissions, "GET", "/v1/procurement/site-material-requests", rbac.ProcurementView, h.Projects.ListProcurementSiteMaterialRequests)
	protect(mux, authMiddleware, permissions, "POST", "/v1/material-requests", rbac.MRCreate, h.Projects.CreateMaterialRequest)
	protect(mux, authMiddleware, permissions, "GET", "/v1/material-requests/{public_id}", rbac.ProcurementView, h.Projects.GetMaterialRequest)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/material-requests/{public_id}", rbac.MRCreate, h.Projects.UpdateMaterialRequest)
	protect(mux, authMiddleware, permissions, "POST", "/v1/material-requests/{public_id}/submit", rbac.MRCreate, h.Projects.SubmitMaterialRequest)
	protect(mux, authMiddleware, permissions, "POST", "/v1/material-requests/{public_id}/cancel", rbac.MRCreate, h.Projects.CancelMaterialRequest)

	protect(mux, authMiddleware, permissions, "GET", "/v1/requisitions", rbac.ProcurementView, h.Projects.ListRequisitions)
	protect(mux, authMiddleware, permissions, "POST", "/v1/requisitions", rbac.PRCreate, h.Projects.CreatePurchaseRequisition)
	protect(mux, authMiddleware, permissions, "POST", "/v1/requisitions/from-requests", rbac.PRCreate, h.Projects.CreateRequisitionFromRequests)
	protect(mux, authMiddleware, permissions, "GET", "/v1/requisitions/{public_id}", rbac.ProcurementView, h.Projects.GetRequisition)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/requisitions/{public_id}", rbac.PRCreate, h.Projects.UpdateRequisition)
	protect(mux, authMiddleware, permissions, "POST", "/v1/requisitions/{public_id}/submit", rbac.PRCreate, h.Projects.SubmitRequisition)
	protect(mux, authMiddleware, permissions, "POST", "/v1/requisitions/{public_id}/cancel", rbac.PRCreate, h.Projects.CancelRequisition)

	protect(mux, authMiddleware, permissions, "GET", "/v1/rfqs", rbac.ProcurementView, h.Projects.ListRfqs)
	protect(mux, authMiddleware, permissions, "POST", "/v1/rfqs", rbac.RFQManage, h.Projects.CreateRfq)
	protect(mux, authMiddleware, permissions, "GET", "/v1/rfqs/{public_id}", rbac.ProcurementView, h.Projects.GetRfq)
	protect(mux, authMiddleware, permissions, "GET", "/v1/rfqs/{public_id}/pdf", rbac.ProcurementView, h.Projects.RfqPdf)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/rfqs/{public_id}", rbac.RFQManage, h.Projects.UpdateRfq)
	protect(mux, authMiddleware, permissions, "POST", "/v1/rfqs/{public_id}/suppliers", rbac.RFQManage, h.Projects.AddRfqSupplier)
	protect(mux, authMiddleware, permissions, "POST", "/v1/rfqs/{public_id}/suppliers/{supplier_public_id}/response", rbac.RFQManage, h.Projects.RecordSupplierResponse)
	protect(mux, authMiddleware, permissions, "POST", "/v1/rfqs/{public_id}/issue", rbac.RFQManage, h.Projects.IssueRfq)
	protect(mux, authMiddleware, permissions, "POST", "/v1/rfqs/{public_id}/cancel", rbac.RFQManage, h.Projects.CancelRfq)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/rfqs/{public_id}", rbac.RFQManage, h.Projects.DeleteRfq)
	protect(mux, authMiddleware, permissions, "POST", "/v1/rfqs/{public_id}/quotations", rbac.RFQManage, h.Projects.RecordQuotation)
	protect(mux, authMiddleware, permissions, "GET", "/v1/rfqs/{public_id}/comparison", rbac.ProcurementView, h.Projects.ComparisonRfq)
	protect(mux, authMiddleware, permissions, "POST", "/v1/rfqs/{public_id}/award", rbac.RFQAward, h.Projects.AwardRfq)
	protect(mux, authMiddleware, permissions, "GET", "/v1/quotations/{public_id}", rbac.ProcurementView, h.Projects.GetQuotation)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/quotations/{public_id}/status", rbac.RFQManage, h.Projects.ScoreQuotation)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/quotations/{public_id}", rbac.RFQManage, h.Projects.DeleteQuotation)

	protect(mux, authMiddleware, permissions, "GET", "/v1/purchase-orders", rbac.ProcurementView, h.Projects.ListPurchaseOrders)
	protect(mux, authMiddleware, permissions, "POST", "/v1/purchase-orders", rbac.POCreate, h.Projects.CreatePurchaseOrder)
	protect(mux, authMiddleware, permissions, "GET", "/v1/purchase-orders/{public_id}", rbac.ProcurementView, h.Projects.GetPurchaseOrder)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/purchase-orders/{public_id}", rbac.POCreate, h.Projects.UpdatePurchaseOrder)
	protect(mux, authMiddleware, permissions, "POST", "/v1/purchase-orders/{public_id}/submit", rbac.POCreate, h.Projects.SubmitPurchaseOrder)
	protect(mux, authMiddleware, permissions, "POST", "/v1/purchase-orders/{public_id}/issue", rbac.POIssue, h.Projects.IssuePurchaseOrder)
	protect(mux, authMiddleware, permissions, "POST", "/v1/purchase-orders/{public_id}/acknowledge", rbac.POIssue, h.Projects.AcknowledgePurchaseOrder)
	protect(mux, authMiddleware, permissions, "POST", "/v1/purchase-orders/{public_id}/cancel", rbac.POCreate, h.Projects.CancelPurchaseOrder)
	protect(mux, authMiddleware, permissions, "POST", "/v1/purchase-orders/{public_id}/amend", rbac.POCreate, h.Projects.AmendPurchaseOrder)
	protect(mux, authMiddleware, permissions, "GET", "/v1/purchase-orders/{public_id}/revisions", rbac.ProcurementView, h.Projects.ListPurchaseOrderRevisions)
	protect(mux, authMiddleware, permissions, "POST", "/v1/purchase-orders/{public_id}/close", rbac.POIssue, h.Projects.ClosePurchaseOrder)
	protect(mux, authMiddleware, permissions, "GET", "/v1/purchase-orders/{public_id}/pdf", rbac.ProcurementView, h.Projects.PurchaseOrderPDF)

	// Goods receipts and goods returns. Receiving is the only path that moves
	// quantity into a project; both halves are grn.manage territory (doc 9).
	protect(mux, authMiddleware, permissions, "GET", "/v1/goods-receipts", rbac.GRNManage, h.Projects.ListGoodsReceipts)
	protect(mux, authMiddleware, permissions, "GET", "/v1/goods-receipts/{public_id}", rbac.GRNManage, h.Projects.GetGoodsReceipt)
	protect(mux, authMiddleware, permissions, "POST", "/v1/goods-receipts", rbac.GRNManage, h.Projects.CreateGoodsReceipt)
	protect(mux, authMiddleware, permissions, "POST", "/v1/goods-receipts/{public_id}/post", rbac.GRNManage, h.Projects.PostGoodsReceipt)
	protect(mux, authMiddleware, permissions, "POST", "/v1/goods-receipts/{public_id}/cancel", rbac.GRNManage, h.Projects.CancelGoodsReceipt)
	protect(mux, authMiddleware, permissions, "GET", "/v1/goods-returns", rbac.GRNManage, h.Projects.ListGoodsReturns)
	protect(mux, authMiddleware, permissions, "POST", "/v1/goods-returns", rbac.GRNManage, h.Projects.CreateGoodsReturn)

	// Supplier invoices and the 3-way match (Phase 4D, doc 7.6/8.4). Capture,
	// match and submit sit on invoice.capture; only the approve verb needs
	// invoice.approve, so the person who keys the invoice in is not necessarily
	// the person the separation-of-duties rule lets sign it off. The literal
	// exceptions path is declared before the {public_id} route.
	protect(mux, authMiddleware, permissions, "GET", "/v1/supplier-invoices/exceptions", rbac.InvoiceCapture, h.Projects.ListSupplierInvoiceExceptions)
	protect(mux, authMiddleware, permissions, "GET", "/v1/supplier-invoices", rbac.InvoiceCapture, h.Projects.ListSupplierInvoices)
	protect(mux, authMiddleware, permissions, "POST", "/v1/supplier-invoices", rbac.InvoiceCapture, h.Projects.CreateSupplierInvoice)
	protect(mux, authMiddleware, permissions, "GET", "/v1/supplier-invoices/{public_id}", rbac.InvoiceCapture, h.Projects.GetSupplierInvoice)
	protect(mux, authMiddleware, permissions, "POST", "/v1/supplier-invoices/{public_id}/match", rbac.InvoiceCapture, h.Projects.MatchSupplierInvoice)
	protect(mux, authMiddleware, permissions, "POST", "/v1/supplier-invoices/{public_id}/submit", rbac.InvoiceCapture, h.Projects.SubmitSupplierInvoice)
	protect(mux, authMiddleware, permissions, "POST", "/v1/supplier-invoices/{public_id}/approve", rbac.InvoiceApprove, h.Projects.ApproveSupplierInvoice)

	// Procurement settings and the company's buying policy (doc 7.7). The row is
	// written on first save; a GET before that answers the built-in defaults so
	// the screen always has something to edit.
	protect(mux, authMiddleware, permissions, "GET", "/v1/procurement/settings", rbac.ProcurementView, h.Projects.GetProcurementSettings)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/procurement/settings", rbac.ProcurementSettings, h.Projects.UpdateProcurementSettings)
	protect(mux, authMiddleware, permissions, "GET", "/v1/procurement/policy-rules", rbac.ProcurementView, h.Projects.ListPolicyRules)
	protect(mux, authMiddleware, permissions, "POST", "/v1/procurement/policy-rules", rbac.ProcurementSettings, h.Projects.CreatePolicyRule)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/procurement/policy-rules/{public_id}", rbac.ProcurementSettings, h.Projects.UpdatePolicyRule)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/procurement/policy-rules/{public_id}", rbac.ProcurementSettings, h.Projects.DeletePolicyRule)

	// The report catalogue (doc 15). One dispatcher, thirteen names; an unknown
	// name answers 404 with the list of valid ones. Reads and cost columns are
	// gated by procurement.reports and boq.view_rates inside the handlers.
	protect(mux, authMiddleware, permissions, "GET", "/v1/procurement/reports/{name}", rbac.ProcurementReports, h.Projects.ProcurementReport)

	// Approval eligibility is still checked against each frozen step. Every
	// entity family that can raise an approval request is listed here so a
	// specialist approver (payroll, fleet, BOQ) reaches the inbox; the handler
	// then narrows the list to the entity types their permissions cover.
	approvalInboxPerms := []string{
		rbac.ProcurementView, rbac.SiteRequestsApprove, rbac.TendersView, rbac.TendersManage, rbac.TendersApprove,
		rbac.BOQApprove, rbac.HRPayrollApprove, rbac.HRPayrollPay, rbac.FleetView, rbac.FleetManage,
	}
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/approvals/inbox", approvalInboxPerms, h.Projects.ListApprovalInbox)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/approvals/{public_id}", approvalInboxPerms, h.Projects.GetApprovalRequest)
	protectAny(mux, authMiddleware, permissions, "POST", "/v1/approvals/{public_id}/approve", approvalInboxPerms, h.Projects.ApproveDecision)
	protectAny(mux, authMiddleware, permissions, "POST", "/v1/approvals/{public_id}/reject", approvalInboxPerms, h.Projects.RejectDecision)
	// Return for changes (doc 3.4): the third decision, same eligibility as
	// approve/reject.
	protectAny(mux, authMiddleware, permissions, "POST", "/v1/approvals/{public_id}/return", approvalInboxPerms, h.Projects.ReturnApprovalDecision)
	protectAny(mux, authMiddleware, permissions, "POST", "/v1/approvals/{public_id}/cancel", append(append([]string{}, approvalInboxPerms...), rbac.SiteRequestsCreate, rbac.SiteReportsCreate, rbac.TendersManage), h.Projects.CancelApproval)
	protect(mux, authMiddleware, permissions, "GET", "/v1/approval-rules", rbac.ProcurementSettings, h.Projects.ListApprovalRules)
	protect(mux, authMiddleware, permissions, "POST", "/v1/approval-rules", rbac.ProcurementSettings, h.Projects.CreateApprovalRule)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/approval-rules/{public_id}", rbac.ProcurementSettings, h.Projects.UpdateApprovalRule)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/approval-rules/{public_id}", rbac.ProcurementSettings, h.Projects.DeleteApprovalRule)

	// Approval engine v2 administration (doc 3.4/3.5). Reads ride the same
	// procurement.settings guard as the rules; mutations additionally require
	// the owner role inside the handlers (reserved matters, doc 3.3).
	// Delegations are self-service: any signed-in member may hand their own
	// decisions to a colleague, so they sit on the plain auth guard.
	protect(mux, authMiddleware, permissions, "GET", "/v1/approval-settings", rbac.ProcurementSettings, h.Projects.GetApprovalSettings)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/approval-settings", rbac.ProcurementSettings, h.Projects.UpdateApprovalSettings)
	protect(mux, authMiddleware, permissions, "GET", "/v1/approval-authority-limits", rbac.ProcurementSettings, h.Projects.ListAuthorityLimits)
	protect(mux, authMiddleware, permissions, "POST", "/v1/approval-authority-limits", rbac.ProcurementSettings, h.Projects.CreateAuthorityLimit)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/approval-authority-limits/{public_id}", rbac.ProcurementSettings, h.Projects.UpdateAuthorityLimit)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/approval-authority-limits/{public_id}", rbac.ProcurementSettings, h.Projects.DeleteAuthorityLimit)
	// Literal sub-paths must be declared before the {public_id} routes so
	// "generate" and "preview" are not read as public ids.
	protect(mux, authMiddleware, permissions, "POST", "/v1/approval-authority-limits/generate", rbac.ProcurementSettings, h.Projects.GenerateApprovalRules)
	protect(mux, authMiddleware, permissions, "GET", "/v1/approval-authority-limits/preview", rbac.ProcurementSettings, h.Projects.PreviewAuthorityChain)
	mux.Handle("GET /v1/approval-delegations", authMiddleware.Required(http.HandlerFunc(h.Projects.ListApprovalDelegations)))
	mux.Handle("POST /v1/approval-delegations", authMiddleware.Required(http.HandlerFunc(h.Projects.CreateApprovalDelegation)))
	mux.Handle("POST /v1/approval-delegations/{public_id}/revoke", authMiddleware.Required(http.HandlerFunc(h.Projects.RevokeApprovalDelegation)))

	// Phase 6: inventory (doc section 4). Reads need inventory.view; mutations
	// carry their own action codes. Cost columns are additionally hidden
	// without inventory.view_cost inside the handlers.
	protect(mux, authMiddleware, permissions, "GET", "/v1/stores", rbac.InventoryView, h.Projects.ListStores)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stores", rbac.InventoryManageStore, h.Projects.CreateStore)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/stores/{public_id}", rbac.InventoryManageStore, h.Projects.UpdateStore)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock", rbac.InventoryView, h.Projects.ListStock)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/ledger", rbac.InventoryView, h.Projects.ListStockLedger)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/issues", rbac.InventoryView, h.Projects.ListStockIssues)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/issues", rbac.InventoryIssue, h.Projects.CreateStockIssue)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/issues/{public_id}", rbac.InventoryView, h.Projects.GetStockIssue)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/issues/{public_id}/post", rbac.InventoryIssue, h.Projects.PostStockIssue)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/returns", rbac.InventoryView, h.Projects.ListStockReturns)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/returns", rbac.InventoryIssue, h.Projects.CreateStockReturn)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/returns/{public_id}/post", rbac.InventoryIssue, h.Projects.PostStockReturn)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/issues/{public_id}/cancel", rbac.InventoryIssue, h.Projects.CancelStockIssue)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/returns/{public_id}/cancel", rbac.InventoryIssue, h.Projects.CancelStockReturn)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stores/{public_id}/locations", rbac.InventoryView, h.Projects.ListStoreLocations)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stores/{public_id}/locations", rbac.InventoryManageStore, h.Projects.CreateStoreLocation)
	protect(mux, authMiddleware, permissions, "DELETE", "/v1/stores/{public_id}/locations/{code}", rbac.InventoryManageStore, h.Projects.DeleteStoreLocation)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/item-settings", rbac.InventoryView, h.Projects.ListItemStockSettings)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/stock/item-settings", rbac.InventoryManageStore, h.Projects.UpsertItemStockSetting)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/batches", rbac.InventoryView, h.Projects.ListBatches)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/batches", rbac.InventoryManageStore, h.Projects.CreateBatch)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/adjustments", rbac.InventoryAdjust, h.Projects.PostStockAdjustment)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/reorder", rbac.InventoryView, h.Projects.ListReorderItems)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/valuation", rbac.InventoryReports, h.Projects.StockValuation)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/transfers", rbac.InventoryView, h.Projects.ListStockTransfers)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/transfers", rbac.InventoryManageStore, h.Projects.CreateStockTransfer)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/transfers/{public_id}", rbac.InventoryView, h.Projects.GetStockTransfer)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/transfers/{public_id}/dispatch", rbac.InventoryManageStore, h.Projects.DispatchStockTransfer)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/transfers/{public_id}/receive", rbac.InventoryManageStore, h.Projects.ReceiveStockTransfer)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/transfers/{public_id}/cancel", rbac.InventoryManageStore, h.Projects.CancelStockTransfer)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/stocktakes", rbac.InventoryView, h.Projects.ListStocktakes)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/stocktakes", rbac.InventoryManageStore, h.Projects.CreateStocktake)
	protect(mux, authMiddleware, permissions, "GET", "/v1/stock/stocktakes/{public_id}", rbac.InventoryView, h.Projects.GetStocktake)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/stocktakes/{public_id}/count", rbac.InventoryManageStore, h.Projects.RecordStocktakeCount)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/stocktakes/{public_id}/post", rbac.InventoryAdjust, h.Projects.PostStocktake)
	protect(mux, authMiddleware, permissions, "POST", "/v1/stock/stocktakes/{public_id}/cancel", rbac.InventoryManageStore, h.Projects.CancelStocktake)

	// Phase 7: finance (doc section 5). Reads need finance.view; account and
	// period administration need finance.manage_accounts / finance.period_close;
	// journals post only through journal_approve so maker-checker holds.
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/accounts", rbac.FinanceView, h.Projects.ListAccounts)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/accounts", rbac.FinanceAccountsManage, h.Projects.CreateAccount)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/finance/accounts/{public_id}", rbac.FinanceAccountsManage, h.Projects.UpdateAccount)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/posting-rules", rbac.FinanceView, h.Projects.ListFinancePostingRules)
	protect(mux, authMiddleware, permissions, "PUT", "/v1/finance/posting-rules/{event_type}", rbac.FinanceAccountsManage, h.Projects.UpsertFinancePostingRule)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/posting-events", rbac.FinanceView, h.Projects.ListPostingEvents)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/fiscal-years", rbac.FinanceView, h.Projects.ListFiscalYears)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/fiscal-years", rbac.FinanceAccountsManage, h.Projects.CreateFiscalYear)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/periods", rbac.FinanceView, h.Projects.ListAccountingPeriods)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/periods/{id}/status", rbac.FinancePeriodClose, h.Projects.SetPeriodStatus)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/journals", rbac.FinanceView, h.Projects.ListJournalEntries)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/journals", rbac.FinanceJournalCreate, h.Projects.CreateJournalEntry)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/journals/{public_id}", rbac.FinanceView, h.Projects.GetJournalEntry)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/journals/{public_id}/post", rbac.FinanceJournalApprove, h.Projects.PostJournalEntry)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/trial-balance", rbac.FinanceReports, h.Projects.TrialBalance)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/bank-accounts", rbac.FinanceView, h.Projects.ListBankAccounts)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/bank-accounts", rbac.FinanceAccountsManage, h.Projects.CreateBankAccount)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/payables", rbac.FinanceAPView, h.Projects.ListPayableInvoices)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/payment-batches", rbac.FinancePaymentPrepare, h.Projects.CreatePaymentBatch)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/finance/payment-batches", []string{rbac.FinancePaymentPrepare, rbac.FinancePaymentApprove, rbac.FinancePaymentRelease}, h.Projects.ListPaymentBatches)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/finance/payment-batches/{public_id}", []string{rbac.FinancePaymentPrepare, rbac.FinancePaymentApprove, rbac.FinancePaymentRelease}, h.Projects.GetPaymentBatch)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/payment-batches/{public_id}/approve", rbac.FinancePaymentApprove, h.Projects.ApprovePaymentBatch)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/payment-batches/{public_id}/release", rbac.FinancePaymentRelease, h.Projects.ReleasePaymentBatch)
	protect(mux, authMiddleware, permissions, "PATCH", "/v1/finance/payments/{public_id}/reference", rbac.FinancePaymentPrepare, h.Projects.UpdatePaymentReference)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/valuations", rbac.FinanceView, h.Projects.ListValuations)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/valuations", rbac.FinanceValuationPrepare, h.Projects.CreateValuation)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/client-invoices", rbac.FinanceView, h.Projects.ListClientInvoices)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/client-invoices", rbac.FinanceInvoiceIssue, h.Projects.CreateClientInvoice)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/client-invoices/{public_id}/issue", rbac.FinanceInvoiceIssue, h.Projects.IssueClientInvoice)
	protect(mux, authMiddleware, permissions, "GET", "/v1/finance/receipts", rbac.FinanceReceiptRecord, h.Projects.ListClientReceipts)
	protect(mux, authMiddleware, permissions, "POST", "/v1/finance/receipts", rbac.FinanceReceiptRecord, h.Projects.CreateClientReceipt)
	protectAny(mux, authMiddleware, permissions, "GET", "/v1/finance/payroll-runs", []string{rbac.HRPayrollPay, rbac.HRPayrollView}, h.Projects.ListFinancePayrollRuns)
}

// protect mounts one permission-guarded route.
func protect(mux *http.ServeMux, authMiddleware *auth.Middleware, permissions *rbac.Service, method, path, code string, fn http.HandlerFunc) {
	mux.Handle(method+" "+path, authMiddleware.Required(permissions.Require(code, fn)))
}

func protectAny(mux *http.ServeMux, authMiddleware *auth.Middleware, permissions *rbac.Service, method, path string, codes []string, fn http.HandlerFunc) {
	mux.Handle(method+" "+path, authMiddleware.Required(permissions.RequireAny(codes, fn)))
}
