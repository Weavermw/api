package handlers

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/konzani/buildflow/internal/audit"
	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
	"github.com/konzani/buildflow/internal/mail"
	"github.com/konzani/buildflow/internal/numbering"
	"github.com/konzani/buildflow/internal/rbac"
)

// CompanyHandler owns the tenant itself: registration, profile, settings,
// subscription and closure (doc 8).
type CompanyHandler struct {
	store
}

// NewCompanyHandler wires the company handler to its dependencies.
func NewCompanyHandler(s store) *CompanyHandler {
	return &CompanyHandler{store: s}
}

// trialPlanCode is the plan a new company is subscribed to. Billing itself is
// Phase 7; the row exists so the UI can always show a plan.
const trialPlanCode = "trial"

// trialDuration is how long a brand new company stays on the trial.
const trialDuration = 30 * 24 * time.Hour

// demoRequestInput is the public "book a demo" form on the marketing site. It
// creates no account - sales follows up from the stored request.
type demoRequestInput struct {
	CompanyName string  `json:"company_name"`
	ContactName string  `json:"contact_name"`
	Email       string  `json:"email"`
	Phone       *string `json:"phone"`
	ProjectSize *string `json:"project_size"`
	Message     *string `json:"message"`
}

// SubmitDemoRequest POST /v1/demo-requests - public, unauthenticated.
func (h *CompanyHandler) SubmitDemoRequest(w http.ResponseWriter, r *http.Request) {
	var req demoRequestInput
	if !decodeBody(w, r, &req) {
		return
	}
	req.CompanyName = strings.TrimSpace(req.CompanyName)
	req.ContactName = strings.TrimSpace(req.ContactName)
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if req.CompanyName == "" || req.ContactName == "" || req.Email == "" {
		httpx.WriteBadRequest(w, "company_name, contact_name and email are required")
		return
	}
	if !strings.Contains(req.Email, "@") {
		httpx.WriteBadRequest(w, "a valid email is required")
		return
	}
	if len(req.CompanyName) > 191 || len(req.ContactName) > 191 || len(req.Email) > 191 {
		httpx.WriteBadRequest(w, "field too long")
		return
	}
	opt := func(v *string) sql.NullString {
		if v == nil {
			return sql.NullString{}
		}
		return sql.NullString{String: strings.TrimSpace(*v), Valid: strings.TrimSpace(*v) != ""}
	}
	if err := h.q.InsertDemoRequest(r.Context(), db.InsertDemoRequestParams{
		CompanyName: req.CompanyName, ContactName: req.ContactName, Email: req.Email,
		Phone: opt(req.Phone), ProjectSize: opt(req.ProjectSize), Message: opt(req.Message),
	}); err != nil {
		slog.ErrorContext(r.Context(), "insert demo request", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// Sales notification goes out after the insert commits: SMTP latency must
	// never hold up the form, and a mail failure must not fail the request.
	if h.mailer != nil && h.mailer.Enabled() {
		to := os.Getenv("DEMO_NOTIFY_EMAIL")
		if to == "" {
			to = "weaver360mw@gmail.com"
		}
		phone, projectSize, message := "", "", ""
		if req.Phone != nil {
			phone = *req.Phone
		}
		if req.ProjectSize != nil {
			projectSize = *req.ProjectSize
		}
		if req.Message != nil {
			message = *req.Message
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			subject, textBody, htmlBody := mail.DemoRequestNotification(
				req.CompanyName, req.ContactName, req.Email, phone, projectSize, message)
			if err := h.mailer.SendHTML(to, subject, textBody, htmlBody); err != nil {
				slog.ErrorContext(ctx, "demo request notification failed", "error", err, "to", to)
				return
			}
			slog.InfoContext(ctx, "demo request notification sent", "to", to, "company", req.CompanyName)
		}()
	}

	httpx.WriteSuccess(w, http.StatusCreated, map[string]any{"message": "demo request received"})
}

// demoRequestView is one row of the platform console's demo-request list.
type demoRequestView struct {
	ID          uint64 `json:"id"`
	CompanyName string `json:"company_name"`
	ContactName string `json:"contact_name"`
	Email       string `json:"email"`
	Phone       any    `json:"phone"`
	ProjectSize any    `json:"project_size"`
	Message     any    `json:"message"`
	Status      string `json:"status"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

func demoRequestViewOf(r db.DemoRequest) demoRequestView {
	return demoRequestView{
		ID: r.ID, CompanyName: r.CompanyName, ContactName: r.ContactName, Email: r.Email,
		Phone: nullStr(r.Phone), ProjectSize: nullStr(r.ProjectSize), Message: nullStr(r.Message),
		Status: r.Status, CreatedAt: timeRFC3339(r.CreatedAt), UpdatedAt: timeRFC3339(r.UpdatedAt),
	}
}

// AdminListDemoRequests GET /v1/admin/demo-requests - platform admin only.
func (h *CompanyHandler) AdminListDemoRequests(w http.ResponseWriter, r *http.Request) {
	if !h.requirePlatformAdmin(w, r) {
		return
	}
	rows, err := h.q.ListDemoRequests(r.Context())
	if err != nil {
		slog.ErrorContext(r.Context(), "list demo requests", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]demoRequestView, 0, len(rows))
	for _, row := range rows {
		out = append(out, demoRequestViewOf(row))
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"demo_requests": out})
}

// AdminUpdateDemoRequestStatus POST /v1/admin/demo-requests/{id}/status
// Platform admin only; moves a request through new -> contacted -> closed.
func (h *CompanyHandler) AdminUpdateDemoRequestStatus(w http.ResponseWriter, r *http.Request) {
	if !h.requirePlatformAdmin(w, r) {
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if !decodeBody(w, r, &req) {
		return
	}
	status := strings.TrimSpace(req.Status)
	switch status {
	case "new", "contacted", "closed":
	default:
		httpx.WriteBadRequest(w, "status must be new, contacted or closed")
		return
	}
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
	if err != nil || id == 0 {
		httpx.WriteBadRequest(w, "a valid request id is required")
		return
	}
	if err := h.q.UpdateDemoRequestStatus(r.Context(), db.UpdateDemoRequestStatusParams{
		Status: status, ID: id,
	}); err != nil {
		slog.ErrorContext(r.Context(), "update demo request status", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"status": "saved"})
}

// ---------------------------------------------------------------------------
// Views
// ---------------------------------------------------------------------------

// CompanyProfileView is the full tenant profile. There is no numeric id in it
// and no per-user data (doc 5).
type CompanyProfileView struct {
	PublicID               string `json:"public_id"`
	Name                   string `json:"name"`
	LegalName              any    `json:"legal_name"`
	Slug                   string `json:"slug"`
	RegistrationNumber     any    `json:"registration_number"`
	Tpin                   any    `json:"tpin"`
	NcicRegistrationNumber any    `json:"ncic_registration_number"`
	NcicCategory           any    `json:"ncic_category"`
	VatRegistered          bool   `json:"vat_registered"`
	VatNumber              any    `json:"vat_number"`
	Email                  any    `json:"email"`
	Phone                  any    `json:"phone"`
	Website                any    `json:"website"`
	AddressLine            any    `json:"address_line"`
	City                   any    `json:"city"`
	District               any    `json:"district"`
	Region                 any    `json:"region"`
	CountryCode            string `json:"country_code"`
	Currency               string `json:"currency"`
	Timezone               string `json:"timezone"`
	LogoURL                any    `json:"logo_url"`
	Status                 string `json:"status"`
	CreatedAt              string `json:"created_at"`
	Role                   string `json:"caller_role"`
}

// SettingsView is one company's localisation and numbering configuration.
// Document prefixes are not here: since Phase 2 each document type owns its own
// prefix, so the catalogue in /v1/document-types is the single source (doc 4.12).
type SettingsView struct {
	VATRate              any    `json:"vat_rate"`
	FiscalYearStartMonth int8   `json:"fiscal_year_start_month"`
	DateFormat           string `json:"date_format"`
	NumberFormat         string `json:"number_format"`
	CompanyCode          any    `json:"company_code"`
	UpdatedAt            string `json:"updated_at"`
}

// SubscriptionView is the plan the company is on.
type SubscriptionView struct {
	PublicID             string   `json:"public_id"`
	Status               string   `json:"status"`
	EffectiveStatus      string   `json:"effective_status"`
	TrialEndsAt          any      `json:"trial_ends_at"`
	CurrentPeriodStart   any      `json:"current_period_start"`
	CurrentPeriodEnd     any      `json:"current_period_end"`
	PaidUntil            any      `json:"paid_until"`
	PaymentTermMonths    any      `json:"payment_term_months"`
	DaysUntilExpiry      any      `json:"days_until_expiry"`
	CancelledAt          any      `json:"cancelled_at"`
	UserLimitOverride    any      `json:"user_limit_override"`
	ProjectLimitOverride any      `json:"project_limit_override"`
	ProjectCount         int64    `json:"project_count"`
	Plan                 PlanView `json:"plan"`
}

// PlanView is a catalogue entry from the plans table.
type PlanView struct {
	PublicID         string          `json:"public_id"`
	Code             string          `json:"code"`
	Name             string          `json:"name"`
	Description      any             `json:"description"`
	PriceMWK         string          `json:"price_mwk"`
	BillingInterval  string          `json:"billing_interval"`
	MaxUsers         uint32          `json:"max_users"`
	MaxProjects      uint32          `json:"max_projects"`
	MaxStorageMb     uint32          `json:"max_storage_mb"`
	MaxFileSizeMb    uint32          `json:"max_file_size_mb"`
	Features         json.RawMessage `json:"features"`
	PrepaidDiscounts json.RawMessage `json:"prepaid_discounts"`
	PricingVersion   uint32          `json:"pricing_version"`
}

// ---------------------------------------------------------------------------
// Registration
// ---------------------------------------------------------------------------

// RegisterCompanyRequest creates the tenant and its first owner in one call.
// It is the only Phase 1 endpoint that writes users, company, roles, settings
// and a subscription at once, so it runs inside a single transaction (doc 8).
type RegisterCompanyRequest struct {
	CompanyName        string `json:"company_name"`
	LegalName          string `json:"legal_name,omitempty"`
	Slug               string `json:"slug,omitempty"`
	Email              string `json:"email"`
	Phone              string `json:"phone"`
	Password           string `json:"password"`
	FirstName          string `json:"first_name"`
	LastName           string `json:"last_name"`
	RegistrationNumber string `json:"registration_number,omitempty"`
	Tpin               string `json:"tpin,omitempty"`
	VatNumber          string `json:"vat_number,omitempty"`
	AddressLine        string `json:"address_line,omitempty"`
	City               string `json:"city,omitempty"`
	District           string `json:"district,omitempty"`
	Region             string `json:"region,omitempty"`
}

// errEmailTaken is turned into a 409 after the transaction rolls back.
var errEmailTaken = errors.New("an account with that email already exists")

// slugPattern keeps slugs to what a URL can carry.
var slugPattern = regexp.MustCompile(`[^a-z0-9]+`)

// RegisterCompany POST /v1/auth/register-company
func (h *CompanyHandler) RegisterCompany(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var req RegisterCompanyRequest
	if !decodeBody(w, r, &req) {
		return
	}

	companyName := strings.TrimSpace(req.CompanyName)
	email := strings.ToLower(strings.TrimSpace(req.Email))
	firstName := strings.TrimSpace(req.FirstName)
	lastName := strings.TrimSpace(req.LastName)
	region := strings.TrimSpace(req.Region)

	phone := ""
	if strings.TrimSpace(req.Phone) != "" {
		var ok bool
		phone, ok = normalizeMWPhone(req.Phone)
		if !ok {
			httpx.WriteBadRequest(w, "phone must be a Malawian number, for example +265991234567")
			return
		}
	}
	if companyName == "" || email == "" || firstName == "" || lastName == "" {
		httpx.WriteBadRequest(w, "company_name, email, first_name and last_name are required")
		return
	}
	if !strings.Contains(email, "@") {
		httpx.WriteBadRequest(w, "a valid email is required")
		return
	}
	if len(req.Password) < minPasswordLen {
		httpx.WriteBadRequest(w, fmt.Sprintf("password must be at least %d characters", minPasswordLen))
		return
	}
	if region != "" && !validRegion(region) {
		httpx.WriteBadRequest(w, "region must be Northern, Central or Southern")
		return
	}

	hashed, err := h.hasher.HashPassword(req.Password)
	if err != nil {
		slog.ErrorContext(ctx, "register-company: hashing failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	slug := slugify(nonEmpty(req.Slug, companyName))
	if slug == "" {
		httpx.WriteBadRequest(w, "company_name must contain letters or digits to build a URL slug")
		return
	}

	var (
		newUser     db.User
		company     db.Company
		companyDBID uint64
		memberID    string
		ownerRole   db.Role
		verifyTok   string
		createdUser bool
	)

	err = db.Transact(ctx, h.sqlDB, func(q *db.Queries) error {
		// 1. Owner account: reuse it when the email exists and the password
		// matches, otherwise create it (doc 8.3).
		existing, err := q.GetUserByEmail(ctx, email)
		switch {
		case err == nil:
			matches, verifyErr := h.hasher.VerifyPassword(req.Password, existing.PasswordHash)
			if verifyErr != nil || !matches {
				return errEmailTaken
			}
			if existing.Status != "active" || existing.DeletedAt.Valid {
				return errEmailTaken
			}
			newUser = existing
		case errors.Is(err, sql.ErrNoRows):
			publicIDBytes, _ := db.NewPublicID()
			if _, err := q.CreateUser(ctx, db.CreateUserParams{
				PublicID:     publicIDBytes,
				Email:        email,
				Phone:        sql.NullString{String: phone, Valid: phone != ""},
				PasswordHash: hashed,
				FirstName:    firstName,
				LastName:     lastName,
			}); err != nil {
				return err
			}
			createdUser = true
			if newUser, err = q.GetUserByEmail(ctx, email); err != nil {
				return err
			}
		default:
			return err
		}

		// 2. The tenant itself.
		slug, err = uniqueSlug(ctx, q, slug)
		if err != nil {
			return err
		}

		companyPublicID, _ := db.NewPublicID()
		result, err := q.CreateCompany(ctx, db.CreateCompanyParams{
			PublicID:           companyPublicID,
			Name:               companyName,
			LegalName:          nullIfBlank(req.LegalName),
			Slug:               slug,
			RegistrationNumber: nullIfBlank(req.RegistrationNumber),
			Tpin:               nullIfBlank(req.Tpin),
			VatNumber:          nullIfBlank(req.VatNumber),
			Email:              sql.NullString{String: email, Valid: true},
			Phone:              sql.NullString{String: phone, Valid: phone != ""},
			AddressLine:        nullIfBlank(req.AddressLine),
			City:               nullIfBlank(req.City),
			District:           nullIfBlank(req.District),
			Region:             nullIfBlank(region),
			CreatedByUserID:    sql.NullInt64{Int64: int64(newUser.ID), Valid: true},
		})
		if err != nil {
			return err
		}
		companyID, err := result.LastInsertId()
		if err != nil {
			return err
		}
		companyDBID = uint64(companyID)

		// 3. Settings row with the Malawi defaults. company_code stays unset: it is
		// the optional {CO} token input, and a code invented from the company name
		// would be the kind of detail an owner then has to go and fix (doc 4.12).
		if err := q.CreateCompanySetting(ctx, db.CreateCompanySettingParams{
			CompanyID:            uint64(companyID),
			VatRate:              "17.50",
			FiscalYearStartMonth: 7,
			DateFormat:           "DD/MM/YYYY",
			NumberFormat:         "#,##0.00",
		}); err != nil {
			return err
		}

		// 4. The document catalogue and the starter folder tree (doc 7).
		if err := seedDocumentCatalogue(ctx, q, uint64(companyID)); err != nil {
			return err
		}

		// 4b. The HR catalogue (doc 7) and the company's hr_settings row. It sits
		// inside this transaction rather than after it for the same reason the
		// document catalogue does: a company that is committed without departments,
		// pay components, leave types or a number format cannot record its first
		// worker, and there is no way for an admin to notice the gap from the login
		// screen.
		if err := seedHRCatalogue(ctx, q, uint64(companyID)); err != nil {
			return err
		}

		// 5. Clone every system role into the company. company_members has a
		// composite foreign key on (company_id, role_id), so the parent rows
		// with company_id NULL can never be assigned directly.
		systemRoles, err := q.ListAllSystemRoles(ctx)
		if err != nil {
			return err
		}
		if len(systemRoles) == 0 {
			return errors.New("the role catalogue is empty; migrations were not applied")
		}

		for _, sr := range systemRoles {
			rolePublicID, _ := db.NewPublicID()
			created, err := q.CreateRole(ctx, db.CreateRoleParams{
				PublicID:      rolePublicID,
				CompanyID:     sql.NullInt64{Int64: companyID, Valid: true},
				BasedOnRoleID: sql.NullInt64{Int64: int64(sr.ID), Valid: true},
				Code:          sr.Code,
				Name:          sr.Name,
				Description:   sr.Description,
				IsSystem:      true,
			})
			if err != nil {
				return err
			}
			roleID, err := created.LastInsertId()
			if err != nil {
				return err
			}

			if err := q.CopyRolePermissions(ctx, db.CopyRolePermissionsParams{
				TargetRoleID: uint64(roleID),
				SourceRoleID: sr.ID,
			}); err != nil {
				return err
			}

			if sr.Code == "owner" {
				ownerRole = sr
				ownerRole.ID = uint64(roleID)
				ownerRole.PublicID = rolePublicID
				ownerRole.CompanyID = sql.NullInt64{Int64: companyID, Valid: true}
			}
		}
		if ownerRole.ID == 0 {
			return errors.New("the owner role is missing from the catalogue")
		}

		// 5b. The Phase 4 reference data (doc 18): the default number-series
		// prefixes, the starter approval rules and the construction catalogue.
		// This runs after the role clone because the starter rules point at
		// company roles by code — before step 5 exists, every lookup would
		// return no rows and the rules would be silently skipped.
		if err := seedProjectCatalogue(ctx, q, uint64(companyID)); err != nil {
			return err
		}

		// 5c. The finance catalogue: chart of accounts, default posting rules
		// and the current fiscal year with monthly periods. Without these the
		// posting outbox has nowhere to send the first approved document.
		if err := seedFinanceCatalogue(ctx, q, uint64(companyID)); err != nil {
			return err
		}

		// 6. The registrant is the active owner from the first second.
		memberPublicID, memberPublicIDStr := db.NewPublicID()
		if _, err := q.CreateCompanyMember(ctx, db.CreateCompanyMemberParams{
			PublicID:  memberPublicID,
			CompanyID: uint64(companyID),
			UserID:    newUser.ID,
			RoleID:    ownerRole.ID,
			Status:    "active",
			JoinedAt:  sql.NullTime{Time: time.Now(), Valid: true},
		}); err != nil {
			return err
		}
		memberID = memberPublicIDStr

		// 7. Trial subscription.
		plan, err := q.GetPlanByCode(ctx, trialPlanCode)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		subscriptionPublicID, _ := db.NewPublicID()
		if _, err := q.CreateSubscription(ctx, db.CreateSubscriptionParams{
			PublicID:           subscriptionPublicID,
			CompanyID:          uint64(companyID),
			PlanID:             plan.ID,
			TrialEndsAt:        sql.NullTime{Time: now.Add(trialDuration), Valid: true},
			CurrentPeriodStart: sql.NullTime{Time: now, Valid: true},
			CurrentPeriodEnd:   sql.NullTime{Time: now.Add(trialDuration), Valid: true},
		}); err != nil {
			return err
		}

		// 8. Email verification token (mailed by the Phase 1b worker).
		verifyRaw, err := h.jwt.GenerateRefreshToken()
		if err != nil {
			return err
		}
		verifyTok = verifyRaw
		if err := q.CreateAuthToken(ctx, db.CreateAuthTokenParams{
			UserID:    newUser.ID,
			Purpose:   "verify_email",
			TokenHash: hashToken(verifyRaw),
			ExpiresAt: now.Add(verifyTokenTTL),
		}); err != nil {
			return err
		}

		// 9. Audit row, written with the same transaction as the data (doc 7.6
		// rule 7) so a rollback can never leave a claim behind.
		metadata, err := json.Marshal(map[string]interface{}{
			"slug":             slug,
			"email":            email,
			"created_new_user": createdUser,
			"roles_cloned":     len(systemRoles),
		})
		if err != nil {
			return err
		}
		auditPublicID, _ := db.NewPublicID()
		return q.CreateAuditLog(ctx, db.CreateAuditLogParams{
			PublicID:       auditPublicID,
			CompanyID:      sql.NullInt64{Int64: companyID, Valid: true},
			UserID:         sql.NullInt64{Int64: int64(newUser.ID), Valid: true},
			Action:         audit.ActionCompanyCreate,
			EntityType:     "company",
			EntityPublicID: sql.NullString{String: db.UUIDString(companyPublicID), Valid: true},
			Metadata:       metadata,
			IpAddress:      sql.NullString{String: clientIP(r), Valid: true},
			UserAgent:      sql.NullString{String: r.UserAgent(), Valid: true},
		})
	})
	switch {
	case errors.Is(err, errEmailTaken):
		httpx.WriteError(w, http.StatusConflict, "an account with that email already exists. Sign in first, then ask a company owner to invite you")
		return
	case err != nil:
		slog.ErrorContext(ctx, "register-company: transaction failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	company, err = h.q.GetCompanyByID(ctx, companyDBID)
	if err != nil {
		slog.ErrorContext(ctx, "register-company: reload failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	// The session is issued outside the transaction: the rows are committed, and
	// a failed session insert must not roll a company back.
	tokens, err := h.newSession(ctx, r, newUser, company.ID, company.PublicID)
	if err != nil {
		slog.ErrorContext(ctx, "register-company: session creation failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	permissions, err := h.q.ListMemberPermissionCodes(ctx, db.ListMemberPermissionCodesParams{
		UserID:    newUser.ID,
		CompanyID: company.ID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "register-company: permission lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.rbac.InvalidateUser(uuid.Must(uuid.FromBytes(newUser.PublicID)))
	setBrowserRefreshCookie(w, r, &tokens)

	body := map[string]interface{}{
		"session":     tokens,
		"company":     companyViewFrom(company, ownerRole.Code, ownerRole.Name),
		"member_id":   memberID,
		"role":        map[string]string{"code": ownerRole.Code, "name": ownerRole.Name},
		"permissions": permissions,
	}
	slog.InfoContext(ctx, "company registered", "email", email, "company", company.Name, "new_user", createdUser, "ip", clientIP(r))

	// Verification mail goes out after the response is decided: SMTP latency
	// must never hold up signup, and a mail failure must not fail registration.
	if createdUser && !newUser.EmailVerifiedAt.Valid && verifyTok != "" {
		go sendVerificationEmail(context.Background(), h.mailer, email, newUser.FirstName, company.Name, verifyTok)
	} else {
		reason := "existing_user"
		if createdUser {
			reason = "already_verified"
		}
		slog.InfoContext(ctx, "verification email skipped", "email", email, "reason", reason)
	}

	httpx.WriteSuccess(w, http.StatusCreated, body)
}

// sendVerificationEmail mails the one-click activation link. The link hits the
// public GET verify endpoint, which marks the address verified and bounces the
// browser back to the website.
func sendVerificationEmail(ctx context.Context, m *mail.Mailer, to, firstName, companyName, token string) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	apiBase := os.Getenv("PUBLIC_API_URL")
	if apiBase == "" {
		apiBase = os.Getenv("PAYCHANGU_CALLBACK_BASE")
	}
	if apiBase == "" {
		apiBase = "http://localhost:8000"
	}
	activateURL := strings.TrimRight(apiBase, "/") + "/v1/auth/verify-email?token=" + token

	subject, textBody, htmlBody := mail.VerifyEmail(firstName, companyName, activateURL)
	if err := m.SendHTML(to, subject, textBody, htmlBody); err != nil {
		slog.ErrorContext(ctx, "verification email failed", "error", err, "to", to)
		return
	}
	slog.InfoContext(ctx, "verification email sent", "to", to)
}

// ---------------------------------------------------------------------------
// Profile
// ---------------------------------------------------------------------------

// GetCompany returns the active company's profile. GET /v1/company
func (h *CompanyHandler) GetCompany(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	company, err := h.q.GetCompanyByID(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "get company: lookup failed", "error", err)
		httpx.WriteNotFound(w, "company")
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, companyProfileView(company, scope.RoleCode))
}

// UpdateCompanyRequest patches the profile. Omitted fields are left alone; a
// null clears a nullable one is deliberately not supported, because every
// profile field matters for tax documents.
type UpdateCompanyRequest struct {
	Name                   string `json:"name,omitempty"`
	LegalName              string `json:"legal_name,omitempty"`
	RegistrationNumber     string `json:"registration_number,omitempty"`
	Tpin                   string `json:"tpin,omitempty"`
	NcicRegistrationNumber string `json:"ncic_registration_number,omitempty"`
	NcicCategory           string `json:"ncic_category,omitempty"`
	VatRegistered          *bool  `json:"vat_registered,omitempty"`
	VatNumber              string `json:"vat_number,omitempty"`
	Email                  string `json:"email,omitempty"`
	Phone                  string `json:"phone,omitempty"`
	Website                string `json:"website,omitempty"`
	AddressLine            string `json:"address_line,omitempty"`
	City                   string `json:"city,omitempty"`
	District               string `json:"district,omitempty"`
	Region                 string `json:"region,omitempty"`
	LogoURL                string `json:"logo_url,omitempty"`
}

// UpdateCompany PATCH /v1/company
func (h *CompanyHandler) UpdateCompany(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req UpdateCompanyRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.Region != "" && !validRegion(req.Region) {
		httpx.WriteBadRequest(w, "region must be Northern, Central or Southern")
		return
	}

	params := db.UpdateCompanyParams{
		ID:                     scope.CompanyID,
		Name:                   nullIfBlank(strings.TrimSpace(req.Name)),
		LegalName:              nullIfBlank(strings.TrimSpace(req.LegalName)),
		RegistrationNumber:     nullIfBlank(strings.TrimSpace(req.RegistrationNumber)),
		Tpin:                   nullIfBlank(strings.TrimSpace(req.Tpin)),
		NcicRegistrationNumber: nullIfBlank(strings.TrimSpace(req.NcicRegistrationNumber)),
		NcicCategory:           nullIfBlank(strings.TrimSpace(req.NcicCategory)),
		VatNumber:              nullIfBlank(strings.TrimSpace(req.VatNumber)),
		Website:                nullIfBlank(strings.TrimSpace(req.Website)),
		AddressLine:            nullIfBlank(strings.TrimSpace(req.AddressLine)),
		City:                   nullIfBlank(strings.TrimSpace(req.City)),
		District:               nullIfBlank(strings.TrimSpace(req.District)),
		Region:                 nullIfBlank(strings.TrimSpace(req.Region)),
		LogoUrl:                nullIfBlank(strings.TrimSpace(req.LogoURL)),
	}
	if req.VatRegistered != nil {
		params.VatRegistered = sql.NullBool{Bool: *req.VatRegistered, Valid: true}
	}

	if req.Email != "" {
		email := strings.ToLower(strings.TrimSpace(req.Email))
		if !strings.Contains(email, "@") {
			httpx.WriteBadRequest(w, "a valid email is required")
			return
		}
		params.Email = sql.NullString{String: email, Valid: true}
	}
	if req.Phone != "" {
		phone, ok := normalizeMWPhone(req.Phone)
		if !ok {
			httpx.WriteBadRequest(w, "phone must be a Malawian number, for example +265991234567")
			return
		}
		params.Phone = sql.NullString{String: phone, Valid: true}
	}

	if params.Name.Valid && params.Name.String == "" {
		httpx.WriteBadRequest(w, "name cannot be blank")
		return
	}
	if params == (db.UpdateCompanyParams{ID: scope.CompanyID}) {
		httpx.WriteBadRequest(w, "nothing to update")
		return
	}

	if err := h.q.UpdateCompany(ctx, params); err != nil {
		slog.ErrorContext(ctx, "update company: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	company, err := h.q.GetCompanyByID(ctx, scope.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionCompanyUpdate, "company", publicID(company.PublicID), changedProfileFields(params))
	httpx.WriteSuccess(w, http.StatusOK, companyProfileView(company, scope.RoleCode))
}

// ---------------------------------------------------------------------------
// Settings
// ---------------------------------------------------------------------------

// GetSettings returns the localisation configuration. GET /v1/company/settings
func (h *CompanyHandler) GetSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	settings, err := h.q.GetCompanySetting(ctx, scope.CompanyID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "company settings")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "get settings: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	httpx.WriteSuccess(w, http.StatusOK, settingsView(settings))
}

// UpdateSettingsRequest patches the configuration.
type UpdateSettingsRequest struct {
	VATRate              *string `json:"vat_rate,omitempty"`
	FiscalYearStartMonth *int    `json:"fiscal_year_start_month,omitempty"`
	DateFormat           string  `json:"date_format,omitempty"`
	NumberFormat         string  `json:"number_format,omitempty"`
	CompanyCode          *string `json:"company_code,omitempty"`
}

// UpdateSettings PATCH /v1/company/settings
func (h *CompanyHandler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	var req UpdateSettingsRequest
	if !decodeBody(w, r, &req) {
		return
	}

	params := db.UpdateCompanySettingParams{CompanyID: scope.CompanyID}
	if req.VATRate != nil {
		if !decimalPattern.MatchString(*req.VATRate) {
			httpx.WriteBadRequest(w, "vat_rate must be a number like 17.50")
			return
		}
		params.VatRate = sql.NullString{String: *req.VATRate, Valid: true}
	}
	if req.FiscalYearStartMonth != nil {
		month := *req.FiscalYearStartMonth
		if month < 1 || month > 12 {
			httpx.WriteBadRequest(w, "fiscal_year_start_month must be between 1 and 12")
			return
		}
		params.FiscalYearStartMonth = sql.NullInt16{Int16: int16(month), Valid: true}
	}
	if req.DateFormat != "" {
		params.DateFormat = sql.NullString{String: req.DateFormat, Valid: true}
	}
	if req.NumberFormat != "" {
		params.NumberFormat = sql.NullString{String: req.NumberFormat, Valid: true}
	}
	if req.CompanyCode != nil {
		// An empty string clears the code, which is what the UI's "not set" state
		// needs: a half-typed code would silently break every {CO} number.
		code := strings.ToUpper(strings.TrimSpace(*req.CompanyCode))
		if err := numbering.ValidateCompanyCode(code); err != nil {
			httpx.WriteBadRequest(w, err.Error())
			return
		}
		params.CompanyCode = sql.NullString{String: code, Valid: code != ""}
	}

	if err := h.q.UpdateCompanySetting(ctx, params); err != nil {
		slog.ErrorContext(ctx, "update settings: write failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	settings, err := h.q.GetCompanySetting(ctx, scope.CompanyID)
	if err != nil {
		slog.ErrorContext(ctx, "update settings: read-back failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, "company.settings_updated", "company", scope.CompanyPublicID.String(), nil)
	httpx.WriteSuccess(w, http.StatusOK, settingsView(settings))
}

// ---------------------------------------------------------------------------
// Companies the caller belongs to
// ---------------------------------------------------------------------------

// CompanyBriefView is one row of the company switcher.
type CompanyBriefView struct {
	PublicID string `json:"public_id"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
	Status   string `json:"status"`
	RoleCode string `json:"role_code"`
	RoleName string `json:"role_name"`
}

// ListMyCompanies GET /v1/companies is paginated like every other list.
func (h *CompanyHandler) ListMyCompanies(w http.ResponseWriter, r *http.Request) {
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

	rows, err := h.q.ListUserCompaniesPaged(ctx, db.ListUserCompaniesPagedParams{
		UserID: scope.UserID,
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list companies: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountUserCompanies(ctx, scope.UserID)
	if err != nil {
		slog.ErrorContext(ctx, "list companies: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	companies := make([]CompanyBriefView, 0, len(rows))
	for _, row := range rows {
		companies = append(companies, CompanyBriefView{
			PublicID: publicID(row.PublicID),
			Name:     row.Name,
			Slug:     row.Slug,
			Status:   row.Status,
			RoleCode: row.RoleCode,
			RoleName: row.RoleName,
		})
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"companies": companies},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// ---------------------------------------------------------------------------
// Subscription
// ---------------------------------------------------------------------------

// GetSubscription returns the plan and billing state. GET /v1/subscription
func (h *CompanyHandler) GetSubscription(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	subscription, err := h.q.GetSubscriptionByCompany(ctx, scope.CompanyID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.WriteNotFound(w, "subscription")
		return
	}
	if err != nil {
		slog.ErrorContext(ctx, "get subscription: lookup failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	view := subscriptionView(subscription)
	// Live project count for the plan-limit meter: only projects that still
	// occupy a slot (not closed/cancelled), same rule createProject enforces.
	if count, err := h.q.CountProjectsForPlanLimit(ctx, scope.CompanyID); err == nil {
		view.ProjectCount = count
	}

	httpx.WriteSuccess(w, http.StatusOK, view)
}

// ListPlans returns the catalogue a company could move to. GET /v1/plans
func (h *CompanyHandler) ListPlans(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if _, ok := h.resolveScope(w, r); !ok {
		return
	}

	page, err := httpx.ParsePagination(r)
	if err != nil {
		httpx.WriteBadRequest(w, "limit and offset must be positive numbers")
		return
	}

	rows, err := h.q.ListPlans(ctx, db.ListPlansParams{
		Limit:  int32(page.Limit),
		Offset: int32(page.Offset),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list plans: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	total, err := h.q.CountPlans(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "list plans: count failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	plans := make([]PlanView, 0, len(rows))
	for _, plan := range rows {
		plans = append(plans, planView(plan))
	}

	httpx.WriteList(w, http.StatusOK, map[string]interface{}{"plans": plans},
		httpx.NewPagination(page.Limit, page.Offset, total))
}

// ---------------------------------------------------------------------------
// Closure
// ---------------------------------------------------------------------------

// CloseCompany soft-deletes the tenant. DELETE /v1/company (owner only, per the
// 7.5 matrix: only owner holds company.delete).
func (h *CompanyHandler) CloseCompany(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	// Belt and braces: the route guard already requires company.delete, but the
	// rule "only the owner can close the company" is a data invariant too.
	if scope.RoleCode != "owner" && !scope.IsPlatformAdmin {
		httpx.WriteForbidden(w, rbac.CompanyDelete)
		return
	}

	if err := h.q.SoftDeleteCompany(ctx, scope.CompanyID); err != nil {
		slog.ErrorContext(ctx, "close company: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionCompanyDelete, "company", scope.CompanyPublicID.String(), nil)
	// Every membership in the company just lost its meaning.
	h.rbac.InvalidateCompany(scope.CompanyPublicID)

	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"message": "company closed"})
}

// ---------------------------------------------------------------------------
// Mapping helpers
// ---------------------------------------------------------------------------

func companyProfileView(c db.Company, roleCode string) CompanyProfileView {
	return CompanyProfileView{
		PublicID:               publicID(c.PublicID),
		Name:                   c.Name,
		LegalName:              nullStr(c.LegalName),
		Slug:                   c.Slug,
		RegistrationNumber:     nullStr(c.RegistrationNumber),
		Tpin:                   nullStr(c.Tpin),
		NcicRegistrationNumber: nullStr(c.NcicRegistrationNumber),
		NcicCategory:           nullStr(c.NcicCategory),
		VatRegistered:          c.VatRegistered,
		VatNumber:              nullStr(c.VatNumber),
		Email:                  nullStr(c.Email),
		Phone:                  nullStr(c.Phone),
		Website:                nullStr(c.Website),
		AddressLine:            nullStr(c.AddressLine),
		City:                   nullStr(c.City),
		District:               nullStr(c.District),
		Region:                 nullStr(c.Region),
		CountryCode:            c.CountryCode,
		Currency:               c.Currency,
		Timezone:               c.Timezone,
		LogoURL:                nullStr(c.LogoUrl),
		Status:                 c.Status,
		CreatedAt:              timeRFC3339(c.CreatedAt),
		Role:                   roleCode,
	}
}

func settingsView(s db.GetCompanySettingRow) SettingsView {
	return SettingsView{
		VATRate:              s.VatRate,
		FiscalYearStartMonth: s.FiscalYearStartMonth,
		DateFormat:           s.DateFormat,
		NumberFormat:         s.NumberFormat,
		CompanyCode:          nullStr(s.CompanyCode),
		UpdatedAt:            timeRFC3339(s.UpdatedAt),
	}
}

func subscriptionView(s db.GetSubscriptionByCompanyRow) SubscriptionView {
	effective := effectiveSubscriptionStatus(s, time.Now().UTC())
	var daysUntilExpiry any
	if end := subscriptionAccessEnd(s); end != nil {
		days := int(time.Until(*end).Hours() / 24)
		if days < 0 {
			days = 0
		}
		daysUntilExpiry = days
	}
	return SubscriptionView{
		PublicID:             publicID(s.PublicID),
		Status:               s.Status,
		EffectiveStatus:      effective,
		TrialEndsAt:          nullTimeRFC3339(s.TrialEndsAt),
		CurrentPeriodStart:   nullTimeRFC3339(s.CurrentPeriodStart),
		CurrentPeriodEnd:     nullTimeRFC3339(s.CurrentPeriodEnd),
		PaidUntil:            nullTimeRFC3339(s.PaidUntil),
		PaymentTermMonths:    s.PaymentTermMonths.Int32,
		DaysUntilExpiry:      daysUntilExpiry,
		CancelledAt:          nullTimeRFC3339(s.CancelledAt),
		UserLimitOverride:    nullInt32(s.CompanyMaxUsersOverride),
		ProjectLimitOverride: nullInt32(s.CompanyMaxProjectsOverride),
		Plan: PlanView{
			PublicID:         publicID(s.PlanPublicID),
			Code:             s.PlanCode,
			Name:             s.PlanName,
			PriceMWK:         s.PlanPriceMwk,
			BillingInterval:  s.PlanBillingInterval,
			MaxUsers:         effectivePlanCap(s.PlanMaxUsers, s.CompanyMaxUsersOverride),
			MaxProjects:      effectivePlanCap(s.PlanMaxProjects, s.CompanyMaxProjectsOverride),
			MaxStorageMb:     s.PlanMaxStorageMb,
			MaxFileSizeMb:    s.PlanMaxFileSizeMb,
			Features:         s.PlanFeatures,
			PrepaidDiscounts: s.PlanPrepaidDiscounts,
			PricingVersion:   s.PlanPricingVersion,
		},
	}
}

func planView(p db.Plan) PlanView {
	return PlanView{
		PublicID:         publicID(p.PublicID),
		Code:             p.Code,
		Name:             p.Name,
		Description:      nullStr(p.Description),
		PriceMWK:         p.PriceMwk,
		BillingInterval:  p.BillingInterval,
		MaxUsers:         p.MaxUsers,
		MaxProjects:      p.MaxProjects,
		MaxStorageMb:     p.MaxStorageMb,
		MaxFileSizeMb:    p.MaxFileSizeMb,
		Features:         p.Features,
		PrepaidDiscounts: p.PrepaidDiscounts,
		PricingVersion:   p.PricingVersion,
	}
}

// changedProfileFields keeps the audit metadata to the columns that actually
// moved, so the log does not record a wall of nulls.
func changedProfileFields(p db.UpdateCompanyParams) map[string]interface{} {
	changed := map[string]interface{}{}
	add := func(name string, value sql.NullString) {
		if value.Valid {
			changed[name] = value.String
		}
	}
	add("name", p.Name)
	add("legal_name", p.LegalName)
	add("email", p.Email)
	add("phone", p.Phone)
	add("tpin", p.Tpin)
	add("vat_number", p.VatNumber)
	add("city", p.City)
	add("district", p.District)
	add("region", p.Region)
	if p.VatRegistered.Valid {
		changed["vat_registered"] = p.VatRegistered.Bool
	}
	return changed
}

var decimalPattern = regexp.MustCompile(`^[0-9]{1,3}(\.[0-9]{1,2})?$`)

func validRegion(region string) bool {
	switch region {
	case "Northern", "Central", "Southern":
		return true
	}
	return false
}

// slugify turns a company name into a URL-safe unique key.
func slugify(name string) string {
	slug := slugPattern.ReplaceAllString(strings.ToLower(name), "-")
	return strings.Trim(slug, "-")
}

// uniqueSlug appends -2, -3 ... until the slug is free. The slug has a unique
// index, so this also has to run inside the transaction to stay correct.
func uniqueSlug(ctx context.Context, q *db.Queries, base string) (string, error) {
	slug := base
	for attempt := 2; ; attempt++ {
		total, err := q.SlugExists(ctx, slug)
		if err != nil {
			return "", err
		}
		if total == 0 {
			return slug, nil
		}
		if attempt > 50 {
			return "", errors.New("could not derive a unique slug for this company")
		}
		suffix := fmt.Sprintf("-%d", attempt)
		if len(base)+len(suffix) > 100 {
			return "", errors.New("company name is too long to build a unique slug")
		}
		slug = base + suffix
	}
}

// phoneDigits strips the separators a Malawian number is usually typed with.
var phoneSeparators = regexp.MustCompile(`[\s\-()]`)

// normalizeMWPhone accepts +265 in the shapes people actually use (0991 234 567,
// +265 991 234 567, 265991234567) and returns the E.164 form.
func normalizeMWPhone(raw string) (string, bool) {
	digits := phoneSeparators.ReplaceAllString(strings.TrimSpace(raw), "")
	digits = strings.TrimPrefix(digits, "00")

	switch {
	case strings.HasPrefix(digits, "+265"):
		digits = digits[len("+265"):]
	case strings.HasPrefix(digits, "265"):
		digits = digits[len("265"):]
	case strings.HasPrefix(digits, "0"):
		digits = digits[1:]
	default:
		return "", false
	}

	// Mobile numbers are 9 digits after the country code (991234567), landlines
	// are 8 (1234567 in Blantyre, 2123456 in Lilongwe area).
	if len(digits) < 8 || len(digits) > 9 {
		return "", false
	}
	for _, digit := range digits {
		if digit < '0' || digit > '9' {
			return "", false
		}
	}
	return "+265" + digits, true
}

func nullIfBlank(value string) sql.NullString {
	return sql.NullString{String: value, Valid: value != ""}
}

// ---------------------------------------------------------------------------
// Logo
// ---------------------------------------------------------------------------

// maxLogoBytes caps the raw upload. Base64 inflates it by a third, so the
// stored data: URI stays under ~700 KB inside companies.logo_url (MEDIUMTEXT).
const maxLogoBytes = 512 << 10

// logoTypes are the raster formats a company logo may be. SVG is deliberately
// absent: it is scriptable and DetectContentType does not identify it as an
// image anyway.
var logoTypes = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/webp": true,
	"image/gif":  true,
}

// UploadCompanyLogo stores the logo inline. POST /v1/company/logo
// (multipart/form-data, field "file"). The bytes are identified by content,
// not by the client's filename or declared type, and kept as a data: URI so an
// <img> tag can render it without an authenticated fetch.
func (h *CompanyHandler) UploadCompanyLogo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxLogoBytes+(1<<20))
	if err := r.ParseMultipartForm(uploadMemoryBudget); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the logo must be 512 KB or smaller")
			return
		}
		httpx.WriteBadRequest(w, "expected multipart/form-data with a \""+uploadFormFile+"\" field")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			r.MultipartForm.RemoveAll()
		}
	}()

	upload, header, err := r.FormFile(uploadFormFile)
	if err != nil {
		httpx.WriteBadRequest(w, "a \""+uploadFormFile+"\" field is required")
		return
	}
	defer upload.Close()

	if header.Size > maxLogoBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the logo must be 512 KB or smaller")
		return
	}
	data, err := io.ReadAll(io.LimitReader(upload, maxLogoBytes+1))
	if err != nil || int64(len(data)) > maxLogoBytes {
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "the logo must be 512 KB or smaller")
		return
	}

	mimeType := http.DetectContentType(data)
	if !logoTypes[mimeType] {
		httpx.WriteBadRequest(w, "the logo must be a PNG, JPEG, WebP or GIF image")
		return
	}

	logoURL := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(data)
	if err := h.q.SetCompanyLogo(ctx, db.SetCompanyLogoParams{
		LogoUrl: sql.NullString{String: logoURL, Valid: true},
		ID:      scope.CompanyID,
	}); err != nil {
		slog.ErrorContext(ctx, "company logo update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	company, err := h.q.GetCompanyByID(ctx, scope.CompanyID)
	if err != nil {
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionCompanyUpdate, "company", publicID(company.PublicID), map[string]interface{}{"logo": "uploaded"})
	httpx.WriteSuccess(w, http.StatusOK, companyProfileView(company, scope.RoleCode))
}

// DeleteCompanyLogo removes the logo. DELETE /v1/company/logo
func (h *CompanyHandler) DeleteCompanyLogo(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}

	if err := h.q.SetCompanyLogo(ctx, db.SetCompanyLogoParams{ID: scope.CompanyID}); err != nil {
		slog.ErrorContext(ctx, "company logo delete failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}

	h.auditOf(r, scope, audit.ActionCompanyUpdate, "company", scope.CompanyPublicID.String(), map[string]interface{}{"logo": "removed"})
	httpx.WriteSuccess(w, http.StatusOK, map[string]interface{}{"logo_url": nil})
}
