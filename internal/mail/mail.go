// Package mail provides transactional email delivery over SMTP.
//
// Env vars:
//
//	SMTP_HOST      — e.g. mail.suprimecluster.com (required)
//	SMTP_PORT      — 465 for implicit TLS, 587/25 for STARTTLS/plain (default 465)
//	SMTP_USER      — mailbox login (required)
//	SMTP_PASSWORD  — mailbox password (required)
//	SMTP_FROM      — From address; defaults to SMTP_USER
//	SMTP_FROM_NAME — optional display name
package mail

import (
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/smtp"
	"os"
	"strings"
	"time"
)

// BrandLogoURL is the publicly reachable URL of the Weaver360 logo, used in
// HTML email headers. Set by New() from PUBLIC_API_URL; empty falls back to
// the plain wordmark.
var BrandLogoURL string

type Mailer struct {
	host     string
	port     string
	user     string
	password string
	from     string
	fromName string
}

func New() *Mailer {
	user := os.Getenv("SMTP_USER")
	from := os.Getenv("SMTP_FROM")
	if from == "" {
		from = user
	}
	base := strings.TrimRight(os.Getenv("PUBLIC_API_URL"), "/")
	if base == "" {
		base = strings.TrimRight(os.Getenv("PAYCHANGU_CALLBACK_BASE"), "/")
	}
	if base == "" {
		base = "http://localhost:8000"
	}
	BrandLogoURL = base + "/v1/public/brand-logo"
	return &Mailer{
		host:     os.Getenv("SMTP_HOST"),
		port:     envOr("SMTP_PORT", "465"),
		user:     user,
		password: os.Getenv("SMTP_PASSWORD"),
		from:     from,
		fromName: os.Getenv("SMTP_FROM_NAME"),
	}
}

// Enabled reports whether SMTP is configured.
func (m *Mailer) Enabled() bool {
	return m.host != "" && m.user != "" && m.password != ""
}

// Send delivers a plain-text email. Returns an error if SMTP is not configured.
func (m *Mailer) Send(to, subject, body string) error {
	return m.send(to, subject, "text/plain; charset=UTF-8", body)
}

// SendHTML delivers an HTML email (with a plain-text fallback part).
func (m *Mailer) SendHTML(to, subject, textBody, htmlBody string) error {
	if !m.Enabled() {
		return fmt.Errorf("mail: SMTP is not configured")
	}
	boundary := "w360alt"
	msg := strings.Join([]string{
		"From: " + m.fromHeader(),
		"To: " + to,
		"Subject: " + subject,
		"Date: " + time.Now().UTC().Format(time.RFC1123Z),
		"Message-ID: <" + m.messageID() + ">",
		"MIME-Version: 1.0",
		"Content-Type: multipart/alternative; boundary=\"" + boundary + "\"",
		"",
		"--" + boundary,
		"Content-Type: text/plain; charset=UTF-8",
		"",
		textBody,
		"--" + boundary,
		"Content-Type: text/html; charset=UTF-8",
		"",
		htmlBody,
		"--" + boundary + "--",
	}, "\r\n")
	return m.deliver(to, m.from, []byte(msg))
}

// SendAttachment delivers an HTML email (text fallback) with one file attached.
func (m *Mailer) SendAttachment(to, subject, textBody, htmlBody, attachName, attachMime string, attachData []byte) error {
	if !m.Enabled() {
		return fmt.Errorf("mail: SMTP is not configured")
	}
	boundary := "w360mix"
	altBoundary := "w360alt"
	var b strings.Builder
	b.WriteString("From: " + m.fromHeader() + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: " + subject + "\r\n")
	b.WriteString("Date: " + time.Now().UTC().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: <" + m.messageID() + ">\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"\r\n\r\n")

	// Body part: multipart/alternative text+html
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: multipart/alternative; boundary=\"" + altBoundary + "\"\r\n\r\n")
	b.WriteString("--" + altBoundary + "\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n\r\n" + textBody + "\r\n")
	b.WriteString("--" + altBoundary + "\r\n")
	b.WriteString("Content-Type: text/html; charset=UTF-8\r\n\r\n" + htmlBody + "\r\n")
	b.WriteString("--" + altBoundary + "--\r\n")

	// Attachment part
	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: " + attachMime + "; name=\"" + attachName + "\"\r\n")
	b.WriteString("Content-Transfer-Encoding: base64\r\n")
	b.WriteString("Content-Disposition: attachment; filename=\"" + attachName + "\"\r\n\r\n")
	b.WriteString(mimeBase64(attachData))
	b.WriteString("\r\n--" + boundary + "--\r\n")

	return m.deliver(to, m.from, []byte(b.String()))
}

// mimeBase64 encodes data as base64 wrapped at 76 chars per RFC 2045.
func mimeBase64(data []byte) string {
	enc := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	b.Grow(len(enc) + len(enc)/76*2)
	for len(enc) > 76 {
		b.WriteString(enc[:76])
		b.WriteString("\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc)
	return b.String()
}

func (m *Mailer) send(to, subject, contentType, body string) error {
	if !m.Enabled() {
		return fmt.Errorf("mail: SMTP is not configured")
	}
	from := m.fromHeader()
	msg := strings.Join([]string{
		"From: " + from,
		"To: " + to,
		"Subject: " + subject,
		"Date: " + time.Now().UTC().Format(time.RFC1123Z),
		"Message-ID: <" + m.messageID() + ">",
		"MIME-Version: 1.0",
		"Content-Type: " + contentType,
		"",
		body,
	}, "\r\n")
	return m.deliver(to, m.from, []byte(msg))
}

func (m *Mailer) deliver(to, from string, msg []byte) error {
	addr := net.JoinHostPort(m.host, m.port)
	if m.port == "465" {
		return m.sendTLS(addr, from, to, msg)
	}
	return smtp.SendMail(addr, smtp.PlainAuth("", m.user, m.password, m.host), from, []string{to}, msg)
}

// sendTLS delivers over implicit TLS (port 465).
func (m *Mailer) sendTLS(addr, from, to string, msg []byte) error {
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, &tls.Config{
		ServerName: m.host,
	})
	if err != nil {
		return fmt.Errorf("mail: connect %s: %w", addr, err)
	}
	defer conn.Close()

	client, err := smtp.NewClient(conn, m.host)
	if err != nil {
		return fmt.Errorf("mail: smtp client: %w", err)
	}
	defer client.Close()

	if err := client.Auth(smtp.PlainAuth("", m.user, m.password, m.host)); err != nil {
		return fmt.Errorf("mail: auth: %w", err)
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("mail: mail from: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("mail: rcpt to: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("mail: data: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("mail: write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: close data: %w", err)
	}
	return client.Quit()
}

// messageID generates a unique-enough Message-ID for spam-filter friendliness.
func (m *Mailer) messageID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%d.%s@%s", time.Now().UnixNano(), hex.EncodeToString(b[:]), m.host)
}

func (m *Mailer) fromHeader() string {
	if m.fromName != "" {
		return fmt.Sprintf("%q <%s>", m.fromName, m.from)
	}
	return m.from
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
