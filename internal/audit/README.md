# Audit Logging Service

The audit logging service provides a centralized, easy-to-use way to track all important actions in the BuildFlow system. This ensures compliance, security monitoring, and debugging capabilities across all modules.

## Overview

The audit service is located in `internal/audit/audit.go` and provides:

- A reusable `Auditor` struct that can be injected into any handler
- Pre-defined action constants for consistency across modules
- Two main logging methods: `LogAction` and `LogFromRequest`
- Automatic handling of optional fields (company_id, user_id, ip_address, etc.)

## Initialization

The auditor is initialized in `cmd/api/main.go`:

```go
auditor := audit.NewAuditor(queries)
```

Then injected into handlers:

```go
authHandler := handlers.NewAuthHandler(queries, jwtManager, passwordHasher, auditor)
```

## Usage

### Method 1: LogFromRequest (Recommended)

Use this method when you have HTTP request context:

```go
err = h.auditor.LogFromRequest(ctx, audit.ActionProjectCreate, "project", projectPublicID.String(), audit.RequestContext{
    CompanyID: companyID,
    UserID:    userID,
    IPAddress: getClientIP(r),
    UserAgent: r.UserAgent(),
}, map[string]interface{}{
    "project_name": project.Name,
    "budget":      project.Budget,
})
```

### Method 2: LogAction

Use this method for background tasks or when you don't have HTTP context:

```go
err = h.auditor.LogAction(ctx, audit.LogParams{
    Action:         audit.ActionEmployeeUpdate,
    EntityType:     "employee",
    EntityPublicID: employeePublicID.String(),
    CompanyID:      companyID,
    UserID:        userID,
    IPAddress:      "system",
    UserAgent:     "background-job",
    Metadata: map[string]interface{}{
        "old_salary": oldSalary,
        "new_salary": newSalary,
        "reason":     "annual_review",
    },
})
```

## Pre-defined Action Constants

The audit service includes pre-defined action constants for consistency:

### User Actions
- `audit.ActionUserLogin` - User login
- `audit.ActionUserLogout` - User logout
- `audit.ActionUserCreate` - User creation
- `audit.ActionUserUpdate` - User update
- `audit.ActionUserDelete` - User deletion
- `audit.ActionUserInvite` - User invitation
- `audit.ActionUserRemove` - User removal from company

### Company Actions
- `audit.ActionCompanyCreate` - Company creation
- `audit.ActionCompanyUpdate` - Company update
- `audit.ActionCompanyDelete` - Company deletion
- `audit.ActionCompanyView` - Company view

### Role Actions
- `audit.ActionRoleCreate` - Role creation
- `audit.ActionRoleUpdate` - Role update
- `audit.ActionRoleDelete` - Role deletion
- `audit.ActionRoleAssign` - Role assignment

### Project Actions
- `audit.ActionProjectCreate` - Project creation
- `audit.ActionProjectUpdate` - Project update
- `audit.ActionProjectDelete` - Project deletion
- `audit.ActionProjectView` - Project view

### Employee Actions
- `audit.ActionEmployeeCreate` - Employee creation
- `audit.ActionEmployeeUpdate` - Employee update
- `audit.ActionEmployeeDelete` - Employee deletion
- `audit.ActionEmployeeView` - Employee view

### Department Actions
- `audit.ActionDepartmentCreate` - Department creation
- `audit.ActionDepartmentUpdate` - Department update
- `audit.ActionDepartmentDelete` - Department deletion

### Position Actions
- `audit.ActionPositionCreate` - Position creation
- `audit.ActionPositionUpdate` - Position update
- `audit.ActionPositionDelete` - Position deletion

### Leave Actions
- `audit.ActionLeaveRequest` - Leave request
- `audit.ActionLeaveApprove` - Leave approval
- `audit.ActionLeaveReject` - Leave rejection
- `audit.ActionLeaveCancel` - Leave cancellation

### Attendance Actions
- `audit.ActionAttendanceCreate` - Attendance record creation
- `audit.ActionAttendanceUpdate` - Attendance record update

### Financial Actions
- `audit.ActionInvoiceCreate` - Invoice creation
- `audit.ActionInvoiceUpdate` - Invoice update
- `audit.ActionPaymentCreate` - Payment creation

## Example: Adding Audit Logging to a New Handler

### Step 1: Add Auditor to Handler Struct

```go
type ProjectHandler struct {
    db      *db.Queries
    auditor *audit.Auditor
}
```

### Step 2: Update Constructor

```go
func NewProjectHandler(db *db.Queries, auditor *audit.Auditor) *ProjectHandler {
    return &ProjectHandler{
        db:      db,
        auditor: auditor,
    }
}
```

### Step 3: Use in Handler Methods

```go
func (h *ProjectHandler) CreateProject(w http.ResponseWriter, r *http.Request) {
    // ... your business logic ...

    // Log the action
    err = h.auditor.LogFromRequest(r.Context(), audit.ActionProjectCreate, "project", projectPublicID.String(), audit.RequestContext{
        CompanyID: companyID,
        UserID:    userID,
        IPAddress: getClientIP(r),
        UserAgent: r.UserAgent(),
    }, map[string]interface{}{
        "project_name": req.Name,
        "budget":       req.Budget,
        "start_date":   req.StartDate,
    })
    if err != nil {
        // Log warning but don't fail the operation
        log.Printf("Warning: Failed to create audit log: %v", err)
    }

    // ... return response ...
}
```

### Step 4: Update main.go

```go
// Initialize handlers
projectHandler := handlers.NewProjectHandler(queries, auditor)
```

## Best Practices

1. **Always use pre-defined constants**: Use the provided action constants for consistency
2. **Don't fail operations on audit errors**: Audit logging should not block business logic
3. **Include relevant metadata**: Add context-specific information to the metadata field
4. **Use LogFromRequest for HTTP handlers**: This method is cleaner and more convenient
5. **Log sensitive changes**: Especially important for financial, employee, and security-related changes
6. **Use descriptive entity types**: The entity type should clearly indicate what was acted upon

## Database Schema

Audit logs are stored in the `audit_logs` table with the following structure:

- `public_id` - Unique identifier for the audit log
- `company_id` - Company where the action occurred (optional)
- `user_id` - User who performed the action (optional)
- `action` - Action performed (e.g., "user.login", "project.create")
- `entity_type` - Type of entity acted upon (e.g., "user", "project")
- `entity_public_id` - Public ID of the entity (optional)
- `metadata` - JSON metadata with additional context
- `ip_address` - IP address of the request (optional)
- `user_agent` - User agent of the request (optional)
- `created_at` - Timestamp when the log was created

## Adding New Action Constants

To add a new action constant:

1. Open `internal/audit/audit.go`
2. Add the constant to the appropriate section:

```go
const (
    // ... existing constants ...

    // New module actions
    ActionNewModuleCreate = "new_module.create"
    ActionNewModuleUpdate = "new_module.update"
    ActionNewModuleDelete = "new_module.delete"
)
```

3. Use the constant in your handlers

## Helper Functions

You may want to create helper functions to extract request context:

```go
// In a shared utils package
func GetRequestContext(r *http.Request, userID, companyID uint64) audit.RequestContext {
    return audit.RequestContext{
        CompanyID: companyID,
        UserID:    userID,
        IPAddress: getClientIP(r),
        UserAgent: r.UserAgent(),
    }
}
```

This makes your handler code cleaner:

```go
reqCtx := utils.GetRequestContext(r, userID, companyID)
err = h.auditor.LogFromRequest(ctx, audit.ActionProjectCreate, "project", projectID, reqCtx, metadata)
```
