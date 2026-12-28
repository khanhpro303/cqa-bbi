package notifications

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strings"
	"time"
)

// maxEmailAttachmentBytes stays under common provider limits after base64.
const maxEmailAttachmentBytes = 10 << 20

// EmailAttachment is one file sent with an email.
type EmailAttachment struct {
	Filename    string
	ContentType string
	Data        []byte
}

// ErrEmailRouteUnusable means the saved route cannot send customer email.
var ErrEmailRouteUnusable = errors.New("email route cannot send")

// ErrEmailUnconfirmed marks (errors.Is) a failure that leaves it unknown
// whether the email went out: the line was cut while the server was taking it.
// After any other error the email certainly did not.
var ErrEmailUnconfirmed = errors.New("email may have been sent")

// emailUnconfirmed marks an error without changing what it says.
type emailUnconfirmed struct{ error }

func (e emailUnconfirmed) Unwrap() error        { return e.error }
func (e emailUnconfirmed) Is(target error) bool { return target == ErrEmailUnconfirmed }

// smtpDataError is smtpRouteError once the message is being handed over: only
// a server that answered has surely refused it.
func smtpDataError(ctx context.Context, message string, err error) error {
	var answered *textproto.Error
	if errors.As(err, &answered) {
		return smtpRouteError(ctx, message, err)
	}
	return emailUnconfirmed{smtpRouteError(ctx, message, err)}
}

// EmailRouteSender returns the sender address of an email route that can
// send now (enabled, complete, SMTP or Resend), for the UI and checks.
func EmailRouteSender(ctx context.Context, tenantID, routeID string) (string, error) {
	route, _, err := LoadRoute(ctx, tenantID, routeID)
	if err != nil {
		return "", err
	}
	if err := emailRouteUsable(route); err != nil {
		return "", err
	}
	return route.From, nil
}

func emailRouteUsable(route NotificationRoute) error {
	if route.Provider != "smtp" && route.Provider != "resend" {
		return fmt.Errorf("%w: not an email route", ErrEmailRouteUnusable)
	}
	if !route.Enabled {
		return fmt.Errorf("%w: route is paused", ErrEmailRouteUnusable)
	}
	if !route.Configured {
		return fmt.Errorf("%w: route is incomplete", ErrEmailRouteUnusable)
	}
	return nil
}

// SendRouteEmailWithAttachment sends one email through a saved SMTP or
// Resend route to the given addresses instead of the route's own
// recipients. The route only supplies the sender and credentials.
func SendRouteEmailWithAttachment(ctx context.Context, tenantID, routeID string, to []string, subject, html string, attachment EmailAttachment) error {
	if len(attachment.Data) == 0 {
		return errors.New("invalid email attachment")
	}
	return SendRouteEmailFiles(ctx, tenantID, routeID, to, subject, html, []EmailAttachment{attachment})
}

// maxEmailAttachments bounds the files of one email.
const maxEmailAttachments = 5

// SendRouteEmailFiles sends one email with 0 to 5 files through a saved
// SMTP or Resend route to the given addresses (see
// SendRouteEmailWithAttachment).
func SendRouteEmailFiles(ctx context.Context, tenantID, routeID string, to []string, subject, html string, attachments []EmailAttachment) error {
	route, secret, err := LoadRoute(ctx, tenantID, routeID)
	if err != nil {
		return err
	}
	if err := emailRouteUsable(route); err != nil {
		return err
	}
	if len(to) == 0 || len(to) > 10 {
		return errors.New("email needs 1 to 10 recipients")
	}
	for _, address := range to {
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address != address {
			return errors.New("invalid email recipient")
		}
	}
	if len(attachments) > maxEmailAttachments {
		return errors.New("too many email attachments")
	}
	total := 0
	for i := range attachments {
		attachment := &attachments[i]
		total += len(attachment.Data)
		if len(attachment.Data) == 0 || total > maxEmailAttachmentBytes ||
			attachment.Filename == "" || strings.ContainsAny(attachment.Filename, "\r\n\"/\\") {
			return errors.New("invalid email attachment")
		}
		if attachment.ContentType == "" {
			attachment.ContentType = "application/octet-stream"
		}
	}
	switch route.Provider {
	case "smtp":
		return (&smtpRouteNotifier{route: route, password: secret}).sendWithAttachments(ctx, to, subject, html, attachments)
	default:
		n := &resendNotifier{config: resendConfig{apiKey: secret, from: route.From}, to: to, client: resendHTTPClient}
		return n.sendWithAttachments(ctx, subject, html, attachments)
	}
}

func (n *smtpRouteNotifier) sendWithAttachments(ctx context.Context, to []string, subject, html string, attachments []EmailAttachment) error {
	from, err := mail.ParseAddress(n.route.From)
	if err != nil {
		return errors.New("invalid SMTP sender address")
	}
	ctx, cancel := context.WithTimeout(ctx, smtpRouteTimeout+15*time.Second)
	defer cancel()
	client, closeConnection, err := n.connect(ctx)
	if err != nil {
		return err
	}
	defer closeConnection()
	if n.route.SMTPUser != "" {
		if err := client.Auth(smtp.PlainAuth("", n.route.SMTPUser, n.password, n.route.SMTPHost)); err != nil {
			return smtpRouteError(ctx, "authentication failed", err)
		}
	}
	if err := client.Mail(from.Address); err != nil {
		return smtpRouteError(ctx, "sender was rejected", err)
	}
	for _, recipient := range to {
		if err := client.Rcpt(recipient); err != nil {
			return smtpRouteError(ctx, "recipient was rejected", err)
		}
	}
	writer, err := client.Data()
	if err != nil {
		return smtpRouteError(ctx, "message was rejected", err)
	}
	message, err := buildMIME(from.String(), to, subject, html, attachments)
	if err != nil {
		return err
	}
	if _, err := writer.Write(message); err != nil {
		return smtpDataError(ctx, "message transmission failed", err)
	}
	if err := writer.Close(); err != nil {
		return smtpDataError(ctx, "message was rejected", err)
	}
	_ = client.Quit()
	return nil
}

// buildMIMEWithAttachment writes a multipart/mixed message: the HTML body
// and one base64 attachment, with 76-character lines.
func buildMIMEWithAttachment(from string, to []string, subject, html string, attachment EmailAttachment) ([]byte, error) {
	return buildMIME(from, to, subject, html, []EmailAttachment{attachment})
}

// buildMIME writes a multipart/mixed message: the HTML body and each
// base64 attachment, with 76-character lines.
func buildMIME(from string, to []string, subject, html string, attachments []EmailAttachment) ([]byte, error) {
	var token [12]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, errors.New("could not build email boundary")
	}
	boundary := "cqa-" + hex.EncodeToString(token[:])
	cleanSubject := strings.NewReplacer("\r", " ", "\n", " ").Replace(subject)
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\n", from, strings.Join(to, ", "), mime.QEncoding.Encode("UTF-8", cleanSubject))
	fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%q\r\n\r\n", boundary)
	fmt.Fprintf(&b, "--%s\r\nContent-Type: text/html; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n", boundary)
	writeBase64Lines(&b, []byte(html))
	for _, attachment := range attachments {
		name := mime.QEncoding.Encode("UTF-8", attachment.Filename)
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s; name=\"%s\"\r\nContent-Transfer-Encoding: base64\r\nContent-Disposition: attachment; filename=\"%s\"\r\n\r\n",
			boundary, attachment.ContentType, name, name)
		writeBase64Lines(&b, attachment.Data)
	}
	fmt.Fprintf(&b, "--%s--\r\n", boundary)
	return b.Bytes(), nil
}

func writeBase64Lines(w io.Writer, data []byte) {
	encoded := base64.StdEncoding.EncodeToString(data)
	for len(encoded) > 76 {
		_, _ = io.WriteString(w, encoded[:76]+"\r\n")
		encoded = encoded[76:]
	}
	_, _ = io.WriteString(w, encoded+"\r\n")
}

type resendAttachment struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

func resendFiles(attachments []EmailAttachment) []resendAttachment {
	out := make([]resendAttachment, len(attachments))
	for i, a := range attachments {
		out[i] = resendAttachment{Filename: a.Filename, Content: base64.StdEncoding.EncodeToString(a.Data)}
	}
	return out
}

func (n *resendNotifier) sendWithAttachments(ctx context.Context, subject, html string, attachments []EmailAttachment) error {
	if err := n.HealthCheck(ctx); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, resendSendTimeout+20*time.Second)
	defer cancel()
	payload, err := json.Marshal(struct {
		From        string             `json:"from"`
		To          []string           `json:"to"`
		Subject     string             `json:"subject"`
		HTML        string             `json:"html"`
		Attachments []resendAttachment `json:"attachments,omitempty"`
	}{From: n.config.from, To: n.to, Subject: subject, HTML: html, Attachments: resendFiles(attachments)})
	if err != nil {
		return fmt.Errorf("encode Resend email: %w", err)
	}
	client := *n.client
	client.Timeout = resendSendTimeout + 20*time.Second
	n.client = &client
	resp, err := n.postEmail(ctx, payload)
	if err != nil {
		return emailUnconfirmed{err}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		hint := ""
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			hint = ": check the sending API key and verified sender domain"
		case http.StatusTooManyRequests:
			hint = ": rate limit exceeded"
		}
		err := fmt.Errorf("Resend rejected the email (HTTP %d)%s", resp.StatusCode, hint)
		if resp.StatusCode >= 500 {
			return emailUnconfirmed{err}
		}
		return err
	}
	var result struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil || strings.TrimSpace(result.ID) == "" {
		return emailUnconfirmed{errors.New("Resend response did not include an email ID")}
	}
	return nil
}
