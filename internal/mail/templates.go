package mail

import (
	"fmt"
	"html"
	"strings"
)

// VerifyEmail renders the account-verification email. activateURL is the
// one-click link that marks the user's email verified.
func VerifyEmail(firstName, companyName, activateURL string) (subject, textBody, htmlBody string) {
	subject = "Activate your Weaver360 account"
	greeting := "Hi"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	company := strings.TrimSpace(companyName)

	textBody = fmt.Sprintf(`%s,

Welcome to Weaver360%s! Please activate your email address to secure your account.

Activate your email:
%s

This link expires in 24 hours. If you didn't create this account, you can ignore this email.

— The Weaver360 team`, greeting, companySuffix(company), activateURL)

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">Activate your account</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">%s, welcome to Weaver360%s. Confirm your email address to secure your account and get started.</p>
          <table role="presentation" cellpadding="0" cellspacing="0" style="margin:0 0 24px;"><tr><td style="border-radius:8px;background:#204b36;">
            <a href="%s" style="display:inline-block;padding:14px 32px;color:#ffffff;font-size:15px;font-weight:bold;text-decoration:none;">Activate email</a>
          </td></tr></table>
          <p style="margin:0 0 24px;color:#8a9a92;font-size:13px;line-height:1.6;">Button not working? Copy the activation link from this email into your browser.</p>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">This link expires in 24 hours. If you didn't create this account, you can safely ignore this email.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, html.EscapeString(greeting), html.EscapeString(companySuffix(company)), html.EscapeString(activateURL))

	return subject, textBody, htmlBody
}

func companySuffix(company string) string {
	if company == "" {
		return ""
	}
	return " — " + company
}

// brandMark renders the email header brand: the logo image when BrandLogoURL
// is configured, otherwise the plain "Weaver360" wordmark.
func brandMark() string {
	if BrandLogoURL == "" {
		return `<span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>`
	}
	return fmt.Sprintf(`<span style="display:inline-block;background:#ffffff;border-radius:8px;padding:6px 14px;"><img src="%s" alt="Weaver360" style="height:26px;width:auto;border:0;display:block;" /></span>`, html.EscapeString(BrandLogoURL))
}

// InvoiceEmail renders the payment-receipt email that carries the invoice PDF.
func InvoiceEmail(firstName, companyName, invoiceNumber, planName, amountLabel string) (subject, textBody, htmlBody string) {
	subject = "Your Weaver360 invoice " + invoiceNumber
	greeting := "Hi"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	company := strings.TrimSpace(companyName)

	textBody = fmt.Sprintf(`%s,

Thank you — your Weaver360 subscription payment has been received.

Invoice: %s
Plan: %s
Amount paid: %s

Your invoice is attached to this email as a PDF.

— The Weaver360 team`, greeting, invoiceNumber, planName, amountLabel)

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          %s
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">Payment received</h1>
          <p style="margin:0 0 20px;color:#4a5a52;font-size:15px;line-height:1.6;">%s, thank you — your subscription payment has been confirmed%s.</p>
          <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;background:#f4f6f5;border-radius:8px;">
            <tr><td style="padding:14px 18px;">
              <p style="margin:0 0 6px;font-size:13px;color:#8a9a92;">Invoice</p>
              <p style="margin:0 0 10px;font-size:16px;font-weight:bold;color:#1a2b22;">%s</p>
              <p style="margin:0 0 4px;font-size:13px;color:#8a9a92;">Plan</p>
              <p style="margin:0 0 10px;font-size:14px;color:#1a2b22;">%s</p>
              <p style="margin:0 0 4px;font-size:13px;color:#8a9a92;">Amount paid</p>
              <p style="margin:0;font-size:16px;font-weight:bold;color:#204b36;">%s</p>
            </td></tr>
          </table>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">Your invoice is attached to this email as a PDF — keep it for your records.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, brandMark(), html.EscapeString(greeting), html.EscapeString(companySuffix(company)),
		html.EscapeString(invoiceNumber), html.EscapeString(planName), html.EscapeString(amountLabel))

	return subject, textBody, htmlBody
}

// InviteEmail renders the team-invitation email. acceptURL is the one-click
// link that opens the accept-invitation screen with the invite token.
func InviteEmail(firstName, companyName, inviterName, roleName, acceptURL string, expiresDays int) (subject, textBody, htmlBody string) {
	subject = "You've been invited to join " + companyName + " on Weaver360"
	greeting := "Hi"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	company := strings.TrimSpace(companyName)
	if company == "" {
		company = "a company"
	}
	role := strings.TrimSpace(roleName)
	if role == "" {
		role = "a team member"
	}
	by := strings.TrimSpace(inviterName)
	byLine := ""
	if by != "" {
		byLine = " invited you"
	}

	textBody = fmt.Sprintf(`%s,

%s%s has invited you to join %s on Weaver360 as %s.

Accept the invitation:
%s

This invitation expires in %d days. If you weren't expecting this, you can ignore this email.

— The Weaver360 team`, greeting, by, byLine, company, role, acceptURL, expiresDays)

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">You're invited to join %s</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">%s%s has invited you to join <strong>%s</strong> on Weaver360 as <strong>%s</strong>.</p>
          <table role="presentation" cellpadding="0" cellspacing="0" style="margin:0 0 24px;"><tr><td style="border-radius:8px;background:#204b36;">
            <a href="%s" style="display:inline-block;padding:14px 32px;color:#ffffff;font-size:15px;font-weight:bold;text-decoration:none;">Accept invitation</a>
          </td></tr></table>
          <p style="margin:0 0 24px;color:#8a9a92;font-size:13px;line-height:1.6;">Button not working? Copy the invitation link from this email into your browser.</p>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">This invitation expires in %d days. If you weren't expecting this, you can safely ignore this email.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, html.EscapeString(company), html.EscapeString(greeting), html.EscapeString(by), html.EscapeString(company), html.EscapeString(role), html.EscapeString(acceptURL), expiresDays)

	return subject, textBody, htmlBody
}

// TaskAssignedEmail notifies a team member they have been given a task.
func TaskAssignedEmail(firstName, taskTitle, projectName, assignedBy, dueDate string, documentRequired bool) (subject, textBody, htmlBody string) {
	subject = "New task assigned: " + taskTitle
	greeting := "Hi"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	project := strings.TrimSpace(projectName)
	if project == "" {
		project = "a project"
	}
	due := strings.TrimSpace(dueDate)
	dueLine := ""
	if due != "" {
		dueLine = "Due date: " + due + "\n"
	}
	docLabel := "No"
	if documentRequired {
		docLabel = "Yes"
	}

	textBody = fmt.Sprintf(`%s,

%s has assigned you a task on %s.

Task: %s
Project: %s
Assigned by: %s
%sDocument required: %s

Log in to Weaver360 to view the details and upload any required documents.

— The Weaver360 team`, greeting, assignedBy, project, taskTitle, project, assignedBy, dueLine, docLabel)

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">You've been assigned a task</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">%s, <strong>%s</strong> has assigned you a task on <strong>%s</strong>.</p>
          <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;border-radius:8px;margin:0 0 24px;">
            <tr><td style="padding:16px 20px;">
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Task</div>
              <div style="font-size:16px;font-weight:bold;color:#1a2b22;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Project</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Assigned by</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>
              %s
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Document required</div>
              <div style="font-size:14px;font-weight:bold;color:%s;">%s</div>
            </td></tr>
          </table>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">Log in to Weaver360 to view the task details and upload any required documents.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, greeting, assignedBy, project, taskTitle, project, assignedBy,
		func() string {
			if due == "" {
				return ""
			}
			return fmt.Sprintf(`<div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Due date</div><div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>`, due)
		}(),
		map[bool]string{true: "#b45309", false: "#4a5a52"}[documentRequired],
		map[bool]string{true: "Yes — upload the deliverable on the task", false: "No"}[documentRequired])
	return subject, textBody, htmlBody
}

// SiteRequestSentEmail tells procurement a site request has been sent their
// way and a draft purchase requisition is waiting.
func SiteRequestSentEmail(firstName, requestTitle, requestNumber, projectName, siteName, requestType, neededBy, requestedBy string) (subject, textBody, htmlBody string) {
	subject = "New site request: " + requestTitle
	greeting := "Hello"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	project := strings.TrimSpace(projectName)
	if project == "" {
		project = "a project"
	}
	site := strings.TrimSpace(siteName)
	if site == "" {
		site = "—"
	}
	typeLabel := requestType
	if typeLabel == "" {
		typeLabel = "General"
	}
	needed := strings.TrimSpace(neededBy)
	neededLine := ""
	if needed != "" {
		neededLine = "Needed by: " + needed + "\n"
	}

	textBody = fmt.Sprintf(`%s,

A new site request has been sent to procurement.

Request: %s (%s)
Project: %s
Site: %s
Type: %s
%sRequested by: %s

A draft purchase requisition has been raised. Log in to Weaver360 to review and action it.

— The Weaver360 team`, greeting, requestTitle, requestNumber, project, site, typeLabel, neededLine, requestedBy)

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">New site request for procurement</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">%s, a site request on <strong>%s</strong> has been sent to procurement.</p>
          <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;border-radius:8px;margin:0 0 24px;">
            <tr><td style="padding:16px 20px;">
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Request</div>
              <div style="font-size:16px;font-weight:bold;color:#1a2b22;margin-bottom:12px;">%s <span style="font-size:13px;font-weight:normal;color:#8a9a92;">%s</span></div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Project</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Site</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Type of request</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>
              %s
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Requested by</div>
              <div style="font-size:14px;color:#4a5a52;">%s</div>
            </td></tr>
          </table>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">A draft purchase requisition has been raised. Log in to Weaver360 to review and action it.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, greeting, project, requestTitle, requestNumber, project, site, typeLabel,
		func() string {
			if needed == "" {
				return ""
			}
			return fmt.Sprintf(`<div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Needed by</div><div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>`, needed)
		}(),
		requestedBy)
	return subject, textBody, htmlBody
}

// ApprovalRequestedEmail tells an approver a document is waiting on their
// decision.
func ApprovalRequestedEmail(firstName, entityLabel, amount, requesterName, projectName string) (subject, textBody, htmlBody string) {
	subject = "Approval needed: " + entityLabel
	greeting := "Hello"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	project := strings.TrimSpace(projectName)
	if project == "" {
		project = "—"
	}
	requester := strings.TrimSpace(requesterName)
	if requester == "" {
		requester = "A team member"
	}
	amt := strings.TrimSpace(amount)
	if amt == "" {
		amt = "—"
	}

	textBody = fmt.Sprintf(`%s,

%s has submitted %s for your approval.

Document: %s
Amount: %s
Project: %s
Requested by: %s

Log in to Weaver360 to review and decide.

— The Weaver360 team`, greeting, requester, entityLabel, entityLabel, amt, project, requester)

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">Approval needed</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">%s, <strong>%s</strong> has submitted the following for your approval.</p>
          <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;border-radius:8px;margin:0 0 24px;">
            <tr><td style="padding:16px 20px;">
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Document</div>
              <div style="font-size:16px;font-weight:bold;color:#1a2b22;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Amount</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Project</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Requested by</div>
              <div style="font-size:14px;color:#4a5a52;">%s</div>
            </td></tr>
          </table>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">Log in to Weaver360 to review the document and approve, reject, or return it for changes.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, greeting, requester, entityLabel, amt, project, requester)
	return subject, textBody, htmlBody
}

// ApprovalOutcomeEmail tells the requester how their submission was decided.
func ApprovalOutcomeEmail(firstName, entityLabel, outcome, comment, decidedBy string) (subject, textBody, htmlBody string) {
	outcomeLabel := map[string]string{
		"approved": "approved",
		"rejected": "rejected",
		"returned": "returned for changes",
	}[outcome]
	if outcomeLabel == "" {
		outcomeLabel = outcome
	}
	subject = "Approval " + outcomeLabel + ": " + entityLabel
	greeting := "Hello"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	decider := strings.TrimSpace(decidedBy)
	if decider == "" {
		decider = "An approver"
	}
	comment = strings.TrimSpace(comment)
	commentLine := ""
	if comment != "" {
		commentLine = "Comment: " + comment + "\n"
	}

	textBody = fmt.Sprintf(`%s,

Your submission %s has been %s by %s.

Document: %s
%s
Log in to Weaver360 for details.

— The Weaver360 team`, greeting, entityLabel, outcomeLabel, decider, entityLabel, commentLine)

	commentBlock := ""
	if comment != "" {
		commentBlock = fmt.Sprintf(`<div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Comment</div><div style="font-size:14px;color:#4a5a52;">%s</div>`, comment)
	}

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">%s</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">%s, your submission <strong>%s</strong> has been <strong>%s</strong> by %s.</p>
          <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;border-radius:8px;margin:0 0 24px;">
            <tr><td style="padding:16px 20px;">
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Document</div>
              <div style="font-size:16px;font-weight:bold;color:#1a2b22;margin-bottom:12px;">%s</div>
              %s
            </td></tr>
          </table>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">Log in to Weaver360 to view the full details.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, strings.ToUpper(outcomeLabel[:1])+outcomeLabel[1:], greeting, entityLabel, outcomeLabel, decider, entityLabel, commentBlock)
	return subject, textBody, htmlBody
}

// DemoRequestNotification is the internal heads-up sent to sales when the
// marketing site collects a "book a demo" request.
func DemoRequestNotification(companyName, contactName, email, phone, projectSize, message string) (subject, textBody, htmlBody string) {
	subject = "New demo request: " + companyName
	orDash := func(v string) string {
		if strings.TrimSpace(v) == "" {
			return "—"
		}
		return v
	}

	textBody = fmt.Sprintf(`New demo request from the Weaver360 website.

Company: %s
Contact: %s
Email: %s
Phone: %s
Project size: %s

Message:
%s

— Weaver360 website`,
		companyName, contactName, email, orDash(phone), orDash(projectSize), orDash(message))

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">New demo request</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">Someone asked for a demo on the website.</p>
          <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;border-radius:8px;margin:0 0 24px;">
            <tr><td style="padding:16px 20px;">
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Company</div>
              <div style="font-size:16px;font-weight:bold;color:#1a2b22;margin-bottom:12px;">%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Contact</div>
              <div style="font-size:14px;color:#4a5a52;margin-bottom:12px;">%s &middot; <a href="mailto:%s" style="color:#204b36;">%s</a>%s</div>
              <div style="font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;margin-bottom:4px;">Project size</div>
              <div style="font-size:14px;color:#4a5a52;">%s</div>
            </td></tr>
          </table>
          <p style="margin:0 0 8px;font-size:12px;color:#8a9a92;text-transform:uppercase;letter-spacing:0.5px;">Message</p>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:14px;line-height:1.6;white-space:pre-wrap;">%s</p>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">Reply directly to the requester to schedule the demo.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`,
		html.EscapeString(companyName), html.EscapeString(contactName),
		html.EscapeString(email), html.EscapeString(email),
		func() string {
			if strings.TrimSpace(phone) == "" {
				return ""
			}
			return " · " + html.EscapeString(phone)
		}(),
		html.EscapeString(orDash(projectSize)),
		html.EscapeString(orDash(message)))
	return subject, textBody, htmlBody
}

// ResetPasswordEmail renders the password-reset email. resetURL is the one-click
// link that opens the reset-password screen with the token.
func ResetPasswordEmail(firstName, companyName, resetURL string) (subject, textBody, htmlBody string) {
	subject = "Reset your Weaver360 password"
	greeting := "Hi"
	if strings.TrimSpace(firstName) != "" {
		greeting = "Hi " + strings.TrimSpace(firstName)
	}
	company := strings.TrimSpace(companyName)

	textBody = fmt.Sprintf(`%s,

We received a request to reset the password for your Weaver360 account%s.

Reset your password:
%s

This link expires in 24 hours and can only be used once. If you didn't request this, you can safely ignore this email - your password stays unchanged.

— The Weaver360 team`, greeting, companySuffix(company), resetURL)

	htmlBody = fmt.Sprintf(`<!DOCTYPE html>
<html><body style="margin:0;padding:0;background:#f4f6f5;font-family:Arial,Helvetica,sans-serif;">
  <table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background:#f4f6f5;padding:32px 0;">
    <tr><td align="center">
      <table role="presentation" width="560" cellpadding="0" cellspacing="0" style="background:#ffffff;border-radius:12px;overflow:hidden;">
        <tr><td style="background:#204b36;padding:24px 32px;">
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
        </td></tr>
        <tr><td style="padding:32px;">
          <h1 style="margin:0 0 8px;font-size:22px;color:#1a2b22;">Reset your password</h1>
          <p style="margin:0 0 24px;color:#4a5a52;font-size:15px;line-height:1.6;">%s, we received a request to reset the password for your Weaver360 account%s.</p>
          <table role="presentation" cellpadding="0" cellspacing="0" style="margin:0 0 24px;"><tr><td style="border-radius:8px;background:#204b36;">
            <a href="%s" style="display:inline-block;padding:14px 32px;color:#ffffff;font-size:15px;font-weight:bold;text-decoration:none;">Reset password</a>
          </td></tr></table>
          <p style="margin:0 0 24px;color:#8a9a92;font-size:13px;line-height:1.6;">Button not working? Copy the reset link from this email into your browser.</p>
          <p style="margin:0;color:#8a9a92;font-size:13px;line-height:1.6;">This link expires in 24 hours and can only be used once. If you didn't request this, you can safely ignore this email - your password stays unchanged.</p>
        </td></tr>
        <tr><td style="padding:20px 32px;background:#f4f6f5;color:#8a9a92;font-size:12px;">
          &copy; Weaver360 &middot; Construction management for Malawi
        </td></tr>
      </table>
    </td></tr>
  </table>
</body></html>`, html.EscapeString(greeting), html.EscapeString(companySuffix(company)), html.EscapeString(resetURL))

	return subject, textBody, htmlBody
}
