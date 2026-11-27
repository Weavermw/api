package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/konzani/buildflow/internal/db"
)

// Auditor handles audit logging
type Auditor struct {
	db *db.Queries
}

// NewAuditor creates a new audit logger
func NewAuditor(db *db.Queries) *Auditor {
	return &Auditor{db: db}
}

// LogAction logs an audit event
func (a *Auditor) LogAction(ctx context.Context, params LogParams) error {
	auditLogID := uuid.Must(uuid.NewV7())

	metadataJSON, err := json.Marshal(params.Metadata)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	// Convert entity public ID to string if provided
	var entityPublicID sql.NullString
	if params.EntityPublicID != "" {
		entityPublicID = sql.NullString{String: params.EntityPublicID, Valid: true}
	}

	// Convert company ID to sql.NullInt64
	var companyID sql.NullInt64
	if params.CompanyID > 0 {
		companyID = sql.NullInt64{Int64: int64(params.CompanyID), Valid: true}
	}

	// Convert user ID to sql.NullInt64
	var userID sql.NullInt64
	if params.UserID > 0 {
		userID = sql.NullInt64{Int64: int64(params.UserID), Valid: true}
	}

	// Convert IP address to sql.NullString
	var ipAddress sql.NullString
	if params.IPAddress != "" {
		ipAddress = sql.NullString{String: params.IPAddress, Valid: true}
	}

	// Convert user agent to sql.NullString
	var userAgent sql.NullString
	if params.UserAgent != "" {
		userAgent = sql.NullString{String: params.UserAgent, Valid: true}
	}

	err = a.db.CreateAuditLog(ctx, db.CreateAuditLogParams{
		PublicID:       auditLogID[:],
		CompanyID:      companyID,
		UserID:         userID,
		Action:         params.Action,
		EntityType:     params.EntityType,
		EntityPublicID: entityPublicID,
		Metadata:       metadataJSON,
		IpAddress:      ipAddress,
		UserAgent:      userAgent,
	})
	if err != nil {
		return fmt.Errorf("failed to create audit log: %w", err)
	}

	return nil
}

// LogParams represents parameters for logging an audit event
type LogParams struct {
	Action         string                 // The action being performed (e.g., "user.login", "project.create")
	EntityType     string                 // The type of entity being acted upon (e.g., "user", "project", "company")
	EntityPublicID string                 // The public ID of the entity (optional)
	CompanyID      uint64                 // The company ID (optional)
	UserID         uint64                 // The user ID performing the action (optional)
	IPAddress      string                 // The IP address of the request (optional)
	UserAgent      string                 // The user agent of the request (optional)
	Metadata       map[string]interface{} // Additional metadata about the action (optional)
}

// RequestContext holds request context information
type RequestContext struct {
	CompanyID uint64
	UserID    uint64
	IPAddress string
	UserAgent string
}

// LogFromRequest logs an audit event with request context
func (a *Auditor) LogFromRequest(ctx context.Context, action, entityType string, entityPublicID string, reqCtx RequestContext, metadata map[string]interface{}) error {
	params := LogParams{
		Action:         action,
		EntityType:     entityType,
		EntityPublicID: entityPublicID,
		CompanyID:      reqCtx.CompanyID,
		UserID:         reqCtx.UserID,
		IPAddress:      reqCtx.IPAddress,
		UserAgent:      reqCtx.UserAgent,
		Metadata:       metadata,
	}

	return a.LogAction(ctx, params)
}

// Common action constants for consistency
const (
	// User actions
	ActionUserLogin  = "user.login"
	ActionUserLogout = "user.logout"
	ActionUserCreate = "user.create"
	ActionUserUpdate = "user.update"
	ActionUserDelete = "user.delete"
	ActionUserInvite = "user.invite"
	ActionUserRemove = "user.remove"

	// Company actions
	ActionCompanyCreate = "company.create"
	ActionCompanyUpdate = "company.update"
	ActionCompanyDelete = "company.delete"
	ActionCompanyView   = "company.view"

	// Role actions
	ActionRoleCreate = "role.create"
	ActionRoleUpdate = "role.update"
	ActionRoleDelete = "role.delete"
	ActionRoleAssign = "role.assign"

	// Project actions
	ActionProjectCreate = "project.create"
	ActionProjectUpdate = "project.update"
	ActionProjectDelete = "project.delete"
	ActionProjectView   = "project.view"

	// Employee actions
	ActionEmployeeCreate = "employee.create"
	ActionEmployeeUpdate = "employee.update"
	ActionEmployeeDelete = "employee.delete"
	ActionEmployeeView   = "employee.view"

	// Department actions
	ActionDepartmentCreate = "department.create"
	ActionDepartmentUpdate = "department.update"
	ActionDepartmentDelete = "department.delete"

	// Position actions
	ActionPositionCreate = "position.create"
	ActionPositionUpdate = "position.update"
	ActionPositionDelete = "position.delete"

	// Leave actions
	ActionLeaveRequest = "leave.request"
	ActionLeaveApprove = "leave.approve"
	ActionLeaveReject  = "leave.reject"
	ActionLeaveCancel  = "leave.cancel"

	// Attendance actions
	ActionAttendanceCreate = "attendance.create"
	ActionAttendanceUpdate = "attendance.update"

	// Financial actions
	ActionInvoiceCreate = "invoice.create"
	ActionInvoiceUpdate = "invoice.update"
	ActionPaymentCreate = "payment.create"
)
