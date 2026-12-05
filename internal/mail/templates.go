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
          <span style="color:#ffffff;font-size:20px;font-weight:bold;">Weaver360</span>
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
</body></html>`, html.EscapeString(greeting), html.EscapeString(companySuffix(company)),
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
