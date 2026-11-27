package handlers

import (
	"context"
	"database/sql"
	"encoding/base64"
	"log/slog"
	"net/http"
	"strings"

	"github.com/konzani/buildflow/internal/db"
	"github.com/konzani/buildflow/internal/httpx"
)

// Employee biometric templates enrolled through the Site Weaver mobile app.
// The app captures the template on-device, encrypts it, and posts the blob;
// the server stores it sealed and only uses it to gate site clock-in.

// ListEmployeeBiometrics GET /v1/hr/employees/{public_id}/biometrics
func (h *HRHandler) ListEmployeeBiometrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	empID, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	rows, err := h.q.ListEmployeeBiometrics(ctx, db.ListEmployeeBiometricsParams{
		CompanyID: scope.CompanyID, EmployeePublicID: empID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "list employee biometrics: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"public_id":       publicID(row.PublicID),
			"finger_index":    row.FingerIndex,
			"biometric_type":  string(row.BiometricType),
			"template_format": row.TemplateFormat,
			"key_version":     row.KeyVersion,
			"quality_score":   row.QualityScore,
			"created_at":      row.CreatedAt,
			"updated_at":      row.UpdatedAt,
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"biometrics": out})
}

// EnrolEmployeeBiometric POST /v1/hr/employees/{public_id}/biometrics
func (h *HRHandler) EnrolEmployeeBiometric(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	empID, ok := parsePublicID(w, r.PathValue("public_id"))
	if !ok {
		return
	}
	var body struct {
		FingerIndex      int    `json:"finger_index"`
		BiometricType    string `json:"biometric_type"`
		Template         string `json:"template"` // base64 sealed blob from the device
		TemplateFormat   string `json:"template_format"`
		KeyVersion       int    `json:"key_version"`
		QualityScore     *int   `json:"quality_score"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	emp, ok := h.loadEmployee(ctx, w, scope.CompanyID, empID)
	if !ok {
		return
	}
	bioType := db.EmployeeBiometricTemplatesBiometricTypeFingerprint
	if body.BiometricType == "face" {
		bioType = db.EmployeeBiometricTemplatesBiometricTypeFace
	} else if body.BiometricType != "" && body.BiometricType != "fingerprint" {
		httpx.WriteBadRequest(w, "biometric_type must be fingerprint or face")
		return
	}
	blob, err := base64.StdEncoding.DecodeString(strings.TrimSpace(body.Template))
	if err != nil || len(blob) == 0 {
		httpx.WriteBadRequest(w, "template must be a base64-encoded sealed blob")
		return
	}
	format := strings.TrimSpace(body.TemplateFormat)
	if format == "" {
		format = "device-sealed-v1"
	}
	keyVersion := body.KeyVersion
	if keyVersion <= 0 {
		keyVersion = 1
	}
	var quality sql.NullInt16
	if body.QualityScore != nil {
		quality = sql.NullInt16{Int16: int16(*body.QualityScore), Valid: true}
	}
	publicIDBytes, _ := db.NewPublicID()
	if _, err := h.q.CreateEmployeeBiometric(ctx, db.CreateEmployeeBiometricParams{
		PublicID:          publicIDBytes,
		CompanyID:         scope.CompanyID,
		EmployeeID:        emp.ID,
		FingerIndex:       uint8(body.FingerIndex),
		BiometricType:     bioType,
		TemplateEncrypted: blob,
		TemplateFormat:    format,
		KeyVersion:        uint8(keyVersion),
		QualityScore:      quality,
	}); err != nil {
		slog.ErrorContext(ctx, "enrol employee biometric: insert failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	h.auditOf(r, scope, "hr.employee_biometric.enrol", "employee", publicID(emp.PublicID),
		map[string]any{"biometric_type": string(bioType), "finger_index": body.FingerIndex})
	httpx.WriteSuccess(w, http.StatusCreated, map[string]string{"status": "enrolled"})
}

// DeleteEmployeeBiometric DELETE /v1/hr/employees/{public_id}/biometrics/{biometric_public_id}
func (h *HRHandler) DeleteEmployeeBiometric(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := h.resolveScope(w, r)
	if !ok {
		return
	}
	bioID, ok := parsePublicID(w, r.PathValue("biometric_public_id"))
	if !ok {
		return
	}
	if err := h.q.DeleteEmployeeBiometric(ctx, db.DeleteEmployeeBiometricParams{
		CompanyID: scope.CompanyID, PublicID: bioID,
	}); err != nil {
		slog.ErrorContext(ctx, "delete employee biometric: update failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Site Weaver mobile endpoints (ProjectsHandler) ---

// ListSiteBiometricEmployees GET /v1/projects/{public_id}/site-attendance/biometric-employees?site=
// The mobile clock-in picker: site-assigned employees who have an enrolled
// biometric template.
func (h *ProjectsHandler) ListSiteBiometricEmployees(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, project, ok := h.siteAttendanceScope(w, r)
	if !ok {
		return
	}
	site, ok := h.loadAttendanceSite(ctx, w, scope, project, r.URL.Query().Get("site"))
	if !ok {
		return
	}
	rows, err := h.q.ListSiteBiometricEmployees(ctx, db.ListSiteBiometricEmployeesParams{
		CompanyID: scope.CompanyID, ProjectID: uint64(project.ID), SiteID: uint64(site.ID),
	})
	if err != nil {
		slog.ErrorContext(ctx, "list site biometric employees: query failed", "error", err)
		httpx.WriteInternalError(w)
		return
	}
	type rowView struct {
		EmployeePublicID string `json:"employee_public_id"`
		EmployeeNumber   string `json:"employee_number"`
		EmployeeName     string `json:"employee_name"`
		BiometricType    string `json:"biometric_type"`
	}
	out := make([]rowView, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if seen[row.EmployeePublicID] {
			continue
		}
		seen[row.EmployeePublicID] = true
		out = append(out, rowView{
			EmployeePublicID: row.EmployeePublicID,
			EmployeeNumber:   row.EmployeeNumber,
			EmployeeName:     row.EmployeeName,
			BiometricType:    string(row.BiometricType),
		})
	}
	httpx.WriteSuccess(w, http.StatusOK, map[string]any{"employees": out})
}

// BiometricClockInSiteAttendance POST .../site-attendance/biometric-clock-in
// Same punch as clock-in, but only succeeds when the employee has an enrolled
// biometric template of the claimed type.
func (h *ProjectsHandler) BiometricClockInSiteAttendance(w http.ResponseWriter, r *http.Request) {
	h.siteAttendancePunchGate(w, r, true, true)
}

// hasEnrolledBiometric reports whether the employee holds at least one live
// template, optionally of a specific type.
func (h *ProjectsHandler) hasEnrolledBiometric(ctx context.Context, companyID, employeeID uint64, bioType string) bool {
	count, err := h.q.CountEmployeeBiometrics(ctx, db.CountEmployeeBiometricsParams{
		CompanyID: companyID,
		EmployeeID: employeeID,
		BiometricType: db.NullEmployeeBiometricTemplatesBiometricType{
			EmployeeBiometricTemplatesBiometricType: db.EmployeeBiometricTemplatesBiometricType(bioType),
			Valid: bioType != "",
		},
	})
	return err == nil && count > 0
}
